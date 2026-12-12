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
	"keryx-server/internal/store"
)

// MCP integration: per-user servers (store.MCPServers) are discovered per
// run and their tools are exposed to the model under sanitized names
// (mcp_<server>_<tool>). Discovery is cached per user for a few minutes;
// cache invalidation happens on every CRUD/OAuth change of that user.

const mcpDiscoveryTTL = 5 * time.Minute

// mcpToolRef binds an exposed tool name back to its server and remote tool.
type mcpToolRef struct {
	serverID    string
	serverName  string
	remoteName  string
	destructive bool
	client      *mcp.Client
	// Title is the server-provided human-readable tool title (empty when
	// the server provides none) and IconURL the stored server favicon URL
	// (empty when the server has no icon). Both ride along in tool-call
	// broadcasts and the persisted timeline part so the chat can show the
	// server's brand icon and a readable tool name while the call runs.
	Title   string
	IconURL string
}

// mcpMetaMap builds the MCP display metadata for toolName (server id/name,
// icon URL, human title) under the wire names the frontend transport reads
// back into the tool part's metadata. Nil for non-MCP tools.
func mcpMetaMap(refs map[string]mcpToolRef, toolName string) map[string]string {
	ref, ok := refs[toolName]
	if !ok {
		return nil
	}
	meta := map[string]string{
		"mcpServerId":   ref.serverID,
		"mcpServerName": ref.serverName,
	}
	if ref.IconURL != "" {
		meta["mcpIconUrl"] = ref.IconURL
	}
	if ref.Title != "" {
		meta["title"] = ref.Title
	}
	return meta
}

// mergeMCPMeta adds the MCP display metadata for toolName to a broadcast
// extra map, in place. Non-MCP tools pass through untouched.
func mergeMCPMeta(extra map[string]string, refs map[string]mcpToolRef, toolName string) map[string]string {
	for k, v := range mcpMetaMap(refs, toolName) {
		extra[k] = v
	}
	return extra
}

