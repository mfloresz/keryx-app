package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// skillRequest is the create/update body for skill routes. AgentID binds
// the skill privately to one of the caller's agents (create only; ignored
// on update, where the binding is immutable) and forbids Shared.
type skillRequest struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Instructions string   `json:"instructions"`
	AllowedTools []string `json:"allowedTools"`
	Enabled      bool     `json:"enabled"`
	Shared       bool     `json:"shared"`
	AgentID      string   `json:"agentId"`
}

// validateSkillAgent resolves the optional agent binding of a skill
// create/import: a private skill must never be shared, and its agent must
// be visible to (owned by) the caller. Answers the error itself.
func (s *Server) validateSkillAgent(w http.ResponseWriter, userID, agentID string, shared bool) (string, bool) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return "", true
	}
	if shared {
		errorResponse(w, "A private (per-agent) skill cannot be shared", http.StatusBadRequest)
		return "", false
	}
	if _, err := s.Store.GetAgentForStream(agentID, userID); err != nil {
		errorResponse(w, "Agent not found", http.StatusNotFound)
		return "", false
	}
	return agentID, true
}

// skillErrorResponse maps store sentinel errors to HTTP statuses.
func skillErrorResponse(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		errorResponse(w, "Skill not found", http.StatusNotFound)
	case errors.Is(err, store.ErrInvalid):
		errorResponse(w, "Invalid skill: name is required and must be unique", http.StatusBadRequest)
	default:
		internalError(w, r, fallback, err)
	}
}

// ---- User routes ----

// skillSummary is the public shape of GET /api/skills.
type skillSummary struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	AllowedTools []string `json:"allowedTools,omitempty"`
	AgentID      string   `json:"agentId,omitempty"`
}

// skillForRequest resolves the {id} skill for the caller. With needEdit the
// caller must own it (or be an admin over a shared skill); otherwise merely
// seeing it (own or shared) is enough. Failures answer 404 so invisible or
// uneditable skills are indistinguishable from missing ones.
func (s *Server) skillForRequest(w http.ResponseWriter, r *http.Request, needEdit bool) (*store.Skill, bool) {
	userID, _ := userIDFromContext(r)
	sk, err := s.Store.GetSkillByID(r.PathValue("id"))
	if err != nil {
		errorResponse(w, "Skill not found", http.StatusNotFound)
		return nil, false
	}
	editable := sk.OwnerID == userID || (s.isRequestAdmin(r) && sk.Shared)
	visible := editable || sk.OwnerID == userID || sk.Shared
	if needEdit {
		if !editable {
			errorResponse(w, "Skill not found", http.StatusNotFound)
			return nil, false
		}
	} else if !visible {
		errorResponse(w, "Skill not found", http.StatusNotFound)
		return nil, false
	}
	return sk, true
}

// handleListSkills returns the skills effectively active for the caller
// (own + shared panel skills, globally enabled, not deactivated by them) —
// names and descriptions only, for pinning in the prompt input. With
// ?agentId= it returns that agent's effective skills instead (its private
// skills plus its assigned panel skills), which is what the composer of an
// agent chat may pin.
func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	var skills []store.Skill
	if agentID := strings.TrimSpace(r.URL.Query().Get("agentId")); agentID != "" {
		ag, err := s.Store.GetAgentForStream(agentID, userID)
		if err != nil {
			errorResponse(w, "Agent not found", http.StatusNotFound)
			return
		}
		skills = s.agentAllowedSkills(userID, ag)
	} else {
		var err error
		skills, err = s.Store.ListEnabledSkillsForUser(userID)
		if err != nil {
			internalError(w, r, "Failed to list skills", err)
			return
		}
	}
	out := make([]skillSummary, 0, len(skills))
	for _, sk := range skills {
		out = append(out, skillSummary{ID: sk.ID, Name: sk.Name, Description: sk.Description, AllowedTools: sk.AllowedTools, AgentID: sk.AgentID})
	}
	jsonResponse(w, out, http.StatusOK)
}

