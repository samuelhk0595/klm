package main

import (
	"errors"
	"os"
	"path/filepath"
)

// This guard protects only a rejected operation's checkout and descendants. A
// registered ancestor is deliberately not a managed-root policy or exclusion.
type onboardingPath struct {
	lexical   string
	canonical string
}

func onboardingLexicalPath(path string) (string, error) {
	if !filepath.IsAbs(path) || len(path) > directoryPathBytes {
		return "", controlError(400, "An absolute checkout path is required.")
	}
	path = filepath.Clean(path)
	if filepath.Dir(path) == path {
		return "", controlError(400, "A checkout directory below a filesystem root is required.")
	}
	return path, nil
}

// Preflight/rejection may precede clone creation. Resolve its existing parent,
// and reject a final link, file or unresolved directory instead of guarding an
// uncertain deletion target. Werbert separately proves ownership before deletion.
func inspectOnboardingPath(path string) (onboardingPath, error) {
	lexical, err := onboardingLexicalPath(path)
	if err != nil {
		return onboardingPath{}, err
	}
	parent, err := runnerCanonicalDirectory(filepath.Dir(lexical))
	if err != nil {
		return onboardingPath{}, controlError(409, "Checkout parent cannot be resolved safely.")
	}
	canonical := filepath.Join(parent, filepath.Base(lexical))
	info, err := os.Lstat(lexical)
	if errors.Is(err, os.ErrNotExist) {
		return onboardingPath{lexical: lexical, canonical: canonical}, nil
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return onboardingPath{}, controlError(409, "Checkout must be a directory without a substituted link.")
	}
	resolved, err := filepath.EvalSymlinks(lexical)
	if err != nil || !sameProjectFolder(canonical, resolved) {
		return onboardingPath{}, controlError(409, "Checkout path cannot be resolved safely.")
	}
	return onboardingPath{lexical: lexical, canonical: canonical}, nil
}

func onboardingContains(parent, child string) bool {
	if sameProjectFolder(parent, child) || directoryContainsPath(parent, child) {
		return true
	}
	// SameFile also recognizes filesystem aliases that EvalSymlinks does not
	// rewrite (for example a bind-mounted directory). Walk only the child's
	// ancestors so a registered ancestor does not exclude a new checkout.
	root, err := os.Stat(parent)
	if err != nil {
		return false
	}
	for current := child; ; current = filepath.Dir(current) {
		info, err := os.Stat(current)
		if err == nil && os.SameFile(root, info) {
			return true
		}
		if filepath.Dir(current) == current {
			return false
		}
	}
}

func (p onboardingPath) contains(other onboardingPath) bool {
	return onboardingContains(p.lexical, other.lexical) || onboardingContains(p.canonical, other.canonical)
}

// Active and removed registrations both retain ownership. Existing ancestors
// are resolved even for a temporarily missing registered checkout.
func (st *sqliteSessionTx) checkOnboardingProjects(path onboardingPath) error {
	rows, err := st.tx.QueryContext(st.ctx, `SELECT x_folder FROM data_projects`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var folder string
		if err := rows.Scan(&folder); err != nil {
			return err
		}
		if !filepath.IsAbs(folder) {
			return controlError(409, "A registered project path cannot be resolved safely.")
		}
		lexical := filepath.Clean(folder)
		if onboardingContains(path.lexical, lexical) {
			return controlError(409, "Checkout is used by an active or removed project.")
		}
		canonical, err := resolveProtectedDirectory(lexical)
		if err != nil {
			return controlError(409, "A registered project path cannot be resolved safely.")
		}
		if onboardingContains(path.canonical, canonical) {
			return controlError(409, "Checkout is used by an active or removed project.")
		}
	}
	return rows.Err()
}

// Called from every registration, under app.mu and the SQLite writer. Retain
// both captured aliases and current resolution so retargeted parents cannot
// make the original guarded checkout available through another alias.
func (st *sqliteSessionTx) checkProjectCleanupGuards(folder string) error {
	var guarded bool
	err := st.tx.QueryRowContext(st.ctx, `SELECT EXISTS(
 SELECT 1 FROM runner_project_onboarding WHERE guard_active=1)`).Scan(&guarded)
	if err != nil || !guarded {
		return err
	}
	canonical, err := resolveProtectedDirectory(folder)
	if err != nil {
		return controlError(409, "Project path cannot be resolved during checkout cleanup.")
	}
	return st.checkOnboardingGuards(onboardingPath{lexical: filepath.Clean(folder), canonical: canonical}, false)
}

func (st *sqliteSessionTx) checkOnboardingGuards(path onboardingPath, cleanup bool) error {
	rows, err := st.tx.QueryContext(st.ctx, `SELECT path,canonical_path
 FROM runner_project_onboarding WHERE guard_active=1`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var guard onboardingPath
		if err := rows.Scan(&guard.lexical, &guard.canonical); err != nil {
			return err
		}
		// Preflight/reject also exclude a containing cleanup operation: neither
		// operation may delete the other's checkout during its guarded window.
		overlaps := guard.contains(path) || cleanup && path.contains(guard)
		if overlaps {
			return controlError(409, "Checkout cleanup is in progress for this path.")
		}
		current, err := resolveProtectedDirectory(guard.lexical)
		if err != nil {
			return controlError(409, "A checkout cleanup path cannot be resolved safely.")
		}
		if onboardingContains(current, path.canonical) {
			return controlError(409, "Checkout cleanup is in progress for this path.")
		}
	}
	return rows.Err()
}
