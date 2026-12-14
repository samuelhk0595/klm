package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func runnerCoordinatorRecoveryFixture(t *testing.T) (*app, runnerExecution, nativeSession) {
	t.Helper()
	a, execution, native := runnerRecoveryFixture(t, "coordinator")
	execution.Kind, execution.RecoveryPolicy = "coordinator", ""
	execution.Applied.ConfigurationGate = true
	execution.Desired = execution.Applied
	execution.RecoveryBlocked = "application_call_unsettled"
	if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
		return st.putRunnerExecution(execution)
	}); err != nil {
		t.Fatal(err)
	}
	execution, _ = a.store.readRunnerExecution(a.ctx, execution.ID)
	return a, execution, native
}

func runnerCoordinatorResumeBody(execution runnerExecution, operation string) runnerResumeRequest {
	body := runnerRecoveryFences(execution, operation)
	body.ExpectedExecutionID, body.ExpectedProjectID = execution.ID, execution.ProjectID
	body.ExpectedKey, body.RecoveryPolicy = execution.Key, "resume_drained"
	return body
}

func runnerCoordinatorResumeRequest(a *app, execution runnerExecution, body runnerResumeRequest) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/runner/conversations/"+execution.ID+"/resume", bytes.NewReader(runnerRawJSON(body)))
	r.Header.Set("X-KLM-Runner-ID", execution.IntegrationID)
	w := httptest.NewRecorder()
	mux := http.NewServeMux()
	a.runnerRoutes(mux)
	mux.ServeHTTP(w, r)
	return w
}

