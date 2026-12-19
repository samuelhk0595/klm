package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRunnerPassiveBacklogDoesNotStarveActionableInput(t *testing.T) {
	for _, passiveCount := range []int{0, 31, 32, 96} {
		t.Run(fmt.Sprint(passiveCount), func(t *testing.T) {
			a, execution := runnerRegressionApp(t, "coordinator")
			// A captured shared identity avoids unrelated credential discovery.
			execution.ProjectGit = &ProjectGitIdentitySnapshot{}
			if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
				if err := st.putRunnerExecution(execution); err != nil {
					return err
				}
				for i := range passiveCount {
					id := fmt.Sprintf("passive-%03d", i)
					if err := a.runner.enqueueTx(st, execution, runnerInput{ID: id, SourceID: id, SourceKind: "application_event", Mode: "passive", Text: id}); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			a.mu.Lock()
			err := a.runner.scheduleLocked(execution.ID)
			a.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			current, err := a.store.readRunnerExecution(a.ctx, execution.ID)
			if err != nil || current.State != "idle" {
				t.Fatal("passive input started a turn", current, err)
			}
			if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
				for _, id := range []string{"actionable-1", "actionable-2"} {
					if err := a.runner.enqueueTx(st, execution, runnerInput{ID: id, SourceID: id, SourceKind: "human", Mode: "queue", Text: id}); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			a.mu.Lock()
			err = a.runner.scheduleLocked(execution.ID)
			a.mu.Unlock()
			// The fixture has no binary. Reach the post-claim launch guard without
			// actually launching a native harness or making provider requests.
			if err == nil || !strings.Contains(err.Error(), "Captured harness is unavailable") {
				t.Fatal("actionable input did not reach admission", err)
			}
			rows, err := a.store.readers.Query(`SELECT body,state FROM runner_inputs WHERE execution_id=? ORDER BY position`, execution.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			index, claimed := 0, 0
			for rows.Next() {
				var body []byte
				var state string
				if err := rows.Scan(&body, &state); err != nil {
					t.Fatal(err)
				}
				var input runnerInput
				if err := json.Unmarshal(body, &input); err != nil {
					t.Fatal(err)
				}
				wantState := "retained"
				if index < min(passiveCount, 31) || index == passiveCount || index == passiveCount+1 && passiveCount < 31 {
					wantState = "claimed"
					claimed++
				}
				if state != wantState || input.SourceID != input.ID || input.Text != input.ID {
					t.Fatal("input changed identity or admission order", input, state, wantState)
				}
				if index < passiveCount && (input.Mode != "passive" || input.SourceKind != "application_event") {
					t.Fatal("passive provenance was promoted", input)
				}
				index++
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if index != passiveCount+2 || claimed != min(passiveCount+2, 32) {
				t.Fatal("claim lost inputs or exceeded its bound", index, claimed)
			}
		})
	}
}

func TestRunnerDuplicateSourceReceiptsCanonicalInput(t *testing.T) {
	for _, state := range []string{"retained", "included"} {
		t.Run(state, func(t *testing.T) {
			a, execution := runnerRegressionApp(t, "worker")
			if _, err := a.store.writer.Exec(`INSERT INTO runner_integrations VALUES(?,?,?)`, execution.IntegrationID, "", "input-regression-client"); err != nil {
				t.Fatal(err)
			}
			// Reserve native dispatch without starting a harness.
			a.runs[execution.SessionID] = &turn{}
			mux := http.NewServeMux()
			a.runnerRoutes(mux)
			input := runnerInput{OperationID: "first-operation", SourceKind: "application_event", SourceID: "same-source", Mode: "queue", Text: "Original attributed continuation"}
			if state == "retained" {
				input.Mode = "steer"
			}
			post := func(input runnerInput) runnerInput {
				t.Helper()
				r := httptest.NewRequest("POST", "http://localhost/api/runner/work/"+execution.ID+"/inputs", bytes.NewReader(runnerRawJSON(input)))
				r.Header.Set("X-KLM-Runner-ID", execution.IntegrationID)
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, r)
				if w.Code != 202 {
					t.Fatal(w.Code, w.Body.String())
				}
				var receipt runnerOperation
				if err := json.Unmarshal(w.Body.Bytes(), &receipt); err != nil {
					t.Fatal(err)
				}
				var result runnerInput
				if err := json.Unmarshal(receipt.Result, &result); err != nil {
					t.Fatal(err)
				}
				return result
			}
			original := post(input)
			if input.Mode == "steer" {
				var payload queuedPayload
				err := decodeSQLiteRecord(a.ctx, a.store.readers, "queue_payloads", original.ID, 2<<20, &payload)
				if err != nil || !strings.HasSuffix(payload.Submission.piText(), "\n"+input.Text) {
					t.Fatal("native steering lost the message body", err)
				}
			}
			if original.ID == "" || original.State != "retained" {
				t.Fatalf("new input receipt is not durable: %+v", original)
			}
			if state == "included" {
				if _, err := a.store.sessionTransaction(a.ctx, func(st *sqliteSessionTx) error {
					if err := st.runnerInputState(original.ID, state); err != nil {
						return err
					}
					execution.State = "native_completed"
					return st.putRunnerExecution(execution)
				}); err != nil {
					t.Fatal(err)
				}
				delete(a.runs, execution.SessionID)
			}
			input.OperationID = "retry-operation"
			retry := post(input)
			if retry.ID != original.ID || retry.State != state || retry.SourceKind != original.SourceKind || retry.SourceID != original.SourceID {
				t.Fatalf("retry changed durable input identity/state: original=%+v retry=%+v", original, retry)
			}
			var count int
			if err := a.store.readers.QueryRow(`SELECT count(*) FROM runner_inputs WHERE execution_id=?`, execution.ID).Scan(&count); err != nil || count != 1 {
				t.Fatal("retry inserted another input", count, err)
			}
			if state == "included" {
				current, err := a.store.readRunnerExecution(a.ctx, execution.ID)
				if err != nil || current.State != "native_completed" {
					t.Fatal("duplicate reopened completed worker", current, err)
				}
			}
			// Retrying either operation must keep its immutable original receipt.
			if again := post(input); again.ID != retry.ID || again.State != retry.State {
				t.Fatal("retry receipt changed", again, retry)
			}
			input.OperationID = "first-operation"
			if again := post(input); again.ID != original.ID || again.State != original.State {
				t.Fatal("original receipt changed", again, original)
			}
		})
	}
}
