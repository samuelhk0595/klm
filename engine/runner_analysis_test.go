package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestRunnerEvidenceSearchPreviewUnicode(t *testing.T) {
	for _, text := range []string{
		strings.Repeat("Ⱥ", 200) + "TARGET",
		strings.Repeat("K", 200) + "TARGET",
		strings.Repeat("Ⱥ", 200) + "KȺ-TARGET-ȺK",
	} {
		snippet, found := runnerEvidenceSearchPreview([]byte(text), "target")
		if !found || !strings.Contains(snippet, "TARGET") || !utf8.ValidString(snippet) {
			t.Fatalf("original UTF-8 match lost: %q (%v)", snippet, found)
		}
	}
	snippet, found := runnerEvidenceSearchPreview([]byte(strings.Repeat("Ⱥ", 200)+"KȺ-TARGET"), "kⱥ-target")
	if !found || !strings.Contains(snippet, "KȺ-TARGET") {
		t.Fatalf("width-changing match lost: %q (%v)", snippet, found)
	}
}

func analysisFixture(t *testing.T) (*app, runnerExecution, *adapter) {
	t.Helper()
	store, ctx, project, ordinary := delegationStorageFixture(t)
	a := &app{ctx: ctx, dir: t.TempDir(), store: store, sqlChanges: &sqliteChangeBus{}, runs: map[string]*turn{}, runtimes: map[string]*sessionRuntime{}, binaries: map[string]binary{}}
	if err := a.initializeRunner(ctx); err != nil {
		t.Fatal(err)
	}
	_, _, _, template := delegationStorageRecords(ordinary, project.Folder, "template")
	capture := runnerCapture{Purpose: runnerAnalysisPurpose, Harness: "opencode", Model: "fixture/model", Capabilities: template.Capture.ExternalCapabilities, Manifest: []map[string]any{{"name": "evidence_read", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}}, {"name": "ticket_publish_artifact", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}}}}
	execution := runnerExecution{ID: "analysis-work", IntegrationID: "integration", ProjectID: project.ID, SessionID: "analysis-parent", Generation: "1", TurnID: "analysis-turn", State: "running", Applied: capture, Desired: capture, Kind: "worker", Key: "analysis", Revision: "1"}
	parent := ordinary
	parent.ID = execution.SessionID
	parent.Role = runnerAnalysisRole
	parent.Origin = runnerOrigin
	parent.RunnerID = execution.ID
	parent.IntegrationID = execution.IntegrationID
	parent.YOLO = true
	parent.ExecutionCWD = t.TempDir()
	_, err := store.sessionTransaction(ctx, func(st *sqliteSessionTx) error {
		if _, err := st.tx.ExecContext(st.ctx, `INSERT INTO runner_integrations VALUES(?,?,?)`, execution.IntegrationID, "", "fixture-integration"); err != nil {
			return err
		}
		if err := st.createSession(parent, a.dir); err != nil {
			return err
		}
		if err := st.putRoot("native_sessions", parent.ID, nativeSession{ID: "native-analysis"}); err != nil {
			return err
		}
		return st.putRunnerExecution(execution)
	})
	if err != nil {
		t.Fatal(err)
	}
	turnCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	rootTurn := &turn{ctx: turnCtx, cancel: cancel, done: make(chan struct{}), runner: &runnerTurn{ExecutionID: execution.ID, TurnID: execution.TurnID, Capture: capture}}
	a.runs[parent.ID] = rootTurn
	p := &adapter{app: a, id: parent.ID, role: parent.Role, harness: parent.Harness, model: capture.Model, cwd: parent.ExecutionCWD, turn: rootTurn, capabilities: capture.Capabilities, yolo: true}
	return a, execution, p
}