// skillCatalogItem is the per-user catalog shape for the capabilities page.
type skillCatalogItem struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Instructions string   `json:"instructions,omitempty"`
	AllowedTools []string `json:"allowedTools,omitempty"`
	Enabled      bool     `json:"enabled"`
	Shared       bool     `json:"shared"`
	Mine         bool     `json:"mine"`
	Active       bool     `json:"active"`
	// AgentID/AgentName mark a private (per-agent) skill of the caller.
	AgentID   string `json:"agentId,omitempty"`
	AgentName string `json:"agentName,omitempty"`
}

// handleListSkillsCatalog lists every skill visible to the caller with its
// effective state for them. Full instructions ride along only for skills
// the caller owns (or admins over shared ones) — what the edit UI needs.
func (s *Server) handleListSkillsCatalog(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	items, err := s.Store.ListSkillsCatalogForUser(userID)
	if err != nil {
		internalError(w, r, "Failed to list skills", err)
		return
	}
	out := make([]skillCatalogItem, 0, len(items))
	for _, item := range items {
		ci := skillCatalogItem{
			ID: item.ID, Name: item.Name, Description: item.Description,
			AllowedTools: item.AllowedTools, Enabled: item.Enabled,
			Shared: item.Shared, Mine: item.Mine, Active: item.Active,
			AgentID: item.AgentID,
		}
		if item.AgentID != "" {
			if ag, err := s.Store.GetAgentForStream(item.AgentID, userID); err == nil {
				ci.AgentName = ag.Name
			}
		}
		if item.Mine || (s.isRequestAdmin(r) && item.Shared) {
			ci.Instructions = item.Instructions
		}
		out = append(out, ci)
	}
	jsonResponse(w, out, http.StatusOK)
}

// handleSetSkillActivation records the caller's personal on/off choice for a
// visible skill (shared ones included).
func (s *Server) handleSetSkillActivation(w http.ResponseWriter, r *http.Request) {
	sk, ok := s.skillForRequest(w, r, false)
	if !ok {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	userID, _ := userIDFromContext(r)
	if err := s.Store.SetSkillActivationForUser(userID, sk.ID, req.Enabled); err != nil {
		skillErrorResponse(w, r, err, "Failed to update skill activation")
		return
	}
	jsonResponse(w, map[string]any{"success": true, "active": req.Enabled}, http.StatusOK)
}

// handleCreateSkill inserts a skill owned by the caller (shared when
// requested — any user may share their own skills).
func (s *Server) handleCreateSkill(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	var req skillRequest
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	agentID, ok := s.validateSkillAgent(w, userID, req.AgentID, req.Shared)
	if !ok {
		return
	}
	skill, err := s.Store.CreateSkill(&store.Skill{
		OwnerID:      userID,
		AgentID:      agentID,
		Shared:       req.Shared,
		Name:         req.Name,
		Description:  req.Description,
		Instructions: req.Instructions,
		AllowedTools: req.AllowedTools,
		Enabled:      req.Enabled,
	})
	if err != nil {
		skillErrorResponse(w, r, err, "Failed to create skill")
		return
	}
	auditLog(r, "skill.create", skill.ID, "name", skill.Name, "shared", skill.Shared)
	jsonResponse(w, skill, http.StatusCreated)
}

// handleUpdateSkill edits a skill the caller may manage (own, or admin over
// shared).
func (s *Server) handleUpdateSkill(w http.ResponseWriter, r *http.Request) {
	existing, ok := s.skillForRequest(w, r, true)
	if !ok {
		return
	}
	var req skillRequest
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if existing.AgentID != "" && req.Shared {
		errorResponse(w, "A private (per-agent) skill cannot be shared", http.StatusBadRequest)
		return
	}
	skill, err := s.Store.UpdateSkill(existing.ID, &store.Skill{
		Shared:       req.Shared,
		Name:         req.Name,
		Description:  req.Description,
		Instructions: req.Instructions,
		AllowedTools: req.AllowedTools,
		Enabled:      req.Enabled,
	})
	if err != nil {
		skillErrorResponse(w, r, err, "Failed to update skill")
		return
	}
	auditLog(r, "skill.update", existing.ID, "name", skill.Name, "shared", skill.Shared)
	jsonResponse(w, skill, http.StatusOK)
}

// handleDeleteSkill removes a skill the caller may manage.
func (s *Server) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	existing, ok := s.skillForRequest(w, r, true)
	if !ok {
		return
	}
	if err := s.Store.DeleteSkill(existing.ID); err != nil {
		skillErrorResponse(w, r, err, "Failed to delete skill")
		return
	}
	auditLog(r, "skill.delete", existing.ID)
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

// ---- load_skill tool (stream side) ----

// loadSkillToolInputSchema is the JSON Schema for the load_skill tool.
const loadSkillToolInputSchema = `{
  "type": "object",
  "properties": {
    "name": {
      "type": "string",
      "description": "The name of the skill to load, exactly as listed in the Skills section"
    },
    "path": {
      "type": "string",
      "description": "Optional bundled resource file of the skill (e.g. 'templates/email.md'); omit to load the skill instructions"
    },
    "label": {
      "type": "string",
      "description": "Optional short user-visible summary of what you are doing and why, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."
    }
  },
  "required": ["name"]
}`

// buildLoadSkillToolDefinition returns the tool that loads a skill's full
// instructions on demand (progressive disclosure).
func buildLoadSkillToolDefinition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "load_skill",
		Description: "Load the detailed instructions of a skill by name, or one of its bundled resource files with path. Use it when the current task matches one of the available skills before attempting the task.",
		InputSchema: loadSkillToolInputSchema,
	}
}

