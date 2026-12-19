package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// The proof is ephemeral. Admission checks its exact execution and native
// reference again under app.mu and the SQLite write transaction.
type runnerRecoveryProof struct {
	Member    *runnerMemberEvidence
	Execution runnerExecution
	Native    nativeSession
	CWD       string
	Reason    string
}

type runnerRecoveryBoundary struct {
	TurnID          string `json:"turn_id"`
	SessionID       string `json:"session_id"`
	Generation      string `json:"generation"`
	NativeID        string `json:"native_id"`
	ReferenceDigest string `json:"reference_digest"`
	DirectoryDigest string `json:"directory_digest"`
}

func (a *app) runnerRecoveryProof(ctx context.Context, execution runnerExecution) (runnerRecoveryProof, error) {
	proof := runnerRecoveryProof{Execution: execution}
	var meta Session
	err := a.store.readSnapshot(ctx, func(tx *sql.Tx) error {
		st := &sqliteSessionTx{ctx: ctx, tx: tx}
		var err error
		meta, err = st.sessionMeta(execution.SessionID)
		if err != nil {
			return err
		}
		proof.Native, err = st.native(execution.SessionID)
		if err != nil {
			return err
		}
		proof.CWD, err = st.conversationDirectory(meta)
		return err
	})
	if err != nil {
		return proof, err
	}
	project, err := a.store.readProjectMeta(ctx, execution.ProjectID)
	if err != nil {
		return proof, err
	}
	if validateRunnerLaunchDirectory(project, proof.CWD) != nil {
		proof.Reason = "workspace_unavailable"
		return proof, nil
	}
	wrongOwner := meta.RunnerID != execution.ID || meta.IntegrationID != execution.IntegrationID
	wrongOwner = wrongOwner || meta.ProjectID != execution.ProjectID
	wrongCapture := meta.Harness != execution.Applied.Harness || !externalSession(meta)
	if wrongOwner || wrongCapture {
		proof.Reason = "original_context_identity_changed"
		return proof, nil
	}
	if proof.Native.ID == "" {
		proof.Reason = "original_native_context_missing"
		return proof, nil
	}
	switch meta.Harness {
	case "pi":
		proof.Reason = runnerPiRecoveryReference(proof.Native, proof.CWD)
	case "codex":
		// Use the same provider storage reader as persisted-history verification.
		// thread/read never starts/resumes a thread and sends no model input.
		a.mu.Lock()
		b, ok := a.binaries["codex"]
		a.mu.Unlock()
		if !ok {
			proof.Reason = "original_native_context_unverified"
			break
		}
		proof.Reason = runnerCodexRecoveryReference(ctx, b, proof)
	case "opencode":
		proof.Reason = runnerOpenCodeRecoveryReference(ctx, proof)
	default:
		proof.Reason = "original_native_context_unverified"
	}
	return proof, nil
}

func runnerNativeReference(native nativeSession) string {
	return revision(runnerRawJSON(map[string]string{"id": native.ID, "path": native.Path}))
}

func runnerPiRecoveryReference(native nativeSession, cwd string) string {
	if !filepath.IsAbs(native.Path) {
		return "original_native_context_missing"
	}
	f, err := os.Open(native.Path)
	if err != nil {
		return "original_native_context_missing"
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 64<<10)
	var header struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		CWD  string `json:"cwd"`
	}
	valid := scanner.Scan() && json.Unmarshal(scanner.Bytes(), &header) == nil
	if !valid || header.Type != "session" || header.ID != native.ID || !piSamePath(header.CWD, cwd) {
		return "original_context_identity_changed"
	}
	return ""
}

func runnerOpenCodeRecoveryReference(ctx context.Context, proof runnerRecoveryProof) string {
	path := os.Getenv("OPENCODE_DB")
	if path == "" {
		path = filepath.Join(configHome("XDG_DATA_HOME", ".local", "share"), "opencode", "opencode.db")
	}
	if !filepath.IsAbs(path) {
		return "original_native_context_unverified"
	}
	// Read-only opening cannot create a replacement database or native session.
	db, err := sql.Open("sqlite", sqliteDSN(path, true))
	if err != nil {
		return "original_native_context_unverified"
	}
	defer db.Close()
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var id, directory string
	err = db.QueryRowContext(check, `SELECT id,directory FROM session WHERE id=?`, proof.Native.ID).Scan(&id, &directory)
	if err == sql.ErrNoRows {
		return "original_native_context_missing"
	}
	if err != nil {
		return "original_native_context_unverified"
	}
	if id != proof.Native.ID || !piSamePath(directory, proof.CWD) {
		return "original_context_identity_changed"
	}
	return ""
}

func runnerCodexRecoveryReference(ctx context.Context, b binary, proof runnerRecoveryProof) (reason string) {
	check, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	t := &turn{ctx: check}
	args := append(codexLibraryFlags(), "app-server", "--listen", "stdio://")
	process, err := startInteractive(t, b, args, proof.CWD, nil)
	if err != nil {
		return "original_native_context_unverified"
	}
	defer func() {
		if process.Close() != nil || !process.Drained() {
			reason = "context_probe_drainage_unconfirmed"
		}
	}()
	init := map[string]any{
		"id": "recovery-init", "method": "initialize",
		"params": map[string]any{
			"clientInfo":   map[string]string{"name": "klm", "version": "0.1.0"},
			"capabilities": map[string]bool{"experimentalApi": true},
		},
	}
	if process.Send(init) != nil {
		return "original_native_context_unverified"
	}
	phase := "recovery-init"
	for {
		select {
		case <-check.Done():
			return "original_native_context_unverified"
		case frame, ok := <-process.Frames:
			if !ok {
				return "original_native_context_unverified"
			}
			if str(frame, "id") != phase {
				continue
			}
			if frame["error"] != nil {
				return "original_native_context_unverified"
			}
			if phase == "recovery-init" {
				if process.Send(map[string]any{"method": "initialized"}) != nil {
					return "original_native_context_unverified"
				}
				phase = "recovery-read"
				request := map[string]any{
					"id": phase, "method": "thread/read",
					"params": map[string]any{"threadId": proof.Native.ID, "includeTurns": false},
				}
				if process.Send(request) != nil {
					return "original_native_context_unverified"
				}
				continue
			}
			thread := object(object(frame["result"])["thread"])
			if str(thread, "id") != proof.Native.ID || !piSamePath(str(thread, "cwd"), proof.CWD) {
				return "original_context_identity_changed"
			}
			if finishCodexProcess(process, check, nil) != nil {
				return "context_probe_drainage_unconfirmed"
			}
			return ""
		}
	}
}
