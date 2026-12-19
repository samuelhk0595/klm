package main

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
)

type runnerInterruption struct {
	Cause      string                   `json:"cause"`
	Summary    string                   `json:"summary"`
	TurnID     string                   `json:"turn_id"`
	OccurredAt string                   `json:"occurred_at"`
	ObservedAt string                   `json:"observed_at"`
	Status     string                   `json:"status"`
	NextAction string                   `json:"next_action"`
	Blockers   []string                 `json:"blockers"`
	Settlement runnerRecoverySettlement `json:"settlement"`
	Attempt    string                   `json:"latest_attempt,omitempty"`
}

// Counts and codes only: application arguments/results and native errors are
// intentionally absent. Truncating an arbitrary provider error is not redaction.
type runnerRecoverySettlement struct {
	ApplicationUnsettled int  `json:"application_unsettled"`
	ApplicationReplied   int  `json:"application_replied"`
	JobsRunning          int  `json:"jobs_running"`
	JobsUnknown          int  `json:"jobs_unknown"`
	MCPUnknown           int  `json:"mcp_unknown"`
	HumanUnanswered      int  `json:"human_unanswered"`
	AnswersRetained      int  `json:"answers_retained"`
	ProcessesDrained     bool `json:"processes_drained"`
	ContextVerified      bool `json:"context_verified"`
	CallbackConfirmed    bool `json:"original_callback_consumption_confirmed"`
}

type runnerResumeRequest struct {
	OperationID         string `json:"operation_id"`
	ExpectedRevision    string `json:"expected_revision"`
	ExpectedTurnID      string `json:"expected_turn_id"`
	ExpectedSessionID   string `json:"expected_session_id"`
	ExpectedGeneration  string `json:"expected_generation"`
	ExpectedExecutionID string `json:"expected_execution_id,omitempty"`
	ExpectedProjectID   string `json:"expected_project_id,omitempty"`
	ExpectedKey         string `json:"expected_key,omitempty"`
	RecoveryPolicy      string `json:"recovery_policy,omitempty"`
	MissingRoundID      string `json:"missing_round_id,omitempty"`
	ExpectedInstanceKey string `json:"expected_instance_key,omitempty"`
}

type runnerResumeResult struct {
	Status    string           `json:"status"`
	WorkID    string           `json:"work_id"`
	State     string           `json:"state"`
	Revision  string           `json:"revision"`
	Reason    string           `json:"reason"`
	Message   string           `json:"message"`
	Execution *runnerExecution `json:"execution,omitempty"`
}

func runnerRecoveryMessage(reason string) string {
	switch reason {
	case "missing_member_result":
		return "The member ended without recording a result for the original dispatch."
	case "continuation_queued":
		return "One original-context continuation is queued; execution outcome is pending."
	case "continuation_already_queued":
		return "An original-context continuation is already queued; no additional continuation was admitted."
	case "application_call_unsettled":
		return "An admitted application call still needs its original result."
	case "application_reply_timeout":
		return "The native turn ended after an application reply timeout; retained results do not confirm callback consumption."
	case "owned_jobs_running":
		return "Owned jobs are still running; wait for their original settlement."
	case "owned_job_outcome_unknown", "mcp_result_unknown":
		return "An effect outcome is unknown; authoritative reconciliation is required before continuation."
	case "human_decision_required":
		return "An unanswered native question or permission remains; recovery cannot supply a human decision."
	case "original_native_context_missing", "original_native_context_unverified", "original_context_identity_changed":
		return "The original native context could not be verified. Restore or inspect that context; no replacement was created."
	case "workspace_unavailable":
		return "The original execution directory is unavailable; restore it before reevaluation."
	case "native_resume_failed", "provider_resume_failed":
		return "The native continuation failed. Inspect the original provider context before another explicit attempt."
	case "cancelled_or_sealed":
		return "Cancellation or the owning group seal prevents continuation."
	case "native_process_drainage_unconfirmed", "context_probe_drainage_unconfirmed":
		return "Owned process drainage is unconfirmed; establish cessation before continuation."
	case "git_identity_capture_missing":
		return "The original Git identity capture is missing; recovery cannot recapture credentials."
	case "recovery_policy_required":
		return "This work did not opt into original-context recovery."
	case "configuration_changed":
		return "The captured configuration changed; recovery cannot create a replacement generation."
	default:
		return "A recovery prerequisite is unconfirmed; inspect the structured blockers before reevaluation."
	}
}