func TestRunnerCoordinatorRecoveryLateReplyAdoptionAndReceipt(t *testing.T) {
	a, execution, native := runnerCoordinatorRecoveryFixture(t)
	call := runnerRecoveryCall(t, a, execution, "replied")
	call.Name, call.ReplyTimedOut, call.Reply = "chat_reply", true, json.RawMessage(`{"published":true}`)
	callBytes := runnerRawJSON(call)
	if _, err := a.store.writer.Exec(`UPDATE runner_calls SET body=? WHERE id=?`, callBytes, call.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
		for _, input := range []runnerInput{
			{SourceKind: "application_event", SourceID: "original-terminal-notice", Mode: "steer", Text: "Original terminal handoff"},
			{SourceKind: "human", SourceID: "unknown-original-input", Mode: "steer", Text: "Uncertain prior input"},
		} {
			if err := a.runner.enqueueTx(st, execution, input); err != nil {
				return err
			}
		}
		_, err := st.tx.Exec(`UPDATE runner_inputs SET state='unknown' WHERE source_id='unknown-original-input'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	current, _ := a.store.readRunnerExecution(a.ctx, execution.ID)
	if current.RecoveryPolicy != "" || runnerRecoveryInputCount(t, a, execution) != 0 {
		t.Fatal("legacy conversation was implicitly adopted", current)
	}
	body := runnerCoordinatorResumeBody(current, "explicit-foreman-adoption")
	receipt, result := runnerRecoveryResult(t, runnerCoordinatorResumeRequest(a, current, body))
	if result.Status != "accepted" || result.Execution.RecoveryPolicy != "resume_drained" {
		t.Fatal(result)
	}
	current, _ = a.store.readRunnerExecution(a.ctx, execution.ID)
	if current.State != "idle" || current.SessionID != execution.SessionID || current.Generation != execution.Generation || current.TurnID != execution.TurnID {
		t.Fatal("capture gate replaced the original continuation", current)
	}
	if !bytes.Equal(runnerRawJSON(current.Applied), runnerRawJSON(execution.Applied)) ||
		!bytes.Equal(runnerRawJSON(current.ProjectGit), runnerRawJSON(execution.ProjectGit)) {
		t.Fatal("recovery refreshed the original capture")
	}
	if current.RecoveryBoundary.NativeID != native.ID || current.Interruption.Settlement.CallbackConfirmed {
		t.Fatal("lost native identity or fabricated callback consumption", current)
	}
	var retainedCall []byte
	var unknown, notice string
	if err := a.store.readers.QueryRow(`SELECT body FROM runner_calls WHERE id=?`, call.ID).Scan(&retainedCall); err != nil {
		t.Fatal(err)
	}
	if err := a.store.readers.QueryRow(`SELECT state FROM runner_inputs WHERE source_id='unknown-original-input'`).Scan(&unknown); err != nil {
		t.Fatal(err)
	}
	if err := a.store.readers.QueryRow(`SELECT state FROM runner_inputs WHERE source_id='original-terminal-notice'`).Scan(&notice); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(callBytes, retainedCall) || unknown != "unknown" || notice != "retained" {
		t.Fatal("recovery replayed or acknowledged original effects/inputs", unknown, notice)
	}
	replayed, _ := runnerRecoveryResult(t, runnerCoordinatorResumeRequest(a, current, body))
	if !bytes.Equal(receipt.Result, replayed.Result) || runnerRecoveryInputCount(t, a, execution) != 1 {
		t.Fatal("lost-response retry changed the receipt or duplicated recovery")
	}
	if w := runnerRecoveryRequest(t, a, execution, body); w.Code != 409 {
		t.Fatal("worker route accepted a coordinator", w.Code)
	}
	current.Desired.Model = "later-configuration"
	a.mu.Lock()
	a.runner.applyDesiredLocked(current)
	a.mu.Unlock()
	unchanged, _ := a.store.readRunnerExecution(a.ctx, execution.ID)
	if unchanged.SessionID != execution.SessionID || unchanged.State != "idle" {
		t.Fatal("configuration replaced an admitted recovery", unchanged)
	}
	if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
		native.ID = "replacement-native-context"
		return st.putRoot("native_sessions", execution.SessionID, native)
	}); err != nil {
		t.Fatal(err)
	}
	a.binaries["pi"] = binary{path: "must-never-launch"}
	a.mu.Lock()
	err := a.runner.scheduleLocked(execution.ID)
	a.mu.Unlock()
	current, _ = a.store.readRunnerExecution(a.ctx, execution.ID)
	if err != nil || current.State != "interrupted" || current.RecoveryBlocked != "original_context_identity_changed" || len(a.runs) != 0 {
		t.Fatal("coordinator launch lost the original native fence", current, err)
	}
}

func TestRunnerCoordinatorRecoveryFencesAndBlockers(t *testing.T) {
	cases := []struct {
		name   string
		code   int
		mutate func(*testing.T, *app, *runnerExecution, *runnerResumeRequest)
	}{
		{name: "explicit_opt_in", code: 400, mutate: func(_ *testing.T, _ *app, _ *runnerExecution, b *runnerResumeRequest) { b.RecoveryPolicy = "" }},
		{name: "project", code: 409, mutate: func(_ *testing.T, _ *app, _ *runnerExecution, b *runnerResumeRequest) { b.ExpectedProjectID = "other" }},
		{name: "key", code: 409, mutate: func(_ *testing.T, _ *app, _ *runnerExecution, b *runnerResumeRequest) { b.ExpectedKey = "other" }},
		{name: "revision", code: 409, mutate: func(_ *testing.T, _ *app, _ *runnerExecution, b *runnerResumeRequest) { b.ExpectedRevision = "1" }},
		{name: "integration", code: 403, mutate: func(_ *testing.T, _ *app, e *runnerExecution, _ *runnerResumeRequest) { e.IntegrationID = "other" }},
		{name: "stopped", code: 409, mutate: func(_ *testing.T, _ *app, e *runnerExecution, _ *runnerResumeRequest) { e.State = "stopped" }},
		{name: "cancelled", code: 202, mutate: func(_ *testing.T, _ *app, e *runnerExecution, _ *runnerResumeRequest) { e.CancelRequested = true }},
		{name: "human", code: 202, mutate: func(t *testing.T, a *app, e *runnerExecution, _ *runnerResumeRequest) {
			if _, err := a.store.writer.Exec(`INSERT INTO runner_requests VALUES('human',?,'request','pending_questions','unavailable',?,NULL)`, e.ID, []byte(`{}`)); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "unknown_job", code: 202, mutate: func(t *testing.T, a *app, e *runnerExecution, _ *runnerResumeRequest) {
			runnerRegressionJob(t, a, *e, "unknown")
		}},
		{name: "active_job", code: 202, mutate: func(t *testing.T, a *app, e *runnerExecution, _ *runnerResumeRequest) {
			runnerRegressionJob(t, a, *e, "running")
		}},
		{name: "unsettled_call", code: 202, mutate: func(t *testing.T, a *app, e *runnerExecution, _ *runnerResumeRequest) {
			runnerRecoveryCall(t, a, *e, "admitted")
		}},
		{name: "drainage", code: 202, mutate: func(_ *testing.T, _ *app, e *runnerExecution, _ *runnerResumeRequest) { e.ProcessesDrained = false }},
		{name: "capture", code: 202, mutate: func(_ *testing.T, _ *app, e *runnerExecution, _ *runnerResumeRequest) { e.Desired.Model = "changed" }},
		{name: "stop_receipt", code: 202, mutate: func(t *testing.T, a *app, e *runnerExecution, _ *runnerResumeRequest) {
			if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
				stopped := *e
				stopped.State = "cancelling"
				return st.runnerEvent(stopped, "execution", stopped)
			}); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, execution, _ := runnerCoordinatorRecoveryFixture(t)
			body := runnerCoordinatorResumeBody(execution, "refused")
			tc.mutate(t, a, &execution, &body)
			if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error { return st.putRunnerExecution(execution) }); err != nil {
				t.Fatal(err)
			}
			// Account only for the fixture write, preserving intentionally stale fences.
			current, _ := a.store.readRunnerExecution(a.ctx, execution.ID)
			if tc.name != "revision" {
				body.ExpectedRevision = current.Revision
			}
			w := runnerCoordinatorResumeRequest(a, execution, body)
			if w.Code != tc.code {
				t.Fatal(w.Code, w.Body.String())
			}
			if w.Code == 202 {
				_, result := runnerRecoveryResult(t, w)
				if result.Status == "accepted" {
					t.Fatal("unsafe recovery admitted", result)
				}
			}
			current, _ = a.store.readRunnerExecution(a.ctx, execution.ID)
			if current.RecoveryPolicy != "" || runnerRecoveryInputCount(t, a, execution) != 0 {
				t.Fatal("refused adoption enabled recovery", current)
			}
		})
	}
}

func TestRunnerCoordinatorRecoveryAutomaticFutureLateReply(t *testing.T) {
	a, execution, _ := runnerCoordinatorRecoveryFixture(t)
	execution.RecoveryPolicy = "resume_drained"
	if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error { return st.putRunnerExecution(execution) }); err != nil {
		t.Fatal(err)
	}
	runnerRecoveryCall(t, a, execution, "replied")
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	current, _ := a.store.readRunnerExecution(a.ctx, execution.ID)
	if current.State != "idle" || current.RecoveryAttempts != 1 || runnerRecoveryInputCount(t, a, execution) != 1 {
		t.Fatal(current)
	}
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	if runnerRecoveryInputCount(t, a, execution) != 1 {
		t.Fatal("automatic recovery duplicated continuation")
	}
}
