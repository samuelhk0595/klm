package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
)

const mcpConnectionAddToolName = "mcp_connection_add"

func mcpConnectionAddTool() map[string]any {
	stringArray := func(description string, max int) map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": max, "description": description}
	}
	config := map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"transport", "auth"},
		"properties": map[string]any{
			"transport":   map[string]any{"type": "string", "enum": []string{"stdio", "http"}, "description": "http means Streamable HTTP."},
			"auth":        map[string]any{"type": "string", "enum": []string{"none", "manual", "oauth"}, "description": "OAuth is HTTP only. Configure any secrets and complete authorization in Settings → Library."},
			"command":     agentString("Stdio executable on the engine computer, without arguments."),
			"args":        stringArray("Separate stdio arguments. Do not put credentials here.", 128),
			"cwd":         agentString("Stdio working directory: an existing absolute path on the engine computer. Omit to use the execution directory in turns; the Library's manual stdio test still requires a fixed path. Never infer it from a project or the general workspace."),
			"url":         agentString("Streamable HTTP endpoint without credentials, query or fragment."),
			"clientId":    agentString("Optional public OAuth client ID; omit for dynamic registration."),
			"redirectUri": agentString("For OAuth, supply the provider-accepted URL to this engine's /api/library/mcp/oauth/callback."),
			"scopes":      stringArray("Optional OAuth scopes.", 64),
		},
	}
	return agentTool(mcpConnectionAddToolName, "Register one MCP connection in the engine's shared Library only on the user's explicit request. Saves non-secret configuration only; does not start or contact the server, discover tools, or select capabilities. Returns the new connection ID. Invalid arguments create nothing.", map[string]any{
		"name":   map[string]any{"type": "string", "minLength": 1, "maxLength": 100, "description": "Connection name shown in Library."},
		"config": config,
	}, "name", "config")
}

func (p *adapter) addMCPConnection(ctx context.Context, raw json.RawMessage) (any, error) {
	if p.role != sessionRoleGeneralAgent || p.graphNode() {
		return nil, errors.New("General-agent capability is required.")
	}
	var args struct {
		Name   string              `json:"name"`
		Config MCPConnectionConfig `json:"config"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if len(raw) > 512<<10 || decoder.Decode(&args) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return nil, errors.New("Supply a connection name and non-secret config. Set credentials in Settings → Library.")
	}
	c, err := p.app.saveMCPConnectionConfig(ctx, "", mcpConnectionSave{Name: args.Name, Config: args.Config}, p.activeToolLocked)
	if err != nil {
		return nil, err
	}
	return map[string]any{"connectionId": c.ID, "name": c.Name, "outcome": "created", "catalogDiscovered": false}, nil
}
