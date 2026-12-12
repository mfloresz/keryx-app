package store

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"
)

// MCP servers (per-user configured): streamable HTTP endpoints or local stdio
// commands. Headers (HTTP) and Env values (stdio) may carry secrets, so both
// JSON blobs are stored encrypted with the same encryptor as provider keys
// and are never exposed: the public shape lists header/env names only.

const (
	MCPTransportHTTP  = "http"
	MCPTransportStdio = "stdio"
)

// Auth modes for HTTP MCP servers. OAuth servers obtain/refresh access
// tokens through the authorization-code flow (DCR + PKCE) instead of static
// headers; the resulting state lives encrypted in MCPOAuthState.
const (
	MCPAuthNone  = "none"
	MCPAuthOAuth = "oauth"
)

// MCPAuthOf normalizes a requested auth mode: anything other than "oauth"
// is the default static-header authentication.
func MCPAuthOf(auth string) string {
	if auth == MCPAuthOAuth {
		return MCPAuthOAuth
	}
	return MCPAuthNone
}

// MCPServer is a per-user registered MCP server (HTTP or stdio).
type MCPServer struct {
	ID        string            `json:"id"`
	OwnerID   string            `json:"ownerId,omitempty"`
	Name      string            `json:"name"`
	Transport string            `json:"transport"` // "http" (default) | "stdio"
	Auth      string            `json:"auth"`      // "none" (default) | "oauth"
	URL       string            `json:"url"`
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Enabled   bool              `json:"enabled"`
	Headers   map[string]string `json:"-"` // decrypted, internal use only
	Env       map[string]string `json:"-"` // decrypted, internal use only
	// Instructions are extra system-prompt guidance attached to this
	// server's tools only (injected into a run's prompt when at least one
	// of its tools is present), instead of bloating the global prompt.
	Instructions string `json:"instructions,omitempty"`
	// InstructionsSet distinguishes "update did not mention instructions"
	// (keep stored) from an explicit empty value (clear), at update time.
	InstructionsSet bool `json:"-"`
	// DisabledTools lists remote tool names the model must never receive
	// (tool-level opt-out to keep chat context free of unwanted tools).
	DisabledTools []string `json:"disabled_tools,omitempty"`
	// OAuthConnected reports whether an OAuth state blob is stored (the
	// tokens themselves are only available via GetMCPOAuthState).
	OAuthConnected bool `json:"-"`
	// Icon is the stored favicon filename (fetched from the server URL's
	// origin at create/update time; empty when none was found). The wire
	// shape only exposes IconURL.
	Icon string `json:"-"`
}

// MCPServerInfo is the API-facing view of an MCPServer.
type MCPServerInfo struct {
	ID             string   `json:"id"`
	OwnerID        string   `json:"ownerId,omitempty"`
	Name           string   `json:"name"`
	Transport      string   `json:"transport"`
	Auth           string   `json:"auth"`
	URL            string   `json:"url,omitempty"`
	Command        string   `json:"command,omitempty"`
	Args           []string `json:"args,omitempty"`
	Enabled        bool     `json:"enabled"`
	HeaderNames    []string `json:"headerNames,omitempty"`
	EnvNames       []string `json:"envNames,omitempty"`
	OAuthConnected bool     `json:"oauthConnected"`
	Instructions   string   `json:"instructions,omitempty"`
	DisabledTools  []string `json:"disabledTools,omitempty"`
	IconURL        string   `json:"iconUrl,omitempty"`
}

