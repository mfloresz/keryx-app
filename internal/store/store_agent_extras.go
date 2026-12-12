package store

import (
	"encoding/json"
	"fmt"
	"strings"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// ---- Agent activity log (memory_log tool) ----

// AgentLogEntry is one line of an agent's activity log (memory_log tool).
type AgentLogEntry struct {
	ID        string `json:"id"`
	OwnerID   string `json:"ownerId,omitempty"`
	AgentID   string `json:"agentId"`
	Text      string `json:"text"`
	CreatedAt string `json:"createdAt,omitempty"`
}

func (s *Store) ensureAgentLogsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(AgentLogsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(AgentLogsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "agent_id", Max: 80})
	c.Fields.Add(&core.TextField{Name: "body", Max: maxLongTextChars})
	addSystemDateFields(c)
	c.AddIndex("idx_agent_logs_owner_agent", false, "owner, agent_id", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// AppendAgentLog adds a line to the agent's activity log.
func (s *Store) AppendAgentLog(ownerID, agentID, text string) (*AgentLogEntry, error) {
	text = strings.TrimSpace(text)
	if ownerID == "" || agentID == "" || text == "" || len(text) > 4000 {
		return nil, ErrInvalid
	}
	collection, err := s.App.FindCollectionByNameOrId(AgentLogsCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("owner", ownerID)
	record.Set("agent_id", agentID)
	record.Set("body", text)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return &AgentLogEntry{ID: record.Id, OwnerID: ownerID, AgentID: agentID, Text: text, CreatedAt: record.GetString("created")}, nil
}

// ListAgentLogs returns the agent's activity log, newest first, capped at limit.
func (s *Store) ListAgentLogs(ownerID, agentID string, limit int) ([]AgentLogEntry, error) {
	if limit <= 0 {
		limit = 20
	}
	records, err := s.App.FindRecordsByFilter(AgentLogsCollection,
		"owner = {:o} && agent_id = {:a}", "-created", limit, 0,
		dbx.Params{"o": ownerID, "a": agentID})
	if err != nil {
		return nil, err
	}
	out := make([]AgentLogEntry, 0, len(records))
	for _, r := range records {
		out = append(out, AgentLogEntry{
			ID: r.Id, OwnerID: ownerID, AgentID: agentID,
			Text: r.GetString("body"), CreatedAt: r.GetString("created"),
		})
	}
	return out, nil
}

// ---- Agent creation defaults (templates applied to new agents) ----

// AutomationTemplate is one routine template in the creation defaults.
type AutomationTemplate struct {
	Name         string `json:"name"`
	Instructions string `json:"instructions"`
	Schedule     string `json:"schedule"`
	Checks       string `json:"checks,omitempty"`
	Enabled      bool   `json:"enabled"`
}

// AgentDefaults are the per-user templates applied when a new agent is
// created (panel skills assigned by ID, routines created for it, model).
type AgentDefaults struct {
	OwnerID  string               `json:"ownerId,omitempty"`
	SkillIDs []string             `json:"skillIds,omitempty"`
	Routines []AutomationTemplate `json:"routines,omitempty"`
	ModelID  string               `json:"modelId,omitempty"`
}

func (s *Store) ensureAgentDefaultsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(AgentDefaultsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(AgentDefaultsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.JSONField{Name: "skill_ids"})
	c.Fields.Add(&core.JSONField{Name: "routines"})
	c.Fields.Add(&core.TextField{Name: "model_id", Max: 160})
	addSystemDateFields(c)
	c.AddIndex("idx_agent_defaults_owner_unique", true, "owner", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// GetAgentDefaults returns the owner's agent defaults, or ErrNotFound.
func (s *Store) GetAgentDefaults(ownerID string) (*AgentDefaults, error) {
	record, err := s.App.FindFirstRecordByFilter(AgentDefaultsCollection, "owner = {:o}", dbx.Params{"o": ownerID})
	if err != nil {
		return nil, ErrNotFound
	}
	def := &AgentDefaults{OwnerID: ownerID, ModelID: record.GetString("model_id")}
	def.SkillIDs = recordStringSlice(record, "skill_ids")
	if raw := record.GetString("routines"); raw != "" && !isEmptyJSONValue(raw) {
		if err := json.Unmarshal([]byte(raw), &def.Routines); err != nil {
			return nil, fmt.Errorf("decode agent routines: %w", err)
		}
	}
	return def, nil
}

// SetAgentDefaults creates or replaces the owner's agent defaults.
func (s *Store) SetAgentDefaults(ownerID string, def *AgentDefaults) (*AgentDefaults, error) {
	if ownerID == "" {
		return nil, ErrInvalid
	}
	if len(def.SkillIDs) > 50 || len(def.Routines) > 100 {
		return nil, ErrInvalid
	}
	routinesJSON, err := json.Marshal(def.Routines)
	if err != nil {
		return nil, fmt.Errorf("encode agent routines: %w", err)
	}
	record, err := s.App.FindFirstRecordByFilter(AgentDefaultsCollection, "owner = {:o}", dbx.Params{"o": ownerID})
	if err != nil {
		collection, cerr := s.App.FindCollectionByNameOrId(AgentDefaultsCollection)
		if cerr != nil {
			return nil, cerr
		}
		record = core.NewRecord(collection)
		record.Set("owner", ownerID)
	}
	record.Set("skill_ids", jsonFieldString(def.SkillIDs))
	record.Set("routines", string(routinesJSON))
	record.Set("model_id", def.ModelID)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return s.GetAgentDefaults(ownerID)
}

// ---- Skill space grants + per-agent opt-outs ----

func (s *Store) ensureSkillGrantsCollections(users *core.Collection) error {
	if _, err := s.ensureSimpleOwnerCollection(SkillSpaceGrantsCollection, users, []core.Field{
		&core.TextField{Name: "skill_id", Max: 30},
		&core.TextField{Name: "space_id", Max: 30},
	}); err != nil {
		return err
	}
	_, err := s.ensureSimpleOwnerCollection(AgentSkillOptoutsCollection, users, []core.Field{
		&core.TextField{Name: "agent_id", Max: 80},
		&core.TextField{Name: "skill_id", Max: 30},
	})
	return err
}

func (s *Store) ensureSimpleOwnerCollection(name string, users *core.Collection, fields []core.Field) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(name); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(name)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	for _, f := range fields {
		c.Fields.Add(f)
	}
	addSystemDateFields(c)
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// GrantSkillToSpace makes a panel skill available to every agent in a
// space (unless the agent opted out). Idempotent.
func (s *Store) GrantSkillToSpace(ownerID, skillID, spaceID string) error {
	if ownerID == "" || skillID == "" || spaceID == "" {
		return ErrInvalid
	}
	if _, err := s.App.FindFirstRecordByFilter(SkillSpaceGrantsCollection,
		"owner = {:o} && skill_id = {:s} && space_id = {:sp}",
		dbx.Params{"o": ownerID, "s": skillID, "sp": spaceID}); err == nil {
		return nil
	}
	collection, err := s.App.FindCollectionByNameOrId(SkillSpaceGrantsCollection)
	if err != nil {
		return err
	}
	record := core.NewRecord(collection)
	record.Set("owner", ownerID)
	record.Set("skill_id", skillID)
	record.Set("space_id", spaceID)
	return s.App.Save(record)
}

// RevokeSkillFromSpace deletes the grant of skillID to spaceID for ownerID.
func (s *Store) RevokeSkillFromSpace(ownerID, skillID, spaceID string) error {
	record, err := s.App.FindFirstRecordByFilter(SkillSpaceGrantsCollection,
		"owner = {:o} && skill_id = {:s} && space_id = {:sp}",
		dbx.Params{"o": ownerID, "s": skillID, "sp": spaceID})
	if err != nil {
		return ErrNotFound
	}
	return s.App.Delete(record)
}

// ListSpaceSkillIDs returns panel skill IDs granted to a space.
func (s *Store) ListSpaceSkillIDs(ownerID, spaceID string) ([]string, error) {
	records, err := s.App.FindRecordsByFilter(SkillSpaceGrantsCollection,
		"owner = {:o} && space_id = {:sp}", "", 500, 0,
		dbx.Params{"o": ownerID, "sp": spaceID})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(records))
	for _, r := range records {
		out = append(out, r.GetString("skill_id"))
	}
	return out, nil
}

// OptOutAgentSkill records that an agent does not want a space-granted
// skill (explicit assignment by ID still wins over the opt-out).
func (s *Store) OptOutAgentSkill(ownerID, agentID, skillID string) error {
	if _, err := s.App.FindFirstRecordByFilter(AgentSkillOptoutsCollection,
		"owner = {:o} && agent_id = {:a} && skill_id = {:s}",
		dbx.Params{"o": ownerID, "a": agentID, "s": skillID}); err == nil {
		return nil
	}
	collection, err := s.App.FindCollectionByNameOrId(AgentSkillOptoutsCollection)
	if err != nil {
		return err
	}
	record := core.NewRecord(collection)
	record.Set("owner", ownerID)
	record.Set("agent_id", agentID)
	record.Set("skill_id", skillID)
	return s.App.Save(record)
}

// OptInAgentSkill clears an agent's opt-out for a space-granted skill.
func (s *Store) OptInAgentSkill(ownerID, agentID, skillID string) error {
	record, err := s.App.FindFirstRecordByFilter(AgentSkillOptoutsCollection,
		"owner = {:o} && agent_id = {:a} && skill_id = {:s}",
		dbx.Params{"o": ownerID, "a": agentID, "s": skillID})
	if err != nil {
		return ErrNotFound
	}
	return s.App.Delete(record)
}

// ListAgentSkillOptouts returns the skill IDs an agent opted out of.
func (s *Store) ListAgentSkillOptouts(ownerID, agentID string) ([]string, error) {
	records, err := s.App.FindRecordsByFilter(AgentSkillOptoutsCollection,
		"owner = {:o} && agent_id = {:a}", "", 500, 0,
		dbx.Params{"o": ownerID, "a": agentID})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(records))
	for _, r := range records {
		out = append(out, r.GetString("skill_id"))
	}
	return out, nil
}
