package main

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestRunnerNativeInputProjectedContent(t *testing.T) {
	for _, harness := range []string{"pi", "codex"} {
		t.Run(harness, func(t *testing.T) {
			a, execution := runnerRegressionApp(t, "coordinator", harness)
			inputs := []runnerInput{
				{ID: "notice", SourceID: "awareness-episode", State: "claimed", TurnID: execution.TurnID},
				{ID: "other-turn", SourceID: "old-episode", State: "claimed", TurnID: "old-turn"},
				{ID: "retained", SourceID: "next-episode", State: "retained", TurnID: execution.TurnID},
				{ID: "unknown", SourceID: "uncertain-episode", State: "unknown", TurnID: execution.TurnID},
				{ID: "absent", SourceID: "absent-episode", State: "claimed", TurnID: execution.TurnID},
			}
			_, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
				for _, input := range inputs {
					input.SourceKind, input.Mode = "application_event", "steer"
					body, err := runnerJSON(input)
					if err != nil {
						return err
					}
					_, err = st.tx.ExecContext(st.ctx,
						`INSERT INTO runner_inputs VALUES(?,?,?,?,?,?,?)`,
						input.ID, execution.ID, input.SourceKind, input.SourceID, 1, input.State, body,
					)
					if err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			dir := protocolTestDir(t)
			scope := &protocolContentScope{dir: dir, ctx: a.ctx}
			defer scope.Close()
			frame := &protocolFrame{ctx: a.ctx, dir: dir}
			defer func() {
				if !frame.retained {
					_ = frame.Close()
				}
			}()
			text := strings.Repeat("x", 104623) + "\nInput notice (application_event, source awareness-episode):\nnotice body"
			text += "\nInput other-turn (\nInput retained (\nInput unknown ("
			message := map[string]any{
				"role": "user", "content": []any{map[string]any{"type": "text", "text": text}},
			}
			envelope := map[string]any{"type": "message_end", "message": message}
			if harness == "codex" {
				envelope = map[string]any{
					"method": "item/completed", "params": map[string]any{
						"threadId": "thread_1", "turnId": "turn_1",
						"item": map[string]any{"id": "user_1", "type": "userMessage", "content": message["content"]},
					},
				}
			}
			raw, err := json.Marshal(envelope)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := frame.Write(raw); err != nil {
				t.Fatal(err)
			}
			value, err := frame.projectNative(harness, 4<<20, scope)
			if err != nil {
				t.Fatal(err)
			}
			content := object(value["message"])["content"]
			if harness == "codex" {
				content = object(object(value["params"])["item"])["content"]
			}
			if !protocolHasContent(content) || contentText(content) != "" {
				t.Fatal("fixture must reproduce the streamed-content string extraction failure")
			}
			p := &adapter{app: a, turn: &turn{ctx: a.ctx, runner: &runnerTurn{
				ExecutionID: execution.ID, TurnID: execution.TurnID,
			}}}
			for range 2 {
				if err := p.runnerNativeInput(content, false); err != nil {
					t.Fatal(err)
				}
			}
			for _, input := range inputs {
				var state string
				var body []byte
				err := a.store.readers.QueryRow(`SELECT state,body FROM runner_inputs WHERE id=?`, input.ID).Scan(&state, &body)
				if err != nil {
					t.Fatal(err)
				}
				want := input.State
				if input.ID == "notice" {
					want = "included"
				}
				var stored runnerInput
				if err := json.Unmarshal(body, &stored); err != nil {
					t.Fatal(err)
				}
				if state != want || stored.State != want || stored.TurnID != input.TurnID {
					t.Fatalf("input %s: SQL=%s body=%s turn=%s", input.ID, state, stored.State, stored.TurnID)
				}
			}
			var count int
			err = a.store.readers.QueryRow(
				`SELECT count(*) FROM runner_events WHERE execution_id=? AND type='input_included'
				AND json_extract(body,'$.turn_id')=? AND json_extract(body,'$.input_ids[0]')='notice'`,
				execution.ID, execution.TurnID,
			).Scan(&count)
			if err != nil || count != 1 {
				t.Fatalf("expected exactly one turn-bound inclusion event: count=%d err=%v", count, err)
			}
		})
	}
}

func TestRunnerNativeInputMarkerChunkBoundary(t *testing.T) {
	marker := "Input notice ("
	// Split the marker across the scan buffer boundary, after a full chunk.
	text := strings.Repeat("x", protocolChunkSize+len(marker)-3) + marker
	ids, err := runnerNativeInputMatches(text, []string{"notice", "missing"})
	if err != nil || len(ids) != 1 || ids[0] != "notice" {
		t.Fatalf("split native marker lost: %v %v", ids, err)
	}
}

func TestRunnerNativeInputReadFailure(t *testing.T) {
	want := errors.New("native source read failed")
	content := &protocolText{open: func() (io.Reader, error) {
		return io.MultiReader(strings.NewReader("Input notice ("), nativeInputErrorReader{err: want}), nil
	}}
	ids, err := runnerNativeInputMatches(content, []string{"notice"})
	if !errors.Is(err, want) || len(ids) != 0 {
		t.Fatalf("partial native source supplied inclusion evidence: %v %v", ids, err)
	}
}

type nativeInputErrorReader struct{ err error }

func (r nativeInputErrorReader) Read([]byte) (int, error) { return 0, r.err }
