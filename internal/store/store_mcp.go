package store

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// MCP servers (admin-configured): streamable HTTP endpoints or local stdio
// commands. Headers (HTTP) and Env values (stdio) may carry secrets, so both
// JSON blobs are stored encrypted with the same encryptor as provider keys
// and are never exposed: the public shape lists header/env names only.

const (
	McpTransportHTTP  = "http"
	McpTransportStdio = "stdio"
)

type McpServer struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Transport string            `json:"transport"` // "http" (default) | "stdio"
	URL       string            `json:"url"`
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Enabled   bool              `json:"enabled"`
	Headers   map[string]string `json:"-"` // decrypted, internal use only
	Env       map[string]string `json:"-"` // decrypted, internal use only
}

type McpServerInfo struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Transport   string   `json:"transport"`
	URL         string   `json:"url,omitempty"`
	Command     string   `json:"command,omitempty"`
	Args        []string `json:"args,omitempty"`
	Enabled     bool     `json:"enabled"`
	HeaderNames []string `json:"headerNames,omitempty"`
	EnvNames    []string `json:"envNames,omitempty"`
}

// McpTransportOf normalizes a stored/requested transport value: anything
// other than "stdio" is the default streamable HTTP transport.
func McpTransportOf(t string) string {
	if t == McpTransportStdio {
		return McpTransportStdio
	}
	return McpTransportHTTP
}

func (s *Store) ensureMcpServersCollection() (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(McpServersCollection); err == nil {
		if err := s.migrateMcpServersCollection(existing); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c := core.NewBaseCollection(McpServersCollection)
	adminOnly := adminRule
	c.ListRule = new(adminOnly)
	c.ViewRule = new(adminOnly)
	c.CreateRule = new(adminOnly)
	c.UpdateRule = new(adminOnly)
	c.DeleteRule = new(adminOnly)
	c.Fields.Add(&core.TextField{Name: "name", Required: true, Max: 80})
	// url is not required at the DB level: stdio servers have no URL. The
	// per-transport requirement is enforced by validateMcpServer.
	c.Fields.Add(&core.TextField{Name: "url", Max: 1000})
	c.Fields.Add(&core.TextField{Name: "transport", Max: 20})
	c.Fields.Add(&core.TextField{Name: "command", Max: 1000})
	c.Fields.Add(&core.TextField{Name: "args", Max: maxLongTextChars})
	c.Fields.Add(&core.BoolField{Name: "enabled"})
	c.Fields.Add(&core.TextField{Name: "headers_encrypted", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "env_encrypted", Max: maxLongTextChars})
	addSystemDateFields(c)
	c.AddIndex("idx_mcp_servers_name_unique", true, "name", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// migrateMcpServersCollection adds the stdio fields to pre-existing
// collections and relaxes url (required at creation time) so stdio servers
// can be saved without one. The per-transport requirement lives in
// validateMcpServer.
func (s *Store) migrateMcpServersCollection(c *core.Collection) error {
	if err := s.ensureField(c, &core.TextField{Name: "transport", Max: 20}); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.TextField{Name: "command", Max: 1000}); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.TextField{Name: "args", Max: maxLongTextChars}); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.TextField{Name: "env_encrypted", Max: maxLongTextChars}); err != nil {
		return err
	}
	if field, ok := c.Fields.GetByName("url").(*core.TextField); ok && field.Required {
		field.Required = false
		return s.App.Save(c)
	}
	return nil
}

func (s *Store) mcpMapDecrypted(r *core.Record, field string) map[string]string {
	enc := r.GetString(field)
	if enc == "" || s.Encryptor == nil {
		return nil
	}
	plain, err := s.Encryptor.Decrypt(enc)
	if err != nil || plain == "" {
		return nil
	}
	var values map[string]string
	if err := json.Unmarshal([]byte(plain), &values); err != nil {
		return nil
	}
	return values
}

func (s *Store) mcpHeadersDecrypted(r *core.Record) map[string]string {
	return s.mcpMapDecrypted(r, "headers_encrypted")
}

func mcpFromRecord(s *Store, r *core.Record) *McpServer {
	return &McpServer{
		ID:        r.Id,
		Name:      r.GetString("name"),
		Transport: McpTransportOf(r.GetString("transport")),
		URL:       r.GetString("url"),
		Command:   r.GetString("command"),
		Args:      recordStringSlice(r, "args"),
		Enabled:   r.GetBool("enabled"),
		Headers:   s.mcpHeadersDecrypted(r),
		Env:       s.mcpMapDecrypted(r, "env_encrypted"),
	}
}

func (m *McpServer) Info() McpServerInfo {
	names := make([]string, 0, len(m.Headers))
	for k := range m.Headers {
		names = append(names, k)
	}
	envNames := make([]string, 0, len(m.Env))
	for k := range m.Env {
		envNames = append(envNames, k)
	}
	info := McpServerInfo{
		ID: m.ID, Name: m.Name, Transport: McpTransportOf(m.Transport),
		URL: m.URL, Enabled: m.Enabled, HeaderNames: names, EnvNames: envNames,
	}
	if info.Transport == McpTransportStdio {
		info.Command = m.Command
		info.Args = m.Args
	}
	return info
}

