package api

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"keryx-server/internal/store"
)

// Agent creation defaults + portable agent packages.
// Defaults (per user): panel skills (by ID), routine templates and a
// model pin applied to every newly created agent (HTTP create, create_bot
// tool, team setup creates). Packages export/import a whole agent
// (profile + private skills with files + automations, routines paused on
// import) as JSON, modeled on OpenMausBot share packages.

const agentPackageFormat = "keryx-agent-package/v1"

type agentPackageFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type agentPackageSkill struct {
	Name         string             `json:"name"`
	Description  string             `json:"description"`
	Instructions string             `json:"instructions"`
	AllowedTools []string           `json:"allowedTools,omitempty"`
	Enabled      bool               `json:"enabled"`
	Files        []agentPackageFile `json:"files,omitempty"`
}

type agentPackageAutomation struct {
	Name             string `json:"name"`
	TaskPrompt       string `json:"taskPrompt"`
	Schedule         string `json:"schedule"`
	Checks           string `json:"checks,omitempty"`
	Overlap          string `json:"overlap,omitempty"`
	TimeoutMinutes   int    `json:"timeoutMinutes,omitempty"`
	SameConversation bool   `json:"sameConversation,omitempty"`
	Enabled          bool   `json:"enabled"`
}

type agentPackage struct {
	Format        string                   `json:"format"`
	Agent         store.Agent              `json:"agent"`
	SkillIDs      []string                 `json:"skillIds,omitempty"`
	PrivateSkills []agentPackageSkill      `json:"privateSkills,omitempty"`
	Automations   []agentPackageAutomation `json:"automations,omitempty"`
}

// applyAgentDefaults applies the owner's creation defaults to a freshly
// created agent: default panel skill assignments (union), model pin when
// unset, and routine templates (created, then enabled ones seeded).
// Best-effort: failures are logged, the agent creation itself stands.
func (s *Server) applyAgentDefaults(ownerID string, ag *store.Agent) *store.Agent {
	def, err := s.Store.GetAgentDefaults(ownerID)
	if err != nil || def == nil {
		return ag
	}
	current := ag
	// Union assigned panel skills with defaults (panel-visible only).
	if len(def.SkillIDs) > 0 || def.ModelID != "" {
		allowed := s.resolveAgentSkillsByID(ownerID, def.SkillIDs)
		merged := append([]string{}, ag.Skills...)
		seen := map[string]bool{}
		for _, id := range merged {
			seen[id] = true
		}
		for _, sk := range allowed {
			if !seen[sk.ID] {
				merged = append(merged, sk.ID)
				seen[sk.ID] = true
			}
		}
		updated, uerr := s.Store.UpdateAgent(ag.ID, func(cur *store.Agent) (*store.Agent, error) {
			next := *cur
			next.Skills = merged
			if next.ModelID == "" && def.ModelID != "" {
				next.ModelID = def.ModelID
			}
			return &next, nil
		})
		if uerr == nil && updated != nil {
			current = updated
		} else if uerr != nil {
			slog.Warn("agent defaults: skills/model apply failed", "agent", ag.ID, "err", uerr)
		}
	}
	for _, tmpl := range def.Routines {
		if strings.TrimSpace(tmpl.Instructions) == "" {
			continue
		}
		auto, cerr := s.Store.CreateAutomation(&store.Automation{
			AgentID:    ag.ID,
			Name:       tmpl.Name,
			TaskPrompt: tmpl.Instructions,
			Schedule:   tmpl.Schedule,
			Checks:     tmpl.Checks,
		}, ownerID)
		if cerr != nil {
			slog.Warn("agent defaults: routine template failed", "agent", ag.ID, "err", cerr)
			continue
		}
		if tmpl.Enabled {
			s.seedAutomationNextRun(*auto)
		} else {
			off := *auto
			off.Enabled = false
			if _, uerr := s.Store.UpdateAutomation(auto.ID, ownerID, &off); uerr != nil {
				slog.Warn("agent defaults: failed to pause routine template", "agent", ag.ID, "automation", auto.ID, "err", uerr)
			}
		}
	}
	return current
}

func (s *Server) handleGetAgentDefaults(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	def, err := s.Store.GetAgentDefaults(userID)
	if err != nil || def == nil {
		jsonResponse(w, &store.AgentDefaults{OwnerID: userID}, http.StatusOK)
		return
	}
	jsonResponse(w, def, http.StatusOK)
}

func (s *Server) handleSetAgentDefaults(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	var req store.AgentDefaults
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if len(req.Routines) > 100 {
		errorResponse(w, "Too many routine templates (max 100)", http.StatusBadRequest)
		return
	}
	for _, tmpl := range req.Routines {
		if strings.TrimSpace(tmpl.Instructions) == "" || len(tmpl.Instructions) > 20000 || len(tmpl.Name) > 80 {
			errorResponse(w, "Invalid routine template (name max 80, instructions 1-20000)", http.StatusBadRequest)
			return
		}
		if _, err := store.ParseSchedule(tmpl.Schedule); err != nil {
			errorResponse(w, "Invalid routine schedule: "+tmpl.Schedule, http.StatusBadRequest)
			return
		}
	}
	saved, err := s.Store.SetAgentDefaults(userID, &req)
	if err != nil {
		internalError(w, r, "Failed to save agent defaults", err)
		return
	}
	jsonResponse(w, saved, http.StatusOK)
}