// buildSkillsPrompt returns the system prompt section advertising the
// available skills. Only names and descriptions go into the prompt; the full
// instructions are fetched via load_skill when a task matches.
func buildSkillsPrompt(skills []store.Skill) string {
	var out strings.Builder
	out.WriteString("\n\n### Skills\nYou can load a skill's detailed instructions with the load_skill tool when a task matches. Available skills:\n")
	for _, sk := range skills {
		line := "- " + sk.Name + ": " + sk.Description
		if len(sk.AllowedTools) > 0 {
			line += " (tools: " + strings.Join(sk.AllowedTools, ", ") + ")"
		}
		out.WriteString(line + "\n")
	}
	return out.String()
}

// buildSkillsPromptWithResources is buildSkillsPrompt plus, per skill that
// bundles resource files, a line naming them so the model knows what it can
// load via load_skill's path parameter.
func (s *Server) buildSkillsPromptWithResources(skills []store.Skill) string {
	var out strings.Builder
	out.WriteString(buildSkillsPrompt(skills))
	for _, sk := range skills {
		files, err := s.Store.ListSkillFiles(sk.ID)
		if err != nil || len(files) == 0 {
			continue
		}
		paths := make([]string, 0, len(files))
		for _, f := range files {
			paths = append(paths, f.Path)
		}
		out.WriteString(fmt.Sprintf("- %s resources (load_skill path): %s\n", sk.Name, strings.Join(paths, ", ")))
	}
	return out.String()
}

