package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The caller supplies a captured repository identity, never a transport URL,
// destination ref, command line or credential selector.
type runnerGitFetch struct {
	OperationID       string `json:"operation_id"`
	RunID             string `json:"run_id"`
	MemberID          string `json:"member_id"`
	Path              string `json:"path"`
	Repository        string `json:"repository"`
	Remote            string `json:"remote"`
	RemoteFingerprint string `json:"remote_fingerprint"`
	SourceIdentity    string `json:"source_identity"`
	GitIdentity       string `json:"git_identity"`
	CommonIdentity    string `json:"common_identity"`
	Ref               string `json:"ref"`
	ExpectedCommit    string `json:"expected_commit"`
}

type runnerGitFetchResult struct {
	OperationID string `json:"operation_id"`
	State       string `json:"state"`
	Commit      string `json:"commit,omitempty"`
	Error       string `json:"error,omitempty"`
}

var (
	fetchID     = regexp.MustCompile(`^[a-f0-9]{32}$`)
	fetchSHA    = regexp.MustCompile(`^[a-f0-9]{40}([a-f0-9]{24})?$`)
	fetchDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
	fetchDirID  = regexp.MustCompile(`^[0-9]{1,20}(:[0-9]{1,20}){1,2}$`)
	fetchRemote = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,99}$`)
	fetchRepo   = regexp.MustCompile(`^github\.com/[a-z0-9-]{1,39}/[a-z0-9_.-]{1,100}$`)
	fetchPull   = regexp.MustCompile(`^refs/pull/[1-9][0-9]{0,9}/head$`)
)

func (b runnerGitFetch) valid() bool {
	if !fetchID.MatchString(b.OperationID) || !fetchID.MatchString(b.RunID) || !fetchID.MatchString(b.MemberID) {
		return false
	}
	if !fetchRepo.MatchString(b.Repository) || !fetchDigest.MatchString(b.RemoteFingerprint) {
		return false
	}
	if strings.HasSuffix(b.Repository, "/.") || strings.HasSuffix(b.Repository, "/..") {
		return false
	}
	if !fetchRemote.MatchString(b.Remote) || !validGitBranch(b.Remote) {
		return false
	}
	for _, id := range []string{b.SourceIdentity, b.GitIdentity, b.CommonIdentity} {
		if !fetchDirID.MatchString(id) {
			return false
		}
	}
	if strings.ContainsFunc(b.Path, unicode.IsControl) {
		return false
	}
	if len(b.Path) > 1024 || !fs.ValidPath(b.Path) || strings.ContainsAny(b.Path, `\:`) || !filepath.IsLocal(b.Path) {
		return false
	}
	for _, part := range strings.Split(b.Path, "/") {
		if strings.EqualFold(part, ".git") || strings.EqualFold(part, ".werbert") {
			return false
		}
	}
	if b.ExpectedCommit != "" && !fetchSHA.MatchString(b.ExpectedCommit) {
		return false
	}
	if branch, ok := strings.CutPrefix(b.Ref, "refs/heads/"); ok {
		return len(branch) <= 1024 && validGitBranch(branch) && !strings.ContainsFunc(branch, unicode.IsControl)
	}
	return b.ExpectedCommit != "" && (b.Ref == b.ExpectedCommit || fetchPull.MatchString(b.Ref))
}

func (a *app) runnerGitFetchHTTP(w http.ResponseWriter, r *http.Request) {
	owner, err := a.runnerOwner(r)
	if err != nil || clientIdentity(r) == "" || r.Header.Get("X-KLM-Engine-ID") == "" {
		fail(w, 403, "A paired runner and matching engine identity are required.")
		return
	}
	var b runnerGitFetch
	if !decode(w, r, &b) {
		return
	}
	if !b.valid() || r.URL.RawQuery != "" {
		fail(w, 400, "Invalid project Git fetch request.")
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(110 * time.Second))
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	project, err := a.store.readProjectMeta(ctx, r.PathValue("projectId"))
	if err != nil || project.Removed {
		fail(w, 404, "The linked project is unavailable.")
		return
	}
	// Reserve the exact effect once. An interrupted admission is never rerun.
	digest := revision(append([]byte("project-git-fetch/"+project.ID+"/"), runnerRawJSON(b)...))
	result := runnerGitFetchResult{OperationID: b.OperationID, State: "uncertain"}
	var receipt runnerOperation
	var admitted bool
	a.mu.Lock()
	snapshot, identityErr := a.captureProjectGitIdentities(ctx, project.ID)
	err = a.writeSQLLocked(ctx, func(st *sqliteSessionTx) error {
		prior, err := st.runnerReceipt(owner, b.OperationID, digest, nil)
		if err == nil {
			return json.Unmarshal(prior.Result, &result)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		admitted = true
		receipt, err = st.runnerReceipt(owner, b.OperationID, digest, result)
		return err
	})
	if err == nil && admitted {
		a.wg.Add(1)
	}
	a.mu.Unlock()
	if err != nil {
		sqlHTTPError(w, err)
		return
	}
	if !admitted {
		respond(w, 200, result)
		return
	}
	defer a.wg.Done()
	if identityErr != nil || !snapshot.Configured() {
		result.State, result.Error = "failed", "Configure a default Git identity for the linked KLM project."
	} else {
		result = a.fetchProjectRef(ctx, project, b, snapshot)
	}
	receipt.Result = runnerRawJSON(result)
	finish, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	a.mu.Lock()
	err = a.persistSQLLocked(finish, func(st *sqliteSessionTx) error {
		updated, err := st.tx.ExecContext(
			finish,
			`UPDATE runner_operations SET body=? WHERE integration_id=? AND id=? AND digest=?`,
			runnerRawJSON(receipt),
			owner,
			b.OperationID,
			digest,
		)
		if err != nil {
			return err
		}
		if n, err := updated.RowsAffected(); err != nil || n != 1 {
			return errors.New("Git fetch reservation was lost")
		}
		return nil
	})
	a.mu.Unlock()
	if err != nil {
		fail(w, 503, "Git fetch settlement could not be recorded.")
		return
	}
	respond(w, 200, result)
}

// Foreman serializes the same device/inode or volume/file index in decimal.
func fetchDirectoryMatches(path, expected string) bool {
	canonical, err := runnerCanonicalDirectory(path)
	if err != nil || !sameGraphDirectory(canonical, path) {
		return false
	}
	identity, err := runnerDirectoryIdentity(path)
	if err != nil {
		return false
	}
	parts := strings.Split(identity, ":")
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 16, 64)
		if err != nil {
			return false
		}
		parts[i] = strconv.FormatUint(n, 10)
	}
	return strings.Join(parts, ":") == expected
}

func (b runnerGitFetch) source(ctx context.Context, project Project) (string, string, error) {
	invalid := errors.New("The captured Git checkout or remote changed. Check the environment repository.")
	root, err := runnerCanonicalDirectory(project.Folder)
	if err != nil || !sameGraphDirectory(root, project.Folder) {
		return "", "", invalid
	}
	dir := filepath.Join(root, filepath.FromSlash(b.Path))
	if !fetchDirectoryMatches(dir, b.SourceIdentity) {
		return "", "", invalid
	}
	metadata, err := runnerGit(ctx, dir, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir")
	paths := strings.Split(metadata, "\n")
	if err != nil || len(paths) != 3 || !sameGraphDirectory(paths[0], dir) {
		return "", "", invalid
	}
	if !fetchDirectoryMatches(paths[1], b.GitIdentity) || !fetchDirectoryMatches(paths[2], b.CommonIdentity) {
		return "", "", invalid
	}
	if !onboardingContains(root, paths[2]) || !onboardingContains(paths[2], paths[1]) {
		return "", "", invalid
	}
	raw, err := runnerGit(ctx, dir, "config", "--local", "--no-includes", "--get-all", "remote."+b.Remote+".url")
	if err != nil || revision([]byte(raw)) != b.RemoteFingerprint {
		return "", "", invalid
	}
	effective, err := runnerGit(ctx, dir, "remote", "get-url", "--all", b.Remote)
	remote := strings.TrimSuffix(strings.ToLower(raw), ".git")
	remote = strings.Replace(remote, "https://github.com:443/", "https://github.com/", 1)
	if err != nil || effective != raw || remote != "https://"+b.Repository {
		return "", "", invalid
	}
	objects := filepath.Join(paths[2], "objects")
	resolved, err := runnerCanonicalDirectory(objects)
	if err != nil || !sameGraphDirectory(objects, resolved) {
		return "", "", invalid
	}
	return dir, objects, nil
}

func (a *app) fetchProjectRef(
	ctx context.Context,
	project Project,
	b runnerGitFetch,
	snapshot *ProjectGitIdentitySnapshot,
) runnerGitFetchResult {
	result := runnerGitFetchResult{OperationID: b.OperationID, State: "failed"}
	dir, objects, err := b.source(ctx, project)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	// Fetch in a private bare repository so local Git config, credential helpers,
	// hooks and remote refspecs cannot affect the authenticated network request.
	tmp, err := os.MkdirTemp("", "klm-fetch-")
	if err != nil {
		result.Error = "Cannot prepare isolated Git storage."
		return result
	}
	defer func() {
		if result.State != "uncertain" {
			_ = os.RemoveAll(tmp)
		}
	}()
	git, err := projectGitLookPath("git", os.Environ())
	if err != nil {
		result.Error = "Git is unavailable on the KLM host."
		return result
	}
	env := projectGitCleanEnvironment(runnerGitEnvironment())
	env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0",
		"GIT_NO_LAZY_FETCH=1", "GIT_LFS_SKIP_SMUDGE=1", "LC_ALL=C")
	local := func(cwd string, args ...string) (string, bool) {
		options := []string{
			"--no-optional-locks", "--no-replace-objects", "-c", "core.hooksPath=" + os.DevNull,
			"-c", "core.fsmonitor=false", "-c", "protocol.allow=never",
		}
		out, err := ownedGraphCommandEnvironment(ctx, cwd, git, append(options, args...), env)
		if !out.Drained {
			result.State = "uncertain"
		}
		return strings.TrimSpace(out.Output), err == nil && out.ExitCode == 0 && !out.Truncated
	}
	result.Error = "Could not prepare the local Git object store."
	format, ok := local(dir, "rev-parse", "--show-object-format")
	if !ok || (format != "sha1" && format != "sha256") {
		return result
	}
	if b.ExpectedCommit != "" && (len(b.ExpectedCommit) == 64) != (format == "sha256") {
		result.Error = "Expected commit does not match the repository object format."
		return result
	}
	if _, ok := local(tmp, "init", "--bare", "--quiet", "--template=", "--object-format="+format); !ok {
		return result
	}
	env = append(env, "GIT_OBJECT_DIRECTORY="+objects)
	// Advertise the existing tip for incremental negotiation without changing it.
	if head, ok := local(dir, "rev-parse", "--verify", "HEAD^{commit}"); ok && fetchSHA.MatchString(head) {
		if _, ok := local(tmp, "update-ref", "refs/heads/baseline", head); !ok {
			return result
		}
	}
	if result.State == "uncertain" {
		return result
	}
	out, err := a.fetchGitHubRef(ctx, snapshot, b, tmp, env)
	if !out.Drained {
		result.State, result.Error = "uncertain", "KLM could not confirm Git process termination."
		return result
	}
	if err != nil || out.ExitCode != 0 || out.Truncated {
		result.Error = "GitHub fetch failed. Check the default KLM Git identity, repository access and requested ref."
		return result
	}
	commit, ok := local(tmp, "rev-parse", "--verify", "refs/klm/acquired^{commit}")
	if !ok || !fetchSHA.MatchString(commit) || b.ExpectedCommit != "" && b.ExpectedCommit != commit {
		result.Error = "The fetched commit does not match the expected GitHub commit."
		return result
	}
	current, err := a.store.readProjectMeta(ctx, project.ID)
	if err != nil || current.Removed || !sameGraphDirectory(current.Folder, project.Folder) {
		result.Error = "The linked project changed during acquisition."
		return result
	}
	if _, checked, err := b.source(ctx, current); err != nil || checked != objects {
		result.Error = "The captured checkout or remote changed during acquisition."
		return result
	}
	pin := "refs/werbert/preparations/" + b.RunID + "/" + b.MemberID
	if _, ok := local(dir, "update-ref", "--no-deref", pin, commit, strings.Repeat("0", len(commit))); !ok {
		result.Error = "Cannot create the preparation pin. Check permissions or an existing pin."
		return result
	}
	result.State, result.Commit, result.Error = "fetched", commit, ""
	return result
}

func (a *app) fetchGitHubRef(
	ctx context.Context,
	snapshot *ProjectGitIdentitySnapshot,
	b runnerGitFetch,
	tmp string,
	env []string,
) (graphProcessResult, error) {
	notStarted := graphProcessResult{Drained: true}
	if !snapshot.Configured() {
		return notStarted, errors.New("GitHub fetch requires a configured project identity")
	}
	projectEnv, cleanup, err := a.projectGitEnvironment(env, snapshot)
	if err != nil {
		return notStarted, err
	}
	// Revoke the credential lease even if process drainage is uncertain.
	defer cleanup()
	shim, err := projectedGraphGitExecutable(projectEnv)
	if err != nil {
		return notStarted, err
	}
	args := []string{"--no-optional-locks", "--literal-pathspecs", "fetch", "--no-tags", "--no-write-fetch-head",
		"--no-recurse-submodules", "--no-auto-maintenance", "--no-prune", "--no-progress", "--refmap=", "--",
		"https://" + b.Repository + ".git", b.Ref + ":refs/klm/acquired"}
	return ownedGraphCommandEnvironment(ctx, tmp, shim, args, projectEnv)
}