// MCPOAuthState is the encrypted per-server OAuth client+token state. It is
// never part of MCPServerInfo; only OAuthConnected leaks its existence.
type MCPOAuthState struct {
	ClientID     string    `json:"client_id"`
	ClientSecret string    `json:"client_secret,omitempty"`
	AuthURL      string    `json:"auth_url,omitempty"`
	TokenURL     string    `json:"token_url,omitempty"`
	AuthStyle    int       `json:"auth_style,omitempty"`
	RedirectURL  string    `json:"redirect_url,omitempty"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	Expiry       time.Time `json:"expiry"`
}

// MCPTransportOf normalizes a stored/requested transport value: anything
// other than "stdio" is the default streamable HTTP transport.
func MCPTransportOf(t string) string {
	if t == MCPTransportStdio {
		return MCPTransportStdio
	}
	return MCPTransportHTTP
}

// mcpOwnerRule scopes direct PocketBase API access to the record owner.
// The Keryx API enforces the same check in its handlers; this is defense in
// depth for the raw collection API.
const mcpOwnerRule = "@request.auth.id != '' && owner = @request.auth.id"

func (s *Store) ensureMCPServersCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(MCPServersCollection); err == nil {
		if err := s.migrateMCPServersCollection(existing, users); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c := core.NewBaseCollection(MCPServersCollection)
	ownerRule := mcpOwnerRule
	c.ListRule = new(ownerRule)
	c.ViewRule = new(ownerRule)
	c.CreateRule = new(ownerRule)
	c.UpdateRule = new(ownerRule)
	c.DeleteRule = new(ownerRule)
	c.Fields.Add(&core.RelationField{Name: "owner", CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "name", Required: true, Max: 80})
	// url is not required at the DB level: stdio servers have no URL. The
	// per-transport requirement is enforced by validateMCPServer.
	c.Fields.Add(&core.TextField{Name: "url", Max: 1000})
	c.Fields.Add(&core.TextField{Name: "transport", Max: 20})
	c.Fields.Add(&core.TextField{Name: "auth", Max: 20})
	c.Fields.Add(&core.TextField{Name: "oauth_encrypted", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "command", Max: 1000})
	c.Fields.Add(&core.TextField{Name: "args", Max: maxLongTextChars})
	c.Fields.Add(&core.BoolField{Name: "enabled"})
	c.Fields.Add(&core.TextField{Name: "headers_encrypted", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "env_encrypted", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "instructions", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "disabled_tools", Max: maxLongTextChars})
	c.Fields.Add(&core.FileField{Name: "icon", MaxSelect: 1, MaxSize: mcpIconMaxBytes})
	addSystemDateFields(c)
	c.AddIndex("idx_mcp_servers_owner", false, "owner", "")
	c.AddIndex("idx_mcp_servers_owner_name_unique", true, "owner, name", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// migrateMCPServersCollection adds the stdio fields to pre-existing
// collections and relaxes url (required at creation time) so stdio servers
// can be saved without one. The per-transport requirement lives in
// validateMCPServer.
func (s *Store) migrateMCPServersCollection(c *core.Collection, users *core.Collection) error {
	if err := s.ensureField(c, &core.RelationField{Name: "owner", CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true}); err != nil {
		return err
	}
	// Backfill legacy global servers to the oldest admin (the user who most
	// likely created them and completed their OAuth). Rows stay ownerless —
	// and therefore invisible to everyone — when no admin exists yet.
	if adminID, err := s.oldestAdminID(); err == nil && adminID != "" {
		records, ferr := s.App.FindRecordsByFilter(MCPServersCollection, "", "", 0, 0)
		if ferr != nil {
			return ferr
		}
		for _, r := range records {
			if r.GetString("owner") == "" {
				r.Set("owner", adminID)
				if err := s.App.Save(r); err != nil {
					return err
				}
			}
		}
	}
	// Owner-scoped API rules (replace the historical admin-only rules).
	ownerRule := mcpOwnerRule
	rulesChanged := c.ListRule == nil || *c.ListRule != ownerRule ||
		c.ViewRule == nil || *c.ViewRule != ownerRule ||
		c.CreateRule == nil || *c.CreateRule != ownerRule ||
		c.UpdateRule == nil || *c.UpdateRule != ownerRule ||
		c.DeleteRule == nil || *c.DeleteRule != ownerRule
	if rulesChanged {
		c.ListRule = new(ownerRule)
		c.ViewRule = new(ownerRule)
		c.CreateRule = new(ownerRule)
		c.UpdateRule = new(ownerRule)
		c.DeleteRule = new(ownerRule)
		if err := s.App.Save(c); err != nil {
			return err
		}
	}
	// Name uniqueness becomes per-owner.
	if err := s.dropIndex(c, "idx_mcp_servers_name_unique"); err != nil {
		return err
	}
	if err := s.ensureIndex(c, "idx_mcp_servers_owner", false, "owner", ""); err != nil {
		return err
	}
	if err := s.ensureIndex(c, "idx_mcp_servers_owner_name_unique", true, "owner, name", ""); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.TextField{Name: "transport", Max: 20}); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.TextField{Name: "auth", Max: 20}); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.TextField{Name: "oauth_encrypted", Max: maxLongTextChars}); err != nil {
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
	if err := s.ensureField(c, &core.TextField{Name: "instructions", Max: maxLongTextChars}); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.TextField{Name: "disabled_tools", Max: maxLongTextChars}); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.FileField{Name: "icon", MaxSelect: 1, MaxSize: mcpIconMaxBytes}); err != nil {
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

func mcpFromRecord(s *Store, r *core.Record) *MCPServer {
	return &MCPServer{
		ID:             r.Id,
		OwnerID:        r.GetString("owner"),
		Name:           r.GetString("name"),
		Transport:      MCPTransportOf(r.GetString("transport")),
		Auth:           MCPAuthOf(r.GetString("auth")),
		URL:            r.GetString("url"),
		Command:        r.GetString("command"),
		Args:           recordStringSlice(r, "args"),
		Enabled:        r.GetBool("enabled"),
		Instructions:   r.GetString("instructions"),
		DisabledTools:  recordStringSlice(r, "disabled_tools"),
		Headers:        s.mcpHeadersDecrypted(r),
		Env:            s.mcpMapDecrypted(r, "env_encrypted"),
		OAuthConnected: r.GetString("oauth_encrypted") != "",
		Icon:           r.GetString("icon"),
	}
}

// Info returns the API-facing view of the server.
func (m *MCPServer) Info() MCPServerInfo {
	names := make([]string, 0, len(m.Headers))
	for k := range m.Headers {
		names = append(names, k)
	}
	envNames := make([]string, 0, len(m.Env))
	for k := range m.Env {
		envNames = append(envNames, k)
	}
	info := MCPServerInfo{
		ID: m.ID, OwnerID: m.OwnerID, Name: m.Name, Transport: MCPTransportOf(m.Transport), Auth: MCPAuthOf(m.Auth),
		URL: m.URL, Enabled: m.Enabled, HeaderNames: names, EnvNames: envNames,
		OAuthConnected: m.OAuthConnected,
	}
	if info.Transport == MCPTransportStdio {
		info.Command = m.Command
		info.Args = m.Args
	}
	info.Instructions = m.Instructions
	info.DisabledTools = m.DisabledTools
	if m.Icon != "" {
		info.IconURL = "/api/mcp-servers/" + m.ID + "/icon"
	}
	return info
}

const (
	maxMCPStdioArgs       = 32
	maxMCPStdioArgLen     = 500
	maxMCPEnvEntries      = 32
	maxMCPInstructions    = 8000
	maxMCPDisabledTools   = 200
	maxMCPDisabledToolLen = 200
	mcpIconMaxBytes       = 256 << 10
)

func validateMCPServer(srv *MCPServer) error {
	srv.Name = strings.TrimSpace(srv.Name)
	srv.URL = strings.TrimSpace(srv.URL)
	srv.Command = strings.TrimSpace(srv.Command)
	srv.Transport = MCPTransportOf(srv.Transport)
	srv.Auth = MCPAuthOf(srv.Auth)
	if srv.Name == "" || len(srv.Name) > 80 {
		return ErrInvalid
	}
	if strings.TrimSpace(srv.OwnerID) == "" {
		return ErrInvalid
	}
	if len(srv.Instructions) > maxMCPInstructions {
		return ErrInvalid
	}
	// Normalize the disabled-tool list: trimmed, non-empty, deduplicated.
	if len(srv.DisabledTools) > 0 {
		seen := make(map[string]bool, len(srv.DisabledTools))
		normalized := make([]string, 0, len(srv.DisabledTools))
		for _, tool := range srv.DisabledTools {
			tool = strings.TrimSpace(tool)
			if tool == "" || len(tool) > maxMCPDisabledToolLen {
				return ErrInvalid
			}
			if !seen[tool] {
				seen[tool] = true
				normalized = append(normalized, tool)
			}
		}
		if len(normalized) > maxMCPDisabledTools {
			return ErrInvalid
		}
		srv.DisabledTools = normalized
	}
	// OAuth is an HTTP-transport concept (browser redirect flow); stdio
	// servers authenticate through their environment instead.
	if srv.Auth == MCPAuthOAuth && srv.Transport == MCPTransportStdio {
		return ErrInvalid
	}
	if srv.Transport == MCPTransportStdio {
		if srv.Command == "" || len(srv.Command) > 1000 {
			return ErrInvalid
		}
		if len(srv.Args) > maxMCPStdioArgs {
			return ErrInvalid
		}
		for _, arg := range srv.Args {
			if len(arg) > maxMCPStdioArgLen {
				return ErrInvalid
			}
		}
		if len(srv.Env) > maxMCPEnvEntries {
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

func (s *Store) setMCPMap(record *core.Record, field string, values map[string]string) error {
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

func (s *Store) setMCPHeaders(record *core.Record, headers map[string]string) error {
	return s.setMCPMap(record, "headers_encrypted", headers)
}

// setMCPServerFields writes the transport-specific columns of a server
// record. HTTP servers carry no command/args/env (cleared on switch), stdio
// servers carry no URL.
func setMCPServerFields(record *core.Record, srv *MCPServer) error {
	record.Set("owner", srv.OwnerID)
	record.Set("transport", MCPTransportOf(srv.Transport))
	record.Set("auth", MCPAuthOf(srv.Auth))
	if MCPTransportOf(srv.Transport) == MCPTransportStdio {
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
	record.Set("instructions", srv.Instructions)
	var disabledRaw string
	if len(srv.DisabledTools) > 0 {
		raw, _ := json.Marshal(srv.DisabledTools)
		disabledRaw = string(raw)
	}
	record.Set("disabled_tools", disabledRaw)
	return nil
}

// ListMCPServersForUser returns one user's MCP servers (decrypted headers
// included for internal use).
func (s *Store) ListMCPServersForUser(ownerID string) ([]MCPServer, error) {
	records, err := s.App.FindRecordsByFilter(MCPServersCollection, "owner = {:o}", "name", 0, 0, dbx.Params{"o": ownerID})
	if err != nil {
		return nil, err
	}
	out := make([]MCPServer, 0, len(records))
	for _, r := range records {
		out = append(out, *mcpFromRecord(s, r))
	}
	return out, nil
}

// ListEnabledMCPServersForUser returns the user's enabled servers in name
// order (run-time discovery).
func (s *Store) ListEnabledMCPServersForUser(ownerID string) ([]MCPServer, error) {
	records, err := s.App.FindRecordsByFilter(MCPServersCollection, "owner = {:o} && enabled = true", "name", 0, 0, dbx.Params{"o": ownerID})
	if err != nil {
		return nil, err
	}
	out := make([]MCPServer, 0, len(records))
	for _, r := range records {
		out = append(out, *mcpFromRecord(s, r))
	}
	return out, nil
}

// GetMCPServerForUser resolves a server only when it belongs to ownerID;
// another user's server is indistinguishable from a missing one.
func (s *Store) GetMCPServerForUser(ownerID, id string) (*MCPServer, error) {
	record, err := s.App.FindRecordById(MCPServersCollection, id)
	if err != nil || record.GetString("owner") != ownerID {
		return nil, ErrNotFound
	}
	return mcpFromRecord(s, record), nil
}

// CreateMCPServer registers a new MCP server for its owner.
func (s *Store) CreateMCPServer(srv *MCPServer) (*MCPServer, error) {
	if err := validateMCPServer(srv); err != nil {
		return nil, err
	}
	if existing, err := s.App.FindFirstRecordByFilter(MCPServersCollection, "owner = {:o} && name = {:n}", dbx.Params{"o": srv.OwnerID, "n": srv.Name}); err == nil && existing != nil {
		return nil, ErrInvalid
	}
	collection, err := s.App.FindCollectionByNameOrId(MCPServersCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("name", srv.Name)
	setMCPServerFields(record, srv)
	record.Set("enabled", srv.Enabled)
	if err := s.setMCPHeaders(record, srv.Headers); err != nil {
		return nil, err
	}
	if MCPTransportOf(srv.Transport) == MCPTransportStdio {
		if err := s.setMCPMap(record, "env_encrypted", srv.Env); err != nil {
			return nil, err
		}
	}
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return mcpFromRecord(s, record), nil
}

// UpdateMCPServer replaces a registered MCP server's configuration.
func (s *Store) UpdateMCPServer(ownerID, id string, srv *MCPServer) (*MCPServer, error) {
	record, err := s.App.FindRecordById(MCPServersCollection, id)
	if err != nil || record.GetString("owner") != ownerID {
		return nil, ErrNotFound
	}
	srv.OwnerID = ownerID
	// An empty transport keeps the stored one (older clients that only send
	// url/enabled must not clobber a stdio server into an HTTP one), along
	// with its command/args when the update does not provide them. Same for
	// an empty auth mode.
	if srv.Transport == "" {
		srv.Transport = MCPTransportOf(record.GetString("transport"))
		if srv.Transport == MCPTransportStdio && srv.Command == "" {
			srv.Command = record.GetString("command")
			if srv.Args == nil {
				srv.Args = recordStringSlice(record, "args")
			}
		}
	}
	if srv.Auth == "" {
		srv.Auth = MCPAuthOf(record.GetString("auth"))
	}
	// Instructions keep the stored value unless the caller explicitly set
	// them (InstructionsSet, e.g. an admin deliberately clearing them);
	// a nil DisabledTools likewise keeps the stored opt-out list.
	if !srv.InstructionsSet {
		srv.Instructions = record.GetString("instructions")
	}
	if srv.DisabledTools == nil {
		srv.DisabledTools = recordStringSlice(record, "disabled_tools")
	}
	if err := validateMCPServer(srv); err != nil {
		return nil, err
	}
	if existing, err := s.App.FindFirstRecordByFilter(MCPServersCollection, "owner = {:o} && name = {:n}", dbx.Params{"o": ownerID, "n": srv.Name}); err == nil && existing != nil && existing.Id != id {
		return nil, ErrInvalid
	}
	record.Set("name", srv.Name)
	setMCPServerFields(record, srv)
	record.Set("enabled", srv.Enabled)
	// nil headers = keep existing; non-nil (even empty) replaces.
	if srv.Headers != nil {
		if err := s.setMCPHeaders(record, srv.Headers); err != nil {
			return nil, err
		}
	}
	// nil env = keep existing (stdio); non-nil replaces. Switching to HTTP
	// clears any stored env so stale secrets do not linger.
	if MCPTransportOf(srv.Transport) == MCPTransportStdio {
		if srv.Env != nil {
			if err := s.setMCPMap(record, "env_encrypted", srv.Env); err != nil {
				return nil, err
			}
		}
	} else if err := s.setMCPMap(record, "env_encrypted", nil); err != nil {
		return nil, err
	}
	// Switching auth off ("none" explicitly requested) discards any stored
	// OAuth state so stale tokens do not linger.
	if MCPAuthOf(srv.Auth) != MCPAuthOAuth {
		record.Set("oauth_encrypted", "")
	}
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return mcpFromRecord(s, record), nil
}

// GetMCPOAuthState returns the decrypted OAuth state for a server, or
// (nil, nil) when the server has never completed an OAuth login (or was
// disconnected). Decryption/parse failures are real errors, not
// "not connected": a rotated key or corrupt row must stay visible.
func (s *Store) GetMCPOAuthState(serverID string) (*MCPOAuthState, error) {
	record, err := s.App.FindRecordById(MCPServersCollection, serverID)
	if err != nil {
		return nil, ErrNotFound
	}
	enc := record.GetString("oauth_encrypted")
	if enc == "" {
		return nil, nil
	}
	if s.Encryptor == nil {
		return nil, fmt.Errorf("decrypt MCP OAuth state: encryptor not configured")
	}
	plain, err := s.Encryptor.Decrypt(enc)
	if err != nil {
		return nil, fmt.Errorf("decrypt MCP OAuth state: %w", err)
	}
	if plain == "" {
		return nil, nil
	}
	var state MCPOAuthState
	if err := json.Unmarshal([]byte(plain), &state); err != nil {
		return nil, fmt.Errorf("parse MCP OAuth state: %w", err)
	}
	return &state, nil
}

// SetMCPOAuthState replaces the encrypted OAuth state for a server. A nil
// state clears it (disconnect).
func (s *Store) SetMCPOAuthState(serverID string, state *MCPOAuthState) error {
	record, err := s.App.FindRecordById(MCPServersCollection, serverID)
	if err != nil {
		return ErrNotFound
	}
	if state == nil {
		record.Set("oauth_encrypted", "")
		return s.App.Save(record)
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if s.Encryptor == nil {
		return fmt.Errorf("encryptor unavailable")
	}
	enc, err := s.Encryptor.Encrypt(string(raw))
	if err != nil {
		return fmt.Errorf("encrypt mcp oauth state: %w", err)
	}
	record.Set("oauth_encrypted", enc)
	return s.App.Save(record)
}

// DeleteMCPServer removes a registered MCP server.
func (s *Store) DeleteMCPServer(ownerID, id string) error {
	record, err := s.App.FindRecordById(MCPServersCollection, id)
	if err != nil || record.GetString("owner") != ownerID {
		return ErrNotFound
	}
	return s.App.Delete(record)
}

// SetMCPIcon stores the favicon fetched for a server (owner-scoped).
func (s *Store) SetMCPIcon(ownerID, id string, file *filesystem.File) error {
	record, err := s.App.FindRecordById(MCPServersCollection, id)
	if err != nil || record.GetString("owner") != ownerID {
		return ErrNotFound
	}
	record.Set("icon", file)
	return s.App.Save(record)
}

// ClearMCPIcon removes a server's stored favicon (owner-scoped).
func (s *Store) ClearMCPIcon(ownerID, id string) error {
	record, err := s.App.FindRecordById(MCPServersCollection, id)
	if err != nil || record.GetString("owner") != ownerID {
		return ErrNotFound
	}
	record.Set("icon", nil)
	return s.App.Save(record)
}

// GetMCPIconData returns the stored favicon bytes and media type
// (owner-scoped; ErrNotFound when the server has no icon).
func (s *Store) GetMCPIconData(ownerID, id string) ([]byte, string, error) {
	record, err := s.App.FindRecordById(MCPServersCollection, id)
	if err != nil || record.GetString("owner") != ownerID {
		return nil, "", ErrNotFound
	}
	icon := record.GetString("icon")
	if icon == "" {
		return nil, "", ErrNotFound
	}
	fsys, err := s.App.NewFilesystem()
	if err != nil {
		return nil, "", err
	}
	defer fsys.Close()
	reader, err := fsys.GetReader(record.BaseFilesPath() + "/" + icon)
	if err != nil {
		return nil, "", err
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, "", err
	}
	mediaType := ""
	switch strings.ToLower(filepath.Ext(icon)) {
	case ".jpg", ".jpeg":
		mediaType = "image/jpeg"
	case ".png":
		mediaType = "image/png"
	case ".gif":
		mediaType = "image/gif"
	case ".webp":
		mediaType = "image/webp"
	case ".svg":
		mediaType = "image/svg+xml"
	case ".ico":
		mediaType = "image/x-icon"
	case ".avif":
		mediaType = "image/avif"
	default:
		mediaType = http.DetectContentType(data)
	}
	return data, mediaType, nil
}