// execLoadSkillTool resolves one skill by name for the run's user;
// unknown, invisible (not own/shared) or effectively deactivated skills
// yield a soft "not found" tool output so the model can course-correct.
// In an agent run (agentID != "") the allowlist is hard: only the agent's
// private skills and its assigned panel skills load — a private skill of
// another agent never loads here, even for the same owner. General chats
// (agentID == "") keep the panel behavior.
func (s *Server) execLoadSkillTool(userID, agentID string, input json.RawMessage) (string, error) {
	var params struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid load_skill params: %w", err)
	}
	name := strings.TrimSpace(params.Name)
	var skill *store.Skill
	var err error
	if agentID != "" {
		ag, agErr := s.Store.GetAgentForStream(agentID, userID)
		if agErr != nil {
			return "Skill not found.", nil
		}
		skill, err = s.Store.GetSkillByNameForAgent(userID, agentID, name)
		if err != nil {
			return "Skill not found.", nil
		}
		allowed := skill.AgentID == agentID ||
			(skill.AgentID == "" && slices.Contains(ag.Skills, skill.ID))
		if !allowed {
			return "Skill not found.", nil
		}
	} else {
		skill, err = s.Store.GetSkillByNameForUser(userID, name)
		if err != nil {
			return "Skill not found.", nil
		}
	}
	active, aerr := s.Store.SkillActiveForUser(userID, skill)
	if aerr != nil || !active {
		return "Skill not found.", nil
	}
	// Optional path: return one bundled resource file instead of the
	// instructions themselves.
	if strings.TrimSpace(params.Path) != "" {
		content, ferr := s.Store.GetSkillFileContent(skill.ID, params.Path)
		if ferr != nil {
			return fmt.Sprintf("Skill resource not found: %s. Load the skill without a path to see its instructions; resources are listed in the Skills section.", params.Path), nil
		}
		return ai.TruncateText(content, skillInstructionsBudgetChars), nil
	}
	return ai.TruncateText(skill.Instructions, skillInstructionsBudgetChars), nil
}

// ---- Skill bundled resource files (owner, or admin over shared) ----

func (s *Server) handleListSkillFiles(w http.ResponseWriter, r *http.Request) {
	existing, ok := s.skillForRequest(w, r, true)
	if !ok {
		return
	}
	id := existing.ID
	files, err := s.Store.ListSkillFiles(id)
	if err != nil {
		internalError(w, r, "Failed to list skill files", err)
		return
	}
	if files == nil {
		files = []store.SkillFile{}
	}
	jsonResponse(w, files, http.StatusOK)
}

func (s *Server) handleUpsertSkillFile(w http.ResponseWriter, r *http.Request) {
	existing, ok := s.skillForRequest(w, r, true)
	if !ok {
		return
	}
	id := existing.ID
	if _, err := s.Store.GetSkillByID(id); err != nil {
		errorResponse(w, "Skill not found", http.StatusNotFound)
		return
	}
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	file, err := s.Store.UpsertSkillFile(id, req.Path, req.Content)
	if err != nil {
		skillErrorResponse(w, r, err, "Failed to save skill file")
		return
	}
	auditLog(r, "skill_file.upsert", file.ID, "skill", id, "path", file.Path)
	jsonResponse(w, file, http.StatusOK)
}

func (s *Server) handleDeleteSkillFile(w http.ResponseWriter, r *http.Request) {
	existing, ok := s.skillForRequest(w, r, true)
	if !ok {
		return
	}
	id := existing.ID
	fileID := r.PathValue("fileId")
	files, err := s.Store.ListSkillFiles(id)
	if err != nil {
		internalError(w, r, "Failed to load skill files", err)
		return
	}
	found := false
	for _, f := range files {
		if f.ID == fileID {
			found = true
			break
		}
	}
	if !found {
		errorResponse(w, "Skill file not found", http.StatusNotFound)
		return
	}
	if err := s.Store.DeleteSkillFile(fileID); err != nil {
		skillErrorResponse(w, r, err, "Failed to delete skill file")
		return
	}
	auditLog(r, "skill_file.delete", fileID, "skill", id)
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

// ---- SKILL.md import ----

type skillFrontmatter struct {
	Name         string    `yaml:"name"`
	Description  string    `yaml:"description"`
	AllowedTools flexTools `yaml:"allowed-tools"`
	Enabled      *bool     `yaml:"enabled"`
}

// flexTools accepts both a space-separated string and a YAML list.
type flexTools []string

func (f *flexTools) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.SequenceNode {
		var list []string
		if err := value.Decode(&list); err != nil {
			return err
		}
		*f = list
		return nil
	}
	var single string
	if err := value.Decode(&single); err != nil {
		return err
	}
	*f = strings.Fields(single)
	return nil
}

