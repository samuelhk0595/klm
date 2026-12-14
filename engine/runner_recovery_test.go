package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func runnerRecoveryFixture(t *testing.T, kinds ...string) (*app, runnerExecution, nativeSession) {
	t.Helper()
	kind := "worker"
	if len(kinds) > 0 {
		kind = kinds[0]
	}
	a, execution := runnerRegressionApp(t, kind, "pi")
	execution.State, execution.RecoveryPolicy = "interrupted", "resume_drained"
	execution.ProcessesDrained = true
	execution.Applied.Harness = "pi"
	execution.Desired = execution.Applied
	if err := a.bindRunnerProjectGit(a.ctx, &execution); err != nil {
		t.Fatal(err)
	}
	native := nativeSession{ID: "original-pi-context", Path: filepath.Join(t.TempDir(), "original.jsonl")}
	_, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
		meta, err := st.sessionMeta(execution.SessionID)
		if err != nil {
			return err
		}
		meta.Harness = "pi"
		cwd, err := st.conversationDirectory(meta)
		if err != nil {
			return err
		}
		header := runnerRawJSON(map[string]string{"type": "session", "id": native.ID, "cwd": cwd})
		if err := os.WriteFile(native.Path, append(header, '\n'), 0600); err != nil {
			return err
		}
		if err := st.putSessionMeta(meta); err != nil {
			return err
		}
		if err := st.putRoot("native_sessions", execution.SessionID, native); err != nil {
			return err
		}
		return st.putRunnerExecution(execution)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.writer.Exec(`INSERT INTO runner_integrations VALUES(?,?,?)`, execution.IntegrationID, "", newID()); err != nil {
		t.Fatal(err)
	}
	execution, err = a.store.readRunnerExecution(a.ctx, execution.ID)
	if err != nil {
		t.Fatal(err)
	}
	return a, execution, native
}

func runnerRecoveryCall(t *testing.T, a *app, execution runnerExecution, state string) runnerToolCall {
	t.Helper()
	call := runnerToolCall{
		ID: newID(), ExecutionID: execution.ID, TurnID: execution.TurnID, NativeCallID: newID(),
		Name: "team_member_report", State: state, Arguments: json.RawMessage(`{"private":"argument"}`),
	}
	if _, err := a.store.writer.Exec(`INSERT INTO runner_calls VALUES(?,?,?,?,?,?)`,
		call.ID, call.ExecutionID, call.TurnID, call.NativeCallID, "digest", runnerRawJSON(call)); err != nil {
		t.Fatal(err)
	}
	return call
}

func runnerRecoveryRequest(t *testing.T, a *app, execution runnerExecution, body runnerResumeRequest) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", "http://localhost/api/runner/work/"+execution.ID+"/resume", bytes.NewReader(runnerRawJSON(body)))
	r.Header.Set("X-KLM-Runner-ID", execution.IntegrationID)
	w := httptest.NewRecorder()
	mux := http.NewServeMux()
	a.runnerRoutes(mux)
	mux.ServeHTTP(w, r)
	return w
}

func runnerRecoveryFences(execution runnerExecution, operation string) runnerResumeRequest {
	return runnerResumeRequest{
		OperationID: operation, ExpectedRevision: execution.Revision, ExpectedTurnID: execution.TurnID,
		ExpectedSessionID: execution.SessionID, ExpectedGeneration: execution.Generation,
	}
}

func runnerRecoveryResult(t *testing.T, response *httptest.ResponseRecorder) (runnerOperation, runnerResumeResult) {
	t.Helper()
	var receipt runnerOperation
	var result runnerResumeResult
	if response.Code != 202 || json.Unmarshal(response.Body.Bytes(), &receipt) != nil || json.Unmarshal(receipt.Result, &result) != nil {
		t.Fatalf("invalid resume response: %d %s", response.Code, response.Body.String())
	}
	return receipt, result
}