var mcpToolNameUnsafeChars = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// sanitizeMCPToolName builds a provider-safe tool name from a server name
// and a remote tool name: [A-Za-z0-9_-], at most 64 chars (OpenAI limit).
func sanitizeMCPToolName(server, tool string) string {
	raw := "mcp_" + server + "_" + tool
	name := mcpToolNameUnsafeChars.ReplaceAllString(raw, "_")
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

// mcpClientConfig builds the transport config for a registered server:
// streamable HTTP (URL + headers, plus the OAuth handler when the server
// uses OAuth auth) or a local stdio command.
func (s *Server) mcpClientConfig(srv store.MCPServer) mcp.Config {
	if store.MCPTransportOf(srv.Transport) == store.MCPTransportStdio {
		return mcp.Config{Command: srv.Command, Args: srv.Args, Env: srv.Env}
	}
	cfg := mcp.Config{URL: srv.URL, Headers: srv.Headers}
	if store.MCPAuthOf(srv.Auth) == store.MCPAuthOAuth {
		cfg.OAuthHandler = s.mcpOAuthHandler(srv, s.mcpOAuthRedirectURLFor(srv))
	}
	return cfg
}

// mcpClientFor returns the cached client for a server (created on miss).
func (s *Server) mcpClientFor(srv store.MCPServer) *mcp.Client {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	if s.mcpClients == nil {
		s.mcpClients = make(map[string]*mcp.Client)
	}
	if c, ok := s.mcpClients[srv.ID]; ok {
		return c
	}
	c := mcp.NewClientFromConfig(s.mcpClientConfig(srv))
	s.mcpClients[srv.ID] = c
	return c
}

// mcpUserCache is one user's discovery snapshot (tool defs + dispatch refs).
type mcpUserCache struct {
	defs   []ai.ToolDefinition
	refs   map[string]mcpToolRef
	expiry time.Time
}

// invalidateMCPCacheForUser drops one user's discovery cache and, when a
// server is given, its cached client (closed so stdio child processes do
// not outlive their configuration). Other users are untouched.
func (s *Server) invalidateMCPCacheForUser(ownerID, serverID string) {
	s.mcpMu.Lock()
	if s.mcpCaches != nil {
		delete(s.mcpCaches, ownerID)
	}
	var client *mcp.Client
	if serverID != "" {
		if c, ok := s.mcpClients[serverID]; ok {
			client = c
			delete(s.mcpClients, serverID)
		}
	}
	s.mcpMu.Unlock()
	if client != nil {
		_ = client.Close() // best-effort eviction close
	}
}

// invalidateMCPCache drops every user's clients and discovery caches
// (tests and shutdown-style resets).
func (s *Server) invalidateMCPCache() {
	s.mcpMu.Lock()
	clients := s.mcpClients
	s.mcpClients = nil
	s.mcpCaches = nil
	s.mcpMu.Unlock()
	for _, c := range clients {
		_ = c.Close() // best-effort eviction close
	}
}

// mcpToolSet discovers enabled MCP servers and returns tool definitions
// plus the name→ref dispatch map. With includeDestructive=false the
// destructive tools are left out (unattended runs). Discovery failures of
// one server degrade to "no tools from it" instead of failing the run.
//
// onlyServerIDs scopes the run to specific servers: nil means every
// enabled server (internal runs and the plugins gallery); a non-nil slice
// means only the listed servers — an empty (non-nil) slice means none at
// all. Interactive chats pass the plugins the user pinned in the composer
// (possibly none), so unrequested MCP tools never reach the model (nor
// cost tokens); unattended/agent work passes nil to keep its tools.
func (s *Server) mcpToolSet(ctx context.Context, ownerID string, includeDestructive bool, onlyServerIDs []string) ([]ai.ToolDefinition, map[string]mcpToolRef) {
	if onlyServerIDs != nil && len(onlyServerIDs) == 0 {
		return nil, nil
	}
	now := time.Now()
	s.mcpMu.Lock()
	if cached := s.mcpCaches[ownerID]; cached != nil && now.Before(cached.expiry) {
		defs, refs := cached.defs, cached.refs
		s.mcpMu.Unlock()
		return filterMCPDefs(defs, refs, includeDestructive, onlyServerIDs)
	}
	s.mcpMu.Unlock()

	servers, err := s.Store.ListEnabledMCPServersForUser(ownerID)
	if err != nil {
		return nil, nil
	}
	defs := []ai.ToolDefinition{}
	refs := make(map[string]mcpToolRef)
	used := make(map[string]bool)
	for _, srv := range servers {
		client := s.mcpClientFor(srv)
		dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		tools, terr := client.ListTools(dctx)
		cancel()
		if terr != nil {
			continue // one dead server must not break the chat
		}
		disabled := make(map[string]bool, len(srv.DisabledTools))
		for _, name := range srv.DisabledTools {
			disabled[name] = true
		}
		for _, t := range tools {
			if disabled[t.Name] {
				continue // admin opted this tool out: the model never sees it
			}
			name := sanitizeMCPToolName(srv.Name, t.Name)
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
			schema = withTimelineLabel(schema)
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
				Title:       t.Title,
				IconURL:     srv.Info().IconURL,
			}
		}
	}
	s.mcpMu.Lock()
	if s.mcpCaches == nil {
		s.mcpCaches = make(map[string]*mcpUserCache)
	}
	s.mcpCaches[ownerID] = &mcpUserCache{defs: defs, refs: refs, expiry: now.Add(mcpDiscoveryTTL)}
	s.mcpMu.Unlock()
	return filterMCPDefs(defs, refs, includeDestructive, onlyServerIDs)
}

