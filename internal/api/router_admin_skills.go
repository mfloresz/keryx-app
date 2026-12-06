package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"gopkg.in/yaml.v3"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// skillRequest is the create/update body for admin skill routes.
type skillRequest struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Instructions string   `json:"instructions"`
	AllowedTools []string `json:"allowedTools"`
	Enabled      bool     `json:"enabled"`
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
}

// handleListSkills returns the enabled skills for authenticated users (names
// and descriptions only), so clients can offer pinning.
func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	skills, err := s.Store.ListEnabledSkills()
	if err != nil {
		internalError(w, r, "Failed to list skills", err)
		return
	}
	out := make([]skillSummary, 0, len(skills))
	for _, sk := range skills {
		out = append(out, skillSummary{ID: sk.ID, Name: sk.Name, Description: sk.Description, AllowedTools: sk.AllowedTools})
	}
	jsonResponse(w, out, http.StatusOK)
}

// handleAdminListSkills returns every skill (enabled and disabled).
func (s *Server) handleAdminListSkills(w http.ResponseWriter, r *http.Request) {
	skills, err := s.Store.ListSkills()
	if err != nil {
		internalError(w, r, "Failed to list skills", err)
		return
	}
	if skills == nil {
		skills = []store.Skill{}
	}
	jsonResponse(w, skills, http.StatusOK)
}

// handleAdminCreateSkill inserts a skill.
func (s *Server) handleAdminCreateSkill(w http.ResponseWriter, r *http.Request) {
	var req skillRequest
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	skill, err := s.Store.CreateSkill(&store.Skill{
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
	auditLog(r, "skill.create", skill.ID, "name", skill.Name)
	jsonResponse(w, skill, http.StatusCreated)
}

// handleAdminUpdateSkill edits an existing skill.
func (s *Server) handleAdminUpdateSkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req skillRequest
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	skill, err := s.Store.UpdateSkill(id, &store.Skill{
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
	auditLog(r, "skill.update", id, "name", skill.Name)
	jsonResponse(w, skill, http.StatusOK)
}

// handleAdminDeleteSkill removes a skill.
func (s *Server) handleAdminDeleteSkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteSkill(id); err != nil {
		skillErrorResponse(w, r, err, "Failed to delete skill")
		return
	}
	auditLog(r, "skill.delete", id)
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

// execLoadSkillTool resolves one skill by name; unknown or disabled skills
// yield a soft "not found" tool output so the model can course-correct.
func (s *Server) execLoadSkillTool(input json.RawMessage) (string, error) {
	var params struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid load_skill params: %w", err)
	}
	skill, err := s.Store.GetSkillByName(strings.TrimSpace(params.Name))
	if err != nil || !skill.Enabled {
		return "Skill not found.", nil
	}
	// Optional path: return one bundled resource file instead of the
	// instructions themselves.
	if strings.TrimSpace(params.Path) != "" {
		content, ferr := s.Store.GetSkillFileContent(skill.Name, params.Path)
		if ferr != nil {
			return fmt.Sprintf("Skill resource not found: %s. Load the skill without a path to see its instructions; resources are listed in the Skills section.", params.Path), nil
		}
		return ai.TruncateText(content, skillInstructionsBudgetChars), nil
	}
	return ai.TruncateText(skill.Instructions, skillInstructionsBudgetChars), nil
}

// ---- Skill bundled resource files (admin) ----

func (s *Server) handleAdminListSkillFiles(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.Store.GetSkillByID(id); err != nil {
		errorResponse(w, "Skill not found", http.StatusNotFound)
		return
	}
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

func (s *Server) handleAdminUpsertSkillFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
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

func (s *Server) handleAdminDeleteSkillFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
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
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return skillFrontmatter{}, "", fmt.Errorf("unterminated frontmatter")
	}
	fmText := rest[:end]
	body := rest[end+len("\n---"):]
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

// handleAdminImportSkill creates a skill from a SKILL.md document
// (frontmatter name/description/allowed-tools + instruction body).
func (s *Server) handleAdminImportSkill(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Content string `json:"content"`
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
	s.createImportedSkill(w, r, fm, instructions)
}

// createImportedSkill persists a parsed SKILL.md document.
func (s *Server) createImportedSkill(w http.ResponseWriter, r *http.Request, fm skillFrontmatter, instructions string) {
	enabled := true
	if fm.Enabled != nil {
		enabled = *fm.Enabled
	}
	skill, err := s.Store.CreateSkill(&store.Skill{
		Name:         fm.Name,
		Description:  fm.Description,
		Instructions: instructions,
		AllowedTools: []string(fm.AllowedTools),
		Enabled:      enabled,
	})
	if err != nil {
		skillErrorResponse(w, r, err, "Failed to import skill")
		return
	}
	auditLog(r, "skill.import", skill.ID, "name", skill.Name)
	jsonResponse(w, skill, http.StatusCreated)
}

// handleAdminImportSkillURL fetches a SKILL.md document from an http(s) URL
// (through the same SSRF-safe client as fetch_url) and imports it.
func (s *Server) handleAdminImportSkillURL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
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
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512_000))
	if err != nil {
		internalError(w, r, "Failed to read fetched skill", err)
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
	s.createImportedSkill(w, r, fm, instructions)
}
