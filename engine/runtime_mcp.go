package main

import (
	"context"
	"errors"
)

// Only ordinary interactive conversations own servers between turns. All other
// executions must confirm process drainage before publishing their result.
func (p *adapter) canRetainMCP() bool {
	if p.runtime == nil || p.turn.runner != nil || p.turn.delegationChild != nil {
		return false
	}
	if p.automationRunID != "" || p.turn.automationRunID != "" || p.graphNode() || p.subagent {
		return false
	}
	return p.role == "" || p.role == sessionRoleGeneralAgent || p.role == sessionRoleSideAgent
}

func (p *adapter) stoppingAgentOnly() bool {
	return p.turn.agentStop.Load() && p.canRetainMCP()
}

// Ownership moves between the active turn and the idle runtime under r.mu.
// Never hold the runtime lock during MCP I/O or process shutdown.
func (r *sessionRuntime) takeIdleMCP() map[string]*mcpLiveConnection {
	r.mu.Lock()
	defer r.mu.Unlock()
	idle := r.idleMCP
	r.idleMCP = nil
	return idle
}

func (r *sessionRuntime) retainMCP(idle map[string]*mcpLiveConnection) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || !r.turnActive || r.group == nil || r.idleMCP != nil {
		return false
	}
	r.idleMCP = idle
	return true
}

func (r *sessionRuntime) hasMCPWorkload() bool {
	r.mu.Lock()
	groups := make([]*runtimeProcessGroup, 0, len(r.idleMCP))
	for _, live := range r.idleMCP {
		groups = append(groups, live.owner.group)
	}
	r.mu.Unlock()
	for _, group := range groups {
		if group.HasWorkload() {
			return true
		}
	}
	return false
}

func (p *adapter) openTurnMCP(
	ctx context.Context,
	c MCPConnectionSnapshot,
	previous *mcpLiveConnection,
) (*mcpLiveConnection, *MCPCatalog, error) {
	if previous != nil {
		sameServer := previous.revision == c.Revision && previous.credentialID == c.CredentialID && previous.cwd == p.cwd
		if p.canRetainMCP() && sameServer && c.Config.Transport == "stdio" {
			previous.stop = context.AfterFunc(ctx, func() {
				if !p.stoppingAgentOnly() {
					_ = previous.owner.Stop()
				}
			})
			// A change notification invalidates the previous turn's catalog, not
			// the browser. Rebuild routes from the fresh list and current selection.
			previous.catalogChanged.Store(false)
			catalog, err := discoverMCPCatalog(ctx, previous.session)
			if err == nil && !previous.catalogChanged.Load() {
				previous.adapter.Store(p)
				return previous, catalog, nil
			}
			if p.stoppingAgentOnly() {
				return previous, nil, context.Canceled
			}
		}
		// Restart only during discovery, never replay a user tool call.
		if err := previous.close(); err != nil {
			return nil, nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	live, err := p.app.connectMCP(ctx, c, p.cwd, p)
	if err != nil {
		return nil, nil, err
	}
	catalog, err := discoverMCPCatalog(ctx, live.session)
	if err == nil && live.catalogChanged.Load() {
		err = errors.New("MCP catalog changed during capture.")
	}
	if err == nil && live.owner != nil && p.canRetainMCP() {
		// The server and its launcher are infrastructure. A browser launched
		// later by a tool counts as workload for the existing idle timeout.
		live.owner.group.MarkInfrastructure()
	}
	return live, catalog, err
}
