package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"
)

const runnerProjectOnboardingSchema = `
CREATE TABLE IF NOT EXISTS runner_project_onboarding(
 integration_id TEXT NOT NULL,
 id TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('committed','rejected')),
 path TEXT NOT NULL,
 canonical_path TEXT NOT NULL,
 guard_active INTEGER NOT NULL CHECK(guard_active IN (0,1)),
 request_digest TEXT NOT NULL,
 protected_token_hash BLOB,
 result BLOB NOT NULL,
 PRIMARY KEY(integration_id,id)
) STRICT;
CREATE INDEX IF NOT EXISTS runner_project_onboarding_guards
 ON runner_project_onboarding(guard_active) WHERE guard_active=1;
`

type runnerProjectOnboardingRequest struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	Alias        string `json:"alias"`
	Token        string `json:"token"`
	AccountLogin string `json:"account_login"`
}

type runnerProjectOnboardingResult struct {
	State        string `json:"state"`
	ProjectID    string `json:"project_id,omitempty"`
	IdentityID   string `json:"identity_id,omitempty"`
	Name         string `json:"name,omitempty"`
	Path         string `json:"path"`
	Alias        string `json:"alias,omitempty"`
	AccountLogin string `json:"account_login,omitempty"`
	// A pointer includes false for a rejection but omits it on success.
	CleanupAllowed *bool `json:"cleanup_allowed,omitempty"`
}

type runnerProjectOnboardingReceipt struct {
	result    runnerProjectOnboardingResult
	digest    string
	tokenHash []byte
}

func readProjectOnboarding(ctx context.Context, q sqliteQuery, owner, id string) (runnerProjectOnboardingReceipt, error) {
	var receipt runnerProjectOnboardingReceipt
	var body []byte
	var guarded bool
	err := q.QueryRowContext(ctx, `SELECT request_digest,protected_token_hash,result,guard_active
 FROM runner_project_onboarding WHERE integration_id=? AND id=?`, owner, id).Scan(
		&receipt.digest, &receipt.tokenHash, &body, &guarded,
	)
	if err != nil {
		return receipt, err
	}
	if err := json.Unmarshal(body, &receipt.result); err != nil {
		return receipt, err
	}
	if receipt.result.State == "rejected" {
		receipt.result.CleanupAllowed = &guarded
	}
	return receipt, nil
}

func (a *app) runnerProjectOnboardingRoutes(mux *http.ServeMux, verify projectGitIdentityVerifier) {
	const base = "/api/runner/project-onboarding/{operationId}"
	mux.HandleFunc("POST "+base, func(w http.ResponseWriter, r *http.Request) {
		a.runnerProjectOnboardingCommit(w, r, verify)
	})
	mux.HandleFunc("GET "+base, a.runnerProjectOnboardingGet)
	for _, action := range []string{"check-path", "reject", "release"} {
		mux.HandleFunc("POST "+base+"/"+action, a.runnerProjectOnboardingPath)
	}
}

func (a *app) onboardingOwner(w http.ResponseWriter, r *http.Request) (string, bool) {
	w.Header().Set("Cache-Control", "no-store")
	owner, err := a.runnerOwner(r)
	if err != nil {
		sqlHTTPError(w, err)
		return "", false
	}
	id := r.PathValue("operationId")
	if id == "" || len(id) > 200 {
		fail(w, 400, "A bounded operation ID is required.")
		return "", false
	}
	return owner, true
}

func decodeProjectOnboarding(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(target) != nil || d.Decode(&struct{}{}) != io.EOF {
		fail(w, 400, "Invalid project onboarding request body.")
		return false
	}
	return true
}

func (a *app) runnerProjectOnboardingGet(w http.ResponseWriter, r *http.Request) {
	owner, ok := a.onboardingOwner(w, r)
	if !ok {
		return
	}
	receipt, err := readProjectOnboarding(r.Context(), a.store.readers, owner, r.PathValue("operationId"))
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	respond(w, 200, receipt.result)
}

func (a *app) replayProjectOnboarding(receipt runnerProjectOnboardingReceipt, body runnerProjectOnboardingRequest) error {
	if receipt.result.State != "committed" {
		return controlError(409, "This onboarding operation was permanently rejected.")
	}
	token := body.Token
	body.Token = ""
	if receipt.digest != revision(runnerRawJSON(body)) {
		return controlError(409, "Operation identity was reused with another request.")
	}
	plain, err := unprotectMCPCredential(receipt.tokenHash, mcpCredentialStorage{Directory: a.dir, Existing: true})
	if err != nil {
		return controlError(503, "Onboarding credential comparison is unavailable.")
	}
	defer clear(plain)
	hash := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(plain, hash[:]) != 1 {
		return controlError(409, "Operation identity was reused with another request.")
	}
	return nil
}

