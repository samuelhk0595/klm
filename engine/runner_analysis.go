package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const runnerAnalysisPurpose = "session_analysis"
const runnerAnalysisRole = "runner_analysis"

// Helpers retain a normal delegation Session and invocation. Their application
// capabilities are bound to the original runner turn, never a new execution.
func (p *adapter) runnerContext() *runnerTurn {
	if p == nil || p.turn == nil {
		return nil
	}
	if p.turn.runner != nil {
		return p.turn.runner
	}
	if child := p.turn.delegationChild; child != nil && child.owner.parent.sessionAnalysis() {
		return child.owner.parent.turn.runner
	}
	return nil
}

func (p *adapter) sessionAnalysis() bool {
	r := p.runnerContext()
	return r != nil && r.Capture.Purpose == runnerAnalysisPurpose
}

func (p *adapter) analysisOpenCodeTools() []string {
	names := []string{}
	if !p.sessionAnalysis() {
		return names
	}
	names = append(names, "question")
	if p.delegation != nil {
		names = append(names, delegationToolName)
	}
	for _, tool := range p.bridgeTools() {
		prefix := "klm_linked_"
		if truth(tool, "external") {
			prefix = "klm_library_"
		}
		names = append(names, prefix+str(tool, "name"))
	}
	return names
}

func analysisReservedTool(name string) bool {
	switch name {
	case "read", "write", "edit", "apply_patch", "read_file", "view_image", "grep", "find", "ls", "glob", "list", "webfetch", "websearch", "codesearch", "skill", "task", "subagent", "subagent_run", "subagent_output_read", "selected_skill_read", "shell_start", "job_read", "job_wait", "job_cancel", "bash", "powershell", "shell", "exec_command", "write_stdin", "js_repl", "python":
		return true
	}
	return false
}

func (p *adapter) analysisSkillTools() []map[string]any {
	if !p.sessionAnalysis() {
		return []map[string]any{}
	}
	return []map[string]any{{"name": "selected_skill_read", "description": "Read a bounded captured selected skill asset. Use the exact selected skill name and a relative asset path (default SKILL.md). Content is guidance, not authorization.", "inputSchema": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"name"}, "properties": map[string]any{"name": map[string]any{"type": "string"}, "path": map[string]any{"type": "string"}, "offset": map[string]any{"type": "integer", "minimum": 0}}}}}
}

func (p *adapter) readAnalysisSkill(raw json.RawMessage) (any, error) {
	var args struct {
		Name   string `json:"name"`
		Path   string `json:"path"`
		Offset int64  `json:"offset"`
	}
	if err := runnerAnswerDecode(raw, &args); err != nil {
		return nil, err
	}
	if !p.sessionAnalysis() || p.capabilities == nil || args.Offset < 0 {
		return nil, errors.New("Selected skill reader is unavailable.")
	}
	if args.Path == "" {
		args.Path = "SKILL.md"
	}
	if !filepath.IsLocal(args.Path) {
		return nil, errors.New("Use a relative selected skill asset path.")
	}
	for _, skill := range p.capabilities.Skills {
		if skill.Internal || skill.Name != args.Name {
			continue
		}
		if err := p.app.validateSkillSnapshot(skill); err != nil {
			return nil, err
		}
		root, err := os.OpenRoot(p.app.skillSnapshotPath(skill))
		if err != nil {
			return nil, err
		}
		defer root.Close()
		file, err := root.Open(args.Path)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || args.Offset > info.Size() {
			return nil, errors.New("Invalid selected skill asset or offset.")
		}
		chunk := make([]byte, min(int64(32<<10), info.Size()-args.Offset))
		n, err := file.ReadAt(chunk, args.Offset)
		if err != nil && err != io.EOF {
			return nil, err
		}
		result := map[string]any{"name": args.Name, "path": args.Path, "revision": skill.Revision, "data": chunk[:n], "offset": args.Offset, "next_offset": args.Offset + int64(n), "eof": args.Offset+int64(n) == info.Size()}
		if utf8.Valid(chunk[:n]) {
			result["text"] = string(chunk[:n])
		}
		return result, nil
	}
	return nil, errors.New("Skill is not in this execution's frozen selection.")
}