// filterMCPDefs applies the per-run scoping to a full discovery snapshot:
// first the server allowlist (onlyServerIDs; nil = all servers), then the
// destructive-tool opt-out. The returned refs are narrowed to the allowed
// servers so dispatch/approval can never reach an unrequested server.
func filterMCPDefs(defs []ai.ToolDefinition, refs map[string]mcpToolRef, includeDestructive bool, onlyServerIDs []string) ([]ai.ToolDefinition, map[string]mcpToolRef) {
	if onlyServerIDs != nil {
		allowed := make(map[string]bool, len(onlyServerIDs))
		for _, id := range onlyServerIDs {
			if id = strings.TrimSpace(id); id != "" {
				allowed[id] = true
			}
		}
		kept := make([]ai.ToolDefinition, 0, len(defs))
		keptRefs := make(map[string]mcpToolRef, len(refs))
		for _, d := range defs {
			ref, ok := refs[d.Name]
			if !ok || !allowed[ref.serverID] {
				continue
			}
			kept = append(kept, d)
			keptRefs[d.Name] = ref
		}
		defs, refs = kept, keptRefs
	}
	if includeDestructive {
		return defs, refs
	}
	// Exclude destructive tools from BOTH the definitions offered to the
	// model and the refs dispatch resolves against: filtering only the
	// visible list would leave a guessed tool name dispatchable.
	out := make([]ai.ToolDefinition, 0, len(defs))
	keptRefs := make(map[string]mcpToolRef, len(refs))
	for _, d := range defs {
		ref, ok := refs[d.Name]
		if ok && ref.destructive {
			continue
		}
		out = append(out, d)
		if ok {
			keptRefs[d.Name] = ref
		}
	}
	return out, keptRefs
}

// agentMCPScope computes the onlyServerIDs for a run: without an agent
// MCP restriction the incoming scope is kept (chat pins, or nil=all in
// work runs); with a restriction, work runs (pins==nil) get the agent's
// allowlist and chats get pin ∩ allowlist.
func agentMCPScope(ag *store.Agent, pins []string) []string {
	if ag == nil || !ag.MCPRestricted {
		return pins
	}
	if pins == nil {
		out := make([]string, len(ag.MCPServerIDs))
		copy(out, ag.MCPServerIDs)
		return out
	}
	allowed := make(map[string]bool, len(ag.MCPServerIDs))
	for _, id := range ag.MCPServerIDs {
		allowed[id] = true
	}
	out := []string{}
	for _, id := range pins {
		if allowed[id] {
			out = append(out, id)
		}
	}
	return out
}

// isDestructiveMCPTool reports whether an exposed MCP tool is destructive
// (requires approval), resolved against the refs of one specific run —
// never against a shared registry, so one user's tools can neither dispatch
// nor demand approval inside another user's run.
func isDestructiveMCPTool(refs map[string]mcpToolRef, name string) bool {
	ref, ok := refs[name]
	return ok && ref.destructive
}

// Timeline label (UI-only, like the first-party tools' optional "label"
// input): withTimelineLabel advertises it in the exposed schema so the
// model can say what it is doing in the activity timeline, and
// stripTimelineLabel removes it before the call reaches the MCP server,
// which never asked for it and might reject the unknown property.
func withTimelineLabel(schema string) string {
	var decoded map[string]any
	if err := json.Unmarshal([]byte(schema), &decoded); err != nil {
		return schema
	}
	props, ok := decoded["properties"].(map[string]any)
	if !ok {
		props = map[string]any{}
		decoded["properties"] = props
	}
	if _, exists := props["label"]; exists {
		return schema
	}
	props["label"] = map[string]any{
		"type":        "string",
		"description": "Optional short user-visible summary of what you are doing and why, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure.",
	}
	out, err := json.Marshal(decoded)
	if err != nil {
		return schema
	}
	return string(out)
}

func stripTimelineLabel(input json.RawMessage) json.RawMessage {
	var args map[string]json.RawMessage
	if err := json.Unmarshal(input, &args); err != nil {
		return input
	}
	if _, ok := args["label"]; !ok {
		return input
	}
	delete(args, "label")
	out, err := json.Marshal(args)
	if err != nil {
		return input
	}
	return out
}

