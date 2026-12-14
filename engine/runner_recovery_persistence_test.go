package main

import (
	"bytes"
	"testing"
)

type runnerRecoveryPersistenceSnapshot struct {
	execution runnerExecution
	revision  string
	events    int
}

func runnerRecoveryPersistenceRead(t *testing.T, a *app, id string) runnerRecoveryPersistenceSnapshot {
	t.Helper()
	execution, err := a.store.readRunnerExecution(a.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	result := runnerRecoveryPersistenceSnapshot{execution: execution}
	if err := a.store.readers.QueryRow(`SELECT value FROM store_meta WHERE key='revision'`).Scan(&result.revision); err != nil {
		t.Fatal(err)
	}
	if err := a.store.readers.QueryRow(`SELECT count(*) FROM runner_events WHERE execution_id=?`, id).Scan(&result.events); err != nil {
		t.Fatal(err)
	}
	return result
}

func runnerRecoveryPersistenceUnchanged(t *testing.T, before, after runnerRecoveryPersistenceSnapshot) {
	t.Helper()
	if before.revision != after.revision || before.events != after.events {
		t.Fatalf("no-op advanced store revision/events: %s/%d -> %s/%d",
			before.revision, before.events, after.revision, after.events)
	}
	if !bytes.Equal(runnerRawJSON(before.execution), runnerRawJSON(after.execution)) {
		t.Fatal("no-op changed the durable execution, revision or observation timestamp")
	}
}

func TestRunnerRecoveryReconciliationPersistsOnlyMeaningfulChanges(t *testing.T) {
	a, execution, _ := runnerRecoveryFixture(t)
	execution.State, execution.NativeWaiting = "running", true
	execution.RecoveryBlocked = "application_call_unsettled"
	if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
		return st.putRunnerExecution(execution)
	}); err != nil {
		t.Fatal(err)
	}
	first := runnerRecoveryCall(t, a, execution, "admitted")
	second := runnerRecoveryCall(t, a, execution, "admitted")
	before := runnerRecoveryPersistenceRead(t, a, execution.ID)
	if err := a.reconcileRunnerExecutions(a.ctx, false, execution.ID); err != nil {
		t.Fatal(err)
	}
	blocked := runnerRecoveryPersistenceRead(t, a, execution.ID)
	if blocked.events != before.events+1 || blocked.execution.Revision == before.execution.Revision {
		t.Fatal("first interruption was not persisted")
	}
	diagnostic := blocked.execution.Interruption
	if diagnostic == nil || diagnostic.ObservedAt == "" || diagnostic.Settlement.ApplicationUnsettled != 2 {
		t.Fatal("first interruption lost settlement evidence", diagnostic)
	}
	if blocked.execution.State != "interrupted" || blocked.execution.NativeWaiting {
		t.Fatal("first interruption did not retire native waiting")
	}
	// Exercise both periodic/targeted repair and startup reconciliation without sleeps.
	for _, onlyOpted := range []bool{true, true, false, true} {
		if err := a.reconcileRunnerExecutions(a.ctx, onlyOpted, execution.ID); err != nil {
			t.Fatal(err)
		}
		runnerRecoveryPersistenceUnchanged(t, blocked, runnerRecoveryPersistenceRead(t, a, execution.ID))
	}

	// One result changes settlement counts but not the primary blocker or state.
	first.State = "replied"
	if _, err := a.store.writer.Exec(`UPDATE runner_calls SET body=? WHERE id=?`, runnerRawJSON(first), first.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	changed := runnerRecoveryPersistenceRead(t, a, execution.ID)
	if changed.events != blocked.events+1 || changed.execution.Revision == blocked.execution.Revision {
		t.Fatal("changed settlement was not persisted")
	}
	updated := changed.execution.Interruption
	if updated.Settlement.ApplicationUnsettled != 1 || updated.Settlement.ApplicationReplied != 1 {
		t.Fatal("changed settlement counts were lost", updated)
	}
	if changed.execution.RecoveryBlocked != blocked.execution.RecoveryBlocked || changed.execution.State != "interrupted" {
		t.Fatal("partial settlement bypassed the remaining call")
	}
	if updated.ObservedAt == diagnostic.ObservedAt || updated.OccurredAt != diagnostic.OccurredAt || updated.Cause != diagnostic.Cause {
		t.Fatal("meaningful observation did not advance or rewrote the original interruption")
	}
	if runnerRecoveryInputCount(t, a, execution) != 0 {
		t.Fatal("partial settlement queued continuation")
	}
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	runnerRecoveryPersistenceUnchanged(t, changed, runnerRecoveryPersistenceRead(t, a, execution.ID))

	second.State = "replied"
	if _, err := a.store.writer.Exec(`UPDATE runner_calls SET body=? WHERE id=?`, runnerRawJSON(second), second.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	admitted := runnerRecoveryPersistenceRead(t, a, execution.ID)
	current := admitted.execution
	if current.State != "idle" || current.RecoveryAttempts != 1 || current.RecoveryBoundary == nil {
		t.Fatal("settled original-context continuation was not admitted", current)
	}
	if current.SessionID != execution.SessionID || current.Generation != execution.Generation || current.TurnID != execution.TurnID {
		t.Fatal("recovery replaced the original ownership")
	}
	if admitted.events <= changed.events || current.Revision == changed.execution.Revision {
		t.Fatal("admission did not persist/emit")
	}
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	runnerRecoveryPersistenceUnchanged(t, admitted, runnerRecoveryPersistenceRead(t, a, execution.ID))
	if runnerRecoveryInputCount(t, a, execution) != 1 {
		t.Fatal("continuation was lost or duplicated")
	}
}

func TestRunnerRecoveryPersistenceComparisonKeepsEvidence(t *testing.T) {
	a, execution, _ := runnerRecoveryFixture(t)
	runnerRecoveryCall(t, a, execution, "admitted")
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		change func(*runnerExecution)
	}{
		{name: "observation_only", change: func(e *runnerExecution) { e.Revision = "99999" }},
		{name: "settlement", change: func(e *runnerExecution) { e.Interruption.Settlement.AnswersRetained++ }},
		{name: "callback", change: func(e *runnerExecution) { e.Interruption.Settlement.CallbackConfirmed = true }},
		{name: "native_context", change: func(e *runnerExecution) { e.Interruption.Settlement.ContextVerified = false }},
		{name: "blocker", change: func(e *runnerExecution) {
			e.Interruption.Blockers = append(e.Interruption.Blockers, "human_decision_required")
		}},
		{name: "cause", change: func(e *runnerExecution) { e.Interruption.Cause = "human_decision_required" }},
		{name: "occurrence", change: func(e *runnerExecution) { e.Interruption.OccurredAt = "2026-01-01T00:00:00Z" }},
		{name: "attempt", change: func(e *runnerExecution) { e.Interruption.Attempt = "provider_resume_failed" }},
		{name: "attempt_count", change: func(e *runnerExecution) { e.RecoveryAttempts++ }},
		{name: "backoff", change: func(e *runnerExecution) { e.RecoveryRetryAfter = "2099-01-01T00:00:00Z" }},
		{name: "drainage", change: func(e *runnerExecution) { e.ProcessesDrained = false }},
		{name: "domain", change: func(e *runnerExecution) {
			e.ProcessDomains = []runnerProcessDomain{{ID: "owned-domain", Kind: "fixture", PendingStarts: 1}}
		}},
		{name: "boundary", change: func(e *runnerExecution) {
			e.RecoveryBoundary = &runnerRecoveryBoundary{TurnID: e.TurnID, SessionID: e.SessionID, Generation: e.Generation}
		}},
		{name: "cancellation", change: func(e *runnerExecution) { e.CancelRequested = true }},
		{name: "turn", change: func(e *runnerExecution) { e.TurnID = "next-turn" }},
		{name: "state", change: func(e *runnerExecution) { e.State = "cancelling" }},
		{name: "configuration", change: func(e *runnerExecution) { e.Desired.Model = "changed-model" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := runnerRecoveryPersistenceRead(t, a, execution.ID)
			next, err := a.store.readRunnerExecution(a.ctx, execution.ID)
			if err != nil {
				t.Fatal(err)
			}
			next.Interruption.ObservedAt = now()
			tc.change(&next)
			observedAt := next.Interruption.ObservedAt
			if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
				return st.putReconciledRunnerExecution(before.execution, next)
			}); err != nil {
				t.Fatal(err)
			}
			after := runnerRecoveryPersistenceRead(t, a, execution.ID)
			if next.Interruption.ObservedAt != observedAt {
				t.Fatal("comparison mutated its input diagnostic")
			}
			if tc.name == "observation_only" {
				runnerRecoveryPersistenceUnchanged(t, before, after)
				return
			}
			if after.events != before.events+1 || after.revision == before.revision {
				t.Fatal("meaningful evidence was suppressed")
			}
			next.Revision = after.execution.Revision
			if !bytes.Equal(runnerRawJSON(next), runnerRawJSON(after.execution)) {
				t.Fatal("meaningful evidence or its observation timestamp was not retained exactly")
			}
		})
	}
}

func TestRunnerRecoveryNoOpDoesNotSuppressOtherEvents(t *testing.T) {
	a, execution, _ := runnerRecoveryFixture(t)
	runnerRecoveryCall(t, a, execution, "admitted")
	if err := a.reconcileRunnerExecutions(a.ctx, true, execution.ID); err != nil {
		t.Fatal(err)
	}
	before := runnerRecoveryPersistenceRead(t, a, execution.ID)
	if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
		current, err := st.runnerExecution(execution.ID)
		if err != nil {
			return err
		}
		if err := st.putReconciledRunnerExecution(current, current); err != nil {
			return err
		}
		return st.runnerEvent(current, "tool_reply", map[string]string{"turn_id": current.TurnID})
	}); err != nil {
		t.Fatal(err)
	}
	after := runnerRecoveryPersistenceRead(t, a, execution.ID)
	if after.events != before.events+1 || after.revision == before.revision {
		t.Fatal("no-op suppressed a separate event or its store revision")
	}
	if !bytes.Equal(runnerRawJSON(before.execution), runnerRawJSON(after.execution)) {
		t.Fatal("separate event rewrote the execution")
	}
}