const (
	maxMcpStdioArgs   = 32
	maxMcpStdioArgLen = 500
	maxMcpEnvEntries  = 32
)

func validateMcpServer(srv *McpServer) error {
	srv.Name = strings.TrimSpace(srv.Name)
	srv.URL = strings.TrimSpace(srv.URL)
	srv.Command = strings.TrimSpace(srv.Command)
	srv.Transport = McpTransportOf(srv.Transport)
	if srv.Name == "" || len(srv.Name) > 80 {
		return ErrInvalid
	}
	if srv.Transport == McpTransportStdio {
		if srv.Command == "" || len(srv.Command) > 1000 {
			return ErrInvalid
		}
		if len(srv.Args) > maxMcpStdioArgs {
			return ErrInvalid
		}
		for _, arg := range srv.Args {
			if len(arg) > maxMcpStdioArgLen {
				return ErrInvalid
			}
		}
		if len(srv.Env) > maxMcpEnvEntries {
			return ErrInvalid
		}
		for k, v := range srv.Env {
			if k == "" || len(k) > 128 || strings.ContainsAny(k, "= \x00") || len(v) > 4000 {
				return ErrInvalid
			}
		}
		return nil
	}
	if srv.URL == "" || len(srv.URL) > 1000 {
		return ErrInvalid
	}
	if !strings.HasPrefix(srv.URL, "http://") && !strings.HasPrefix(srv.URL, "https://") {
		return ErrInvalid
	}
	return nil
}

func (s *Store) setMcpMap(record *core.Record, field string, values map[string]string) error {
	if len(values) == 0 {
		record.Set(field, "")
		return nil
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return err
	}
	if s.Encryptor == nil {
		return fmt.Errorf("encryptor unavailable")
	}
	enc, err := s.Encryptor.Encrypt(string(raw))
	if err != nil {
		return fmt.Errorf("encrypt mcp %s: %w", field, err)
	}
	record.Set(field, enc)
	return nil
}

func (s *Store) setMcpHeaders(record *core.Record, headers map[string]string) error {
	return s.setMcpMap(record, "headers_encrypted", headers)
}

// setMcpServerFields writes the transport-specific columns of a server
// record. HTTP servers carry no command/args/env (cleared on switch), stdio
// servers carry no URL.
func setMcpServerFields(record *core.Record, srv *McpServer) error {
	record.Set("transport", McpTransportOf(srv.Transport))
	if McpTransportOf(srv.Transport) == McpTransportStdio {
		record.Set("url", "")
		record.Set("command", srv.Command)
		var argsRaw string
		if len(srv.Args) > 0 {
			raw, _ := json.Marshal(srv.Args)
			argsRaw = string(raw)
		}
		record.Set("args", argsRaw)
	} else {
		record.Set("url", srv.URL)
		record.Set("command", "")
		record.Set("args", "")
	}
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
	setMcpServerFields(record, srv)
	record.Set("enabled", srv.Enabled)
	if err := s.setMcpHeaders(record, srv.Headers); err != nil {
		return nil, err
	}
	if McpTransportOf(srv.Transport) == McpTransportStdio {
		if err := s.setMcpMap(record, "env_encrypted", srv.Env); err != nil {
			return nil, err
		}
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
	// An empty transport keeps the stored one (older clients that only send
	// url/enabled must not clobber a stdio server into an HTTP one), along
	// with its command/args when the update does not provide them.
	if srv.Transport == "" {
		srv.Transport = McpTransportOf(record.GetString("transport"))
		if srv.Transport == McpTransportStdio && srv.Command == "" {
			srv.Command = record.GetString("command")
			if srv.Args == nil {
				srv.Args = recordStringSlice(record, "args")
			}
		}
	}
	if err := validateMcpServer(srv); err != nil {
		return nil, err
	}
	if existing, err := s.App.FindFirstRecordByFilter(McpServersCollection, "name = {:n}", dbx.Params{"n": srv.Name}); err == nil && existing != nil && existing.Id != id {
		return nil, ErrInvalid
	}
	record.Set("name", srv.Name)
	setMcpServerFields(record, srv)
	record.Set("enabled", srv.Enabled)
	// nil headers = keep existing; non-nil (even empty) replaces.
	if srv.Headers != nil {
		if err := s.setMcpHeaders(record, srv.Headers); err != nil {
			return nil, err
		}
	}
	// nil env = keep existing (stdio); non-nil replaces. Switching to HTTP
	// clears any stored env so stale secrets do not linger.
	if McpTransportOf(srv.Transport) == McpTransportStdio {
		if srv.Env != nil {
			if err := s.setMcpMap(record, "env_encrypted", srv.Env); err != nil {
				return nil, err
			}
		}
	} else if err := s.setMcpMap(record, "env_encrypted", nil); err != nil {
		return nil, err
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