func runnerRecoveryInputCount(t *testing.T, a *app, execution runnerExecution) int {
	t.Helper()
	var count int
	err := a.store.readers.QueryRow(`SELECT count(*) FROM runner_inputs WHERE execution_id=? AND source_id=?`,
		execution.ID, "recovery/"+execution.TurnID).Scan(&count)
	if err != nil {
		t.Fatal(err)
	}
	return count
}

func TestRunnerRecoveryLateReplyThenJobSettlement(t *testing.T) {
	a, execution, _ := runnerRecoveryFixture(t)
	call := runnerRecoveryCall(t, a, execution, "admitted")
	job := runnerRegressionJob(t, a, execution, "running")
	a.runner.jobs[job.ID] = &runnerLiveJob{} // Existing live job must never be cold-drained.
	defer delete(a.runner.jobs, job.ID)
	active := &turn{ctx: a.ctx, runner: &runnerTurn{ExecutionID: execution.ID, TurnID: execution.TurnID}}
	a.runs[execution.SessionID] = active
	a.mu.Lock()
	a.runner.finishedLocked(&adapter{app: a, id: execution.SessionID, turn: active, processesDrained: true}, errors.New("generic native failure"))
	delete(a.runs, execution.SessionID)
	a.mu.Unlock()
	current, err := a.store.readRunnerExecution(a.ctx, execution.ID)
	if err != nil || current.RecoveryBlocked != "application_call_unsettled" || !strings.Contains(current.Error, "settlement") {
		t.Fatal("native failure erased settlement cause", current, err)
	}
	if !slices.Contains(current.Interruption.Blockers, "owned_jobs_running") {
		t.Fatal("concurrent blocker was omitted", current.Interruption)
	}
	r := httptest.NewRequest("POST", "http://localhost/api/runner/tool-calls/"+call.ID+"/reply",
		bytes.NewReader(runnerRawJSON(map[string]any{"operation_id": "late-result", "result": map[string]bool{"recorded": true}})))
	r.Header.Set("X-KLM-Runner-ID", execution.IntegrationID)
	mux := http.NewServeMux()
	a.runnerRoutes(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	current, _ = a.store.readRunnerExecution(a.ctx, execution.ID)
	if current.State != "interrupted" || current.Interruption.Status != "pending" || runnerRecoveryInputCount(t, a, execution) != 0 {
		t.Fatal("late reply bypassed running job", current)
	}
	job.State = "completed"
	a.runner.jobCompleted(job)
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	current, _ = a.store.readRunnerExecution(a.ctx, execution.ID)
	if current.State != "idle" || current.SessionID != execution.SessionID || current.Generation != execution.Generation {
		t.Fatal("original-context continuation was not retained", current)
	}
	if runnerRecoveryInputCount(t, a, execution) != 1 || current.Interruption.Cause != "application_call_unsettled" {
		t.Fatal("duplicate continuation or lost original cause", current)
	}
	if len(a.runner.recoveryWake) < 2 {
		t.Fatal("settlement did not signal reevaluation")
	}
	var evidence []byte
	if err := a.store.readers.QueryRow(`SELECT body FROM runner_calls WHERE id=?`, call.ID).Scan(&evidence); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(evidence, []byte(`"recorded":true`)) || !bytes.Contains(evidence, call.Arguments) {
		t.Fatal("original call evidence changed", string(evidence))
	}
}

func TestRunnerRecoveryReceiptReplayAndFences(t *testing.T) {
	a, execution, _ := runnerRecoveryFixture(t)
	call := runnerRecoveryCall(t, a, execution, "admitted")
	body := runnerRecoveryFences(execution, "pending-resume")
	receipt, result := runnerRecoveryResult(t, runnerRecoveryRequest(t, a, execution, body))
	if result.Status != "pending" || result.Reason != "application_call_unsettled" {
		t.Fatal(result)
	}
	call.State, call.Reply = "replied", json.RawMessage(`{"retained":true}`)
	if _, err := a.store.writer.Exec(`UPDATE runner_calls SET body=? WHERE id=?`, runnerRawJSON(call), call.ID); err != nil {
		t.Fatal(err)
	}
	replayed, replayResult := runnerRecoveryResult(t, runnerRecoveryRequest(t, a, execution, body))
	if !bytes.Equal(receipt.Result, replayed.Result) || replayResult.Status != "pending" {
		t.Fatal("pending receipt changed after settlement", replayed)
	}
	changedBody := body
	changedBody.ExpectedGeneration = "other-generation"
	if w := runnerRecoveryRequest(t, a, execution, changedBody); w.Code != 409 {
		t.Fatal("operation digest reuse succeeded", w.Code, w.Body.String())
	}
	if w := runnerRecoveryRequest(t, a, execution, runnerRecoveryFences(execution, "stale")); w.Code != 409 {
		t.Fatal("stale revision was accepted", w.Code, w.Body.String())
	}
	current, _ := a.store.readRunnerExecution(a.ctx, execution.ID)
	acceptedBody := runnerRecoveryFences(current, "accepted-resume")
	accepted, acceptedResult := runnerRecoveryResult(t, runnerRecoveryRequest(t, a, execution, acceptedBody))
	if acceptedResult.Status != "accepted" || acceptedResult.Revision == current.Revision {
		t.Fatal(acceptedResult)
	}
	_, replayAccepted := runnerRecoveryResult(t, runnerRecoveryRequest(t, a, execution, acceptedBody))
	if !bytes.Equal(accepted.Result, runnerRawJSON(replayAccepted)) || runnerRecoveryInputCount(t, a, execution) != 1 {
		t.Fatal("accepted receipt did not replay exactly")
	}
	current, _ = a.store.readRunnerExecution(a.ctx, execution.ID)
	if w := runnerRecoveryRequest(t, a, execution, runnerRecoveryFences(current, "second-operation")); w.Code != 409 {
		t.Fatal("second operation reopened the same boundary", w.Code, w.Body.String())
	}
	if err := a.initializeRunner(a.ctx); err != nil {
		t.Fatal(err)
	}
	restarted, _ := runnerRecoveryResult(t, runnerRecoveryRequest(t, a, execution, acceptedBody))
	if !bytes.Equal(restarted.Result, accepted.Result) || runnerRecoveryInputCount(t, a, execution) != 1 {
		t.Fatal("restart lost the original receipt or duplicated continuation")
	}
}

func TestRunnerRecoverySafetyGates(t *testing.T) {
	cases := []struct {
		name   string
		reason string
		mutate func(*testing.T, *app, *runnerExecution, nativeSession)
	}{
		{name: "mcp", reason: "mcp_result_unknown", mutate: func(t *testing.T, a *app, e *runnerExecution, _ nativeSession) {
			call := runnerRecoveryCall(t, a, *e, "mcp_unknown")
			call.Name, call.Arguments = "__mcp/tool", json.RawMessage(`{"operation":"call"}`)
			_, err := a.store.writer.Exec(`UPDATE runner_calls SET body=? WHERE id=?`, runnerRawJSON(call), call.ID)
			if err != nil {
				t.Fatal(err)
			}
		}},
		{name: "job_unknown", reason: "owned_job_outcome_unknown", mutate: func(t *testing.T, a *app, e *runnerExecution, _ nativeSession) {
			runnerRegressionJob(t, a, *e, "unknown")
		}},
		{name: "job_drained_unknown_exit", reason: "owned_job_outcome_unknown", mutate: func(t *testing.T, a *app, e *runnerExecution, _ nativeSession) {
			runnerRegressionJob(t, a, *e, "interrupted")
		}},
		{name: "permission", reason: "human_decision_required", mutate: func(t *testing.T, a *app, e *runnerExecution, _ nativeSession) {
			_, err := a.store.writer.Exec(`INSERT INTO runner_requests VALUES(?,?,?,?,?,?,NULL)`, "human", e.ID, "native-request", "pending_permissions", "unavailable", []byte(`{"private":"secret prompt"}`))
			if err != nil {
				t.Fatal(err)
			}
		}},
		{name: "question", reason: "human_decision_required", mutate: func(t *testing.T, a *app, e *runnerExecution, _ nativeSession) {
			_, err := a.store.writer.Exec(`INSERT INTO runner_requests VALUES(?,?,?,?,?,?,NULL)`, "human", e.ID, "native-request", "pending_questions", "pending", []byte(`{}`))
			if err != nil {
				t.Fatal(err)
			}
		}},
		{name: "drainage", reason: "native_process_drainage_unconfirmed", mutate: func(_ *testing.T, _ *app, e *runnerExecution, _ nativeSession) { e.ProcessesDrained = false }},
		{name: "cancelled", reason: "cancelled_or_sealed", mutate: func(_ *testing.T, _ *app, e *runnerExecution, _ nativeSession) { e.CancelRequested = true }},
		{name: "non_opted", reason: "recovery_policy_required", mutate: func(_ *testing.T, _ *app, e *runnerExecution, _ nativeSession) { e.RecoveryPolicy = "" }},
		{name: "configuration", reason: "configuration_changed", mutate: func(_ *testing.T, _ *app, e *runnerExecution, _ nativeSession) { e.Desired.Model = "changed-model" }},
		{name: "workspace", reason: "workspace_unavailable", mutate: func(t *testing.T, a *app, e *runnerExecution, _ nativeSession) {
			project, err := a.store.readProjectMeta(a.ctx, e.ProjectID)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(project.Folder); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "git_capture", reason: "git_identity_capture_missing", mutate: func(_ *testing.T, _ *app, e *runnerExecution, _ nativeSession) { e.ProjectGit = nil }},
		{name: "missing_context", reason: "original_native_context_missing", mutate: func(t *testing.T, _ *app, _ *runnerExecution, n nativeSession) {
			if err := os.Remove(n.Path); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "wrong_context", reason: "original_context_identity_changed", mutate: func(t *testing.T, _ *app, _ *runnerExecution, n nativeSession) {
			if err := os.WriteFile(n.Path, []byte(`{"type":"session","id":"other","cwd":"other"}`), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "group_seal", reason: "cancelled_or_sealed", mutate: func(t *testing.T, a *app, e *runnerExecution, _ nativeSession) {
			e.InstanceKey = "sealed-instance"
			_, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
				_, err := st.runnerReceipt(e.IntegrationID, runnerGroupRecordID(e.InstanceKey), "seal", runnerGroup{InstanceKey: e.InstanceKey, ProjectID: e.ProjectID, CancelRequested: true, Executions: []runnerExecution{}})
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, execution, native := runnerRecoveryFixture(t)
			tc.mutate(t, a, &execution, native)
			if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error { return st.putRunnerExecution(execution) }); err != nil {
				t.Fatal(err)
			}
			execution, _ = a.store.readRunnerExecution(a.ctx, execution.ID)
			_, result := runnerRecoveryResult(t, runnerRecoveryRequest(t, a, execution, runnerRecoveryFences(execution, "blocked")))
			if result.Status != "blocked" || result.Reason != tc.reason || runnerRecoveryInputCount(t, a, execution) != 0 {
				t.Fatal("gate bypassed", result)
			}
			diagnostic := string(runnerRawJSON(result.Execution.Interruption))
			if strings.Contains(diagnostic, "secret prompt") || strings.Contains(diagnostic, "private") {
				t.Fatal("diagnostic exposed a payload", diagnostic)
			}
		})
	}
}

func TestRunnerRecoveryAutomaticExplicitRace(t *testing.T) {
	a, execution, _ := runnerRecoveryFixture(t)
	call := runnerRecoveryCall(t, a, execution, "replied")
	call.ReplyTimedOut, call.Reply = true, json.RawMessage(`{"retained":true}`)
	if _, err := a.store.writer.Exec(`UPDATE runner_calls SET body=? WHERE id=?`, runnerRawJSON(call), call.ID); err != nil {
		t.Fatal(err)
	}
	body := runnerRecoveryFences(execution, "racing-resume")
	var group sync.WaitGroup
	group.Add(2)
	var automaticErr error
	var response *httptest.ResponseRecorder
	go func() { defer group.Done(); automaticErr = a.reconcileRunnerExecutions(a.ctx, true, execution.ID) }()
	go func() { defer group.Done(); response = runnerRecoveryRequest(t, a, execution, body) }()
	group.Wait()
	if automaticErr != nil || (response.Code != 202 && response.Code != 409) {
		t.Fatal(automaticErr, response.Code, response.Body.String())
	}
	if runnerRecoveryInputCount(t, a, execution) != 1 {
		t.Fatal("concurrent admission duplicated recovery")
	}
}

func TestRunnerRecoveryOriginalReferenceClaimFence(t *testing.T) {
	a, execution, native := runnerRecoveryFixture(t)
	_, result := runnerRecoveryResult(t, runnerRecoveryRequest(t, a, execution, runnerRecoveryFences(execution, "accepted")))
	if result.Status != "accepted" {
		t.Fatal(result)
	}
	if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
		native.ID = "replacement-context"
		return st.putRoot("native_sessions", execution.SessionID, native)
	}); err != nil {
		t.Fatal(err)
	}
	a.binaries["pi"] = binary{path: "must-never-launch"}
	a.mu.Lock()
	err := a.runner.scheduleLocked(execution.ID)
	a.mu.Unlock()
	current, _ := a.store.readRunnerExecution(a.ctx, execution.ID)
	if err != nil || current.State != "interrupted" || current.RecoveryBlocked != "original_context_identity_changed" || len(a.runs) != 0 {
		t.Fatal("native reference was replaced", current, err)
	}
	var state string
	if err := a.store.readers.QueryRow(`SELECT state FROM runner_inputs WHERE execution_id=?`, execution.ID).Scan(&state); err != nil || state != "retained" {
		t.Fatal("invalid reference consumed recovery input", state, err)
	}
}

func TestRunnerRecoveryRetainedHumanAnswerIsNotDelivery(t *testing.T) {
	a, execution, _ := runnerRecoveryFixture(t)
	originalRequestID := revision([]byte(execution.ID + "/pending_permissions/original-request"))
	if _, err := a.store.writer.Exec(`INSERT INTO runner_requests VALUES(?,?,?,?,?,?,?)`, originalRequestID, execution.ID, "original-request", "pending_permissions", "delivery_failed", []byte(`{"kind":"permission"}`), []byte(`{"decision":"once"}`)); err != nil {
		t.Fatal(err)
	}
	_, result := runnerRecoveryResult(t, runnerRecoveryRequest(t, a, execution, runnerRecoveryFences(execution, "answered")))
	if result.Status != "accepted" || result.Execution.Interruption.Settlement.CallbackConfirmed {
		t.Fatal(result)
	}
	var state string
	if err := a.store.readers.QueryRow(`SELECT state FROM runner_requests WHERE id=?`, originalRequestID).Scan(&state); err != nil || state != "delivery_failed" {
		t.Fatal("fabricated callback delivery", state, err)
	}
	var payload []byte
	if err := a.store.readers.QueryRow(`SELECT body FROM runner_inputs WHERE execution_id=?`, execution.ID).Scan(&payload); err != nil || !bytes.Contains(payload, []byte("callback_lost")) {
		t.Fatal("missing lost callback evidence", err)
	}
	current, _ := a.store.readRunnerExecution(a.ctx, execution.ID)
	current.TurnID, current.State = "new-native-turn", "running"
	a.mu.Lock()
	err := a.writeSQLLocked(a.ctx, func(st *sqliteSessionTx) error {
		if err := st.putRunnerExecution(current); err != nil {
			return err
		}
		permission := Permission{ID: "original-request", Title: "Fresh native callback", Decisions: []string{"once", "reject"}}
		return st.putRecord("pending_permissions", sqliteOwnedKey(current.SessionID, permission.ID), current.SessionID, permission.ID, -1, permission)
	})
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	freshRequestID := revision([]byte(originalRequestID + "/" + current.TurnID))
	var unanswered bool
	if err := a.store.readers.QueryRow(`SELECT state,reply IS NULL FROM runner_requests WHERE id=?`, freshRequestID).Scan(&state, &unanswered); err != nil || state != "pending" || !unanswered {
		t.Fatal("re-established callback inherited an old human answer", state, unanswered, err)
	}
}

func TestRunnerRecoveryMissingNativeStorageIsNotIdentityProof(t *testing.T) {
	a, execution, _ := runnerRecoveryFixture(t)
	if _, err := a.store.writer.Exec(`DELETE FROM data_native_sessions WHERE id=?`, execution.SessionID); err != nil {
		t.Fatal(err)
	}
	_, result := runnerRecoveryResult(t, runnerRecoveryRequest(t, a, execution, runnerRecoveryFences(execution, "missing-storage")))
	if result.Status != "blocked" || result.Reason != "original_native_context_missing" {
		t.Fatal(result)
	}
	if err := a.store.readSnapshot(a.ctx, func(tx *sql.Tx) error {
		n, err := (&sqliteSessionTx{ctx: a.ctx, tx: tx}).native(execution.SessionID)
		if n.ID != "" {
			t.Fatal("created replacement context", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerRecoveryReplyBeforeFinalization(t *testing.T) {
	a, execution, _ := runnerRecoveryFixture(t)
	call := runnerRecoveryCall(t, a, execution, "replied")
	call.ReplyTimedOut, call.Reply = true, json.RawMessage(`{"result":"already recorded"}`)
	if _, err := a.store.writer.Exec(`UPDATE runner_calls SET body=? WHERE id=?`, runnerRawJSON(call), call.ID); err != nil {
		t.Fatal(err)
	}
	active := &turn{ctx: a.ctx, runner: &runnerTurn{ExecutionID: execution.ID, TurnID: execution.TurnID}}
	a.mu.Lock()
	a.runner.finishedLocked(&adapter{app: a, id: execution.SessionID, turn: active, processesDrained: true}, errors.New("native timeout"))
	a.mu.Unlock()
	current, _ := a.store.readRunnerExecution(a.ctx, execution.ID)
	if current.RecoveryBlocked != "application_reply_timeout" {
		t.Fatal("reply before finalization lost eligibility", current)
	}
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	if runnerRecoveryInputCount(t, a, execution) != 1 {
		t.Fatal("settled timeout did not admit continuation")
	}
}

func TestRunnerRecoveryLegacyEvidenceAndNoGenericSweep(t *testing.T) {
	for _, lateReply := range []bool{false, true} {
		t.Run(map[bool]string{false: "no_settlement_evidence", true: "late_reply_evidence"}[lateReply], func(t *testing.T) {
			a, execution, _ := runnerRecoveryFixture(t)
			execution.RecoveryBlocked = "native_resume_failed"
			execution.Error = "arbitrary legacy interruption text"
			if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
				return st.putRunnerExecution(execution)
			}); err != nil {
				t.Fatal(err)
			}
			if lateReply {
				call := runnerRecoveryCall(t, a, execution, "replied")
				if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
					return st.runnerEvent(execution, "tool_reply", call)
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
				t.Fatal(err)
			}
			want := 0
			if lateReply {
				want = 1
			}
			if got := runnerRecoveryInputCount(t, a, execution); got != want {
				t.Fatalf("legacy recovery count %d, want %d", got, want)
			}
		})
	}
}

func TestRunnerRecoveryProviderRefusalRemainsInterrupted(t *testing.T) {
	a, execution, _ := runnerRecoveryFixture(t)
	_, result := runnerRecoveryResult(t, runnerRecoveryRequest(t, a, execution, runnerRecoveryFences(execution, "admitted")))
	if result.Status != "accepted" {
		t.Fatal(result)
	}
	current, _ := a.store.readRunnerExecution(a.ctx, execution.ID)
	current.TurnID, current.State = "continuation-native-turn", "running"
	if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error { return st.putRunnerExecution(current) }); err != nil {
		t.Fatal(err)
	}
	active := &turn{ctx: a.ctx, runner: &runnerTurn{ExecutionID: execution.ID, TurnID: current.TurnID}}
	a.mu.Lock()
	a.runner.finishedLocked(&adapter{app: a, id: current.SessionID, turn: active, processesDrained: true}, errors.New("provider refused stored session"))
	a.mu.Unlock()
	current, _ = a.store.readRunnerExecution(a.ctx, execution.ID)
	eligible, err := a.runner.automaticRecoveryEligible(a.ctx, current)
	if err != nil || eligible || current.State != "interrupted" || current.Interruption.Attempt != "provider_resume_failed" {
		t.Fatal("provider refusal broadened technical retries", current, err)
	}
	_, replay := runnerRecoveryResult(t, runnerRecoveryRequest(t, a, execution, runnerRecoveryFences(execution, "admitted")))
	if replay.Status != "accepted" {
		t.Fatal("native refusal changed admitted receipt", replay)
	}
}

func TestRunnerRecoveryCodexStorageReader(t *testing.T) {
	t.Setenv("KLM_USER_SKILLS_DIR", t.TempDir())
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, refusal := range []bool{false, true} {
		t.Run(map[bool]string{false: "retained", true: "provider_refusal"}[refusal], func(t *testing.T) {
			t.Setenv("KLM_RECOVERY_CODEX_FIXTURE", "1")
			if refusal {
				t.Setenv("KLM_RECOVERY_CODEX_REFUSE", "1")
			}
			proof := runnerRecoveryProof{Native: nativeSession{ID: "stored-thread"}, CWD: t.TempDir()}
			b := binary{path: executable, args: []string{"-test.run=^TestRunnerRecoveryCodexReaderHelper$", "--"}}
			reason := runnerCodexRecoveryReference(context.Background(), b, proof)
			if (!refusal && reason != "") || (refusal && reason == "") {
				t.Fatal("provider storage was not checked", reason)
			}
		})
	}
}

func TestRunnerRecoveryRejectsWrongOwnerMalformedAndStaleIdentity(t *testing.T) {
	a, execution, _ := runnerRecoveryFixture(t)
	body := runnerRecoveryFences(execution, "request")
	for _, field := range []string{"revision", "generation", "session", "turn", "missing"} {
		changed := body
		changed.OperationID += "/" + field
		want := 409
		switch field {
		case "revision":
			changed.ExpectedRevision = "0"
			want = 400
		case "generation":
			changed.ExpectedGeneration = "2"
		case "session":
			changed.ExpectedSessionID = "other-session"
		case "turn":
			changed.ExpectedTurnID = "other-turn"
		case "missing":
			changed.ExpectedSessionID = ""
			want = 400
		}
		w := runnerRecoveryRequest(t, a, execution, changed)
		if w.Code != want {
			t.Fatal(field, w.Code, w.Body.String())
		}
	}
	otherOwner := newID()
	if _, err := a.store.writer.Exec(`INSERT INTO runner_integrations VALUES(?,?,?)`, otherOwner, "", newID()); err != nil {
		t.Fatal(err)
	}
	other := execution
	other.IntegrationID = otherOwner
	if w := runnerRecoveryRequest(t, a, other, body); w.Code != 404 {
		t.Fatal("cross-integration recovery", w.Code, w.Body.String())
	}
	if runnerRecoveryInputCount(t, a, execution) != 0 {
		t.Fatal("rejected requests queued input")
	}
}

func TestRunnerRecoveryNativeCompletionDoesNotEraseMCPUncertainty(t *testing.T) {
	a, execution, _ := runnerRecoveryFixture(t)
	active := &turn{ctx: a.ctx, runner: &runnerTurn{
		ExecutionID: execution.ID, TurnID: execution.TurnID, uncertainMCP: map[string]bool{"original-call": true},
	}}
	a.mu.Lock()
	a.runner.finishedLocked(&adapter{app: a, id: execution.SessionID, turn: active, completed: true, processesDrained: true}, nil)
	a.mu.Unlock()
	current, err := a.store.readRunnerExecution(a.ctx, execution.ID)
	if err != nil || current.State != "interrupted" || current.RecoveryBlocked != "mcp_result_unknown" {
		t.Fatal("native completion erased unknown effect", current, err)
	}
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	if runnerRecoveryInputCount(t, a, execution) != 0 {
		t.Fatal("unknown MCP effect was retried")
	}
}

func TestRunnerRecoveryNativeCompletionDoesNotSettleUnknownJob(t *testing.T) {
	a, execution, _ := runnerRecoveryFixture(t)
	runnerRegressionJob(t, a, execution, "unknown")
	active := &turn{ctx: a.ctx, runner: &runnerTurn{ExecutionID: execution.ID, TurnID: execution.TurnID}}
	a.mu.Lock()
	a.runner.finishedLocked(&adapter{app: a, id: execution.SessionID, turn: active, completed: true, processesDrained: true}, nil)
	a.mu.Unlock()
	current, err := a.store.readRunnerExecution(a.ctx, execution.ID)
	if err != nil || current.State != "interrupted" || current.RecoveryBlocked != "owned_job_outcome_unknown" {
		t.Fatal("native completion classified unknown job as settled", current, err)
	}
}

func TestRunnerRecoveryCodexReaderHelper(t *testing.T) {
	if os.Getenv("KLM_RECOVERY_CODEX_FIXTURE") != "1" {
		return
	}
	decoder, encoder := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var request map[string]any
		if decoder.Decode(&request) != nil {
			os.Exit(0)
		}
		method := str(request, "method")
		switch method {
		case "initialize":
			_ = encoder.Encode(map[string]any{"id": request["id"], "result": map[string]any{}})
		case "initialized":
		case "thread/read":
			if os.Getenv("KLM_RECOVERY_CODEX_REFUSE") == "1" {
				_ = encoder.Encode(map[string]any{"id": request["id"], "error": map[string]any{"code": -32000, "message": "missing"}})
				continue
			}
			cwd, _ := os.Getwd()
			_ = encoder.Encode(map[string]any{"id": request["id"], "result": map[string]any{"thread": map[string]string{"id": str(object(request["params"]), "threadId"), "cwd": cwd}}})
		default:
			os.Exit(42) // Starting/resuming a thread is forbidden in this read-only probe.
		}
	}
}

func TestRunnerRecoveryOpenCodeStorageReader(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "opencode.db")
	t.Setenv("OPENCODE_DB", path)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE session(id TEXT PRIMARY KEY,directory TEXT); INSERT INTO session VALUES('retained',?)`, root); err != nil {
		t.Fatal(err)
	}
	proof := runnerRecoveryProof{Native: nativeSession{ID: "retained"}, CWD: root}
	if reason := runnerOpenCodeRecoveryReference(context.Background(), proof); reason != "" {
		t.Fatal(reason)
	}
	proof.Native.ID = "missing"
	if reason := runnerOpenCodeRecoveryReference(context.Background(), proof); reason != "original_native_context_missing" {
		t.Fatal(reason)
	}
	proof.Native.ID, proof.CWD = "retained", t.TempDir()
	if reason := runnerOpenCodeRecoveryReference(context.Background(), proof); reason != "original_context_identity_changed" {
		t.Fatal(reason)
	}
}