func runnerObserveInterruption(execution *runnerExecution, cause string) {
	if cause == "" {
		cause = "interruption_cause_unclassified"
	}
	if execution.Interruption == nil || execution.Interruption.TurnID != execution.TurnID {
		execution.Interruption = &runnerInterruption{
			Cause: cause, Summary: runnerRecoveryMessage(cause), TurnID: execution.TurnID,
			OccurredAt: now(), Blockers: []string{},
		}
	}
	execution.Interruption.ObservedAt = now()
}

func (s *runnerService) recoveryGatesTx(st *sqliteSessionTx, execution *runnerExecution) error {
	previous := execution.RecoveryBlocked
	runnerObserveInterruption(execution, previous)
	diagnostic := execution.Interruption
	diagnostic.Blockers = []string{}
	diagnostic.Settlement = runnerRecoverySettlement{ProcessesDrained: execution.ProcessesDrained}
	facts := &diagnostic.Settlement
	checks := []struct {
		query string
		count *int
	}{
		{query: `SELECT count(*) FROM runner_calls WHERE execution_id=? AND json_extract(body,'$.state')='admitted'`, count: &facts.ApplicationUnsettled},
		{query: `SELECT count(*) FROM runner_calls WHERE execution_id=? AND json_extract(body,'$.state')='replied'`, count: &facts.ApplicationReplied},
		{query: `SELECT count(*) FROM runner_jobs WHERE execution_id=? AND state IN ('starting','running')`, count: &facts.JobsRunning},
		{query: `SELECT count(*) FROM runner_jobs WHERE execution_id=? AND state IN ('unknown','interrupted')`, count: &facts.JobsUnknown},
		{query: `SELECT count(*) FROM runner_calls WHERE execution_id=? AND json_extract(body,'$.state') IN ('mcp_pending','mcp_unknown') AND json_extract(body,'$.arguments.operation')='call'`, count: &facts.MCPUnknown},
		{query: `SELECT count(*) FROM runner_requests WHERE execution_id=? AND state IN ('pending','unavailable','reply_recorded','delivery_failed','callback_lost') AND reply IS NULL`, count: &facts.HumanUnanswered},
		{query: `SELECT count(*) FROM runner_requests WHERE execution_id=? AND state IN ('unavailable','reply_recorded','delivery_failed','callback_lost') AND reply IS NOT NULL`, count: &facts.AnswersRetained},
	}
	for _, check := range checks {
		if err := st.tx.QueryRowContext(st.ctx, check.query, execution.ID).Scan(check.count); err != nil {
			return err
		}
	}
	block := func(condition bool, code string) {
		if condition && !slices.Contains(diagnostic.Blockers, code) {
			diagnostic.Blockers = append(diagnostic.Blockers, code)
		}
	}
	var group runnerGroup
	if execution.InstanceKey != "" {
		var err error
		group, err = st.runnerGroup(execution.IntegrationID, execution.ProjectID, execution.InstanceKey)
		if err != nil {
			return err
		}
	}
	block(execution.CancelRequested || group.CancelRequested, "cancelled_or_sealed")
	if execution.Kind == "coordinator" {
		var stoppedTurn bool
		if err := st.tx.QueryRowContext(st.ctx, `SELECT EXISTS(SELECT 1 FROM runner_events
			WHERE execution_id=? AND type='execution' AND json_extract(body,'$.state')='cancelling'
			AND json_extract(body,'$.turn_id')=?)`, execution.ID, execution.TurnID).Scan(&stoppedTurn); err != nil {
			return err
		}
		block(stoppedTurn, "cancelled_or_sealed")
	}
	block(execution.ProjectGit == nil, "git_identity_capture_missing")
	block(facts.MCPUnknown > 0 || previous == "mcp_result_unknown", "mcp_result_unknown")
	block(facts.JobsUnknown > 0, "owned_job_outcome_unknown")
	block(facts.HumanUnanswered > 0, "human_decision_required")
	block(!execution.ProcessesDrained, "native_process_drainage_unconfirmed")
	block(facts.ApplicationUnsettled > 0, "application_call_unsettled")
	block(facts.JobsRunning > 0, "owned_jobs_running")
	block(revision(runnerCaptureJSON(execution.Applied)) != revision(runnerCaptureJSON(execution.Desired)), "configuration_changed")
	execution.RecoveryBlocked = ""
	if len(diagnostic.Blockers) > 0 {
		execution.RecoveryBlocked = diagnostic.Blockers[0]
	}
	runnerRecoveryObservation(execution)
	return nil
}

