package store

import (
	"encoding/json"
	"strings"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"keryx-server/internal/config"
)

// AgentSource describes where an effective agent comes from.
type AgentSource string

const (
	AgentSourceBuiltin      AgentSource = "builtin"
	AgentSourceOverride     AgentSource = "override"
	AgentSourceGlobalCustom AgentSource = "global_custom"
	AgentSourceUserCustom   AgentSource = "user_custom"
)

// Agent is an effective agent (merged view of catalog + DB).
type Agent struct {
	ID             string      `json:"id"`
	BuiltinID      string      `json:"builtinId,omitempty"`
	OwnerID        string      `json:"ownerId,omitempty"`
	Name           string      `json:"name"`
	Description    string      `json:"description,omitempty"`
	Icon           string      `json:"icon,omitempty"`
	SystemPrompt   string      `json:"systemPrompt"`
	Source         AgentSource `json:"source"`
	Tools          []string    `json:"tools,omitempty"`     // subset of {"web_search","fetch_url","update_artifact","delegate"}
	Skills         []string    `json:"skills,omitempty"`    // skill names whose instructions are preloaded
	Knowledge      []string    `json:"knowledge,omitempty"` // attachment ids (owner-scoped)
	StarterPrompts []string    `json:"starterPrompts,omitempty"`
	// ModelID pins a model preset id or full public model ID ("provider/model")
	// for runs of this agent; empty = use the chat's preset/model.
	ModelID string `json:"modelId,omitempty"`
	// Temperature is the sampling temperature (nil = provider default).
	Temperature *float64 `json:"temperature,omitempty"`
	// MaxSteps caps the model→tool loop iterations (0 = unlimited for
	// agent/task runs; an explicit positive value caps them).
	MaxSteps int `json:"maxSteps,omitempty"`
	// ApprovalMode: "ask" (default), "auto" (writes auto-approved,
	// destructive MCP tools excluded) or "never" (nothing asks).
	ApprovalMode string `json:"approvalMode,omitempty"`
	// SpaceID optionally scopes a user_custom agent to a personal space.
	SpaceID   string `json:"spaceId,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

const maxAgentsPerUser = 50

// Agent tool names allowed in Agent.Tools.
const (
	AgentToolWebSearch      = "web_search"
	AgentToolFetchURL       = "fetch_url"
	AgentToolUpdateArtifact = "update_artifact"
	AgentToolDelegate       = "delegate"
)

// Bundle limits enforced on every agent create/update.
const (
	maxAgentTools      = 4
	maxAgentSkills     = 10
	maxAgentSkillLen   = 100
	maxAgentKnowledge  = 20
	maxAgentStarters   = 4
	maxAgentStarterLen = 200
)

var agentAllowedTools = map[string]bool{
	AgentToolWebSearch:      true,
	AgentToolFetchURL:       true,
	AgentToolUpdateArtifact: true,
	AgentToolDelegate:       true,
}

// validateAgentBundles validates the JSON bundle fields in place (dedup, trim
// starter prompts) and returns ErrInvalid on any violation.
func validateAgentBundles(ag *Agent) error {
	ag.Tools = dedupStrings(ag.Tools)
	if len(ag.Tools) > maxAgentTools {
		return ErrInvalid
	}
	for _, t := range ag.Tools {
		if !agentAllowedTools[t] {
			return ErrInvalid
		}
	}
	ag.Skills = dedupStrings(ag.Skills)
	if len(ag.Skills) > maxAgentSkills {
		return ErrInvalid
	}
	for _, s := range ag.Skills {
		if s == "" || len(s) > maxAgentSkillLen {
			return ErrInvalid
		}
	}
	if len(ag.Knowledge) > maxAgentKnowledge {
		return ErrInvalid
	}
	starters := make([]string, 0, len(ag.StarterPrompts))
	for _, sp := range ag.StarterPrompts {
		sp = strings.TrimSpace(sp)
		if sp == "" {
			continue
		}
		if len(sp) > maxAgentStarterLen {
			return ErrInvalid
		}
		starters = append(starters, sp)
	}
	if len(starters) > maxAgentStarters {
		return ErrInvalid
	}
	ag.StarterPrompts = starters
	return nil
}

// validateAgentGeneration checks the generation knobs: temperature within
// the usual sampling range, steps within a sane cap, model id length.
func validateAgentGeneration(ag *Agent) error {
	if len(ag.ModelID) > 160 {
		return ErrInvalid
	}
	if ag.Temperature != nil && (*ag.Temperature < 0 || *ag.Temperature > 2) {
		return ErrInvalid
	}
	if ag.MaxSteps < 0 || ag.MaxSteps > 64 {
		return ErrInvalid
	}
	switch ag.ApprovalMode {
	case "", "ask", "auto", "never":
	default:
		return ErrInvalid
	}
	return nil
}

// dedupStrings removes duplicates keeping first-occurrence order.
func dedupStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

// recordStringSlice decodes a JSON string-list column; absent/null columns
// decode to nil (builtin catalog agents carry empty bundles).
func recordStringSlice(r *core.Record, key string) []string {
	raw := r.GetString(key)
	if isEmptyJSONValue(raw) {
		return nil
	}
	var out []string
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}

// jsonFieldString encodes a string list for a JSON column; empty lists store
// as "" (PocketBase normalizes to null).
func jsonFieldString(v []string) string {
	if len(v) == 0 {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func agentFromRecord(r *core.Record) *Agent {
	ag := &Agent{
		ID:             r.Id,
		BuiltinID:      r.GetString("builtin_id"),
		OwnerID:        r.GetString("owner"),
		Name:           r.GetString("name"),
		Description:    r.GetString("description"),
		Icon:           r.GetString("icon"),
		SystemPrompt:   r.GetString("system_prompt"),
		Tools:          recordStringSlice(r, "tools"),
		Skills:         recordStringSlice(r, "skills"),
		Knowledge:      recordStringSlice(r, "knowledge"),
		StarterPrompts: recordStringSlice(r, "starter_prompts"),
		ModelID:        r.GetString("model_id"),
		MaxSteps:       int(r.GetFloat("max_steps")),
		ApprovalMode:   r.GetString("approval_mode"),
		SpaceID:        r.GetString("space_id"),
		CreatedAt:      r.GetString("created"),
		UpdatedAt:      r.GetString("updated"),
	}
	// Temperature 0 is a valid explicit value, so distinguish "unset"
	// (null column) from a stored 0 via the raw record value.
	if v := r.Get("temperature"); v != nil {
		t := r.GetFloat("temperature")
		ag.Temperature = &t
	}
	return ag
}

// setGenerationFields writes model_id/temperature/max_steps onto a record.
func setGenerationFields(record *core.Record, ag *Agent) {
	record.Set("model_id", ag.ModelID)
	if ag.Temperature != nil {
		record.Set("temperature", *ag.Temperature)
	} else {
		record.Set("temperature", nil)
	}
	record.Set("max_steps", ag.MaxSteps)
	record.Set("approval_mode", ag.ApprovalMode)
	record.Set("space_id", ag.SpaceID)
}

func (s *Store) findAgentRecord(filter string, params dbx.Params) (*core.Record, error) {
	return s.App.FindFirstRecordByFilter(AgentsCollection, filter, params)
}

// ListEffectiveAgents returns the merged agent list visible to userID:
// embedded catalog (with global overrides applied), global customs, and the
// user's private agents. Admins additionally see who owns what via OwnerID.
func (s *Store) ListEffectiveAgents(userID string, isAdmin bool) ([]Agent, error) {
	byKey := make(map[string]*Agent)

	// 1. Embedded catalog as baseline.
	for _, ba := range config.DefaultAgents {
		byKey[ba.ID] = &Agent{
			ID:           ba.ID,
			BuiltinID:    ba.ID,
			Name:         ba.Name,
			Description:  ba.Description,
			Icon:         ba.Icon,
			SystemPrompt: ba.SystemPrompt,
			Source:       AgentSourceBuiltin,
		}
	}

	// 2. Global records override the catalog or add global customs.
	globals, err := s.App.FindRecordsByFilter(
		AgentsCollection,
		"owner = null || owner = ''",
		"-created",
		500, 0,
		nil,
	)
	if err != nil {
		return nil, err
	}
	for _, r := range globals {
		ag := agentFromRecord(r)
		if ag.BuiltinID != "" {
			ag.ID = ag.BuiltinID
			ag.Source = AgentSourceOverride
		} else {
			ag.Source = AgentSourceGlobalCustom
		}
		byKey[ag.ID] = ag
	}

	// 3. The user's private agents.
	if userID != "" {
		mine, err := s.App.FindRecordsByFilter(
			AgentsCollection,
			"owner = {:owner}",
			"-created",
			500, 0,
			dbx.Params{"owner": userID},
		)
		if err != nil {
			return nil, err
		}
		for _, r := range mine {
			ag := agentFromRecord(r)
			ag.Source = AgentSourceUserCustom
			byKey["user:"+ag.ID] = ag
		}
	}

	out := make([]Agent, 0, len(byKey))
	for _, ag := range byKey {
		out = append(out, *ag)
	}
	return out, nil
}

// GetAgentForStream resolves an agent by ID for a given user, validating
// visibility (global records by record ID or builtin_id, private by record ID).
func (s *Store) GetAgentForStream(agentID, userID string) (*Agent, error) {
	// Direct record hit (global or owned).
	record, err := s.findAgentRecord(
		"id = {:id} && (owner = null || owner = '' || owner = {:owner})",
		dbx.Params{"id": agentID, "owner": userID},
	)
	if err == nil {
		ag := agentFromRecord(record)
		if ag.BuiltinID != "" {
			ag.ID = ag.BuiltinID
			ag.Source = AgentSourceOverride
		} else if ag.OwnerID != "" {
			ag.Source = AgentSourceUserCustom
		} else {
			ag.Source = AgentSourceGlobalCustom
		}
		return ag, nil
	}

	// Builtin catalog hit (possibly with a global override).
	for _, ba := range config.DefaultAgents {
		if ba.ID != agentID {
			continue
		}
		ag := &Agent{
			ID:           ba.ID,
			BuiltinID:    ba.ID,
			Name:         ba.Name,
			Description:  ba.Description,
			Icon:         ba.Icon,
			SystemPrompt: ba.SystemPrompt,
			Source:       AgentSourceBuiltin,
		}
		if ov, ovErr := s.findAgentRecord(
			"builtin_id = {:bid} && (owner = null || owner = '')",
			dbx.Params{"bid": agentID},
		); ovErr == nil {
			ovAg := agentFromRecord(ov)
			ag.Name = ovAg.Name
			ag.Description = ovAg.Description
			ag.Icon = ovAg.Icon
			ag.SystemPrompt = ovAg.SystemPrompt
			ag.Tools = ovAg.Tools
			ag.Skills = ovAg.Skills
			ag.Knowledge = ovAg.Knowledge
			ag.StarterPrompts = ovAg.StarterPrompts
			ag.ModelID = ovAg.ModelID
			ag.Temperature = ovAg.Temperature
			ag.MaxSteps = ovAg.MaxSteps
			ag.ApprovalMode = ovAg.ApprovalMode
			ag.SpaceID = ovAg.SpaceID
			ag.Source = AgentSourceOverride
		}
		return ag, nil
	}
	return nil, ErrNotFound
}

// CreateAgent inserts a new agent record. ownerID empty = global (admin only,
// enforced by callers). builtinID non-empty creates a catalog override.
func (s *Store) CreateAgent(ag *Agent, ownerID, builtinID string) (*Agent, error) {
	if len(ag.Name) == 0 || len(ag.Name) > 80 {
		return nil, ErrInvalid
	}
	if len(ag.SystemPrompt) == 0 || len(ag.SystemPrompt) > 10000 {
		return nil, ErrInvalid
	}
	if len(ag.Description) > 300 || len(ag.Icon) > 40 || len(builtinID) > 80 {
		return nil, ErrInvalid
	}
	if err := validateAgentBundles(ag); err != nil {
		return nil, err
	}
	if err := validateAgentGeneration(ag); err != nil {
		return nil, err
	}

	if ownerID != "" {
		count, err := s.App.CountRecords(AgentsCollection, dbx.NewExp("owner = {:o}", dbx.Params{"o": ownerID}))
		if err != nil {
			return nil, err
		}
		if count >= maxAgentsPerUser {
			return nil, ErrLimitReached
		}
	}

	collection, err := s.App.FindCollectionByNameOrId(AgentsCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("builtin_id", builtinID)
	if ownerID != "" {
		record.Set("owner", ownerID)
	}
	record.Set("name", ag.Name)
	record.Set("description", ag.Description)
	record.Set("icon", ag.Icon)
	record.Set("system_prompt", ag.SystemPrompt)
	record.Set("tools", jsonFieldString(ag.Tools))
	record.Set("skills", jsonFieldString(ag.Skills))
	record.Set("knowledge", jsonFieldString(ag.Knowledge))
	record.Set("starter_prompts", jsonFieldString(ag.StarterPrompts))
	setGenerationFields(record, ag)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return agentFromRecord(record), nil
}

// UpdateAgent edits an existing record. Only the owner (or admin for globals)
// may update; authorization is enforced by callers, here we just locate and save.
func (s *Store) UpdateAgent(id string, mutate func(*Agent) (*Agent, error)) (*Agent, error) {
	record, err := s.App.FindRecordById(AgentsCollection, id)
	if err != nil {
		return nil, ErrNotFound
	}
	current := agentFromRecord(record)
	next, err := mutate(current)
	if err != nil {
		return nil, err
	}
	if len(next.Name) == 0 || len(next.Name) > 80 {
		return nil, ErrInvalid
	}
	if len(next.SystemPrompt) == 0 || len(next.SystemPrompt) > 10000 {
		return nil, ErrInvalid
	}
	if err := validateAgentBundles(next); err != nil {
		return nil, err
	}
	if err := validateAgentGeneration(next); err != nil {
		return nil, err
	}
	record.Set("name", next.Name)
	record.Set("description", next.Description)
	record.Set("icon", next.Icon)
	record.Set("system_prompt", next.SystemPrompt)
	record.Set("tools", jsonFieldString(next.Tools))
	record.Set("skills", jsonFieldString(next.Skills))
	record.Set("knowledge", jsonFieldString(next.Knowledge))
	record.Set("starter_prompts", jsonFieldString(next.StarterPrompts))
	setGenerationFields(record, next)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return agentFromRecord(record), nil
}

// DeleteAgent removes a record. Deleting a builtin override resets to catalog;
// deleting a custom removes it. Chats referencing it degrade gracefully.
func (s *Store) DeleteAgent(id string) error {
	record, err := s.App.FindRecordById(AgentsCollection, id)
	if err != nil {
		return ErrNotFound
	}
	return s.App.Delete(record)
}

// GetAgentRecord loads the raw record for authorization checks in handlers.
func (s *Store) GetAgentRecord(id string) (*core.Record, error) {
	return s.App.FindRecordById(AgentsCollection, id)
}

// DuplicateAgent copies a global agent (or catalog builtin) into a private
// copy owned by userID. The bundle (tools/skills/starters) and generation
// knobs travel with the copy; knowledge files do not, because they are
// owner-scoped to whoever uploaded them.
func (s *Store) DuplicateAgent(fromID, userID string) (*Agent, error) {
	src, err := s.GetAgentForStream(fromID, userID)
	if err != nil {
		return nil, err
	}
	var temp *float64
	if src.Temperature != nil {
		v := *src.Temperature
		temp = &v
	}
	return s.CreateAgent(&Agent{
		Name:           src.Name + " (copia)",
		Description:    src.Description,
		Icon:           src.Icon,
		SystemPrompt:   src.SystemPrompt,
		Tools:          src.Tools,
		Skills:         src.Skills,
		StarterPrompts: src.StarterPrompts,
		ModelID:        src.ModelID,
		Temperature:    temp,
		MaxSteps:       src.MaxSteps,
		ApprovalMode:   src.ApprovalMode,
	}, userID, "")
}