func TestRunnerAnalysisFrozenMutationAndJobOutput(t *testing.T) {
	a, execution, p := analysisFixture(t)
	_, err := a.store.sessionTransaction(p.turn.ctx, func(st *sqliteSessionTx) error {
		_, err := st.appendEvent(execution.SessionID, event("tool", "original evidence"))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var sources []runnerEvidenceSource
	err = a.store.readSnapshot(p.turn.ctx, func(tx *sql.Tx) error {
		var e error
		page, readErr := runnerEvidenceSources(p.turn.ctx, tx, execution.ID, "")
		sources, e = page.Sources, readErr
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.store.sessionTransaction(p.turn.ctx, func(st *sqliteSessionTx) error {
		return st.patchEventMetadata(execution.SessionID, sqliteOwnedKey(execution.SessionID, "0"), func(e *Event) error { e.Title = "late mutation"; return nil })
	})
	if err != nil {
		t.Fatal(err)
	}
	err = a.store.readSnapshot(p.turn.ctx, func(tx *sql.Tx) error {
		page, err := readRunnerEvidenceEvents(p.turn.ctx, tx, execution.SessionID, map[string]string{"through": "0", "source_revision": sources[0].Revision})
		if err != nil {
			return err
		}
		if len(page.Events) != 1 || page.Events[0].Unavailable == "" || page.Events[0].Data != nil || page.Events[0].Content != nil {
			t.Fatal("mutated content was served as frozen evidence", page)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(a.dir, "runner-output")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("x", (2<<20)+100) + strings.Repeat("Ⱥ", 200) + "FULL-JOB-OUTPUT"
	job := runnerJob{ID: "job-evidence", ExecutionID: execution.ID, SourceSessionID: execution.SessionID, TurnID: execution.TurnID, Digest: delegationOutputDigest(text), Bytes: int64(len(text)), State: "completed"}
	if err := os.WriteFile(filepath.Join(root, job.ID+".log"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(job)
	if _, err := a.store.writer.Exec(`INSERT INTO runner_jobs VALUES(?,?,?,?,?,?,?)`, job.ID, execution.ID, execution.TurnID, "job-call", "intent", job.State, raw); err != nil {
		t.Fatal(err)
	}
	source := "job:" + job.ID + "@" + job.Digest
	values := url.Values{"source_id": {source}, "through": {"0"}, "query": {"full-job-output"}}
	read := func() runnerEvidencePage {
		t.Helper()
		request := httptest.NewRequest("GET", "/events?"+values.Encode(), nil)
		response := httptest.NewRecorder()
		a.runnerJobEvidenceHTTP(response, request, execution, false)
		if response.Code != 200 {
			t.Fatalf("job evidence %d %s", response.Code, response.Body.String())
		}
		var page runnerEvidencePage
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	first := read()
	if len(first.Events) != 0 || !first.HasMore {
		t.Fatal("job scan failed to yield continuation", first)
	}
	values.Set("after", first.NextAfter)
	second := read()
	if len(second.Events) != 1 || second.Events[0].Digest != job.Digest || !strings.Contains(second.Events[0].TextPreview, "FULL-JOB-OUTPUT") {
		t.Fatal("full job body was not searchable", second)
	}
	if err := os.WriteFile(filepath.Join(root, job.ID+".log"), []byte(strings.Repeat("y", len(text))), 0600); err != nil {
		t.Fatal(err)
	}
	if file, _, err := a.openRunnerEvidenceJob(p.turn.ctx, execution, source); err == nil {
		file.Close()
		t.Fatal("corrupt retained job output was served")
	}
}

func TestRunnerAnalysisSelectedSkillAssetBoundary(t *testing.T) {
	a, _, p := analysisFixture(t)
	root := t.TempDir()
	source := filepath.Join(root, "selected")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "SKILL.md"), []byte("---\nname: selected\ndescription: Fixture skill\n---\nSelected frozen guidance.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pkg, err := stableSkillPackage(root, "selected", false)
	if err != nil {
		t.Fatal(err)
	}
	skill, err := a.materializeSkill(pkg, false)
	if err != nil {
		t.Fatal(err)
	}
	p.capabilities.Skills = []SkillSnapshot{skill}
	p.capabilities.Selection.Skills = []string{skill.ID}
	sealCapabilitySnapshot(p.capabilities)
	result, err := p.readAnalysisSkill(json.RawMessage(`{"name":"selected"}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(result)
	if !strings.Contains(string(raw), "Selected frozen guidance") {
		t.Fatal("selected skill asset unavailable")
	}
	for _, input := range []string{`{"name":"unselected"}`, `{"name":"selected","path":"../outside"}`, `{"name":"selected","path":"C:\\outside"}`} {
		if _, err := p.readAnalysisSkill(json.RawMessage(input)); err == nil {
			t.Fatal("unselected/escaping asset read accepted", input)
		}
	}
	children, err := p.prepareAnalysisChildren(p.turn.ctx, DelegationRunRequest{OperationID: "skills", Children: []DelegationChildRequest{{Key: "leaf", Task: "Inspect evidence."}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(children[0].Capture.ExternalCapabilities.Skills) != 1 || children[0].Capture.ExternalCapabilities.Skills[0].Revision != skill.Revision {
		t.Fatal("helper recaptured selected skill")
	}
}

func TestRunnerAnalysisOwnedHelpersAndStop(t *testing.T) {
	a, execution, p := analysisFixture(t)
	for _, tool := range p.bridgeTools() {
		if analysisReservedTool(str(tool, "name")) && str(tool, "name") != "selected_skill_read" {
			t.Fatal("execution tool exposed", tool)
		}
	}
	for _, name := range []string{"shell_start", "job_read", "read", "write", "apply_patch", "session_create", "graph_invoke", "subagent_run"} {
		if _, err := a.runner.call(p.turn.ctx, p, name, "stale", json.RawMessage(`{}`)); err == nil {
			t.Fatal("direct call accepted", name)
		}
	}
	allowed := true
	if err := p.requestPermission(Permission{SourceID: "direct-native", Kind: "read"}, nil, func(value bool) error { allowed = value; return nil }); err != nil || allowed {
		t.Fatal("YOLO bypassed purpose at native permission dispatch", err)
	}
	if _, err := a.runner.jobCall(p.turn.ctx, p, "shell_start", "stale", json.RawMessage(`{}`)); err == nil {
		t.Fatal("direct job dispatch accepted")
	}
	var active, peak, ended atomic.Int32
	started := make(chan struct{}, 8)
	applicationCompleted := make(chan struct{})
	var questionAnswered atomic.Bool
	var controller *delegationExecution
	controller, err := newDelegationExecution(p, func(ctx context.Context, item DelegationInvocationRecord) delegationChildOutcome {
		n := active.Add(1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		childTurn := &turn{ctx: ctx, delegationChild: &delegationChildBinding{owner: controller, invocationID: item.ID}}
		child := &adapter{app: a, id: item.ChildSessionID, turn: childTurn, role: sessionRoleSubagent, harness: p.harness, capabilities: item.Capture.ExternalCapabilities}
		a.mu.Lock()
		a.runs[child.id] = childTurn
		a.mu.Unlock()
		started <- struct{}{}
		if item.Key == "a" {
			result, err := a.runner.call(ctx, child, "evidence_read", "actual-helper-call", json.RawMessage(`{"source":"frozen"}`))
			if err != nil {
				t.Error("authenticated helper application tool did not complete", err)
			} else {
				raw, _ := json.Marshal(result)
				if string(raw) != `{"citation":"frozen"}` {
					t.Error("helper received a different evidence result", string(raw))
				}
			}
			if err := child.requestQuestion(QuestionRequest{SourceID: "helper-question", Items: []QuestionItem{{ID: "question", Text: "Continue with the frozen evidence?", Custom: true}}}, func(answers [][]string, cancelled bool) error {
				questionAnswered.Store(!cancelled && len(answers) == 1 && len(answers[0]) == 1 && answers[0][0] == "continue")
				return nil
			}); err != nil {
				t.Error("helper question failed", err)
			}
			close(applicationCompleted)
		}
		<-ctx.Done()
		a.mu.Lock()
		delete(a.runs, child.id)
		a.mu.Unlock()
		active.Add(-1)
		ended.Add(1)
		return delegationChildOutcome{Outcome: DelegationCancelled, Finality: DelegationFinality{NativeSettled: true, ProcessesDrained: true, ToolCallsSettled: true}}
	})
	if err != nil {
		t.Fatal(err)
	}
	p.delegation = controller
	p.turn.delegation = controller
	request := DelegationRunRequest{OperationID: "one-batch", Children: []DelegationChildRequest{}}
	for index := 0; index < 8; index++ {
		request.Children = append(request.Children, DelegationChildRequest{Key: string(rune('a' + index)), Task: "Inspect the frozen source with citations."})
	}
	bad := request
	bad.Children = append([]DelegationChildRequest{}, request.Children...)
	bad.Children[0].AgentID = "saved-specialist"
	if _, err := p.prepareAnalysisChildren(p.turn.ctx, bad); err == nil {
		t.Fatal("saved specialist widened helper")
	}
	prepared, err := p.prepareAnalysisChildren(p.turn.ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	for _, child := range prepared {
		if len(child.Capture.ExternalCapabilities.Connections) != 0 || len(child.Capture.Config.Selection.MCPConnections) != 0 {
			t.Fatal("helper MCP selection widened")
		}
	}
	reply, err := controller.prepare(request, "native-call", "")
	if err != nil {
		t.Fatal(err)
	}
	for reply.Preparing && err == nil {
		reply, err = controller.prepared(p.turn.ctx, reply.PreparationID, "native-call", "")
	}
	if err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 4; index++ {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("helper dispatch did not start")
		}
	}
	if peak.Load() != 4 {
		t.Fatal("wrong concurrency", peak.Load())
	}
	if _, err := a.runner.call(p.turn.ctx, p, "ticket_publish_artifact", "early-report", json.RawMessage(`{"primary_report":true}`)); err == nil {
		t.Fatal("parent continued before all-child settlement")
	}
	var call runnerToolCall
	deadline := time.Now().Add(5 * time.Second)
	for {
		var raw []byte
		err := a.store.readers.QueryRow(`SELECT body FROM runner_calls WHERE execution_id=? AND json_extract(body,'$.native_call_id')=?`, execution.ID, "actual-helper-call").Scan(&raw)
		if err == nil {
			if err := json.Unmarshal(raw, &call); err != nil {
				t.Fatal(err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("helper did not enter authenticated application dispatch", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if call.ExecutionID != execution.ID || call.TurnID != execution.TurnID || !call.AnalysisHelper || call.SourceSessionID == "" || call.SourceSessionID == execution.SessionID {
		t.Fatal("helper publication/evidence identity lost", call)
	}
	for _, step := range []struct{ suffix, body string }{{"admit", `{"operation_id":"helper-admit"}`}, {"reply", `{"operation_id":"helper-reply","result":{"citation":"frozen"}}`}} {
		if step.suffix == "admit" {
			raw, _ := json.Marshal(map[string]any{"operation_id": "helper-admit", "source_session_id": call.SourceSessionID, "analysis_helper": true})
			step.body = string(raw)
		}
		if step.suffix == "reply" {
			wrong := httptest.NewRequest("POST", "/tool/reply", bytes.NewBufferString(`{"operation_id":"wrong-helper-reply","source_session_id":"unrelated","analysis_helper":true,"result":{}}`))
			wrong.SetPathValue("callId", call.ID)
			wrong.Header.Set("X-KLM-Runner-ID", execution.IntegrationID)
			response := httptest.NewRecorder()
			a.runnerToolReply(response, wrong)
			if response.Code != 409 {
				t.Fatalf("mismatched helper reply: %d %s", response.Code, response.Body.String())
			}
			raw, _ := json.Marshal(map[string]any{"operation_id": "helper-reply", "source_session_id": call.SourceSessionID, "analysis_helper": true, "result": map[string]string{"citation": "frozen"}})
			step.body = string(raw)
		}
		request := httptest.NewRequest("POST", "/tool/"+step.suffix, bytes.NewBufferString(step.body))
		request.SetPathValue("callId", call.ID)
		request.Header.Set("X-KLM-Runner-ID", execution.IntegrationID)
		response := httptest.NewRecorder()
		if step.suffix == "admit" {
			a.runnerAdmitEffect(response, request)
		} else {
			a.runnerToolReply(response, request)
		}
		if response.Code != 202 {
			t.Fatalf("helper %s: %d %s", step.suffix, response.Code, response.Body.String())
		}
	}
	select {
	case <-applicationCompleted:
	case <-time.After(5 * time.Second):
		t.Fatal("helper did not receive its admitted application result")
	}
	var requestID string
	if err := a.store.readers.QueryRow(`SELECT id FROM runner_requests WHERE execution_id=? AND json_extract(body,'$.source_session_id')=? AND state='pending'`, execution.ID, call.SourceSessionID).Scan(&requestID); err != nil {
		t.Fatal("helper human request was not retained under the runner", err)
	}
	questionRequest := httptest.NewRequest("POST", "/request/reply", bytes.NewBufferString(`{"operation_id":"helper-answer","answer":{"answers":[["continue"]]}}`))
	questionRequest.SetPathValue("requestId", requestID)
	questionRequest.Header.Set("X-KLM-Runner-ID", execution.IntegrationID)
	questionResponse := httptest.NewRecorder()
	a.runnerRequestReply(questionResponse, questionRequest)
	if questionResponse.Code != 202 || !questionAnswered.Load() {
		t.Fatalf("helper owning question reply failed: %d %s", questionResponse.Code, questionResponse.Body.String())
	}
	var members []DelegationInvocationRecord
	err = a.store.readSnapshot(p.turn.ctx, func(tx *sql.Tx) error {
		var e error
		members, e = (&sqliteSessionTx{ctx: p.turn.ctx, tx: tx}).delegationMembers(reply.Receipt.BatchID)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	childTurn := &turn{ctx: p.turn.ctx, delegationChild: &delegationChildBinding{owner: controller, invocationID: members[0].ID}}
	child := &adapter{app: a, id: members[0].ChildSessionID, turn: childTurn, role: sessionRoleSubagent, capabilities: members[0].Capture.ExternalCapabilities}
	if !child.sessionAnalysis() {
		t.Fatal("helper purpose lost")
	}
	if _, err := child.prepareAnalysisChildren(p.turn.ctx, request); err == nil {
		t.Fatal("helper recursed")
	}
	for _, raw := range []string{`{"primary_report":true}`, `{"PRIMARY_REPORT":true}`} {
		if _, err := a.runner.call(p.turn.ctx, child, "ticket_publish_artifact", "publish", json.RawMessage(raw)); err == nil {
			t.Fatal("helper designated primary report")
		}
	}
	for _, tool := range child.bridgeTools() {
		if analysisReservedTool(str(tool, "name")) && str(tool, "name") != "selected_skill_read" {
			t.Fatal("helper native tool exposed", tool)
		}
	}
	// Cancellation must join both the running slots and all queued children.
	p.turn.cancel()
	if err := controller.close(); err != nil {
		t.Fatal(err)
	}
	if active.Load() != 0 || ended.Load() != 4 {
		t.Fatal("Stop returned before running helpers drained")
	}
	err = a.store.readSnapshot(context.Background(), func(tx *sql.Tx) error {
		st := &sqliteSessionTx{ctx: context.Background(), tx: tx}
		items, err := st.delegationMembers(reply.Receipt.BatchID)
		if err != nil {
			return err
		}
		for _, item := range items {
			if item.State != DelegationInvocationTerminal || !item.Finality.Confirmed() || item.AnalysisExecutionID != execution.ID {
				t.Fatalf("helper not settled/bound: %+v", item)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRunnerAnalysisEvidenceGenerationsDescendantsAndChunks(t *testing.T) {
	a, execution, p := analysisFixture(t)
	var oldID, childID, unrelatedID string
	_, err := a.store.sessionTransaction(p.turn.ctx, func(st *sqliteSessionTx) error {
		parent, err := st.sessionMeta(execution.SessionID)
		if err != nil {
			return err
		}
		old := parent
		old.ID = "earlier-generation"
		oldID = old.ID
		if err := st.createSession(old, a.dir); err != nil {
			return err
		}
		if _, err := st.tx.ExecContext(st.ctx, `INSERT INTO runner_generations VALUES(?,?,?)`, execution.ID, "0", old.ID); err != nil {
			return err
		}
		child := newTopLevelSession(execution.ProjectID, "Retained native child", "Ungrouped", "opencode", "fixture/model", "")
		child.ID = "native-child"
		child.ParentID = old.ID
		child.Role = sessionRoleSubagent
		childID = child.ID
		if err := st.createSession(child, a.dir); err != nil {
			return err
		}
		other := newTopLevelSession(execution.ProjectID, "Unrelated", "Ungrouped", "opencode", "fixture/model", "")
		unrelatedID = other.ID
		if err := st.createSession(other, a.dir); err != nil {
			return err
		}
		if _, err := st.appendEvent(old.ID, event("unknown_future_type", "Retained unknown event.")); err != nil {
			return err
		}
		_, err = st.appendEvent(child.ID, event("tool_error", strings.Repeat("x", (2<<20)+400)+strings.Repeat("Ⱥ", 200)+"DEEP-BOUNDARY-ERROR"+strings.Repeat("z", 100)))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	err = a.store.readSnapshot(p.turn.ctx, func(tx *sql.Tx) error {
		sourcePage, err := runnerEvidenceSources(p.turn.ctx, tx, execution.ID, "")
		sources := sourcePage.Sources
		if err != nil {
			return err
		}
		found := map[string]runnerEvidenceSource{}
		for _, source := range sources {
			found[source.SessionID] = source
		}
		if found[oldID].Generation != "0" || found[childID].ParentSourceID != found[oldID].SourceID || len(found[childID].Coverage) == 0 {
			t.Fatal("generation/native parent or coverage lost", sources)
		}
		if err := runnerEvidenceOwned(p.turn.ctx, tx, execution.ID, unrelatedID); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("unrelated source admitted", err)
		}
		values := map[string]string{"through": "0", "query": "deep-boundary-error"}
		first, err := readRunnerEvidenceEvents(p.turn.ctx, tx, childID, values)
		if err != nil {
			return err
		}
		if len(first.Events) != 0 || !first.HasMore || !strings.Contains(first.NextAfter, ":") {
			t.Fatal("large scan failed to yield empty continuation", first)
		}
		values["after"] = first.NextAfter
		second, err := readRunnerEvidenceEvents(p.turn.ctx, tx, childID, values)
		if err != nil {
			return err
		}
		if len(second.Events) != 1 || second.Events[0].Digest == "" || second.Events[0].Content == nil || !strings.Contains(second.Events[0].TextPreview, "DEEP-BOUNDARY-ERROR") {
			t.Fatal("full output beyond preview unavailable", second)
		}
		chunk, err := readSQLiteContent(p.turn.ctx, tx, "session_events", second.Events[0].Content.Key, second.Events[0].Digest, 2<<20, sqliteContentChunkBytes)
		if err != nil {
			return err
		}
		if !strings.Contains(string(chunk.Data), "DEEP-BOUNDARY-ERROR") {
			t.Fatal("digest-bound full content missing")
		}
		unknown, err := readRunnerEvidenceEvents(p.turn.ctx, tx, oldID, map[string]string{"through": "0"})
		if err != nil {
			return err
		}
		if len(unknown.Events) != 1 || unknown.Events[0].Type != "unknown_future_type" {
			t.Fatal("unknown event filtered")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.store.sessionTransaction(p.turn.ctx, func(st *sqliteSessionTx) error {
		parent, err := st.sessionMeta(execution.SessionID)
		if err != nil {
			return err
		}
		for index := 0; index < 130; index++ {
			session := parent
			session.ID = "paged-generation-" + strconv.Itoa(index)
			if err := st.createSession(session, a.dir); err != nil {
				return err
			}
			if _, err := st.tx.ExecContext(st.ctx, `INSERT INTO runner_generations VALUES(?,?,?)`, execution.ID, strconv.Itoa(index+2), session.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		var page runnerEvidenceSourcesPage
		err := a.store.readSnapshot(p.turn.ctx, func(tx *sql.Tx) error {
			var err error
			page, err = runnerEvidenceSources(p.turn.ctx, tx, execution.ID, cursor)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, source := range page.Sources {
			if seen[source.SourceID] {
				t.Fatal("source pagination repeated ownership", source)
			}
			seen[source.SourceID] = true
		}
		if !page.HasMore {
			break
		}
		cursor = page.NextAfter
		if pages > 4 {
			t.Fatal("source pagination did not terminate")
		}
	}
	if len(seen) != 133 || pages != 2 {
		t.Fatalf("all retained generations/descendants not enumerated: sources=%d pages=%d", len(seen), pages)
	}
	request := httptest.NewRequest("GET", "/history?source_session_id="+unrelatedID, nil)
	if _, err := a.runnerHistorySession(request, execution); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("unrelated analysis history admitted", err)
	}
}
