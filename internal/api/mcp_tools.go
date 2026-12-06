package api

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"keryx-server/internal/ai"
	"keryx-server/internal/mcp"
)

// MCP integration: admin-configured servers (store.McpServers) are
// discovered per run and their tools are exposed to the model under
// sanitized names (mcp_<server>_<tool>). Discovery is cached for a few
// minutes; cache invalidation happens on every admin CRUD change.

const mcpDiscoveryTTL = 5 * time.Minute

// mcpToolRef binds an exposed tool name back to its server and remote tool.
type mcpToolRef struct {
	serverID    string
	serverName  string
	remoteName  string
	destructive bool
	client      *mcp.Client
}

// sanitizeMcpToolName builds a provider-safe tool name from a server name
// and a remote tool name: [A-Za-z0-9_-], at most 64 chars (OpenAI limit).
func sanitizeMcpToolName(server, tool string) string {
	raw := "mcp_" + server + "_" + tool
	re := regexp.MustCompile(`[^A-Za-z0-9_-]`)
	name := re.ReplaceAllString(raw, "_")
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

// mcpClientFor returns the cached client for a server id (created on miss).
func (s *Server) mcpClientFor(serverID, url string, headers map[string]string) *mcp.Client {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	if s.mcpClients == nil {
		s.mcpClients = make(map[string]*mcp.Client)
	}
	if c, ok := s.mcpClients[serverID]; ok {
		return c
	}
	c := mcp.NewClient(url, headers)
	s.mcpClients[serverID] = c
	return c
}

// invalidateMcpCache drops clients and the discovery cache (admin CRUD and
// tests). Wire it from the MCP admin handlers.
func (s *Server) invalidateMcpCache() {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	s.mcpClients = nil
	s.mcpDefs = nil
	s.mcpRefs = nil
	s.mcpExpiry = time.Time{}
}

// mcpToolSet discovers enabled MCP servers and returns tool definitions
// plus the name→ref dispatch map. With includeDestructive=false the
// destructive tools are left out (unattended runs). Discovery failures of
// one server degrade to "no tools from it" instead of failing the run.
func (s *Server) mcpToolSet(ctx context.Context, includeDestructive bool) ([]ai.ToolDefinition, map[string]mcpToolRef) {
	now := time.Now()
	s.mcpMu.Lock()
	if s.mcpDefs != nil && now.Before(s.mcpExpiry) {
		defs, refs := s.mcpDefs, s.mcpRefs
		s.mcpMu.Unlock()
		return filterMcpDefs(defs, refs, includeDestructive)
	}
	s.mcpMu.Unlock()

	servers, err := s.Store.ListEnabledMcpServers()
	if err != nil {
		return nil, nil
	}
	defs := []ai.ToolDefinition{}
	refs := make(map[string]mcpToolRef)
	used := make(map[string]bool)
	for _, srv := range servers {
		client := s.mcpClientFor(srv.ID, srv.URL, srv.Headers)
		dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		tools, terr := client.ListTools(dctx)
		cancel()
		if terr != nil {
			continue // one dead server must not break the chat
		}
		for _, t := range tools {
			name := sanitizeMcpToolName(srv.Name, t.Name)
			base := name
			for i := 2; used[name]; i++ {
				suffix := fmt.Sprintf("_%d", i)
				name = base[:max(0, 64-len(suffix))] + suffix
			}
			used[name] = true
			schema := string(t.InputSchema)
			if strings.TrimSpace(schema) == "" {
				schema = `{"type":"object","properties":{}}`
			}
			destructive := t.Annotations != nil && t.Annotations.DestructiveHint
			defs = append(defs, ai.ToolDefinition{
				Name:        name,
				Description: fmt.Sprintf("[MCP %s] %s", srv.Name, t.Description),
				InputSchema: schema,
			})
			refs[name] = mcpToolRef{
				serverID:    srv.ID,
				serverName:  srv.Name,
				remoteName:  t.Name,
				destructive: destructive,
				client:      client,
			}
		}
	}
	s.mcpMu.Lock()
	s.mcpDefs = defs
	s.mcpRefs = refs
	s.mcpExpiry = now.Add(mcpDiscoveryTTL)
	s.mcpMu.Unlock()
	return filterMcpDefs(defs, refs, includeDestructive)
}

func filterMcpDefs(defs []ai.ToolDefinition, refs map[string]mcpToolRef, includeDestructive bool) ([]ai.ToolDefinition, map[string]mcpToolRef) {
	if includeDestructive {
		return defs, refs
	}
	out := make([]ai.ToolDefinition, 0, len(defs))
	for _, d := range defs {
		if ref, ok := refs[d.Name]; ok && ref.destructive {
			continue
		}
		out = append(out, d)
	}
	return out, refs
}

// isDestructiveMcpTool reports whether an exposed MCP tool is destructive
// (requires approval); used by the tool-approval hook.
func (s *Server) isDestructiveMcpTool(name string) bool {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	ref, ok := s.mcpRefs[name]
	return ok && ref.destructive
}

// execMcpTool calls the remote MCP tool behind an exposed name.
func (s *Server) execMcpTool(ctx context.Context, refs map[string]mcpToolRef, toolName string, input json.RawMessage) (string, error) {
	ref, ok := refs[toolName]
	if !ok {
		// Fall back to the cached registry (refs travel with the run, but a
		// run started before a cache refresh may miss new tools).
		s.mcpMu.Lock()
		ref, ok = s.mcpRefs[toolName]
		s.mcpMu.Unlock()
		if !ok {
			return "", fmt.Errorf("unknown MCP tool: %s", toolName)
		}
	}
	text, err := ref.client.CallTool(ctx, ref.remoteName, input)
	if err != nil {
		return fmt.Sprintf("MCP tool %s failed: %v", toolName, err), nil
	}
	return ai.TruncateText(text, 60_000), nil
}