func runnerRecoveryObservation(execution *runnerExecution) {
	d := execution.Interruption
	d.Status, d.NextAction = "blocked", "Inspect the blocker and refresh execution evidence before reevaluation."
	if len(d.Blockers) == 0 {
		d.Status, d.NextAction = "ready", "The original context may continue through recovery admission."
	}
	knownPending := []string{"application_call_unsettled", "owned_jobs_running", "native_owner_active"}
	if len(d.Blockers) > 0 {
		onlyPending := true
		for _, blocker := range d.Blockers {
			onlyPending = onlyPending && slices.Contains(knownPending, blocker)
		}
		if onlyPending {
			d.Status, d.NextAction = "pending", "Wait for original execution settlement, then refresh evidence."
		}
	}
}

func runnerAddRecoveryBlock(execution *runnerExecution, reason string) {
	if reason == "" {
		return
	}
	if !slices.Contains(execution.Interruption.Blockers, reason) {
		execution.Interruption.Blockers = append(execution.Interruption.Blockers, reason)
	}
	if execution.RecoveryBlocked == "" {
		execution.RecoveryBlocked = reason
	}
	runnerRecoveryObservation(execution)
}

func runnerResumeObservation(execution runnerExecution) runnerResumeResult {
	status, reason := "blocked", execution.RecoveryBlocked
	if execution.Interruption != nil {
		status = execution.Interruption.Status
	}
	if status == "accepted" {
		reason = "continuation_queued"
	}
	if status != "accepted" && status != "pending" {
		status = "blocked"
	}
	return runnerResumeResult{
		Status: status, WorkID: execution.ID, State: execution.State, Revision: execution.Revision,
		Reason: reason, Message: runnerRecoveryMessage(reason), Execution: &execution,
	}
}

func runnerResumeFence(execution runnerExecution, body runnerResumeRequest) error {
	if body.MissingRoundID != "" {
		if !runnerMissingResultOwner(execution, body) {
			return controlError(409, "The original completed member or dispatch changed.")
		}
	} else if execution.Kind != "worker" || execution.State != "interrupted" {
		return controlError(409, "Only interrupted work can resume.")
	}
	boundaryChanged := execution.TurnID != body.ExpectedTurnID || execution.SessionID != body.ExpectedSessionID
	versionChanged := execution.Revision != body.ExpectedRevision || execution.Generation != body.ExpectedGeneration
	if boundaryChanged || versionChanged {
		return controlError(409, "Observed interruption changed; refresh execution evidence.")
	}
	return nil
}

func (a *app) runnerResumeHTTP(w http.ResponseWriter, r *http.Request) {
	a.runnerResumeKindHTTP(w, r, "worker")
}

func (a *app) runnerConversationResumeHTTP(w http.ResponseWriter, r *http.Request) {
	a.runnerResumeKindHTTP(w, r, "coordinator")
}

func runnerConversationResumeFence(execution runnerExecution, body runnerResumeRequest) error {
	if execution.Kind != "coordinator" || execution.State != "interrupted" {
		return controlError(409, "Only interrupted conversations can resume.")
	}
	if body.RecoveryPolicy != "resume_drained" {
		return controlError(400, "Explicit resume_drained conversation opt-in is required.")
	}
	missingOwner := body.ExpectedExecutionID == "" || body.ExpectedProjectID == "" || body.ExpectedKey == ""
	if missingOwner {
		return controlError(400, "Exact execution, project and conversation key fences are required.")
	}
	if len(body.ExpectedExecutionID) > 200 || len(body.ExpectedProjectID) > 200 || len(body.ExpectedKey) > 200 {
		return controlError(400, "Conversation ownership identities must be bounded.")
	}
	wrongOwner := execution.ID != body.ExpectedExecutionID || execution.ProjectID != body.ExpectedProjectID
	if wrongOwner || execution.Key != body.ExpectedKey {
		return controlError(409, "Observed conversation ownership changed; refresh execution evidence.")
	}
	if execution.RecoveryPolicy != "" && execution.RecoveryPolicy != body.RecoveryPolicy {
		return controlError(409, "Conversation recovery policy is incompatible.")
	}
	// Reuse the exact boundary comparison without allowing coordinators through
	// the worker endpoint.
	execution.Kind = "worker"
	return runnerResumeFence(execution, body)
}