func (a *app) runnerProjectOnboardingCommit(w http.ResponseWriter, r *http.Request, verify projectGitIdentityVerifier) {
	owner, ok := a.onboardingOwner(w, r)
	if !ok {
		return
	}
	var body runnerProjectOnboardingRequest
	if !decodeProjectOnboarding(w, r, &body) {
		return
	}
	id := r.PathValue("operationId")
	receipt, err := readProjectOnboarding(r.Context(), a.store.readers, owner, id)
	if err == nil {
		if err := a.replayProjectOnboarding(receipt, body); err != nil {
			sqlHTTPError(w, err)
			return
		}
		respond(w, 200, receipt.result)
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		sqlHTTPError(w, err)
		return
	}
	validIdentity := validProjectGitAlias(body.Alias) && validProjectGitToken(body.Token)
	if !validIdentity || !validGitHubIdentityLogin(body.AccountLogin) {
		fail(w, 400, "Supply a valid Git identity alias, token and verified account login.")
		return
	}
	p, err := prepareProject(body.Name, body.Path, "")
	if err != nil {
		fail(w, 400, "Supply a project name of 1–60 characters and an absolute existing directory.")
		return
	}
	path, err := inspectOnboardingPath(p.Folder)
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	info, err := os.Stat(p.Folder)
	if err != nil {
		fail(w, 409, "Checkout is unavailable.")
		return
	}
	login, err := verify(r.Context(), body.Token)
	if err != nil {
		// Provider and injected transport errors must never echo a credential.
		fail(w, 502, "GitHub account verification failed.")
		return
	}
	if login != body.AccountLogin {
		fail(w, 409, "Verified GitHub account does not match the selected account.")
		return
	}
	var existing bool
	err = a.store.readers.QueryRowContext(r.Context(), existingProtectedCredentialsSQL).Scan(&existing)
	if err != nil {
		fail(w, 503, "Git identity storage is unavailable.")
		return
	}
	storage := mcpCredentialStorage{Directory: a.dir, Existing: existing}
	plain := runnerRawJSON(map[string]string{"kind": "project-git-identity-v1", "token": body.Token})
	encrypted, err := protectMCPCredential(plain, storage)
	clear(plain)
	if err != nil {
		fail(w, 503, "Git identity storage is unavailable.")
		return
	}
	hash := sha256.Sum256([]byte(body.Token))
	protectedHash, err := protectMCPCredential(hash[:], mcpCredentialStorage{Directory: a.dir, Existing: true})
	if err != nil {
		fail(w, 503, "Git identity storage is unavailable.")
		return
	}
	nonsecret := body
	nonsecret.Token = ""
	digest := revision(runnerRawJSON(nonsecret))
	result := runnerProjectOnboardingResult{
		State: "committed", ProjectID: p.ID, IdentityID: newID(), Name: p.Name,
		Path: p.Folder, Alias: body.Alias, AccountLogin: login,
	}
	a.mu.Lock()
	err = a.writeSQLLocked(r.Context(), func(st *sqliteSessionTx) error {
		previous, err := readProjectOnboarding(st.ctx, st.tx, owner, id)
		if err == nil {
			if err := a.replayProjectOnboarding(previous, body); err != nil {
				return err
			}
			result = previous.result
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		current, err := inspectOnboardingPath(p.Folder)
		if err != nil {
			return err
		}
		currentInfo, err := os.Stat(p.Folder)
		if err != nil || !os.SameFile(info, currentInfo) || current != path {
			return controlError(409, "Checkout changed during registration.")
		}
		if err := st.checkOnboardingProjects(current); err != nil {
			return err
		}
		if _, _, err := st.registerProject(p, false, ""); err != nil {
			return err
		}
		_, err = st.tx.ExecContext(st.ctx, `INSERT INTO project_git_identities(
 id,project_id,alias,login,is_default,credential_version,row_version,created_at,encrypted_token)
 VALUES(?,?,?,?,1,?,?,?,?)`,
			result.IdentityID, p.ID, body.Alias, login,
			newID(), newID(), time.Now().UnixNano(), encrypted,
		)
		if err != nil {
			return err
		}
		_, err = st.tx.ExecContext(st.ctx, `INSERT INTO runner_project_onboarding
 VALUES(?,?,'committed',?,?,0,?,?,?)`,
			owner, id, path.lexical, path.canonical, digest, protectedHash, runnerRawJSON(result),
		)
		return err
	})
	a.mu.Unlock()
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	respond(w, 200, result)
}