// parseSkillMarkdown splits a SKILL.md document into frontmatter and body.
func parseSkillMarkdown(content string) (skillFrontmatter, string, error) {
	content = strings.TrimLeft(content, "\ufeff \t\r\n")
	if !strings.HasPrefix(content, "---") {
		return skillFrontmatter{}, "", fmt.Errorf("missing frontmatter")
	}
	rest := strings.TrimPrefix(content, "---")
	rest = strings.TrimPrefix(rest, "\r\n")
	rest = strings.TrimPrefix(rest, "\n")
	before, after, ok := strings.Cut(rest, "\n---")
	if !ok {
		return skillFrontmatter{}, "", fmt.Errorf("unterminated frontmatter")
	}
	fmText := before
	body := after
	body = strings.TrimPrefix(body, "\r\n")
	body = strings.TrimPrefix(body, "\n")
	var fm skillFrontmatter
	if err := yaml.Unmarshal([]byte(fmText), &fm); err != nil {
		return fm, "", fmt.Errorf("invalid frontmatter: %w", err)
	}
	fm.Name = strings.TrimSpace(fm.Name)
	fm.Description = strings.TrimSpace(fm.Description)
	if fm.Name == "" {
		return fm, "", fmt.Errorf("frontmatter name is required")
	}
	return fm, strings.TrimSpace(body), nil
}

// handleImportSkill creates a skill from a SKILL.md document
// (frontmatter name/description/allowed-tools + instruction body), owned by
// the caller and shared when requested.
func (s *Server) handleImportSkill(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Content string `json:"content"`
		Shared  bool   `json:"shared"`
		AgentID string `json:"agentId"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	fm, instructions, err := parseSkillMarkdown(req.Content)
	if err != nil {
		errorResponse(w, "Invalid SKILL.md: "+err.Error(), http.StatusBadRequest)
		return
	}
	if instructions == "" {
		errorResponse(w, "Invalid SKILL.md: empty instructions body", http.StatusBadRequest)
		return
	}
	userID, _ := userIDFromContext(r)
	agentID, ok := s.validateSkillAgent(w, userID, req.AgentID, req.Shared)
	if !ok {
		return
	}
	s.createImportedSkill(w, r, fm, instructions, userID, req.Shared, agentID)
}

// persistImportedSkill creates the skill record for a parsed SKILL.md.
func (s *Server) persistImportedSkill(fm skillFrontmatter, instructions string, ownerID string, shared bool, agentID string) (*store.Skill, error) {
	enabled := true
	if fm.Enabled != nil {
		enabled = *fm.Enabled
	}
	return s.Store.CreateSkill(&store.Skill{
		OwnerID:      ownerID,
		AgentID:      agentID,
		Shared:       shared,
		Name:         fm.Name,
		Description:  fm.Description,
		Instructions: instructions,
		AllowedTools: []string(fm.AllowedTools),
		Enabled:      enabled,
	})
}

// createImportedSkill persists a parsed SKILL.md document.
func (s *Server) createImportedSkill(w http.ResponseWriter, r *http.Request, fm skillFrontmatter, instructions string, ownerID string, shared bool, agentID string) {
	skill, err := s.persistImportedSkill(fm, instructions, ownerID, shared, agentID)
	if err != nil {
		skillErrorResponse(w, r, err, "Failed to import skill")
		return
	}
	auditLog(r, "skill.import", skill.ID, "name", skill.Name)
	jsonResponse(w, skill, http.StatusCreated)
}

// handleImportSkillURL fetches a SKILL.md document from an http(s) URL
// (through the same SSRF-safe client as fetch_url) and imports it as the
// caller's skill.
func (s *Server) handleImportSkillURL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL     string `json:"url"`
		Shared  bool   `json:"shared"`
		AgentID string `json:"agentId"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	target, err := validateFetchURL(req.URL)
	if err != nil {
		errorResponse(w, "Blocked URL: "+err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), fetchURLTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		errorResponse(w, "Invalid URL", http.StatusBadRequest)
		return
	}
	httpReq.Header.Set("User-Agent", "Mozilla/5.0 (compatible; KeryxBot/1.0; skill-import)")
	resp, err := fetchHTTPClient().Do(httpReq)
	if err != nil {
		errorResponse(w, "Failed to fetch URL: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errorResponse(w, fmt.Sprintf("Fetch failed with HTTP %d", resp.StatusCode), http.StatusBadGateway)
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512_001))
	if err != nil {
		internalError(w, r, "Failed to read fetched skill", err)
		return
	}
	if len(body) > 512_000 {
		errorResponse(w, "SKILL.md too large (max 512000 bytes)", http.StatusRequestEntityTooLarge)
		return
	}
	fm, instructions, perr := parseSkillMarkdown(string(body))
	if perr != nil {
		errorResponse(w, "Invalid SKILL.md: "+perr.Error(), http.StatusBadRequest)
		return
	}
	if instructions == "" {
		errorResponse(w, "Invalid SKILL.md: empty instructions body", http.StatusBadRequest)
		return
	}
	userID, _ := userIDFromContext(r)
	agentID, ok := s.validateSkillAgent(w, userID, req.AgentID, req.Shared)
	if !ok {
		return
	}
	s.createImportedSkill(w, r, fm, instructions, userID, req.Shared, agentID)
}