func (a *app) runnerResumeKindHTTP(w http.ResponseWriter, r *http.Request, kind string) {
	owner, err := a.runnerOwner(r)
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	var body runnerResumeRequest
	if !decode(w, r, &body) {
		return
	}
	id := r.PathValue("runnerId")
	if kind != "worker" && body.MissingRoundID != "" {
		fail(w, 400, "Only worker dispatches have member results.")
		return
	}
	prefix := "resume/"
	fence := runnerResumeFence
	if kind == "coordinator" {
		prefix, fence = "conversation-resume/", runnerConversationResumeFence
	}
	digest := revision(append([]byte(prefix+id+"/"), runnerRawJSON(body)...))
	var receipt runnerOperation
	var execution runnerExecution
	replayed := false
	// Receipt lookup precedes all eligibility checks, including the first fence.
	a.mu.Lock()
	err = a.writeSQLLocked(r.Context(), func(st *sqliteSessionTx) error {
		var err error
		receipt, err = st.runnerReceipt(owner, body.OperationID, digest, nil)
		if err == nil {
			replayed = true
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		missingBoundary := body.ExpectedTurnID == "" || body.ExpectedSessionID == ""
		missingVersion := body.ExpectedRevision == "" || body.ExpectedGeneration == ""
		if missingBoundary || missingVersion {
			return controlError(400, "Exact revision, turn, session and generation fences are required.")
		}
		for _, value := range []string{body.ExpectedRevision, body.ExpectedGeneration} {
			parsed, err := strconv.ParseUint(value, 10, 64)
			if err != nil || parsed == 0 || strconv.FormatUint(parsed, 10) != value {
				return controlError(400, "Revision and generation must be canonical positive decimal strings.")
			}
		}
		if len(body.ExpectedTurnID) > 200 || len(body.ExpectedSessionID) > 200 {
			return controlError(400, "Turn and session identities must be bounded.")
		}
		execution, err = st.runnerExecution(id)
		if err != nil {
			return err
		}
		if execution.IntegrationID != owner {
			return sql.ErrNoRows
		}
		return fence(execution, body)
	})
	a.mu.Unlock()
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	if !replayed {
		proof, err := a.runnerRecoveryProof(r.Context(), execution)
		if err != nil {
			sqlHTTPError(w, err)
			return
		}
		a.mu.Lock()
		err = a.writeSQLLocked(r.Context(), func(st *sqliteSessionTx) error {
			var err error
			receipt, err = st.runnerReceipt(owner, body.OperationID, digest, nil)
			if err == nil {
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			execution, err = st.runnerExecution(id)
			if err != nil {
				return err
			}
			if execution.IntegrationID != owner {
				return sql.ErrNoRows
			}
			if err := fence(execution, body); err != nil {
				return err
			}
			if a.closing {
				return controlError(503, "Engine is stopping; recovery admission is unavailable.")
			}
			previousPolicy := execution.RecoveryPolicy
			if body.MissingRoundID != "" {
				member, err := st.memberRecoveryEvidence(execution)
				if err != nil {
					return err
				}
				if member.RoundID != body.MissingRoundID {
					return controlError(409, "Member dispatch changed before recovery.")
				}
				proof.Member = member
				runnerObserveInterruption(&execution, "missing_member_result")
			}
			if kind == "coordinator" {
				execution.RecoveryPolicy = body.RecoveryPolicy
			}
			if err := a.runner.recoverDrainedTx(st, &execution, proof); err != nil {
				return err
			}
			if body.MissingRoundID != "" && execution.State == "native_completed" {
				// A denied application continuation must not opt completed work into automatic retries.
				receipt, err = st.runnerReceipt(owner, body.OperationID, digest, runnerResumeObservation(execution))
				return err
			}
			// Legacy adoption commits with successful fenced admission only. A
			// blocked attempt cannot enable later automatic recovery implicitly.
			if kind == "coordinator" && execution.State == "interrupted" {
				execution.RecoveryPolicy = previousPolicy
			}
			if err := st.putRunnerExecution(execution); err != nil {
				return err
			}
			execution.Revision = st.changes.Revision
			receipt, err = st.runnerReceipt(owner, body.OperationID, digest, runnerResumeObservation(execution))
			return err
		})
		if err == nil && !a.closing {
			// A scheduling/provider failure after commit cannot revoke the receipt.
			_ = a.runner.scheduleLocked(id)
		}
		a.mu.Unlock()
		if err != nil {
			sqlHTTPError(w, err)
			return
		}
	}
	var current *runnerResumeResult
	if observed, err := a.store.readRunnerExecution(r.Context(), id); err == nil && observed.IntegrationID == owner {
		value := runnerResumeObservation(observed)
		current = &value
	}
	respond(w, 202, struct {
		runnerOperation
		Current *runnerResumeResult `json:"current,omitempty"`
	}{runnerOperation: receipt, Current: current})
}
