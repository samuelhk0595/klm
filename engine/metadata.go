package main

import (
	"bufio"
	"context"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type SessionMetadata struct {
	SessionID  string `json:"sessionId"`
	GitBranch  string `json:"gitBranch,omitempty"`
	GitChanges *int   `json:"gitChanges,omitempty"`
	GitAhead   *int   `json:"gitAhead,omitempty"`
}

func (a *app) getSessionMetadata(w http.ResponseWriter, r *http.Request) {
	if a.store != nil {
		s, err := a.store.readSessionMeta(r.Context(), r.PathValue("id"))
		if err != nil {
			sqlHTTPError(w, err)
			return
		}
		cwd := s.ExecutionCWD
		if cwd == "" && s.ProjectID != "" {
			p, err := a.store.readProjectMeta(r.Context(), s.ProjectID)
			if err != nil {
				sqlHTTPError(w, err)
				return
			}
			if !p.Removed {
				cwd = p.Folder
			}
		}
		respond(w, 200, sessionGitMetadata(r.Context(), s.ID, cwd))
		return
	}
	a.mu.Lock()
	s := a.state.session(r.PathValue("id"))
	if s == nil {
		a.mu.Unlock()
		fail(w, 404, "Session not found.")
		return
	}
	id, cwd := s.ID, s.ExecutionCWD
	if cwd == "" {
		if project := a.state.project(s.ProjectID); project != nil {
			cwd = project.Folder
		}
	}
	a.mu.Unlock()

	respond(w, 200, sessionGitMetadata(r.Context(), id, cwd))
}

func sessionGitMetadata(parent context.Context, id, cwd string) SessionMetadata {
	metadata := SessionMetadata{SessionID: id}
	if cwd == "" {
		return metadata
	}
	git, ok := executable("git")
	if !ok {
		return metadata
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, git, "--no-optional-locks", "-c", "core.fsmonitor=false",
		"status", "--porcelain=v2", "--branch", "--ahead-behind", "--untracked-files=all")
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=Never", "GIT_NO_LAZY_FETCH=1")
	cmd.Stderr = &cappedBuffer{}
	cmd.WaitDelay = time.Second
	configureProcess(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return metadata
	}
	// Without -z, Git quotes newlines and emits one record per changed path,
	// including renames and paths with both staged and unstaged changes.
	scanner := bufio.NewScanner(stdout)
	changes := 0
	var ahead *int
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "# branch.head "):
			branch := strings.TrimPrefix(line, "# branch.head ")
			if branch != "(detached)" && branch != "HEAD" && len(branch) <= 4096 {
				metadata.GitBranch = strings.ToValidUTF8(branch, "")
			}
		case strings.HasPrefix(line, "# branch.ab +"):
			count, _, _ := strings.Cut(strings.TrimPrefix(line, "# branch.ab +"), " ")
			if n, err := strconv.Atoi(count); err == nil {
				ahead = &n
			}
		case len(line) > 1 && strings.ContainsRune("12u?", rune(line[0])):
			changes++
		}
	}
	if scanner.Err() != nil {
		cancel()
	}
	if err := cmd.Wait(); err == nil && ctx.Err() == nil && metadata.GitBranch != "" {
		metadata.GitChanges, metadata.GitAhead = &changes, ahead
	}
	return metadata
}
