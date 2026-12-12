package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"keryx-server/internal/mcp"
	"keryx-server/internal/store"
)

// ---- MCP server routes (/api/mcp-servers, per-user) ----

type mcpServerRequest struct {
	Name          string            `json:"name"`
	Transport     string            `json:"transport"`
	Auth          string            `json:"auth"`
	Instructions  *string           `json:"instructions"`
	DisabledTools []string          `json:"disabledTools"`
	URL           string            `json:"url"`
	Command       string            `json:"command"`
	Args          []string          `json:"args"`
	Env           map[string]string `json:"env"`
	Enabled       bool              `json:"enabled"`
	Headers       map[string]string `json:"headers"`
}

func mcpErrorResponse(w http.ResponseWriter, err error, fallback string) {
	if errors.Is(err, store.ErrNotFound) {
		errorResponse(w, "MCP server not found", http.StatusNotFound)
		return
	}
	if errors.Is(err, store.ErrInvalid) {
		errorResponse(w, "Invalid MCP server (name unique per user; http needs an http(s) URL, stdio needs a command)", http.StatusBadRequest)
		return
	}
	slog.Error(fallback, "err", err)
	writeError(w, fallback, http.StatusInternalServerError)
}

// mcpServerForRequest resolves the {id} path value against the caller's own
// servers. Another user's server answers 404, indistinguishable from missing.
func (s *Server) mcpServerForRequest(w http.ResponseWriter, r *http.Request) (*store.MCPServer, bool) {
	userID, _ := userIDFromContext(r)
	srv, err := s.Store.GetMCPServerForUser(userID, r.PathValue("id"))
	if err != nil {
		errorResponse(w, "MCP server not found", http.StatusNotFound)
		return nil, false
	}
	return srv, true
}

// mcpTransportAllowed enforces the per-user transport policy: stdio runs a
// local command on this host, so only admins may register it; remote HTTP
// URLs from non-admins must pass the same SSRF guard as fetch_url.
func (s *Server) mcpTransportAllowed(w http.ResponseWriter, r *http.Request, transport, url string) bool {
	if store.MCPTransportOf(transport) == store.MCPTransportStdio {
		if !s.isRequestAdmin(r) {
			errorResponse(w, "stdio MCP servers require an administrator", http.StatusForbidden)
			return false
		}
		return true
	}
	if !s.isRequestAdmin(r) && strings.TrimSpace(url) != "" {
		if _, err := validateFetchURL(url); err != nil {
			errorResponse(w, "Invalid MCP server URL: "+err.Error(), http.StatusBadRequest)
			return false
		}
	}
	return true
}

func (s *Server) handleListMCPServers(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	servers, err := s.Store.ListMCPServersForUser(userID)
	if err != nil {
		internalError(w, r, "Failed to list MCP servers", err)
		return
	}
	out := make([]store.MCPServerInfo, 0, len(servers))
	for i := range servers {
		out = append(out, servers[i].Info())
	}
	jsonResponse(w, out, http.StatusOK)
}

// mcpServerFromRequest maps the wire shape onto the store shape. A present
// instructions field (even empty) marks InstructionsSet so updates can
// distinguish "clear instructions" from "leave them alone".
func mcpServerFromRequest(req *mcpServerRequest) *store.MCPServer {
	srv := &store.MCPServer{
		Name: req.Name, Transport: req.Transport, Auth: req.Auth, URL: req.URL,
		Command: req.Command, Args: req.Args, Env: req.Env,
		Enabled: req.Enabled, Headers: req.Headers, DisabledTools: req.DisabledTools,
	}
	if req.Instructions != nil {
		srv.Instructions = *req.Instructions
		srv.InstructionsSet = true
	}
	return srv
}

func (s *Server) handleCreateMCPServer(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	var req mcpServerRequest
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if !s.mcpTransportAllowed(w, r, req.Transport, req.URL) {
		return
	}
	srv := mcpServerFromRequest(&req)
	srv.OwnerID = userID
	created, err := s.Store.CreateMCPServer(srv)
	if err != nil {
		mcpErrorResponse(w, err, "Failed to create MCP server")
		return
	}
	s.invalidateMCPCacheForUser(userID, created.ID)
	auditLog(r, "mcp_server.create", created.ID, "name", created.Name)
	s.syncMCPIcon(r.Context(), userID, created, "")
	jsonResponse(w, created.Info(), http.StatusCreated)
}

func (s *Server) handleUpdateMCPServer(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	existing, ok := s.mcpServerForRequest(w, r)
	if !ok {
		return
	}
	var req mcpServerRequest
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	transport := req.Transport
	if transport == "" {
		transport = existing.Transport
	}
	url := req.URL
	if url == "" {
		url = existing.URL
	}
	if !s.mcpTransportAllowed(w, r, transport, url) {
		return
	}
	srv := mcpServerFromRequest(&req)
	updated, err := s.Store.UpdateMCPServer(userID, existing.ID, srv)
	if err != nil {
		mcpErrorResponse(w, err, "Failed to update MCP server")
		return
	}
	s.invalidateMCPCacheForUser(userID, updated.ID)
	auditLog(r, "mcp_server.update", updated.ID, "name", updated.Name)
	s.syncMCPIcon(r.Context(), userID, updated, existing.URL)
	jsonResponse(w, updated.Info(), http.StatusOK)
}

func (s *Server) handleDeleteMCPServer(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	existing, ok := s.mcpServerForRequest(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteMCPServer(userID, existing.ID); err != nil {
		mcpErrorResponse(w, err, "Failed to delete MCP server")
		return
	}
	s.invalidateMCPCacheForUser(userID, existing.ID)
	auditLog(r, "mcp_server.delete", existing.ID)
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

// handleTestMCPServer connects to the server and lists its tools.
func (s *Server) handleTestMCPServer(w http.ResponseWriter, r *http.Request) {
	target, ok := s.mcpServerForRequest(w, r)
	if !ok {
		return
	}
	client := mcp.NewClientFromConfig(s.mcpClientConfig(*target))
	defer client.Close()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	tools, err := client.ListTools(ctx)
	if err != nil {
		errorResponse(w, "MCP connection failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	out := make([]map[string]string, 0, len(tools))
	for _, t := range tools {
		out = append(out, map[string]string{"name": t.Name, "description": t.Description})
	}
	jsonResponse(w, map[string]any{"tools": out}, http.StatusOK)
}
