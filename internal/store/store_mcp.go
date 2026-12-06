package store

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// MCP servers (admin-configured, streamable HTTP). Headers may carry API
// tokens, so the JSON blob is stored encrypted with the same encryptor as
// provider keys and is never exposed: the public shape lists header names
// only.

type McpServer struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	URL     string            `json:"url"`
	Enabled bool              `json:"enabled"`
	Headers map[string]string `json:"-"` // decrypted, internal use only
}

type McpServerInfo struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	URL         string   `json:"url"`
	Enabled     bool     `json:"enabled"`
	HeaderNames []string `json:"headerNames,omitempty"`
}

func (s *Store) ensureMcpServersCollection() (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(McpServersCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(McpServersCollection)
	adminOnly := "@request.auth.id != '' && @collection.users.id = @request.auth.id && @collection.users.role = 'admin'"
	c.ListRule = new(adminOnly)
	c.ViewRule = new(adminOnly)
	c.CreateRule = new(adminOnly)
	c.UpdateRule = new(adminOnly)
	c.DeleteRule = new(adminOnly)
	c.Fields.Add(&core.TextField{Name: "name", Required: true, Max: 80})
	c.Fields.Add(&core.TextField{Name: "url", Required: true, Max: 1000})
	c.Fields.Add(&core.BoolField{Name: "enabled"})
	c.Fields.Add(&core.TextField{Name: "headers_encrypted", Max: maxLongTextChars})
	addSystemDateFields(c)
	c.AddIndex("idx_mcp_servers_name_unique", true, "name", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) mcpHeadersDecrypted(r *core.Record) map[string]string {
	enc := r.GetString("headers_encrypted")
	if enc == "" || s.Encryptor == nil {
		return nil
	}
	plain, err := s.Encryptor.Decrypt(enc)
	if err != nil || plain == "" {
		return nil
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(plain), &headers); err != nil {
		return nil
	}
	return headers
}

func mcpFromRecord(s *Store, r *core.Record) *McpServer {
	return &McpServer{
		ID:      r.Id,
		Name:    r.GetString("name"),
		URL:     r.GetString("url"),
		Enabled: r.GetBool("enabled"),
		Headers: s.mcpHeadersDecrypted(r),
	}
}

func (m *McpServer) Info() McpServerInfo {
	names := make([]string, 0, len(m.Headers))
	for k := range m.Headers {
		names = append(names, k)
	}
	return McpServerInfo{ID: m.ID, Name: m.Name, URL: m.URL, Enabled: m.Enabled, HeaderNames: names}
}

func validateMcpServer(srv *McpServer) error {
	srv.Name = strings.TrimSpace(srv.Name)
	srv.URL = strings.TrimSpace(srv.URL)
	if srv.Name == "" || len(srv.Name) > 80 || srv.URL == "" || len(srv.URL) > 1000 {
		return ErrInvalid
	}
	if !strings.HasPrefix(srv.URL, "http://") && !strings.HasPrefix(srv.URL, "https://") {
		return ErrInvalid
	}
	return nil
}

func (s *Store) setMcpHeaders(record *core.Record, headers map[string]string) error {
	if len(headers) == 0 {
		record.Set("headers_encrypted", "")
		return nil
	}
	raw, err := json.Marshal(headers)
	if err != nil {
		return err
	}
	if s.Encryptor == nil {
		return fmt.Errorf("encryptor unavailable")
	}
	enc, err := s.Encryptor.Encrypt(string(raw))
	if err != nil {
		return fmt.Errorf("encrypt mcp headers: %w", err)
	}
	record.Set("headers_encrypted", enc)
	return nil
}

// ListMcpServers returns all MCP servers (admin view), decrypted headers
// included for internal use.
func (s *Store) ListMcpServers() ([]McpServer, error) {
	records, err := s.App.FindRecordsByFilter(McpServersCollection, "", "name", 0, 0)
	if err != nil {
		return nil, err
	}
	out := make([]McpServer, 0, len(records))
	for _, r := range records {
		out = append(out, *mcpFromRecord(s, r))
	}
	return out, nil
}

// ListEnabledMcpServers returns enabled servers in name order.
func (s *Store) ListEnabledMcpServers() ([]McpServer, error) {
	records, err := s.App.FindRecordsByFilter(McpServersCollection, "enabled = true", "name", 0, 0)
	if err != nil {
		return nil, err
	}
	out := make([]McpServer, 0, len(records))
	for _, r := range records {
		out = append(out, *mcpFromRecord(s, r))
	}
	return out, nil
}

func (s *Store) CreateMcpServer(srv *McpServer) (*McpServer, error) {
	if err := validateMcpServer(srv); err != nil {
		return nil, err
	}
	if existing, err := s.App.FindFirstRecordByFilter(McpServersCollection, "name = {:n}", dbx.Params{"n": srv.Name}); err == nil && existing != nil {
		return nil, ErrInvalid
	}
	collection, err := s.App.FindCollectionByNameOrId(McpServersCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("name", srv.Name)
	record.Set("url", srv.URL)
	record.Set("enabled", srv.Enabled)
	if err := s.setMcpHeaders(record, srv.Headers); err != nil {
		return nil, err
	}
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return mcpFromRecord(s, record), nil
}

func (s *Store) UpdateMcpServer(id string, srv *McpServer) (*McpServer, error) {
	record, err := s.App.FindRecordById(McpServersCollection, id)
	if err != nil {
		return nil, ErrNotFound
	}
	if err := validateMcpServer(srv); err != nil {
		return nil, err
	}
	if existing, err := s.App.FindFirstRecordByFilter(McpServersCollection, "name = {:n}", dbx.Params{"n": srv.Name}); err == nil && existing != nil && existing.Id != id {
		return nil, ErrInvalid
	}
	record.Set("name", srv.Name)
	record.Set("url", srv.URL)
	record.Set("enabled", srv.Enabled)
	// nil headers = keep existing; non-nil (even empty) replaces.
	if srv.Headers != nil {
		if err := s.setMcpHeaders(record, srv.Headers); err != nil {
			return nil, err
		}
	}
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return mcpFromRecord(s, record), nil
}

func (s *Store) DeleteMcpServer(id string) error {
	record, err := s.App.FindRecordById(McpServersCollection, id)
	if err != nil {
		return ErrNotFound
	}
	return s.App.Delete(record)
}