// ---- Folder-shaped skill bundle import ----
//
// A bundle is a whole skill directory (e.g. feynman/ containing SKILL.md
// plus references/, templates/, commands/, …). It arrives either as:
//
//   - a .zip archive (multipart field "bundle"; the skill folder may be at
//     the zip root or inside a single top-level folder), or
//   - JSON {"content": "<SKILL.md>", "files": [{"path", "content"}, …]}
//     (what a browser directory picker or a script sends; paths may carry
//     the top folder prefix, which is stripped).
//
// SKILL.md becomes the skill (frontmatter + instructions body); every other
// text file becomes a bundled skill file loadable via load_skill's path.

const (
	skillBundleMaxBytes     = 10 << 20 // total uncompressed bundle size
	skillBundleMaxFiles     = 100      // bundled resource files per skill
	skillBundleMaxFileBytes = 1_000_000
)

// skillBundleFile is one text file of an imported bundle.
type skillBundleFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// normalizeSkillBundle resolves the SKILL.md inside a bundle, strips the
// skill-root prefix from the remaining files, and validates the bundle.
func normalizeSkillBundle(entries []skillBundleFile) (skillFrontmatter, string, []skillBundleFile, error) {
	if len(entries) > skillBundleMaxFiles+1 {
		return skillFrontmatter{}, "", nil, fmt.Errorf("bundle has too many files (max %d)", skillBundleMaxFiles+1)
	}
	type cleaned struct {
		path    string
		content string
	}
	seen := map[string]bool{}
	list := make([]cleaned, 0, len(entries))
	total := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Path, "/") || strings.HasPrefix(e.Path, "__MACOSX/") {
			continue
		}
		path, err := store.CleanSkillFilePath(e.Path)
		if err != nil {
			return skillFrontmatter{}, "", nil, fmt.Errorf("invalid file path %q", e.Path)
		}
		if path == ".DS_Store" || strings.HasSuffix(path, "/.DS_Store") {
			continue
		}
		if seen[path] {
			return skillFrontmatter{}, "", nil, fmt.Errorf("duplicate file %q", path)
		}
		seen[path] = true
		if !utf8.ValidString(e.Content) {
			return skillFrontmatter{}, "", nil, fmt.Errorf("file %q is not valid UTF-8 text", path)
		}
		total += len(e.Content)
		if total > skillBundleMaxBytes {
			return skillFrontmatter{}, "", nil, fmt.Errorf("bundle exceeds %d bytes uncompressed", skillBundleMaxBytes)
		}
		list = append(list, cleaned{path: path, content: e.Content})
	}

	// The skill root is the directory of the shallowest SKILL.md.
	skillPath, root := "", ""
	depth := -1
	for _, e := range list {
		if e.path != "SKILL.md" && !strings.HasSuffix(e.path, "/SKILL.md") {
			continue
		}
		if d := strings.Count(e.path, "/"); depth < 0 || d < depth {
			depth = d
			skillPath = e.path
			root = strings.TrimSuffix(e.path, "SKILL.md")
		}
	}
	if skillPath == "" {
		return skillFrontmatter{}, "", nil, fmt.Errorf("bundle must contain a SKILL.md file")
	}

	var skillContent string
	files := make([]skillBundleFile, 0, len(list))
	for _, e := range list {
		if e.path == skillPath {
			skillContent = e.content
			continue
		}
		if root != "" && !strings.HasPrefix(e.path, root) {
			return skillFrontmatter{}, "", nil, fmt.Errorf("file %q is outside the skill folder %q", e.path, strings.TrimSuffix(root, "/"))
		}
		rel := strings.TrimPrefix(e.path, root)
		if len(e.content) > skillBundleMaxFileBytes {
			return skillFrontmatter{}, "", nil, fmt.Errorf("file %q exceeds %d bytes", rel, skillBundleMaxFileBytes)
		}
		files = append(files, skillBundleFile{Path: rel, Content: e.content})
	}
	if len(files) > skillBundleMaxFiles {
		return skillFrontmatter{}, "", nil, fmt.Errorf("bundle has too many files (max %d)", skillBundleMaxFiles)
	}
	slices.SortFunc(files, func(a, b skillBundleFile) int { return strings.Compare(a.Path, b.Path) })

	fm, instructions, err := parseSkillMarkdown(skillContent)
	if err != nil {
		return skillFrontmatter{}, "", nil, fmt.Errorf("invalid SKILL.md: %w", err)
	}
	if instructions == "" {
		return skillFrontmatter{}, "", nil, fmt.Errorf("invalid SKILL.md: empty instructions body")
	}
	return fm, instructions, files, nil
}