func (s *Server) handleExportAgentPackage(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	id := r.PathValue("id")
	record, err := s.Store.GetAgentRecord(id)
	if err != nil {
		errorResponse(w, "Agent not found", http.StatusNotFound)
		return
	}
	if !canManageAgent(&store.AgentRecordView{ID: record.Id, OwnerID: record.GetString("owner")}, userID) {
		errorResponse(w, "Agent not found", http.StatusNotFound)
		return
	}
	// Load via ListAllAgents so archived agents export too.
	var ag *store.Agent
	if all, lerr := s.Store.ListAllAgents(userID); lerr == nil {
		for i := range all {
			if all[i].ID == id {
				ag = &all[i]
			}
		}
	}
	if ag == nil {
		errorResponse(w, "Agent not found", http.StatusNotFound)
		return
	}
	pkg := agentPackage{Format: agentPackageFormat, Agent: *ag, SkillIDs: ag.Skills}
	if privates, perr := s.Store.ListSkillsForAgent(ag.ID); perr == nil {
		for _, sk := range privates {
			pk := agentPackageSkill{
				Name: sk.Name, Description: sk.Description, Instructions: sk.Instructions,
				AllowedTools: sk.AllowedTools, Enabled: sk.Enabled,
			}
			if files, ferr := s.Store.ListSkillFiles(sk.ID); ferr == nil {
				for _, f := range files {
					pk.Files = append(pk.Files, agentPackageFile{Path: f.Path, Content: f.Content})
				}
			}
			pkg.PrivateSkills = append(pkg.PrivateSkills, pk)
		}
	}
	if autos, aerr := s.Store.ListAutomations(userID); aerr == nil {
		for _, auto := range autos {
			if auto.AgentID != ag.ID {
				continue
			}
			pkg.Automations = append(pkg.Automations, agentPackageAutomation{
				Name: auto.Name, TaskPrompt: auto.TaskPrompt, Schedule: auto.Schedule,
				Checks: auto.Checks, Overlap: auto.Overlap, TimeoutMinutes: auto.TimeoutMinutes,
				SameConversation: auto.SameConversation, Enabled: auto.Enabled,
			})
		}
	}
	jsonResponse(w, pkg, http.StatusOK)
}

func (s *Server) handleImportAgentPackage(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	var req struct {
		Package agentPackage `json:"package"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	pkg := req.Package
	if pkg.Format != "" && pkg.Format != agentPackageFormat {
		errorResponse(w, "Unsupported package format", http.StatusBadRequest)
		return
	}
	src := pkg.Agent
	if strings.TrimSpace(src.Name) == "" || strings.TrimSpace(src.SystemPrompt) == "" {
		errorResponse(w, "Invalid package (agent name and system prompt required)", http.StatusBadRequest)
		return
	}
	src.IsPrincipal = false
	src.Archived = false
	src.ID = ""
	// Name collisions (same user importing their own export) get a suffix,
	// mirroring OpenMausBot's takeImportName behavior.
	if existing, lerr := s.Store.ListAllAgents(userID); lerr == nil {
		taken := map[string]bool{}
		for _, a := range existing {
			taken[a.Name] = true
		}
		base := src.Name
		for i := 2; taken[src.Name] && i < 100; i++ {
			src.Name = base + " (" + strconv.Itoa(i) + ")"
		}
		if taken[src.Name] {
			src.Name = base + " (imported)"
		}
	}
	created, err := s.Store.CreateAgent(&src, userID)
	if err != nil {
		agentErrorResponse(w, err, "Failed to import agent package")
		return
	}
	created = s.applyAgentDefaults(userID, created)
	// Panel assignments from the package: keep only panel skills visible now.
	if len(pkg.SkillIDs) > 0 {
		allowed := s.resolveAgentSkillsByID(userID, pkg.SkillIDs)
		ids := []string{}
		for _, sk := range allowed {
			ids = append(ids, sk.ID)
		}
		if len(ids) > 0 {
			if updated, uerr := s.Store.UpdateAgent(created.ID, func(cur *store.Agent) (*store.Agent, error) {
				next := *cur
				next.Skills = ids
				return &next, nil
			}); uerr == nil && updated != nil {
				created = updated
			}
		}
	}
	for _, pk := range pkg.PrivateSkills {
		sk, serr := s.Store.CreateSkill(&store.Skill{
			OwnerID: userID, AgentID: created.ID, Name: pk.Name, Description: pk.Description,
			Instructions: pk.Instructions, AllowedTools: pk.AllowedTools, Enabled: pk.Enabled,
		})
		if serr != nil {
			slog.Warn("agent package: private skill import failed", "agent", created.ID, "skill", pk.Name, "err", serr)
			continue
		}
		for _, f := range pk.Files {
			if _, ferr := s.Store.UpsertSkillFile(sk.ID, f.Path, f.Content); ferr != nil {
				slog.Warn("agent package: skill file import failed", "agent", created.ID, "skill", pk.Name, "file", f.Path, "err", ferr)
			}
		}
	}
	// Routines arrive paused (share-package policy), user enables them.
	for _, pa := range pkg.Automations {
		auto, aerr := s.Store.CreateAutomation(&store.Automation{
			AgentID: created.ID, Name: pa.Name, TaskPrompt: pa.TaskPrompt, Schedule: pa.Schedule,
			Checks: pa.Checks, Overlap: pa.Overlap, TimeoutMinutes: pa.TimeoutMinutes,
			SameConversation: pa.SameConversation,
		}, userID)
		if aerr != nil {
			slog.Warn("agent package: automation import failed", "agent", created.ID, "err", aerr)
			continue
		}
		off := *auto
		off.Enabled = false
		if _, uerr := s.Store.UpdateAutomation(auto.ID, userID, &off); uerr != nil {
			slog.Warn("agent package: failed to pause imported automation", "agent", created.ID, "automation", auto.ID, "err", uerr)
		}
	}
	auditLog(r, "agent.package_import", created.ID, "owner", userID)
	jsonResponse(w, s.agentResponse(created, userID), http.StatusCreated)
}
