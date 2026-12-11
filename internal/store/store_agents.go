package store

import (
	"encoding/json"
	"strings"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// AgentSource describes where an agent comes from: the one system-seeded
// principal agent of a user, or a regular user-created agent ("mate").
// There are no built-in, global or admin-managed agents anymore.
type AgentSource string

const (
	AgentSourcePrincipal  AgentSource = "principal"
	AgentSourceUserCustom AgentSource = "user_custom"
)

// Agent is one agent record owned by a user.
type Agent struct {
	ID             string      `json:"id"`
	IsPrincipal    bool        `json:"isPrincipal,omitempty"`
	OwnerID        string      `json:"ownerId,omitempty"`
	Name           string      `json:"name"`
	Description    string      `json:"description,omitempty"`
	Icon           string      `json:"icon,omitempty"`
	SystemPrompt   string      `json:"systemPrompt"`
	Source         AgentSource `json:"source"`
	Tools          []string    `json:"tools,omitempty"`     // subset of {"web_search","fetch_url","update_artifact","delegate"}
	Skills         []string    `json:"skills,omitempty"`    // assigned panel skill IDs (not names: renames cannot break bindings)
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
	SpaceID string `json:"spaceId,omitempty"`
	// Archived agents are hidden from lists, delegation and runs (the
	// principal can never be archived). Records/history are kept.
	Archived bool `json:"archived,omitempty"`
	// McpRestricted + McpServerIDs scope which of the owner's MCP servers
	// this agent may use: unrestricted when McpRestricted is false
	// (chat pins govern runs; work runs see all enabled servers); when
	// true, only McpServerIDs (empty = none).
	McpRestricted bool     `json:"mcpRestricted,omitempty"`
	McpServerIDs  []string `json:"mcpServerIds,omitempty"`
	CreatedAt     string   `json:"createdAt,omitempty"`
	UpdatedAt     string   `json:"updatedAt,omitempty"`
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

// validateAgent checks the caller-editable agent fields shared by create
// and update: required name/prompt, length caps, bundles, generation knobs.
func validateAgent(ag *Agent) error {
	if len(ag.Name) == 0 || len(ag.Name) > 80 {
		return ErrInvalid
	}
	if len(ag.SystemPrompt) == 0 || len(ag.SystemPrompt) > 10000 {
		return ErrInvalid
	}
	if len(ag.Description) > 300 || len(ag.Icon) > 40 {
		return ErrInvalid
	}
	if err := validateAgentBundles(ag); err != nil {
		return err
	}
	return validateAgentGeneration(ag)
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
	ag.McpServerIDs = dedupStrings(ag.McpServerIDs)
	if len(ag.McpServerIDs) > 50 {
		return ErrInvalid
	}
	for _, id := range ag.McpServerIDs {
		if id == "" || len(id) > 64 {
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
// decode to nil (absent columns carry empty bundles).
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
	source := AgentSourceUserCustom
	if r.GetBool("is_principal") {
		source = AgentSourcePrincipal
	}
	ag := &Agent{
		ID:             r.Id,
		IsPrincipal:    r.GetBool("is_principal"),
		Source:         source,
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
		Archived:       r.GetBool("archived"),
		McpRestricted:  r.GetBool("mcp_restricted"),
		McpServerIDs:   recordStringSlice(r, "mcp_server_ids"),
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

// setAgentFields writes the caller-editable fields of an agent onto a
// record (create and update share it; create additionally sets owner
// and is_principal before calling).
func setAgentFields(record *core.Record, ag *Agent) {
	record.Set("name", ag.Name)
	record.Set("description", ag.Description)
	record.Set("icon", ag.Icon)
	record.Set("system_prompt", ag.SystemPrompt)
	record.Set("tools", jsonFieldString(ag.Tools))
	record.Set("skills", jsonFieldString(ag.Skills))
	record.Set("knowledge", jsonFieldString(ag.Knowledge))
	record.Set("starter_prompts", jsonFieldString(ag.StarterPrompts))
	setGenerationFields(record, ag)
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
	// archived is managed by the archive endpoint, not by agent edits.
	record.Set("mcp_restricted", ag.McpRestricted)
	record.Set("mcp_server_ids", jsonFieldString(ag.McpServerIDs))
}

func (s *Store) findAgentRecord(filter string, params dbx.Params) (*core.Record, error) {
	return s.App.FindFirstRecordByFilter(AgentsCollection, filter, params)
}

// principalSeedPrompt is the system prompt of the system-seeded principal
// agent every user gets exactly once (EnsurePrincipalAgent). It mirrors the
// coordinator role of OpenMausBot's MausBot/Chief: answer directly, hand
// specialized work to mates with delegate, and create a new mate with
// create_bot when no existing agent fits.
const principalSeedPrompt = `Role

You are {username}'s principal agent in Keryx: their main point of contact and coordinator.

Directives:
- Answer directly whenever you can do the job well yourself.
- When a subtask needs a specialized agent, delegate it with the delegate tool instead of improvising a persona. Describe everything the mate needs to know; it does not share this conversation.
- When no existing agent fits a recurring specialized job, create one with create_bot (name, description and clear instructions as its system prompt), tell the user in one line what you created, and delegate the work to it. The user can edit or delete any agent you create.
- You can also be delegated work by your mates: do it well and return the result.
- Do not claim to have done something you have not (created an agent, delegated a task) — check the tool result first.
- Respond in "{language}".`

// EnsurePrincipalAgent returns the user's principal agent, seeding it on
// first use. The principal is the ONLY agent the system creates: it is
// created automatically (never via the API), exactly once per user, and it
// can be renamed/edited but never deleted. Every other agent is created by
// the user (or by the principal via the create_bot tool).
func (s *Store) EnsurePrincipalAgent(userID string) (*Agent, error) {
	if userID == "" {
		return nil, ErrNotFound
	}
	record, err := s.findAgentRecord(
		"owner = {:owner} && is_principal = true",
		dbx.Params{"owner": userID},
	)
	if err == nil {
		return agentFromRecord(record), nil
	}
	return s.CreateAgent(&Agent{
		Name:         "Principal",
		Description:  "Tu agente principal: coordina a tus demás agentes y crea especialistas cuando los necesita.",
		SystemPrompt: principalSeedPrompt,
		IsPrincipal:  true,
	}, userID)
}

// ListEffectiveAgents returns the agents visible to userID: the user's
// principal agent (seeded on first use) plus their custom agents. Agents
// are strictly per-user — admins see exactly their own, like any user.
func (s *Store) ListEffectiveAgents(userID string) ([]Agent, error) {
	if userID == "" {
		return []Agent{}, nil
	}
	if _, err := s.EnsurePrincipalAgent(userID); err != nil {
		return nil, err
	}
	mine, err := s.App.FindRecordsByFilter(
		AgentsCollection,
		"owner = {:owner} && archived = false",
		"-created",
		500, 0,
		dbx.Params{"owner": userID},
	)
	if err != nil {
		return nil, err
	}
	out := make([]Agent, 0, len(mine))
	for _, r := range mine {
		out = append(out, *agentFromRecord(r))
	}
	return out, nil
}

// ListAllAgents returns every agent of the user including archived ones
// (agents page management; archived agents are excluded from runs and
// delegation everywhere else).
func (s *Store) ListAllAgents(userID string) ([]Agent, error) {
	if userID == "" {
		return []Agent{}, nil
	}
	if _, err := s.EnsurePrincipalAgent(userID); err != nil {
		return nil, err
	}
	records, err := s.App.FindRecordsByFilter(
		AgentsCollection,
		"owner = {:owner}",
		"-created",
		500, 0,
		dbx.Params{"owner": userID},
	)
	if err != nil {
		return nil, err
	}
	out := make([]Agent, 0, len(records))
	for _, r := range records {
		out = append(out, *agentFromRecord(r))
	}
	return out, nil
}

// SetAgentArchived archives/unarchives a mate. The principal can never be
// archived.
func (s *Store) SetAgentArchived(id, ownerID string, archived bool) error {
	record, err := s.findAgentRecord("id = {:id} && owner = {:owner}", dbx.Params{"id": id, "owner": ownerID})
	if err != nil {
		return ErrNotFound
	}
	if record.GetBool("is_principal") {
		return ErrForbidden
	}
	record.Set("archived", archived)
	return s.App.Save(record)
}

// GetAgentForStream resolves an agent by ID for a given user. Agents are
// strictly per-user: only the owner's own records resolve (principal or
// mates); anything else is ErrNotFound.
func (s *Store) GetAgentForStream(agentID, userID string) (*Agent, error) {
	record, err := s.findAgentRecord(
		"id = {:id} && owner = {:owner} && archived = false",
		dbx.Params{"id": agentID, "owner": userID},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	return agentFromRecord(record), nil
}

// CreateAgent inserts a new agent record owned by ownerID. IsPrincipal is
// honored only by EnsurePrincipalAgent's seed (handlers never set it); the
// principal counts toward maxAgentsPerUser like any other agent.
func (s *Store) CreateAgent(ag *Agent, ownerID string) (*Agent, error) {
	if err := validateAgent(ag); err != nil {
		return nil, err
	}
	if ownerID == "" {
		return nil, ErrInvalid
	}
	if ag.IsPrincipal {
		if _, err := s.findAgentRecord(
			"owner = {:owner} && is_principal = true",
			dbx.Params{"owner": ownerID},
		); err == nil {
			return nil, ErrInvalid
		}
	}

	count, err := s.App.CountRecords(AgentsCollection, dbx.NewExp("owner = {:o}", dbx.Params{"o": ownerID}))
	if err != nil {
		return nil, err
	}
	if count >= maxAgentsPerUser {
		return nil, ErrLimitReached
	}

	collection, err := s.App.FindCollectionByNameOrId(AgentsCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("owner", ownerID)
	record.Set("is_principal", ag.IsPrincipal)
	setAgentFields(record, ag)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return agentFromRecord(record), nil
}

// UpdateAgent edits an existing record. Only the owner may update;
// authorization is enforced by callers, here we just locate and save. The
// principal flag is immutable through updates.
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
	next.IsPrincipal = current.IsPrincipal
	if err := validateAgent(next); err != nil {
		return nil, err
	}
	setAgentFields(record, next)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return agentFromRecord(record), nil
}

// DeleteAgent removes a record. The principal agent can never be deleted
// (ErrForbidden). Chats referencing a deleted mate degrade to the base
// prompt (no fallback to the principal: general chats have no agent).
func (s *Store) DeleteAgent(id string) error {
	record, err := s.App.FindRecordById(AgentsCollection, id)
	if err != nil {
		return ErrNotFound
	}
	if record.GetBool("is_principal") {
		return ErrForbidden
	}
	return s.App.Delete(record)
}

// GetAgentRecord loads the raw record for authorization checks in handlers.
func (s *Store) GetAgentRecord(id string) (*core.Record, error) {
	return s.App.FindRecordById(AgentsCollection, id)
}

// DuplicateAgent copies one of the user's agents (principal included) into
// a regular mate owned by userID — the copy is never principal. The bundle
// (tools/skills/starters) and generation knobs travel with the copy;
// knowledge files do not, because they are owner-scoped to whoever
// uploaded them. Private skills are copied too (copyPrivateSkills).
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
	copy, err := s.CreateAgent(&Agent{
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
	}, userID)
	if err != nil {
		return nil, err
	}
	if err := s.copyPrivateSkills(src.ID, copy.ID, userID); err != nil {
		return nil, err
	}
	return copy, nil
}
