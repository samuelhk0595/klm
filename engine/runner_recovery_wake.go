package main

import "context"

func (s *runnerService) signalRecovery(executionID string) {
	if executionID == "" {
		return
	}
	select {
	case s.recoveryWake <- executionID:
	default: // The periodic repair scan covers a full/coalesced wake queue.
	}
}

func (s *runnerService) automaticRecoveryEligible(ctx context.Context, execution runnerExecution) (bool, error) {
	if execution.RecoveryPolicy != "resume_drained" || execution.CancelRequested {
		return false, nil
	}
	cause := execution.RecoveryBlocked
	if execution.Interruption != nil {
		switch execution.Interruption.Cause {
		case "provider_resume_failed", "native_resume_failed":
			cause = execution.Interruption.Cause
		}
	}
	switch cause {
	case "provider_resume_failed", "mcp_result_unknown":
		return false, nil
	case "native_resume_failed", "":
		// Legacy generic interruptions need authoritative settlement evidence:
		// an admitted call, a recorded timeout, or a reply committed after the
		// interruption. A human-readable error string never grants recovery.
		var evidence bool
		err := s.app.store.readers.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM runner_calls WHERE execution_id=? AND turn_id=?
		AND (json_extract(body,'$.state')='admitted' OR json_extract(body,'$.reply_timed_out')=1))
		OR EXISTS(SELECT 1 FROM runner_events reply WHERE reply.execution_id=? AND reply.type='tool_reply'
		AND json_extract(reply.body,'$.turn_id')=? AND reply.seq >
		(SELECT min(interrupted.seq) FROM runner_events interrupted WHERE interrupted.execution_id=?
		AND interrupted.type='execution' AND json_extract(interrupted.body,'$.state')='interrupted'
		AND json_extract(interrupted.body,'$.turn_id')=?))`,
			execution.ID, execution.TurnID, execution.ID, execution.TurnID, execution.ID, execution.TurnID,
		).Scan(&evidence)
		return evidence, err
	default:
		return true, nil
	}
}
