package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

func (a *app) runnerProjectOnboardingPath(w http.ResponseWriter, r *http.Request) {
	owner, ok := a.onboardingOwner(w, r)
	if !ok {
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if !decodeProjectOnboarding(w, r, &body) {
		return
	}
	path, err := onboardingLexicalPath(body.Path)
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	id := r.PathValue("operationId")
	action := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	if action == "check-path" {
		a.mu.Lock()
		err = a.store.readSnapshot(r.Context(), func(tx *sql.Tx) error {
			if _, err := readProjectOnboarding(r.Context(), tx, owner, id); err == nil {
				return controlError(409, "Onboarding operation already has a terminal result.")
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			return (&sqliteSessionTx{ctx: r.Context(), tx: tx}).checkOnboardingPath(path)
		})
		a.mu.Unlock()
		if err != nil {
			sqlHTTPError(w, err)
			return
		}
		respond(w, 200, map[string]any{})
		return
	}
	var result runnerProjectOnboardingResult
	a.mu.Lock()
	err = a.writeSQLLocked(r.Context(), func(st *sqliteSessionTx) error {
		previous, err := readProjectOnboarding(st.ctx, st.tx, owner, id)
		if err == nil {
			result = previous.result
			if action == "reject" && result.State == "committed" {
				return nil
			}
			if result.State != "rejected" || !sameProjectFolder(result.Path, path) {
				return controlError(409, "Operation does not own a rejection for this path.")
			}
			if action == "reject" {
				// A terminal rejection never acquires a new cleanup guard, even
				// after its original guard was released or could not be acquired.
				return nil
			}
			_, err = st.tx.ExecContext(st.ctx, `UPDATE runner_project_onboarding SET guard_active=0
 WHERE integration_id=? AND id=? AND state='rejected'`, owner, id)
			allowed := false
			result.CleanupAllowed = &allowed
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) || action == "release" {
			return err
		}
		// A conflict forbids deletion but still fences the original operation ID.
		// Tombstone and any cleanup guard are inserted in this one transaction.
		candidate, pathErr := inspectOnboardingPath(path)
		if pathErr == nil {
			pathErr = st.checkOnboardingProjects(candidate)
		}
		if pathErr == nil {
			pathErr = st.checkOnboardingGuards(candidate, true)
		}
		if pathErr != nil {
			var conflict *sessionControlError
			if !errors.As(pathErr, &conflict) || conflict.code != 409 {
				return pathErr
			}
		}
		allowed := pathErr == nil
		result = runnerProjectOnboardingResult{State: "rejected", Path: path, CleanupAllowed: &allowed}
		_, err = st.tx.ExecContext(st.ctx, `INSERT INTO runner_project_onboarding
 VALUES(?,?,'rejected',?,?,?,'',NULL,?)`,
			owner, id, path, candidate.canonical, allowed, runnerRawJSON(result),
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

func (st *sqliteSessionTx) checkOnboardingPath(path string) error {
	candidate, err := inspectOnboardingPath(path)
	if err != nil {
		return err
	}
	if err := st.checkOnboardingProjects(candidate); err != nil {
		return err
	}
	return st.checkOnboardingGuards(candidate, true)
}
