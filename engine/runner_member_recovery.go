package main

import (
	"encoding/json"
	"slices"
)

// Only a paired application that owns the original dispatch may report that
// native completion left its required member result outstanding.
func runnerMissingResultOwner(e runnerExecution, b runnerResumeRequest) bool {
	completed := e.Kind == "worker" && e.State == "native_completed" && e.ProcessesDrained
	bound := e.InstanceKey != "" && e.InstanceKey == b.ExpectedInstanceKey && e.Key == b.ExpectedKey
	owner := e.ProjectID == b.ExpectedProjectID && e.ID == b.ExpectedExecutionID
	eligible := e.RecoveryPolicy == "resume_drained" && !e.CancelRequested && e.RecoveryBlocked == ""
	return completed && bound && owner && eligible && slices.ContainsFunc(e.Applied.Manifest, func(tool map[string]any) bool {
		return tool["name"] == "team_member_finish"
	})
}

type runnerMemberEvidence struct {
	RoundID string            `json:"round_id"`
	Answers []json.RawMessage `json:"retained_leader_answers"`
}

func (st *sqliteSessionTx) memberRecoveryEvidence(e runnerExecution) (*runnerMemberEvidence, error) {
	var raw []byte
	var pos int64
	err := st.tx.QueryRowContext(
		st.ctx,
		`SELECT position,body FROM runner_inputs WHERE execution_id=? AND
		(source_kind='assignment' OR (source_kind='application_event' AND source_id LIKE 'team-round-%'))
		ORDER BY position DESC LIMIT 1`,
		e.ID,
	).Scan(&pos, &raw)
	if err != nil {
		return nil, err
	}
	var input runnerInput
	var dispatch struct {
		RoundID       string `json:"round_id"`
		ParticipantID string `json:"participant_id"`
		InstanceID    string `json:"instance_id"`
		Blueprint     struct {
			RunID string `json:"run_id"`
		} `json:"blueprint_run"`
	}
	if json.Unmarshal(raw, &input) != nil || json.Unmarshal([]byte(input.Text), &dispatch) != nil {
		return nil, controlError(409, "Original member dispatch is unavailable.")
	}
	owner := dispatch.ParticipantID == e.Key && dispatch.InstanceID == e.InstanceKey
	if !owner || dispatch.Blueprint.RunID == "" || dispatch.RoundID == "" {
		return nil, controlError(409, "Original Blueprint member identity is unavailable.")
	}
	var blocked bool
	err = st.tx.QueryRowContext(
		st.ctx,
		`SELECT EXISTS(SELECT 1 FROM runner_inputs WHERE execution_id=? AND position>=? AND state<>'included')
		OR EXISTS(SELECT 1 FROM runner_calls WHERE execution_id=? AND json_extract(body,'$.name')='team_member_finish'
		AND json_extract(body,'$.reply.round_id')=? AND json_extract(body,'$.reply.retained')=1)`,
		e.ID,
		pos,
		e.ID,
		dispatch.RoundID,
	).Scan(&blocked)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, controlError(409, "The dispatch has unresolved inputs or a retained result.")
	}
	rows, err := st.tx.QueryContext(
		st.ctx,
		`SELECT json_extract(body,'$.text') FROM runner_inputs WHERE execution_id=? AND position>?
		AND source_kind='application_event' AND source_id LIKE 'team-answer-%' ORDER BY position`,
		e.ID,
		pos,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	member := &runnerMemberEvidence{RoundID: dispatch.RoundID, Answers: []json.RawMessage{}}
	size := 0
	for rows.Next() {
		var answer []byte
		if err := rows.Scan(&answer); err != nil {
			return nil, err
		}
		var event struct {
			Kind    string `json:"kind"`
			Request struct {
				RoundID string `json:"round_id"`
			} `json:"original_request"`
		}
		if json.Unmarshal(answer, &event) != nil || event.Kind != "leader_task_answer" {
			continue
		}
		if event.Request.RoundID == member.RoundID {
			size += len(answer)
			if size > 120<<10 {
				return nil, controlError(409, "Member recovery evidence exceeds the input limit.")
			}
			member.Answers = append(member.Answers, answer)
		}
	}
	return member, rows.Err()
}
