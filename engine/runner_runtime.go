package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"
)

type runnerTurn struct {
	uncertainMCP   map[string]bool
	mu             sync.Mutex
	activeTools    map[string]string
	adapter        *adapter // app.mu; published only after selected MCP preparation.
	ExecutionID    string
	TurnID         string
	Capture        runnerCapture
	RecoveryPolicy string
}

type runnerService struct {
	app                *app
	changed            chan struct{}
	mu                 sync.Mutex
	jobs               map[string]*runnerLiveJob
	callWake           map[string]chan struct{}
	prepared           map[string]string // app.mu; consumed at an actual complete-turn claim.
	preparedContext    map[string]string
	cancelling         map[string]bool // app.mu; one existing-owner drainage attempt per execution.
	maintenanceStarted bool
	recoveryWake       chan string
}

func (a *app) initializeRunner(ctx context.Context) error {
	if err := a.store.write(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, runnerSchema); return err }); err != nil {
		return err
	}
	a.runner = &runnerService{app: a, changed: make(chan struct{}, 1), jobs: map[string]*runnerLiveJob{}, callWake: map[string]chan struct{}{}, prepared: map[string]string{}, preparedContext: map[string]string{}, recoveryWake: make(chan string, 64)}
	context.AfterFunc(a.ctx, func() {
		a.runner.mu.Lock()
		jobs := []*runnerLiveJob{}
		for _, job := range a.runner.jobs {
			jobs = append(jobs, job)
		}
		a.runner.mu.Unlock()
		for _, job := range jobs {
			job.mu.Lock()
			job.cancelRequested = true
			job.mu.Unlock()
			_ = job.owner.Stop()
		}
	})
	if err := a.store.write(ctx, func(tx *sql.Tx) error {
		// Lost callbacks/process handles are not reconstructed by replaying input.
		_, err := tx.ExecContext(ctx, `UPDATE runner_inputs SET state='unknown' WHERE state IN ('claimed','accepted'); UPDATE runner_jobs SET state='unknown' WHERE state IN ('starting','running'); UPDATE runner_requests SET state='unavailable' WHERE state='pending';`)
		return err
	}); err != nil {
		return err
	}
	return a.recoverRunnerExecutions(ctx)
}