// readSkillBundleZip expands a .zip bundle into text entries.
func readSkillBundleZip(data []byte) ([]skillBundleFile, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("invalid zip bundle: %w", err)
	}
	entries := make([]skillBundleFile, 0, len(zr.File))
	total := uint64(0)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") {
			continue
		}
		total += f.UncompressedSize64
		if total > skillBundleMaxBytes {
			return nil, fmt.Errorf("bundle exceeds %d bytes uncompressed", skillBundleMaxBytes)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("cannot read %q in zip: %w", f.Name, err)
		}
		content, err := io.ReadAll(io.LimitReader(rc, skillBundleMaxFileBytes+1))
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("cannot read %q in zip: %w", f.Name, err)
		}
		if len(content) > skillBundleMaxFileBytes {
			return nil, fmt.Errorf("file %q exceeds %d bytes", f.Name, skillBundleMaxFileBytes)
		}
		entries = append(entries, skillBundleFile{Path: f.Name, Content: string(content)})
	}
	return entries, nil
}

// readSkillBundleZipPart extracts the zip payload from a multipart request,
// plus the optional text field "agentId" binding the skill to an agent.
func readSkillBundleZipPart(w http.ResponseWriter, r *http.Request) ([]byte, string, bool) {
	agentID := ""
	r.Body = http.MaxBytesReader(w, r.Body, skillBundleMaxBytes+(1<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		errorResponse(w, "Invalid multipart bundle", http.StatusBadRequest)
		return nil, "", false
	}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			errorResponse(w, "Invalid multipart bundle", http.StatusBadRequest)
			return nil, "", false
		}
		name := part.FormName()
		if name == "agentId" {
			data, _ := io.ReadAll(io.LimitReader(part, 128))
			_ = part.Close()
			agentID = strings.TrimSpace(string(data))
			continue
		}
		if name != "bundle" && name != "file" && name != "files" {
			_ = part.Close()
			continue
		}
		data, err := io.ReadAll(io.LimitReader(part, skillBundleMaxBytes+1))
		_ = part.Close()
		if err != nil {
			errorResponse(w, "Failed to read bundle", http.StatusBadRequest)
			return nil, "", false
		}
		if len(data) > skillBundleMaxBytes {
			errorResponse(w, "Bundle too large", http.StatusBadRequest)
			return nil, "", false
		}
		return data, agentID, true
	}
	errorResponse(w, "Missing zip bundle file (field \"bundle\")", http.StatusBadRequest)
	return nil, "", false
}

