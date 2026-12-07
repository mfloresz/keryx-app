package api

import (
	"context"
	"net/http"
	"time"

	"keryx-server/internal/mcp"
	"keryx-server/internal/store"
)

// ---- Admin MCP server routes (/api/admin/mcp-servers) ----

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
	if err == store.ErrNotFound {
		errorResponse(w, "MCP server not found", http.StatusNotFound)
		return
	}
	if err == store.ErrInvalid {
		errorResponse(w, "Invalid MCP server (name unique; http needs an http(s) URL, stdio needs a command)", http.StatusBadRequest)
		return
	}
	errorResponse(w, fallback, http.StatusInternalServerError)
}

func (s *Server) handleAdminListMcpServers(w http.ResponseWriter, r *http.Request) {
	servers, err := s.Store.ListMcpServers()
	if err != nil {
		internalError(w, r, "Failed to list MCP servers", err)
		return
	}
	out := make([]store.McpServerInfo, 0, len(servers))
	for i := range servers {
		out = append(out, servers[i].Info())
	}
	jsonResponse(w, out, http.StatusOK)
}

// mcpServerFromRequest maps the wire shape onto the store shape. A present
// instructions field (even empty) marks InstructionsSet so updates can
// distinguish "clear instructions" from "leave them alone".
func mcpServerFromRequest(req *mcpServerRequest) *store.McpServer {
	srv := &store.McpServer{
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

func (s *Server) handleAdminCreateMcpServer(w http.ResponseWriter, r *http.Request) {
	var req mcpServerRequest
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	srv, err := s.Store.CreateMcpServer(mcpServerFromRequest(&req))
	if err != nil {
		mcpErrorResponse(w, err, "Failed to create MCP server")
		return
	}
	s.invalidateMcpCache()
	auditLog(r, "mcp_server.create", srv.ID, "name", srv.Name)
	jsonResponse(w, srv.Info(), http.StatusCreated)
}

func (s *Server) handleAdminUpdateMcpServer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req mcpServerRequest
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	srv, err := s.Store.UpdateMcpServer(id, mcpServerFromRequest(&req))
	if err != nil {
		mcpErrorResponse(w, err, "Failed to update MCP server")
		return
	}
	s.invalidateMcpCache()
	auditLog(r, "mcp_server.update", id, "name", srv.Name)
	jsonResponse(w, srv.Info(), http.StatusOK)
}

func (s *Server) handleAdminDeleteMcpServer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteMcpServer(id); err != nil {
		mcpErrorResponse(w, err, "Failed to delete MCP server")
		return
	}
	s.invalidateMcpCache()
	auditLog(r, "mcp_server.delete", id)
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

// handleAdminTestMcpServer connects to the server and lists its tools.
func (s *Server) handleAdminTestMcpServer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	servers, err := s.Store.ListMcpServers()
	if err != nil {
		internalError(w, r, "Failed to load MCP servers", err)
		return
	}
	var target *store.McpServer
	for i := range servers {
		if servers[i].ID == id {
			target = &servers[i]
			break
		}
	}
	if target == nil {
		errorResponse(w, "MCP server not found", http.StatusNotFound)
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