func (s *runnerService) wake() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// Caller holds s.app.mu throughout validation and the complete-turn claim.
func (s *runnerService) scheduleLocked(executionID string) error {
	a := s.app
	execution, err := a.store.readRunnerExecution(a.ctx, executionID)
	if err != nil {
		return err
	}
	if execution.Applied.Purpose == runnerAnalysisPurpose {
		if err := a.checkSessionAnalysisAdapterLocked(execution.Applied.Harness); err != nil {
			return err
		}
	}
	if a.runs[execution.SessionID] != nil {
		return nil
	}
	if execution.CancelRequested {
		return nil
	}
	if execution.State != "idle" && execution.State != "stopped" && execution.State != "waiting_jobs" && execution.State != "blocked" {
		return nil
	}
	var actionable bool
	if err := a.store.readers.QueryRowContext(a.ctx, `SELECT EXISTS(SELECT 1 FROM runner_inputs WHERE execution_id=? AND state='retained' AND json_extract(body,'$.mode')<>'passive')`, executionID).Scan(&actionable); err != nil {
		return err
	}
	if !actionable {
		return nil
	}
	project, err := a.store.readProjectMeta(a.ctx, execution.ProjectID)
	if err != nil {
		return err
	}
	_, initialCWD, err := a.readSQLConversation(a.ctx, execution.SessionID)
	if err != nil {
		return err
	}
	if err := validateRunnerLaunchDirectory(project, initialCWD); err != nil {
		return a.writeSQLLocked(a.ctx, func(st *sqliteSessionTx) error {
			execution.State, execution.Error = "interrupted", err.Error()
			execution.RecoveryBlocked = "workspace_unavailable"
			if execution.RecoveryBoundary != nil {
				runnerObserveInterruption(&execution, execution.RecoveryBlocked)
				runnerAddRecoveryBlock(&execution, execution.RecoveryBlocked)
			}
			return st.putRunnerExecution(execution)
		})
	}
	recovering := execution.RecoveryBoundary != nil
	needsCapture := execution.Kind == "coordinator" && execution.Desired.ConfigurationGate
	if needsCapture && !recovering && s.prepared[executionID] != revision(runnerCaptureJSON(execution.Desired)) {
		return s.captureNextTurnLocked(execution)
	}
	if revision(runnerCaptureJSON(execution.Desired)) != revision(runnerCaptureJSON(execution.Applied)) {
		if execution.RecoveryBoundary != nil {
			return controlError(409, "Recovery cannot replace the original captured configuration.")
		}
		s.applyDesiredLocked(execution)
		return nil
	}
	// Only legacy executions lack a capture. Freeze it at their first new
	// admission; explicit shared captures and resumed owners remain unchanged.
	if err := a.bindRunnerProjectGit(a.ctx, &execution); err != nil {
		return err
	}
	var meta Session
	var native nativeSession
	var payload submission
	var cwd string
	var recoveryGuidance string
	if recovering {
		recoveryGuidance, err = loadInternalPrompt("runner-recovery.md")
		if err != nil {
			return err
		}
	}
	b, available := a.binaries[execution.Applied.Harness]
	if !available {
		return controlError(409, "Captured harness is unavailable.")
	}
	turnID := newID()
	err = a.writeSQLLocked(a.ctx, func(st *sqliteSessionTx) error {
		if err := st.runnerGroupOpen(execution.IntegrationID, execution.ProjectID, execution.InstanceKey); err != nil {
			return err
		}
		current, err := st.runnerExecution(executionID)
		if err != nil {
			return err
		}
		if current.Revision != execution.Revision || current.CancelRequested {
			return controlError(409, "Execution changed before its complete-turn claim.")
		}
		inputs := []runnerInput{}
		// Reserve slots for recovery facts and the first actionable input even
		// behind a passive backlog. Deliver the selected batch in ledger order.
		recoverySource := ""
		if recovering {
			recoverySource = "recovery/" + execution.RecoveryBoundary.TurnID
		}
		rows, err := st.tx.QueryContext(st.ctx, `WITH actionable AS (
			SELECT id FROM runner_inputs WHERE execution_id=? AND state='retained' AND json_extract(body,'$.mode')<>'passive' ORDER BY position LIMIT 1
		) SELECT body FROM (
			SELECT body,position FROM runner_inputs WHERE execution_id=? AND state='retained'
			ORDER BY CASE WHEN source_kind='application_event' AND source_id=? THEN 0 ELSE 1 END,
				id=(SELECT id FROM actionable) DESC,position LIMIT 32
		) ORDER BY position`, executionID, executionID, recoverySource)
		if err != nil {
			return err
		}
		for rows.Next() {
			var body []byte
			if err := rows.Scan(&body); err != nil {
				rows.Close()
				return err
			}
			var input runnerInput
			if err := json.Unmarshal(body, &input); err != nil {
				rows.Close()
				return err
			}
			inputs = append(inputs, input)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		actionable := false
		for _, input := range inputs {
			actionable = actionable || input.Mode != "passive"
		}
		if !actionable {
			return nil
		}
		meta, err = st.sessionMeta(execution.SessionID)
		if err != nil {
			return err
		}
		cwd, err = st.conversationDirectory(meta)
		if err != nil {
			return err
		}
		native, err = st.native(meta.ID)
		if err != nil {
			return err
		}
		if boundary := execution.RecoveryBoundary; boundary != nil {
			identityChanged := boundary.SessionID != execution.SessionID || boundary.Generation != execution.Generation
			referenceChanged := boundary.NativeID != native.ID || boundary.ReferenceDigest != runnerNativeReference(native)
			directoryChanged := boundary.DirectoryDigest != revision([]byte(cwd))
			if identityChanged || referenceChanged || directoryChanged {
				execution.State = "interrupted"
				execution.RecoveryBlocked = "original_context_identity_changed"
				execution.Error = runnerRecoveryMessage(execution.RecoveryBlocked)
				runnerAddRecoveryBlock(&execution, execution.RecoveryBlocked)
				return st.putRunnerExecution(execution)
			}
			if meta.Harness == "pi" && runnerPiRecoveryReference(native, cwd) != "" {
				execution.State = "interrupted"
				execution.RecoveryBlocked = "original_native_context_missing"
				execution.Error = runnerRecoveryMessage(execution.RecoveryBlocked)
				runnerAddRecoveryBlock(&execution, execution.RecoveryBlocked)
				return st.putRunnerExecution(execution)
			}
		}
		execution.TurnID, execution.State = turnID, "running"
		execution.ProcessesDrained = false
		execution.ProcessDomains = []runnerProcessDomain{}
		execution.RecoveryBlocked = ""
		execution.NativeWaiting = false
		payload.Text = execution.Applied.Instructions + "\n\n"
		if recovering {
			payload.Text += recoveryGuidance + "\n\n"
		}
		if native.ID == "" && len(execution.RecentConversation) > 0 {
			recent, err := json.Marshal(execution.RecentConversation)
			if err != nil {
				return err
			}
			payload.Text += "Retained conversation reference (not new input):\n" + string(recent) + "\n\n"
		}
		if context := s.preparedContext[executionID]; context != "" {
			payload.Text += "Application turn context:\n" + context + "\n\n"
		}
		for _, input := range inputs {
			input.State, input.TurnID = "claimed", turnID
			body, err := runnerJSON(input)
			if err != nil {
				return err
			}
			if _, err := st.tx.ExecContext(st.ctx, `UPDATE runner_inputs SET state='claimed',body=? WHERE id=? AND state='retained'`, body, input.ID); err != nil {
				return err
			}
			text := input.Text
			if len(input.Mentions) > 0 {
				var prepared queuedPayload
				if err := decodeSQLiteRecord(st.ctx, st.tx, "queue_payloads", input.ID, 2<<20, &prepared); err != nil {
					return err
				}
				text = prepared.Submission.piText()
			}
			var queued string
			if err := st.tx.QueryRowContext(st.ctx, `SELECT id FROM data_queued_messages WHERE record_id=? LIMIT 1`, input.ID).Scan(&queued); err == nil {
				if err := st.deleteRecord("queued_messages", queued); err != nil {
					return err
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			payload.Text += "\nInput " + input.ID + " (" + input.SourceKind + ", source " + input.SourceID + "):\n" + text + "\n"
			e := event("runner_input", input.Text)
			e.ID = input.ID
			e.Data = map[string]any{"sourceKind": input.SourceKind, "sourceId": input.SourceID, "mode": input.Mode}
			if len(input.Mentions) > 0 {
				e.Data["mentions"] = input.Mentions
			}
			if _, err := st.appendEvent(meta.ID, e); err != nil {
				return err
			}
		}
		meta.Status, meta.UpdatedAt = "running", now()
		if err := st.putSessionMeta(meta); err != nil {
			return err
		}
		return st.putRunnerExecution(execution)
	})
	if err != nil || payload.Text == "" {
		return err
	}
	ctx, cancel := context.WithCancel(a.ctx)
	delete(s.prepared, executionID)
	delete(s.preparedContext, executionID)
	t := &turn{
		ctx: ctx, cancel: cancel, done: make(chan struct{}), projectGit: execution.ProjectGit,
		runner: &runnerTurn{
			ExecutionID: execution.ID, TurnID: turnID, Capture: execution.Applied, RecoveryPolicy: execution.RecoveryPolicy,
		},
	}
	a.runs[meta.ID] = t
	a.wg.Add(1)
	go a.execute(t, meta, native, b, cwd, payload)
	return nil
}

func (a *app) bindRunnerProjectGit(ctx context.Context, execution *runnerExecution) error {
	if execution.Applied.Purpose == runnerAnalysisPurpose {
		execution.ProjectGit = &ProjectGitIdentitySnapshot{ProjectID: execution.ProjectID, Identities: []ProjectGitIdentityReference{}}
		return nil
	}
	if execution.ProjectGit != nil {
		return nil
	}
	var err error
	execution.ProjectGit, err = a.captureProjectGitIdentities(ctx, execution.ProjectID)
	return err
}

func (s *runnerService) finishedLocked(p *adapter, failure error) {
	a := s.app
	err := a.persistSQLLocked(context.Background(), func(st *sqliteSessionTx) error {
		execution, err := st.runnerExecution(p.turn.runner.ExecutionID)
		if err != nil {
			return err
		}
		stopping := execution.State == "cancelling"
		execution.ProcessesDrained = p.processesDrained && !p.processDrainFailed && p.turn.stopErr == nil
		if !execution.ProcessesDrained {
			execution.RecoveryBlocked = "native_process_drainage_unconfirmed"
		}
		p.turn.runner.mu.Lock()
		if len(p.turn.runner.uncertainMCP) > 0 {
			execution.RecoveryBlocked = "mcp_result_unknown"
		}
		p.turn.runner.mu.Unlock()
		execution.State = "idle"
		var actionable bool
		if err := st.tx.QueryRowContext(st.ctx, `SELECT EXISTS(SELECT 1 FROM runner_inputs WHERE execution_id=? AND state='retained' AND json_extract(body,'$.mode')<>'passive')`, execution.ID).Scan(&actionable); err != nil {
			return err
		}
		if execution.Kind == "worker" && !actionable {
			execution.State = "native_completed"
		}
		var jobs int
		if err := st.tx.QueryRowContext(st.ctx, `SELECT count(*) FROM runner_jobs WHERE execution_id=? AND state IN ('starting','running','unknown')`, execution.ID).Scan(&jobs); err != nil {
			return err
		}
		if jobs > 0 {
			execution.State = "waiting_jobs"
		}
		if execution.RecoveryPolicy == "resume_drained" && jobs > 0 {
			var unknownJob bool
			if err := st.tx.QueryRowContext(st.ctx, `SELECT EXISTS(SELECT 1 FROM runner_jobs WHERE execution_id=? AND state='unknown')`, execution.ID).Scan(&unknownJob); err != nil {
				return err
			}
			if unknownJob {
				execution.State = "interrupted"
				execution.RecoveryBlocked = "owned_job_outcome_unknown"
			}
		}
		var unanswered int
		if err := st.tx.QueryRowContext(st.ctx, `SELECT count(*) FROM runner_requests WHERE execution_id=? AND state='pending'`, execution.ID).Scan(&unanswered); err != nil {
			return err
		}
		if unanswered > 0 {
			execution.State = "interrupted"
			if execution.RecoveryBlocked == "" {
				execution.RecoveryBlocked = "human_decision_required"
			}
			execution.Error = "Native context ended with unanswered requests; original callbacks are unavailable."
		}
		var effects int
		if err := st.tx.QueryRowContext(st.ctx, `SELECT count(*) FROM runner_calls WHERE execution_id=? AND json_extract(body,'$.state')='admitted'`, execution.ID).Scan(&effects); err != nil {
			return err
		}
		if effects > 0 {
			execution.State = "interrupted"
			if execution.RecoveryBlocked == "" {
				execution.RecoveryBlocked = "application_call_unsettled"
			}
			execution.Error = "Application effects have not confirmed settlement."
		}
		if failure != nil || p.failed || !p.completed {
			execution.State = "interrupted"
			var replyTimeout bool
			if err := st.tx.QueryRowContext(st.ctx, `SELECT EXISTS(SELECT 1 FROM runner_calls WHERE execution_id=? AND turn_id=? AND json_extract(body,'$.reply_timed_out')=1)`, execution.ID, execution.TurnID).Scan(&replyTimeout); err != nil {
				return err
			}
			if replyTimeout && execution.RecoveryBlocked == "" {
				execution.RecoveryBlocked = "application_reply_timeout"
			}
			if effects > 0 || unanswered > 0 {
				// Keep the settlement explanation alongside the native error events.
			} else if failure != nil {
				execution.Error = failure.Error()
			} else if p.runnerFailureText != "" {
				execution.Error = p.runnerFailureText
			} else if execution.Error == "" {
				execution.Error = "Native turn ended without confirmed completion; inspect the retained native error events."
			}
			if execution.RecoveryPolicy == "resume_drained" && execution.RecoveryBlocked == "" && p.turn.ctx.Err() == nil {
				execution.RecoveryBlocked = "native_resume_failed"
				var network net.Error
				if errors.As(failure, &network) && network.Timeout() {
					execution.RecoveryBlocked = "native_transport_retry"
					delay := time.Duration(1<<min(execution.RecoveryAttempts+1, 6)) * time.Second
					execution.RecoveryRetryAfter = time.Now().Add(delay).UTC().Format(time.RFC3339Nano)
				}
			}
		}
		if p.turn.ctx.Err() != nil {
			if stopping {
				execution.State = "cancelling"
			} else {
				execution.State = "interrupted"
			}
		}
		// A successful native completion does not settle an unknown MCP effect or
		// establish process cessation for an opted-in original-context owner.
		unsafeSettlement := execution.RecoveryBlocked == "mcp_result_unknown" || !execution.ProcessesDrained
		if execution.RecoveryPolicy == "resume_drained" && unsafeSettlement && !stopping {
			execution.State = "interrupted"
			if execution.Error == "" {
				execution.Error = runnerRecoveryMessage(execution.RecoveryBlocked)
			}
		}
		if execution.State == "interrupted" {
			providerFailure := failure != nil || p.failed || !p.completed
			settlementFailure := effects > 0 || unanswered > 0 || execution.RecoveryBlocked == "application_reply_timeout"
			if execution.RecoveryBoundary != nil && providerFailure && !settlementFailure && execution.RecoveryBlocked != "native_transport_retry" {
				execution.RecoveryBlocked = "provider_resume_failed"
			}
			runnerObserveInterruption(&execution, execution.RecoveryBlocked)
			cause := execution.RecoveryBlocked
			if err := s.recoveryGatesTx(st, &execution); err != nil {
				return err
			}
			if execution.RecoveryBlocked == "" {
				execution.RecoveryBlocked = cause
				runnerAddRecoveryBlock(&execution, execution.RecoveryBlocked)
			}
			if cause == "provider_resume_failed" {
				execution.Interruption.Attempt = "provider_resume_failed"
			}
		} else if execution.RecoveryBoundary != nil {
			execution.RecoveryBoundary = nil
		}
		if _, err := st.tx.ExecContext(st.ctx, `UPDATE runner_inputs SET state='unknown' WHERE execution_id=? AND state IN ('claimed','accepted')`, execution.ID); err != nil {
			return err
		}
		if _, err := st.tx.ExecContext(st.ctx, `UPDATE runner_requests SET state='unavailable' WHERE execution_id=? AND state='pending'`, execution.ID); err != nil {
			return err
		}
		return st.putRunnerExecution(execution)
	})
	if err == nil && p.turn.ctx.Err() == nil && failure == nil {
		_ = s.scheduleLocked(p.turn.runner.ExecutionID)
	}
	if err == nil {
		s.signalRecovery(p.turn.runner.ExecutionID)
		s.cleanupAnalysisScratch(p.turn.runner.ExecutionID)
	}
}

func runnerCaptureJSON(c runnerCapture) []byte { body, _ := json.Marshal(c); return body }

func (s *runnerService) applyDesiredLocked(execution runnerExecution) {
	a := s.app
	if execution.State == "interrupted" && execution.RecoveryPolicy == "resume_drained" || execution.RecoveryBoundary != nil {
		return
	}
	if a.closing || a.runs[execution.SessionID] != nil {
		return
	}
	if pending, err := s.unsettledEffects(a.ctx, execution.ID, ""); err != nil || pending > 0 {
		return
	}
	var jobs int
	if err := a.store.readers.QueryRow(`SELECT count(*) FROM runner_jobs WHERE execution_id=? AND state IN ('starting','running','unknown')`, execution.ID).Scan(&jobs); err != nil || jobs > 0 {
		return
	}
	if err := a.writeSQLLocked(a.ctx, func(st *sqliteSessionTx) error {
		execution.State = "configuring"
		return st.putRunnerExecution(execution)
	}); err != nil {
		return
	}
	oldRuntime := a.runtimes[execution.SessionID]
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		var failure error
		if oldRuntime != nil {
			failure = oldRuntime.shutdown()
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		_ = a.persistSQLLocked(context.Background(), func(st *sqliteSessionTx) error {
			current, err := st.runnerExecution(execution.ID)
			if err != nil {
				return err
			}
			if current.State != "configuring" {
				return nil
			}
			if failure != nil {
				current.State = "interrupted"
				current.Error = failure.Error()
				return st.putRunnerExecution(current)
			}
			previous, err := st.sessionMeta(current.SessionID)
			if err != nil {
				return err
			}
			current.RecentConversation, err = st.runnerRecentConversation(current)
			if err != nil {
				return err
			}
			current.SessionID, current.Generation, current.Applied, current.State = newID(), runnerNext(current.Generation), execution.Desired, "idle"
			previous.ID, previous.Harness, previous.Model, previous.Effort = current.SessionID, current.Applied.Harness, current.Applied.Model, current.Applied.Effort
			previous.Status, previous.CreatedAt, previous.UpdatedAt = "idle", now(), now()
			previous.Capabilities = ConversationCapabilities{Desired: current.Applied.Selection}
			if err := st.createSession(previous, a.dir); err != nil {
				return err
			}
			return st.putRunnerExecution(current)
		})
		_ = s.scheduleLocked(execution.ID)
	}()
}

func (s *runnerService) call(ctx context.Context, p *adapter, name, callID string, raw json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p == nil || p.turn == nil {
		return nil, errors.New("Runner turn is unavailable.")
	}
	if err := p.turn.ctx.Err(); err != nil {
		return nil, err
	}
	runner := p.runnerContext()
	if runner == nil {
		return nil, errors.New("Runner capability is unavailable.")
	}
	known := false
	for _, tool := range p.bridgeTools() {
		known = known || str(tool, "name") == name
	}
	if !known {
		return nil, errors.New("Tool is not in the captured runner catalog.")
	}
	if p.sessionAnalysis() {
		if p.delegation != nil {
			if err := p.delegation.gate(ctx, name); err != nil {
				return nil, err
			}
		}
		if name == "selected_skill_read" {
			return p.readAnalysisSkill(raw)
		}
		if name == "subagent_output_read" {
			return p.callDelegationOutput(ctx, raw)
		}
		if analysisReservedTool(name) {
			return nil, errors.New("Native execution is unavailable for session analysis.")
		}
		if p.turn.delegationChild != nil && name == "ticket_publish_artifact" {
			var input struct {
				PrimaryReport bool `json:"primary_report"`
			}
			if err := json.Unmarshal(raw, &input); err != nil {
				return nil, err
			}
			if input.PrimaryReport {
				return nil, errors.New("An analysis helper cannot designate the primary report.")
			}
		}
	}
	for _, tool := range runnerJobTools() {
		if str(tool, "name") == name {
			return s.jobCall(ctx, p, name, callID, raw)
		}
	}
	if callID == "" {
		return nil, errors.New("Native tool call identity is required.")
	}
	nativeCallKey := callID
	if p.turn.delegationChild != nil {
		nativeCallKey = p.id + "/" + callID
	}
	key := revision([]byte(runner.ExecutionID + "/" + runner.TurnID + "/" + nativeCallKey))
	digest := revision(append([]byte(name+"\n"), raw...))
	a := s.app
	var call runnerToolCall
	a.mu.Lock()
	err := a.writeSQLLocked(ctx, func(st *sqliteSessionTx) error {
		if a.runs[p.id] != p.turn || p.turn.ctx.Err() != nil {
			return controlError(409, "External native call belongs to an inactive turn.")
		}
		var body []byte
		var priorDigest string
		err := st.tx.QueryRowContext(ctx, `SELECT digest,body FROM runner_calls WHERE id=?`, key).Scan(&priorDigest, &body)
		if err == nil {
			if priorDigest != digest {
				return controlError(409, "Native call changed arguments.")
			}
			return json.Unmarshal(body, &call)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		call = runnerToolCall{ID: key, ExecutionID: runner.ExecutionID, TurnID: runner.TurnID, NativeCallID: callID, Name: name, Arguments: raw, State: "pending"}
		if p.sessionAnalysis() {
			call.SourceSessionID = p.id
			call.AnalysisHelper = p.turn.delegationChild != nil
		}
		body, err = runnerJSON(call)
		if err != nil {
			return err
		}
		if _, err := st.tx.ExecContext(ctx, `INSERT INTO runner_calls VALUES(?,?,?,?,?,?)`, key, call.ExecutionID, call.TurnID, nativeCallKey, digest, body); err != nil {
			return err
		}
		execution, err := st.runnerExecution(call.ExecutionID)
		if err != nil {
			return err
		}
		return st.runnerEvent(execution, "tool_call", call)
	})
	a.mu.Unlock()
	if err != nil {
		return nil, err
	}
	for {
		if call.State == "replied" {
			var value any
			err := json.Unmarshal(call.Reply, &value)
			if err == nil && call.IsError {
				err = errors.New("Application tool rejected the request: " + humanError(value))
			}
			return value, err
		}
		s.mu.Lock()
		wake := s.callWake[key]
		if wake == nil {
			wake = make(chan struct{}, 1)
			s.callWake[key] = wake
		}
		s.mu.Unlock()
		var body []byte
		if err := a.store.readers.QueryRowContext(ctx, `SELECT body FROM runner_calls WHERE id=?`, key).Scan(&body); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(body, &call); err != nil {
			return nil, err
		}
		if call.State == "replied" {
			continue
		}
		select {
		case <-wake:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(30 * time.Second):
			// Retain timeout evidence independently of the eventual application reply.
			a.mu.Lock()
			_ = a.writeSQLLocked(context.Background(), func(st *sqliteSessionTx) error {
				_, err := st.tx.ExecContext(st.ctx, `UPDATE runner_calls SET body=CAST(json_set(CAST(body AS TEXT),'$.reply_timed_out',json('true')) AS BLOB) WHERE id=?`, key)
				return err
			})
			a.mu.Unlock()
			return nil, errors.New("Application tool reply timed out; inspect original call before recovery.")
		}
	}
}
