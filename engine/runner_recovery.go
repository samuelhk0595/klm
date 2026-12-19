package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

func (a *app) recoverRunnerExecutions(ctx context.Context) error {
	return a.reconcileRunnerExecutions(ctx, false)
}

func (a *app) reconcileRunnerExecutions(ctx context.Context, onlyOpted bool, targets ...string) error {
	query := `SELECT id,body FROM runner_executions
		WHERE (json_extract(CAST(body AS TEXT),'$.state') IN ('running','cancelling','configuring','capture_pending','waiting_jobs')
		OR (json_extract(CAST(body AS TEXT),'$.state')='interrupted'
		AND json_extract(CAST(body AS TEXT),'$.recovery_policy')='resume_drained'))`
	args := []any{}
	if len(targets) > 0 {
		query += ` AND id=?`
		args = append(args, targets[0])
	}
	if onlyOpted {
		query += ` AND json_extract(body,'$.state')='interrupted' AND json_extract(body,'$.recovery_policy')='resume_drained'`
	}
	rows, err := a.store.readers.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	type lost struct {
		id   string
		body []byte
	}
	items := []lost{}
	for rows.Next() {
		var item lost
		if err := rows.Scan(&item.id, &item.body); err != nil {
			rows.Close()
			return err
		}
		items = append(items, item)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, item := range items {
		var execution runnerExecution
		if err := json.Unmarshal(item.body, &execution); err != nil {
			return err
		}
		if onlyOpted && execution.RecoveryPolicy != "resume_drained" {
			continue
		}
		if onlyOpted && execution.State != "interrupted" {
			continue
		}
		a.mu.Lock()
		active := a.runs[execution.SessionID] != nil
		a.mu.Unlock()
		if active {
			continue
		}
		if until, err := time.Parse(time.RFC3339Nano, execution.RecoveryRetryAfter); err == nil && time.Now().Before(until) {
			continue
		}
		// An admission gate has not claimed a native input. All other interrupted
		// owners retain uncertainty; no lost native callback is recreated.
		state := "interrupted"
		message := "Engine stopped before this execution confirmed settlement; claimed inputs and effects were not replayed."
		if execution.State == "capture_pending" {
			state = "idle"
			message = ""
		}
		cancelled := execution.CancelRequested || execution.State == "cancelling"
		if cancelled && execution.Kind == "worker" {
			execution.CancelRequested = true
		}
		if execution.State == "interrupted" && !cancelled {
			eligible, err := a.runner.automaticRecoveryEligible(ctx, execution)
			if err != nil {
				return err
			}
			if !eligible {
				continue
			}
		}
		observed := execution
		var proof runnerRecoveryProof
		if execution.RecoveryPolicy == "resume_drained" {
			if err := a.reconcileRunnerOwnership(ctx, &execution); err != nil {
				return err
			}
			if err := a.reconcileRunnerJobs(ctx, &execution); err != nil {
				return err
			}
			proof, err = a.runnerRecoveryProof(ctx, observed)
			if err != nil {
				return err
			}
		}
		a.mu.Lock()
		err = a.writeSQLLocked(ctx, func(st *sqliteSessionTx) error {
			current, err := st.runnerExecution(execution.ID)
			if err != nil {
				return err
			}
			boundaryChanged := current.TurnID != observed.TurnID || current.SessionID != observed.SessionID
			versionChanged := current.Generation != observed.Generation || current.Revision != observed.Revision
			if boundaryChanged || versionChanged || a.runs[current.SessionID] != nil {
				return nil
			}
			if current.CancelRequested {
				cancelled = true
				execution.CancelRequested = true
			}
			if execution.InstanceKey != "" {
				group, err := st.runnerGroup(execution.IntegrationID, execution.ProjectID, execution.InstanceKey)
				if err != nil {
					return err
				}
				if group.CancelRequested {
					cancelled = true
					execution.CancelRequested = true
				}
			}
			if execution.RecoveryPolicy == "resume_drained" && !cancelled {
				if execution.State == "capture_pending" {
					execution.State, execution.Error = "idle", ""
					return st.putReconciledRunnerExecution(current, execution)
				}
				execution.State, execution.NativeWaiting = "interrupted", false
				if err := a.runner.recoverDrainedTx(st, &execution, proof); err != nil {
					return err
				}
				if execution.State == "idle" {
					return st.putReconciledRunnerExecution(current, execution)
				}
				if execution.Error == "" {
					execution.Error = runnerRecoveryMessage(execution.RecoveryBlocked)
				}
				return st.putReconciledRunnerExecution(current, execution)
			}
			if cancelled && (execution.InstanceKey != "" || execution.RecoveryPolicy == "resume_drained") {
				state = "cancelling"
			}
			execution.State, execution.Error, execution.NativeWaiting = state, message, false
			return st.putReconciledRunnerExecution(current, execution)
		})
		a.mu.Unlock()
		if err != nil {
			return err
		}
	}
	if onlyOpted {
		return nil
	}
	return a.store.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE runner_calls SET body=CAST(json_set(CAST(body AS TEXT),'$.state','cancelled') AS BLOB) WHERE json_extract(CAST(body AS TEXT),'$.name')='__capture_next_turn' AND json_extract(CAST(body AS TEXT),'$.state')='pending'`)
		return err
	})
}

// Reconciliation still evaluates every recovery gate. Only an observation-only
// refresh is omitted; other writers and event kinds retain their normal semantics.
func (st *sqliteSessionTx) putReconciledRunnerExecution(current, execution runnerExecution) error {
	comparison := execution
	comparison.Revision = current.Revision
	if current.Interruption != nil && execution.Interruption != nil {
		interruption := *execution.Interruption
		interruption.ObservedAt = current.Interruption.ObservedAt
		comparison.Interruption = &interruption
	}
	before, err := runnerJSON(current)
	if err != nil {
		return err
	}
	after, err := runnerJSON(comparison)
	if err != nil {
		return err
	}
	if bytes.Equal(before, after) {
		// Keep the timestamp of the last meaningful durable observation.
		return nil
	}
	return st.putRunnerExecution(execution)
}

// This intentionally admits only a durably drained original native context.
// Abrupt owner loss, unknown jobs/effects and lost human callbacks stay explicit.
func (s *runnerService) recoverDrainedTx(st *sqliteSessionTx, execution *runnerExecution, proofs ...runnerRecoveryProof) error {
	if execution.Interruption == nil {
		runnerObserveInterruption(execution, execution.RecoveryBlocked)
		var occurredAt string
		err := st.tx.QueryRowContext(st.ctx, `SELECT at FROM runner_events WHERE execution_id=? AND type='execution'
		AND json_extract(body,'$.state')='interrupted' AND json_extract(body,'$.turn_id')=? ORDER BY seq LIMIT 1`,
			execution.ID, execution.TurnID).Scan(&occurredAt)
		if err == nil {
			execution.Interruption.OccurredAt = occurredAt
		} else if err != sql.ErrNoRows {
			return err
		}
	}
	if err := s.recoveryGatesTx(st, execution); err != nil {
		return err
	}
	if execution.RecoveryPolicy != "resume_drained" {
		runnerAddRecoveryBlock(execution, "recovery_policy_required")
	}
	if s.app.runs[execution.SessionID] != nil {
		runnerAddRecoveryBlock(execution, "native_owner_active")
	}
	if until, err := time.Parse(time.RFC3339Nano, execution.RecoveryRetryAfter); err == nil && time.Now().Before(until) {
		runnerAddRecoveryBlock(execution, "native_transport_backoff")
	}
	native, err := st.native(execution.SessionID)
	if err != nil {
		return err
	}
	if native.ID == "" {
		runnerAddRecoveryBlock(execution, "original_native_context_missing")
	}
	meta, err := st.sessionMeta(execution.SessionID)
	if err != nil {
		return err
	}
	cwd, err := st.conversationDirectory(meta)
	if err != nil {
		return err
	}
	project, err := st.project(execution.ProjectID)
	if err != nil {
		return err
	}
	if validateRunnerLaunchDirectory(project, cwd) != nil {
		runnerAddRecoveryBlock(execution, "workspace_unavailable")
	}
	if execution.Applied.Harness == "pi" {
		runnerAddRecoveryBlock(execution, runnerPiRecoveryReference(native, cwd))
	}
	if boundary := execution.RecoveryBoundary; boundary != nil {
		identityChanged := boundary.SessionID != execution.SessionID || boundary.Generation != execution.Generation
		referenceChanged := boundary.ReferenceDigest != runnerNativeReference(native) || boundary.DirectoryDigest != revision([]byte(cwd))
		if identityChanged || referenceChanged {
			runnerAddRecoveryBlock(execution, "original_context_identity_changed")
		}
	}
	if len(proofs) == 0 {
		runnerAddRecoveryBlock(execution, "original_native_context_unverified")
	} else {
		proof := proofs[0]
		boundaryChanged := proof.Execution.SessionID != execution.SessionID || proof.Execution.TurnID != execution.TurnID
		referenceChanged := runnerNativeReference(proof.Native) != runnerNativeReference(native) || proof.CWD != cwd
		if boundaryChanged || referenceChanged || proof.Execution.Generation != execution.Generation {
			runnerAddRecoveryBlock(execution, "original_context_identity_changed")
		} else {
			runnerAddRecoveryBlock(execution, proof.Reason)
			execution.Interruption.Settlement.ContextVerified = proof.Reason == ""
		}
	}
	if execution.RecoveryBlocked != "" {
		return nil
	}
	var priorRecoveryState string
	err = st.tx.QueryRowContext(st.ctx, `SELECT state FROM runner_inputs WHERE execution_id=? AND source_kind='application_event' AND source_id=?`,
		execution.ID, "recovery/"+execution.TurnID).Scan(&priorRecoveryState)
	if err == nil {
		if priorRecoveryState == "retained" {
			execution.State = "idle"
			execution.RecoveryBlocked = "continuation_already_queued"
			execution.Interruption.Status = "pending"
			execution.Interruption.NextAction = "Observe the already queued original-context continuation."
			return nil
		}
		runnerAddRecoveryBlock(execution, "continuation_already_admitted")
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}
	inputs := []json.RawMessage{}
	rows, err := st.tx.QueryContext(st.ctx,
		`SELECT body FROM runner_inputs WHERE execution_id=? AND state='unknown' ORDER BY position LIMIT 32`, execution.ID,
	)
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
		input.State = "unknown"
		inputs = append(inputs, runnerRawJSON(input))
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	calls := []runnerToolCall{}
	callRows, err := st.tx.QueryContext(st.ctx, `SELECT body FROM runner_calls WHERE execution_id=? AND turn_id=? ORDER BY id LIMIT 64`, execution.ID, execution.TurnID)
	if err != nil {
		return err
	}
	for callRows.Next() {
		var body []byte
		var call runnerToolCall
		if err := callRows.Scan(&body); err != nil {
			callRows.Close()
			return err
		}
		if err := json.Unmarshal(body, &call); err != nil {
			callRows.Close()
			return err
		}
		calls = append(calls, call)
	}
	if err := callRows.Close(); err != nil {
		return err
	}
	jobs := []json.RawMessage{}
	jobRows, err := st.tx.QueryContext(st.ctx, `SELECT body FROM runner_jobs WHERE execution_id=? AND turn_id=? ORDER BY id LIMIT 32`, execution.ID, execution.TurnID)
	if err != nil {
		return err
	}
	for jobRows.Next() {
		var body []byte
		if err := jobRows.Scan(&body); err != nil {
			jobRows.Close()
			return err
		}
		jobs = append(jobs, json.RawMessage(body))
	}
	if err := jobRows.Close(); err != nil {
		return err
	}
	requests := []json.RawMessage{}
	requestRows, err := st.tx.QueryContext(st.ctx, `SELECT body,reply IS NOT NULL FROM runner_requests WHERE execution_id=? AND state IN ('pending','unavailable','reply_recorded','delivery_failed') ORDER BY id LIMIT 32`, execution.ID)
	if err != nil {
		return err
	}
	for requestRows.Next() {
		var body []byte
		var answered bool
		if err := requestRows.Scan(&body, &answered); err != nil {
			requestRows.Close()
			return err
		}
		requests = append(requests, runnerRawJSON(map[string]any{"original_request": json.RawMessage(body), "answer_retained": answered, "callback_lost": true}))
	}
	if err := requestRows.Close(); err != nil {
		return err
	}
	// This is reference data, not a replay of an unknown input or a claimed
	// native callback. The immutable application role supplies recovery guidance.
	evidence := map[string]any{
		"kind": "runner_recovery", "previous_turn_id": execution.TurnID,
		"original_session_id": execution.SessionID, "original_native_id": native.ID,
		"workspace": execution.Workspace, "processes_drained": true,
		"prior_inputs_with_unknown_inclusion": inputs,
		"retained_calls":                      calls, "retained_jobs": jobs, "native_requests_requiring_reestablishment": requests,
		"original_callback_consumption_confirmed": false,
	}
	if len(proofs) > 0 && proofs[0].Member != nil {
		// Retain the original attribution, including answers whose steering header
		// was included by an older engine without the corresponding message body.
		evidence["missing_member_result"] = proofs[0].Member
	}
	context := runnerRawJSON(evidence)
	if len(context) > 120<<10 {
		runnerAddRecoveryBlock(execution, "recovery_context_exceeds_input_limit")
		return nil
	}
	input := runnerInput{
		SourceKind: "application_event", SourceID: "recovery/" + execution.TurnID,
		Mode: "steer", Text: string(context),
	}
	if err := s.enqueueTx(st, *execution, input); err != nil {
		return err
	}
	execution.State, execution.Error, execution.NativeWaiting = "idle", "", false
	execution.RecoveryBoundary = &runnerRecoveryBoundary{
		TurnID: execution.TurnID, SessionID: execution.SessionID, Generation: execution.Generation,
		NativeID: native.ID, ReferenceDigest: runnerNativeReference(native), DirectoryDigest: revision([]byte(cwd)),
	}
	execution.Interruption.Status = "accepted"
	execution.Interruption.Attempt = "continuation_queued"
	execution.Interruption.NextAction = "Observe native continuation and application outcome independently."
	execution.RecoveryAttempts++
	return nil
}

func (s *runnerService) resumeUnclaimedLocked() error {
	if err := s.resumeCancellationsLocked(); err != nil {
		return err
	}
	if !s.maintenanceStarted {
		s.maintenanceStarted = true
		s.app.wg.Add(1)
		go func() {
			defer s.app.wg.Done()
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				targets := []string{}
				select {
				case <-s.app.ctx.Done():
					return
				case <-ticker.C:
				case id := <-s.recoveryWake:
					targets = append(targets, id)
				}
				s.app.mu.Lock()
				if !s.app.closing {
					_ = s.resumeCancellationsLocked()
				}
				s.app.mu.Unlock()
				_ = s.app.reconcileRunnerExecutions(s.app.ctx, true, targets...)
				s.app.mu.Lock()
				if !s.app.closing {
					_ = s.resumeIdleLocked()
				}
				s.app.mu.Unlock()
			}
		}()
	}
	return s.resumeIdleLocked()
}

func (s *runnerService) resumeIdleLocked() error {
	rows, err := s.app.store.readers.QueryContext(s.app.ctx, `SELECT id FROM runner_executions WHERE json_extract(CAST(body AS TEXT),'$.state')='idle'`)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.scheduleLocked(id); err != nil {
			return err
		}
	}
	return nil
}