// buildMCPSystemPrompt returns the prompt section advertising the
// conventions for MCP tools in this run. The critical case is asynchronous
// generation/editing tools (image/video generation services): they return a
// job handle in a queued/scheduled/running state and only produce the final
// asset later. Without this instruction models tend to end their turn
// announcing "generation started", forcing the user to prod again; the
// section makes waiting-for-completion part of the same turn.
func buildMCPSystemPrompt() string {
	return "\n\n### MCP tools\n" +
		"Some MCP tools start asynchronous jobs (image/video generation and editing): calling one may return a job id with a status such as scheduled, queued, pending or running instead of the finished result. That is an intermediate state, never a final answer:\n" +
		"- Poll the server's status/result tool with that job id, a few seconds apart, within this same turn until the job reaches a terminal state (completed/succeeded or failed). Generation can take a couple of minutes; keep polling for dozens of checks if needed instead of ending your turn.\n" +
		"- Only reply to the user once you have the terminal result. If it is an image, show it in the reply as Markdown image syntax (![short alt](url)) using the URL the tool returned — do not merely announce that generation has started or finished, and do not paste a bare URL when you can embed the image.\n" +
		"- Keryx may rewrite remote image URLs in tool results to internal attachment URLs (/api/attachments/{id}) that it has downloaded and stored for this chat. Those relative URLs are valid here and resolve in the user's browser: embed them exactly as returned. Do not treat them as inaccessible, do not fall back to a smaller thumbnail or a remote URL, and do not ask the user to download the image from the external service just because the URL is internal.\n" +
		"- If many polls pass and the job is still not terminal, say so honestly, include the job id and its current status, and tell the user you can check again on their next message. Never claim completion (or show an image) before the job reports it.\n" +
		"- Synchronous MCP tools (immediate results) need no polling; just use their result normally.\n"
}

// mcpServerInstructionsSection renders the per-server custom instructions
// for the servers whose tools are present in this run. Instructions live on
// the server config (not the global prompt), so they only cost context when
// that server's tools are actually offered to the model.
func (s *Server) mcpServerInstructionsSection(ownerID string, refs map[string]mcpToolRef) string {
	if len(refs) == 0 {
		return ""
	}
	used := make(map[string]bool)
	for _, ref := range refs {
		used[ref.serverName] = true
	}
	servers, err := s.Store.ListEnabledMCPServersForUser(ownerID)
	if err != nil {
		return ""
	}
	var b strings.Builder
	wrote := false
	for _, srv := range servers {
		instructions := strings.TrimSpace(srv.Instructions)
		if !used[srv.Name] || instructions == "" {
			continue
		}
		if !wrote {
			b.WriteString("\n\n### MCP server instructions\nThe instructions below come from the connected MCP servers themselves. Follow them for tasks that use their tools:\n")
			wrote = true
		}
		fmt.Fprintf(&b, "\n#### %s\n%s\n", srv.Name, instructions)
	}
	return b.String()
}

// execMCPTool calls the remote MCP tool behind an exposed name. Image URLs
// in the result are persisted as chat attachments first (see mcp_images.go)
// so the model embeds durable internal URLs instead of expiring remote ones.
func (s *Server) execMCPTool(ctx context.Context, p *chatRunParams, refs map[string]mcpToolRef, toolName string, input json.RawMessage) (string, error) {
	// Only the run's own refs dispatch: a tool from another user's server
	// (same exposed name) must never execute here.
	ref, ok := refs[toolName]
	if !ok {
		return "", fmt.Errorf("unknown MCP tool: %s", toolName)
	}
	text, err := ref.client.CallTool(ctx, ref.remoteName, stripTimelineLabel(input))
	if err != nil {
		return fmt.Sprintf("MCP tool %s failed: %v", toolName, err), nil
	}
	text = s.persistMCPImages(ctx, p.chatID, p.userID, text)
	return ai.TruncateText(text, 60_000), nil
}