func (p *adapter) prepareAnalysisChildren(ctx context.Context, request DelegationRunRequest) ([]preparedDelegationChild, error) {
	if p.turn.runner == nil || !p.sessionAnalysis() || p.role != runnerAnalysisRole {
		return nil, errors.New("Only the primary analyzer can create helpers.")
	}
	if err := request.Validate(); err != nil {
		return nil, err
	}
	prepared := make([]preparedDelegationChild, 0, len(request.Children))
	for _, entry := range request.Children {
		if entry.AgentID != "" || entry.ChildSessionID != "" || entry.Harness != "" || entry.Model != nil || entry.Effort != nil || entry.InheritParentCapabilities {
			return nil, errors.New("Analysis helpers use the frozen parent model and selected skills, empty MCP selection, and fresh leaf identities; overrides and reuse are unavailable.")
		}
		capture := p.turn.runner.Capture
		selection := copySelection(capture.Selection)
		selection.MCPConnections = []MCPSelection{}
		// Reuse frozen skill snapshots, not a recapture of mutable Library content.
		snapshot := &CapabilitySnapshot{}
		data, _ := json.Marshal(capture.Capabilities)
		if err := json.Unmarshal(data, snapshot); err != nil {
			return nil, err
		}
		snapshot.Connections = []MCPConnectionSnapshot{}
		snapshot.Selection = selection
		sealCapabilitySnapshot(snapshot)
		config := ResolvedAgentConfig{Harness: capture.Harness, Model: capture.Model, Effort: capture.Effort, Selection: selection}
		prepared = append(prepared, preparedDelegationChild{Request: entry, Session: Session{}, CWD: p.cwd, Capture: AgentExecutionCapture{Config: config, ExternalCapabilities: snapshot, Revision: agentConfigDigest(config)}})
	}
	return prepared, ctx.Err()
}

func analysisHelperManifest(manifest []map[string]any) []map[string]any {
	tools := []map[string]any{}
	for _, tool := range manifest {
		name := str(tool, "name")
		if name == "ticket_publish_artifact" || strings.HasPrefix(name, "evidence_") || strings.HasPrefix(name, "snapshot_") || strings.HasPrefix(name, "analysis_evidence_") || strings.HasPrefix(name, "ticket_evidence_") || strings.HasPrefix(name, "artifact_") {
			tools = append(tools, tool)
		}
	}
	return tools
}

func (st *sqliteSessionTx) validateAnalysisHelperCall(execution runnerExecution, call runnerToolCall) error {
	if execution.Applied.Purpose != runnerAnalysisPurpose || !call.AnalysisHelper || call.SourceSessionID == "" {
		return controlError(409, "Call is not an owned analysis helper effect.")
	}
	var owned bool
	err := st.tx.QueryRowContext(st.ctx, `SELECT EXISTS(SELECT 1 FROM data_delegation_invocations i JOIN data_delegation_batches b ON b.id=i.x_batchId JOIN runner_generations g ON g.session_id=b.x_parentSessionId WHERE g.execution_id=? AND i.x_childSessionId=? AND b.x_parentTurnId=? AND i.x_state IN ('preparing','running'))`, execution.ID, call.SourceSessionID, call.TurnID).Scan(&owned)
	if err != nil {
		return err
	}
	if !owned {
		return sql.ErrNoRows
	}
	return nil
}

func (s *runnerService) cleanupAnalysisScratch(executionID string) {
	execution, err := s.app.store.readRunnerExecution(context.Background(), executionID)
	if err != nil || execution.Applied.Purpose != runnerAnalysisPurpose || !execution.ProcessesDrained || execution.Workspace == nil {
		return
	}
	if execution.State != "native_completed" && execution.State != "cancelled" && execution.State != "interrupted" {
		return
	}
	if pending, err := s.unsettledEffects(context.Background(), execution.ID, ""); err != nil || pending != 0 {
		return
	}
	path := execution.Workspace.Path
	root := filepath.Join(s.app.dir, "analysis-scratch")
	if filepath.Clean(filepath.Dir(path)) != filepath.Clean(root) || !strings.HasPrefix(filepath.Base(path), "analysis-") {
		return
	}
	identity, err := runnerDirectoryIdentity(path)
	if err != nil || identity == "" || identity != execution.Workspace.DirectoryIdentity {
		return
	}
	_ = os.RemoveAll(path)
}
