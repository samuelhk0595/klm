package main

import (
	"strings"
	"testing"
)

func TestRunnerMissingMemberResult(t *testing.T) {
	a, e, _ := runnerRecoveryFixture(t)
	e.State, e.InstanceKey = "native_completed", "team"
	e.Applied.Manifest = []map[string]any{{"name": "team_member_finish"}}
	e.Desired = e.Applied
	dispatch := runnerRawJSON(map[string]any{
		"instance_id": e.InstanceKey, "participant_id": e.Key, "round_id": "round",
		"blueprint_run": map[string]string{"run_id": "run"},
	})
	answer := `{"kind":"leader_task_answer","original_request":{"round_id":"round"},"text":"original answer"}`
	_, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
		for _, input := range []runnerInput{
			{ID: newID(), SourceKind: "assignment", SourceID: e.Key, Mode: "steer", Text: string(dispatch)},
			{ID: newID(), SourceKind: "application_event", SourceID: "team-answer-1", Mode: "steer", Text: answer},
		} {
			if err := a.runner.enqueueTx(st, e, input); err != nil {
				return err
			}
			if err := st.runnerSteeringState(input.ID, "included", e.TurnID); err != nil {
				return err
			}
		}
		return st.putRunnerExecution(e)
	})
	if err != nil {
		t.Fatal(err)
	}
	e, err = a.store.readRunnerExecution(a.ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	b := runnerRecoveryFences(e, "resume-member")
	b.ExpectedExecutionID, b.ExpectedProjectID = e.ID, e.ProjectID
	b.ExpectedKey, b.ExpectedInstanceKey = e.Key, e.InstanceKey
	b.MissingRoundID = "other"
	if runnerRecoveryRequest(t, a, e, b).Code != 409 {
		t.Fatal("accepted a different round")
	}
	b.MissingRoundID = "round"
	for range 2 {
		_, result := runnerRecoveryResult(t, runnerRecoveryRequest(t, a, e, b))
		if result.Status != "accepted" || runnerRecoveryInputCount(t, a, e) != 1 {
			t.Fatal(result.Status, result.Reason)
		}
	}
	var text string
	err = a.store.readers.QueryRow(`SELECT json_extract(body,'$.text') FROM runner_inputs WHERE source_id=?`,
		"recovery/"+e.TurnID).Scan(&text)
	if err != nil || !strings.Contains(text, "original answer") {
		t.Fatal("retained answer missing from continuation", err)
	}
}