// handleImportSkillBundle imports a folder-shaped skill: SKILL.md plus
// its bundled resource files, in one request (zip upload or JSON file list),
// owned by the caller.
func (s *Server) handleImportSkillBundle(w http.ResponseWriter, r *http.Request) {
	var entries []skillBundleFile
	shared := false
	agentID := ""
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		var data []byte
		var ok bool
		data, agentID, ok = readSkillBundleZipPart(w, r)
		if !ok {
			return
		}
		var err error
		entries, err = readSkillBundleZip(data)
		if err != nil {
			errorResponse(w, "Invalid skill bundle: "+err.Error(), http.StatusBadRequest)
			return
		}
	} else {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, skillBundleMaxBytes))
		if err != nil {
			errorResponse(w, "Invalid request body", http.StatusBadRequest)
			return
		}
		var req struct {
			Content string            `json:"content"`
			Shared  bool              `json:"shared"`
			AgentID string            `json:"agentId"`
			Files   []skillBundleFile `json:"files"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			errorResponse(w, "Invalid request body", http.StatusBadRequest)
			return
		}
		shared = req.Shared
		agentID = req.AgentID
		entries = req.Files
		if strings.TrimSpace(req.Content) != "" {
			hasSkillMD := false
			for _, e := range entries {
				if p, err := store.CleanSkillFilePath(e.Path); err == nil && (p == "SKILL.md" || strings.HasSuffix(p, "/SKILL.md")) {
					hasSkillMD = true
					break
				}
			}
			if !hasSkillMD {
				entries = append(entries, skillBundleFile{Path: "SKILL.md", Content: req.Content})
			}
		}
	}

	fm, instructions, files, err := normalizeSkillBundle(entries)
	if err != nil {
		errorResponse(w, "Invalid skill bundle: "+err.Error(), http.StatusBadRequest)
		return
	}
	userID, _ := userIDFromContext(r)
	agentID, ok := s.validateSkillAgent(w, userID, agentID, shared)
	if !ok {
		return
	}
	skill, err := s.persistImportedSkill(fm, instructions, userID, shared, agentID)
	if err != nil {
		skillErrorResponse(w, r, err, "Failed to import skill bundle")
		return
	}
	for _, f := range files {
		if _, err := s.Store.UpsertSkillFile(skill.ID, f.Path, f.Content); err != nil {
			// Roll back so a rejected bundle leaves no half-imported skill.
			if derr := s.Store.DeleteSkill(skill.ID); derr != nil {
				slog.Warn("skill bundle import: rollback delete failed", "skill", skill.ID, "err", derr)
			}
			if errors.Is(err, store.ErrInvalid) {
				errorResponse(w, fmt.Sprintf("Invalid bundled file %q", f.Path), http.StatusBadRequest)
				return
			}
			internalError(w, r, "Failed to import skill bundle", err)
			return
		}
	}
	auditLog(r, "skill.import", skill.ID, "name", skill.Name, "files", len(files))
	jsonResponse(w, skill, http.StatusCreated)
}
