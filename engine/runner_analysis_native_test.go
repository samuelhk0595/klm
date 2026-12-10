package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestRunnerAnalysisNativeCodexSurface(t *testing.T) {
	if os.Getenv("KLM_RUN_ANALYSIS_NATIVE_PROBES") != "1" {
		t.Skip("explicit local no-inference native probe")
	}
	_, binaries := discoverHarnesses()
	b, ok := binaries["codex"]
	if !ok {
		t.Skip("Codex unavailable")
	}
	controls := codexLibraryControls()
	applyCodexAnalysisControls(controls)
	object(controls["features"])["default_mode_request_user_input"] = true
	object(controls["tools"])["experimental_request_user_input"] = map[string]any{"enabled": true}
	path := filepath.Join(t.TempDir(), "controls.json")
	raw, _ := json.Marshal(controls)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	specPath := filepath.Join(t.TempDir(), "delegation.json")
	spec, _ := json.Marshal(delegationCodexSpecV1())
	if err := os.WriteFile(specPath, spec, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	for _, parent := range []bool{false, true} {
		args := []string{"probes/codex-library.mjs", b.path, "--controls", path, "--thread-projection", "--model-surface", "--analysis"}
		if parent {
			args = append(args, "--dynamic-spec", specPath)
		}
		cmd := exec.CommandContext(ctx, "node", args...)
		output, err := cmd.CombinedOutput()
		t.Logf("primary=%t\n%s", parent, output)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestRunnerAnalysisNativeOpenCodeSurface(t *testing.T) {
	if os.Getenv("KLM_RUN_ANALYSIS_NATIVE_PROBES") != "1" {
		t.Skip("explicit local no-inference native probe")
	}
	_, binaries := discoverHarnesses()
	b, ok := binaries["opencode"]
	if !ok {
		t.Skip("OpenCode unavailable")
	}
	root := t.TempDir()
	home := filepath.Join(root, "home")
	cwd := filepath.Join(root, "scratch")
	state := filepath.Join(root, "state")
	for _, dir := range []string{home, cwd, state} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		t.Setenv(key, home)
	}
	t.Setenv("KLM_USER_SKILLS_DIR", filepath.Join(root, "skills"))
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("OPENCODE_DISABLE_MODELS_FETCH", "true")
	t.Setenv("OPENCODE_DB", "")
	catalogs := make(chan []string, 4)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		names := []string{}
		tools, _ := body["tools"].([]any)
		for _, item := range tools {
			names = append(names, str(object(object(item)["function"]), "name"))
		}
		if len(names) > 0 {
			catalogs <- names
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"fixture-only\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer fixture.Close()
	config, _ := json.Marshal(map[string]any{"enabled_providers": []string{"fixture"}, "model": "fixture/model", "provider": map[string]any{"fixture": map[string]any{"npm": "@ai-sdk/openai-compatible", "name": "Fixture", "options": map[string]any{"baseURL": fixture.URL + "/v1", "apiKey": "fixture-only"}, "models": map[string]any{"model": map[string]any{"name": "Fixture", "limit": map[string]int{"context": 16000, "output": 1024}}}}}})
	t.Setenv("OPENCODE_CONFIG_CONTENT", string(config))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store, _, _, _ := delegationStorageFixture(t)
	for _, parent := range []bool{false, true} {
		a := &app{ctx: ctx, dir: state, store: store, runs: map[string]*turn{}}
		capture := runnerCapture{Purpose: runnerAnalysisPurpose, Harness: "opencode", Model: "fixture/model", Manifest: []map[string]any{{"name": "evidence_read", "description": "Fixture evidence", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}}}}
		rootTurn := &turn{ctx: ctx, runner: &runnerTurn{Capture: capture}}
		p := &adapter{app: a, id: "fixture-parent", turn: rootTurn, cwd: cwd, harness: "opencode", role: runnerAnalysisRole, yolo: true, capabilities: &CapabilitySnapshot{Adapter: "opencode-library-v1", Skills: []SkillSnapshot{}}, mcp: &mcpExecution{tools: []map[string]any{{"name": "ext_fixture", "description": "Selected fixture", "external": true, "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}}}}}
		a.runs[p.id] = rootTurn
		if parent {
			p.delegation = &delegationExecution{parent: p, ctx: ctx, changed: make(chan struct{}), parentTurnID: "fixture-turn"}
		} else {
			owner := &delegationExecution{parent: p, ctx: ctx}
			childTurn := &turn{ctx: ctx, delegationChild: &delegationChildBinding{owner: owner}}
			child := *p
			child.turn = childTurn
			child.role = sessionRoleSubagent
			child.id = "fixture-helper"
			child.mcp = &mcpExecution{tools: []map[string]any{}}
			child.capabilities = &CapabilitySnapshot{Adapter: "opencode-library-v1", Skills: []SkillSnapshot{}}
			p = &child
			a.runs[p.id] = childTurn
		}
		bridge, err := newLinkedBridge(p, ctx)
		if err != nil {
			t.Fatal(err)
		}
		p.bridge = bridge
		server, err := p.startOpenCodeServer(b, cwd, ctx)
		if err != nil {
			bridge.close()
			t.Fatal(err)
		}
		t.Cleanup(server.Close)
		t.Cleanup(bridge.close)
		var session map[string]any
		err = server.h.json(ctx, "POST", "/session", map[string]any{}, &session)
		if err == nil {
			var response map[string]any
			err = server.h.json(ctx, "POST", "/session/"+str(session, "id")+"/message", map[string]any{"model": map[string]string{"providerID": "fixture", "modelID": "model"}, "parts": []map[string]string{{"type": "text", "text": "Return fixture-only."}}}, &response)
		}
		server.Close()
		bridge.close()
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"read", "write", "edit", "bash", "apply_patch", "task", "unknown"} {
			raw, _ := json.Marshal(map[string]any{"sessionID": str(session, "id"), "toolCallId": "stale-" + name, "toolName": name, "cwd": cwd, "input": map[string]any{}})
			if allowed, err := p.openCodePermissionGate(ctx, raw); err == nil || allowed {
				t.Fatalf("parent=%t direct native dispatch admitted %s", parent, name)
			}
		}
		select {
		case names := <-catalogs:
			for _, name := range names {
				if !slices.Contains(p.analysisOpenCodeTools(), name) {
					t.Fatalf("parent=%t unexpected native tool %s in %v", parent, name, names)
				}
			}
			for _, name := range p.analysisOpenCodeTools() {
				if !slices.Contains(names, name) {
					t.Fatalf("parent=%t selected tool %s absent from %v", parent, name, names)
				}
			}
			t.Logf("parent=%t actual native model catalog: %v", parent, names)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
