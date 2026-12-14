package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// Disposable local fixtures only: no provider, Git, harness or service process.
func TestRunnerProjectOnboarding(t *testing.T) {
	setup := func(t *testing.T, verify projectGitIdentityVerifier) (*app, http.Handler) {
		t.Helper()
		a, execution := runnerRegressionApp(t, "worker")
		_, err := a.store.writer.Exec(`INSERT INTO runner_integrations VALUES(?,?,?)`,
			execution.IntegrationID, "onboarding-fixture-client", newID())
		if err != nil {
			t.Fatal(err)
		}
		mux := http.NewServeMux()
		a.runnerProjectOnboardingRoutes(mux, verify)
		return a, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("X-KLM-Runner-ID", execution.IntegrationID)
			r = r.WithContext(context.WithValue(r.Context(), clientIdentityKey{}, "onboarding-fixture-client"))
			mux.ServeHTTP(w, r)
		})
	}
	call := func(t *testing.T, h http.Handler, method, op, suffix string, body any, status int) runnerProjectOnboardingResult {
		t.Helper()
		payload := runnerRawJSON(body)
		r := httptest.NewRequest(method, "/api/runner/project-onboarding/"+op+suffix, bytes.NewReader(payload))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s%s: got %d, want %d: %s", method, op, suffix, w.Code, status, w.Body.String())
		}
		if bytes.Contains(w.Body.Bytes(), []byte("klm-synthetic-github")) {
			t.Fatal("response exposed a credential")
		}
		var result runnerProjectOnboardingResult
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	request := func(path string) runnerProjectOnboardingRequest {
		return runnerProjectOnboardingRequest{
			Name: "Onboarding fixture", Path: path, Alias: "Work",
			Token: "klm-synthetic-github-alice", AccountLogin: "synthetic-alice",
		}
	}
	count := func(t *testing.T, a *app, table string) int {
		t.Helper()
		var n int
		if err := a.store.readers.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	t.Run("atomic_identity_failure", func(t *testing.T) {
		a, h := setup(t, fixtureGitVerifier)
		before := count(t, a, "data_projects")
		body := request(t.TempDir())
		body.Token = "fixture-rejected-secret"
		call(t, h, "POST", "provider-failure", "", body, 502)
		if count(t, a, "data_projects") != before {
			t.Fatal("verification failure published a project")
		}
		_, err := a.store.writer.Exec(`CREATE TRIGGER fixture_identity_failure
 BEFORE INSERT ON project_git_identities BEGIN SELECT RAISE(ABORT,'fixture identity failure'); END`)
		if err != nil {
			t.Fatal(err)
		}
		call(t, h, "POST", "sql-identity-failure", "", request(t.TempDir()), 503)
		if count(t, a, "data_projects") != before || count(t, a, "runner_project_onboarding") != 0 {
			t.Fatal("identity insert failure did not roll back project and receipt")
		}
	})
	t.Run("durable_replay", func(t *testing.T) {
		calls := 0
		a, h := setup(t, func(ctx context.Context, token string) (string, error) {
			calls++
			return fixtureGitVerifier(ctx, token)
		})
		body := request(t.TempDir())
		call(t, h, "GET", "unknown", "", nil, 404)
		call(t, h, "POST", "commit", "/check-path", map[string]string{"path": body.Path}, 200)
		result := call(t, h, "POST", "commit", "", body, 200)
		if result.State != "committed" || result.ProjectID == "" || result.IdentityID == "" {
			t.Fatal("missing committed identities")
		}
		identity, err := readProjectGitIdentity(a.ctx, a.store.readers, result.ProjectID, result.IdentityID)
		if err != nil || !identity.IsDefault || identity.Login != body.AccountLogin {
			t.Fatal("project/default identity did not commit together", err)
		}
		if token, err := a.decryptProjectGitToken(identity.EncryptedToken); err != nil || token != body.Token {
			t.Fatal("stored identity did not reuse credential protection", err)
		}
		if err := os.Remove(body.Path); err != nil {
			t.Fatal(err)
		}
		// Neither provider availability nor a later identity deletion controls replay.
		if _, err := a.store.writer.Exec(`DELETE FROM project_git_identities WHERE id=?`, identity.ID); err != nil {
			t.Fatal(err)
		}
		if got := call(t, h, "POST", "commit", "", body, 200); got != result {
			t.Fatal("exact replay changed durable result")
		}
		if got := call(t, h, "GET", "commit", "", nil, 200); got != result {
			t.Fatal("lookup changed durable result")
		}
		if got := call(t, h, "POST", "commit", "/reject", map[string]string{"path": body.Path}, 200); got != result {
			t.Fatal("rejection did not recover a winning commit")
		}
		body.Token = "klm-synthetic-github-bob"
		call(t, h, "POST", "commit", "", body, 409)
		body.Token = "klm-synthetic-github-alice"
		body.Name = "Changed"
		call(t, h, "POST", "commit", "", body, 409)
		if calls != 1 {
			t.Fatal("completed replay contacted the provider")
		}
	})
	t.Run("guard_and_late_registration", func(t *testing.T) {
		var h http.Handler
		var root string
		a, handler := setup(t, func(ctx context.Context, token string) (string, error) {
			// The request already validated the directory, but rejection wins
			// while verification is outside the writer lock.
			rejected := call(t, h, "POST", "late", "/reject", map[string]string{"path": root}, 200)
			if rejected.CleanupAllowed == nil || !*rejected.CleanupAllowed {
				t.Fatal("safe rejection did not acquire its guard")
			}
			return fixtureGitVerifier(ctx, token)
		})
		h = handler
		parent := t.TempDir()
		root = filepath.Join(parent, "checkout")
		nested := filepath.Join(root, "nested")
		if err := os.MkdirAll(nested, 0700); err != nil {
			t.Fatal(err)
		}
		prepared, err := prepareProject("Prepared before cleanup", root, "")
		if err != nil {
			t.Fatal(err)
		}
		call(t, h, "POST", "late", "", request(root), 409)
		for _, folder := range []string{root, nested} {
			for _, general := range []bool{false, true} {
				p, err := prepareProject("Competing", folder, "")
				if err != nil {
					t.Fatal(err)
				}
				a.mu.Lock()
				_, _, err = a.registerSQLProjectLocked(a.ctx, p, general, "")
				a.mu.Unlock()
				if err == nil {
					t.Fatal("manual/general registration bypassed cleanup guard")
				}
			}
		}
		ancestor, err := prepareProject("Allowed ancestor", parent, "")
		if err != nil {
			t.Fatal(err)
		}
		a.mu.Lock()
		_, _, err = a.registerSQLProjectLocked(a.ctx, ancestor, false, "")
		a.mu.Unlock()
		if err != nil {
			t.Fatal("guard became an ancestor exclusion", err)
		}
		call(t, h, "POST", "other", "/check-path", map[string]string{"path": root}, 409)
		if err := os.RemoveAll(root); err != nil {
			t.Fatal(err)
		}
		call(t, h, "POST", "late", "/release", map[string]string{"path": nested}, 409)
		for range 2 {
			call(t, h, "POST", "late", "/release", map[string]string{"path": root}, 200)
			result := call(t, h, "POST", "late", "/reject", map[string]string{"path": root}, 200)
			if result.CleanupAllowed == nil || *result.CleanupAllowed {
				t.Fatal("repeated rejection reacquired released guard")
			}
		}
		a.mu.Lock()
		_, _, err = a.registerSQLProjectLocked(a.ctx, prepared, false, "")
		a.mu.Unlock()
		if err == nil {
			t.Fatal("validation before cleanup registered a deleted directory")
		}
		call(t, h, "POST", "late", "", request(root), 409)
		// Removed nested registrations still forbid cleanup of their checkout.
		if err := os.MkdirAll(nested, 0700); err != nil {
			t.Fatal(err)
		}
		removed, err := prepareProject("Retained nested project", nested, "")
		if err != nil {
			t.Fatal(err)
		}
		a.mu.Lock()
		_, _, err = a.registerSQLProjectLocked(a.ctx, removed, false, "")
		if err == nil {
			err = a.writeSQLLocked(a.ctx, func(st *sqliteSessionTx) error {
				metadata, err := st.project(removed.ID)
				if err != nil {
					return err
				}
				metadata.Removed = true
				return st.putRoot("projects", metadata.ID, metadata)
			})
		}
		a.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		call(t, h, "POST", "removed-conflict", "/check-path", map[string]string{"path": root}, 409)
		denied := call(t, h, "POST", "removed-conflict", "/reject", map[string]string{"path": root}, 200)
		if denied.State != "rejected" || denied.CleanupAllowed == nil || *denied.CleanupAllowed {
			t.Fatal("removed nested project permitted checkout cleanup")
		}
	})
}
