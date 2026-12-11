package api

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// Agent bundle resolution: an agent's Tools/Skills/Knowledge fields shape the
// chat run. The helpers here are kept pure (or store-lookup-thin) so they can
// be unit-tested without a provider.

// Headers used when injecting preloaded skill instructions into the prompt.
const (
	skillHeaderBound  = "Skill"                  // bound to the agent (### Skill: <name>)
	skillHeaderPinned = "Skill (user-requested)" // pinned for this run by the client
)

// knowledgeBudgetChars caps the total characters of agent knowledge injected
// into the prompt: a quarter of the default context budget.
const knowledgeBudgetChars = ai.DefaultContextBudgetChars / 4

// agentToolAllowed reports whether a tool may be registered given the agent's
// Tools whitelist. An empty whitelist means "agent defaults", i.e. every
// agent-selectable tool keeps its current behavior. Project tools,
// load_skill and create_bot are not whitelist-selectable: load_skill is
// gated by the agent allowlist and create_bot by agent identity.
func agentToolAllowed(tool string, agentTools []string) bool {
	if len(agentTools) == 0 {
		return true
	}
	return slices.Contains(agentTools, tool)
}

// skillInstructionsBudgetChars caps preloaded skill instructions per run
// (an eighth of the default context budget): bound/pinned skills are
// injected verbatim, so without a cap a few long skills could crowd out
// the conversation itself.
const skillInstructionsBudgetChars = ai.DefaultContextBudgetChars / 8

// renderSkillSections renders preloaded skill instructions as prompt
// sections, one per skill: "\n\n### <header>: <name>\n<instructions>".
// The last skill that crosses the budget is truncated with a marker and
// the remaining ones are dropped.
func renderSkillSections(skills []store.Skill, header string) string {
	var b strings.Builder
	remaining := skillInstructionsBudgetChars
	for _, sk := range skills {
		if remaining <= 0 {
			break
		}
		section := fmt.Sprintf("\n\n### %s: %s\n%s", header, sk.Name, sk.Instructions)
		if len(section) > remaining {
			section = ai.TruncateText(section, remaining)
		}
		b.WriteString(section)
		remaining -= len(section)
	}
	return b.String()
}

// agentAllowedSkills is the single resolver for an agent run: the agent's
// own private skills first (they shadow same-named panel skills), then its
// assigned panel skills (Agent.Skills holds skill IDs, so renames cannot
// break bindings), all effectively active for the user.
// Unknown/invisible/deactivated entries are skipped. This set gates
// preload, discovery, load_skill and pinned skills alike.
func (s *Server) agentAllowedSkills(userID string, ag *store.Agent) []store.Skill {
	var out []store.Skill
	seenNames := make(map[string]bool)
	if privates, err := s.Store.ListSkillsForAgent(ag.ID); err == nil {
		for _, sk := range privates {
			active, aerr := s.Store.SkillActiveForUser(userID, &sk)
			if aerr != nil || !active {
				continue
			}
			out = append(out, sk)
			seenNames[sk.Name] = true
		}
	}
	for _, sk := range s.resolveAgentSkillsByID(userID, ag.Skills) {
		if seenNames[sk.Name] {
			continue
		}
		out = append(out, sk)
		seenNames[sk.Name] = true
	}
	// Space grants: panel skills granted to the agent's space join the
	// allowlist unless the agent opted out or explicitly assigned them
	// (explicit assignment above wins over an opt-out).
	assigned := make(map[string]bool, len(ag.Skills))
	for _, id := range ag.Skills {
		assigned[id] = true
	}
	if ag.SpaceID != "" {
		optouts := map[string]bool{}
		if outs, oerr := s.Store.ListAgentSkillOptouts(userID, ag.ID); oerr == nil {
			for _, oid := range outs {
				optouts[oid] = true
			}
		}
		if grants, gerr := s.Store.ListSpaceSkillIDs(userID, ag.SpaceID); gerr == nil {
			for _, sk := range s.resolveAgentSkillsByID(userID, grants) {
				if seenNames[sk.Name] || optouts[sk.ID] || assigned[sk.ID] {
					continue
				}
				out = append(out, sk)
				seenNames[sk.Name] = true
			}
		}
	}
	return out
}

// resolveAgentSkillsByID resolves assigned panel skill IDs to skills
// effectively active for the user, in order. Only panel skills resolve
// (own or shared): an ID pointing at an agent-bound skill never loads
// through assignment. Unknown IDs are skipped.
func (s *Server) resolveAgentSkillsByID(userID string, ids []string) []store.Skill {
	var out []store.Skill
	for _, id := range ids {
		sk, err := s.Store.GetSkillByID(id)
		if err != nil || sk.AgentID != "" {
			continue
		}
		if sk.OwnerID != userID && !sk.Shared {
			continue
		}
		active, aerr := s.Store.SkillActiveForUser(userID, sk)
		if aerr != nil || !active {
			continue
		}
		out = append(out, *sk)
	}
	return out
}

// resolveAgentSkills resolves skill names to skills effectively active for
// the user, in order. Unknown, invisible or user-deactivated names are
// skipped (a deleted skill never breaks a run). Panel skills only —
// agent-bound skills never resolve here.
func (s *Server) resolveAgentSkills(userID string, names []string) []store.Skill {
	var out []store.Skill
	for _, name := range names {
		sk, err := s.Store.GetSkillByNameForUser(userID, name)
		if err != nil {
			continue
		}
		active, aerr := s.Store.SkillActiveForUser(userID, sk)
		if aerr != nil || !active {
			continue
		}
		out = append(out, *sk)
	}
	return out
}

// knowledgeFile is one text-ish knowledge attachment ready for prompt
// injection.
type knowledgeFile struct {
	Filename  string
	MediaType string
	Text      string
}

// formatFileBlock renders a knowledge file as a labeled block for prompts.
// Mirrors ai.formatFileBlock (unexported there).
func formatFileBlock(filename, mediaType, text string) string {
	return fmt.Sprintf("<file name=%q media=%s>\n%s\n</file>", filename, mediaType, text)
}

// capKnowledgeFiles keeps a prefix of files whose combined text fits budget
// chars; the first file that does not fit ends the section (everything after
// it is dropped). ponytail: whole-file granularity — a slightly larger
// per-file truncation scheme is not worth it until real agents hit the cap.
func capKnowledgeFiles(files []knowledgeFile, budget int) []knowledgeFile {
	used := 0
	for i, f := range files {
		if used+len(f.Text) > budget {
			return files[:i]
		}
		used += len(f.Text)
	}
	return files
}

// buildKnowledgeSection renders the "### Knowledge" prompt section.
func buildKnowledgeSection(files []knowledgeFile) string {
	if len(files) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n---\n\n### Knowledge\nReference documents attached to the agent:\n")
	for _, f := range files {
		b.WriteString("\n" + formatFileBlock(f.Filename, f.MediaType, f.Text) + "\n")
	}
	return b.String()
}

// loadAgentKnowledge resolves an agent's knowledge attachment ids into text
// blocks, owner-scoped to ownerID. Policy: knowledge files are owned by the
// user who uploaded them, so only the owner's runs carry usable knowledge. Markdown conversions (ai.MarkdownAttachmentBudget
// chars) are preferred; text media types fall back to raw bytes; binaries are
// skipped. Callers cap the injected section at knowledgeBudgetChars and
// expose the overflow through search_knowledge.
func (s *Server) loadAgentKnowledge(ids []string, ownerID string) []knowledgeFile {
	var files []knowledgeFile
	for _, id := range ids {
		info, data, err := s.Store.GetAttachmentData(id, ownerID)
		if err != nil {
			continue
		}
		var text, media string
		if md, err := s.Store.GetAttachmentMarkdown(id, ownerID, ai.MarkdownAttachmentBudget*utf8.UTFMax); err == nil && md != "" {
			text, media = ai.TruncateText(md, ai.MarkdownAttachmentBudget), "text/markdown"
		} else if len(data) > 0 && ai.IsTextMedia(info.MediaType) {
			text, media = string(data), info.MediaType
		}
		if text == "" {
			continue // binary (or unreadable): skipped
		}
		files = append(files, knowledgeFile{Filename: info.Filename, MediaType: media, Text: text})
	}
	return files
}

// knowledgeOverflowsPrompt reports whether the corpus exceeds what the
// prompt section injects, i.e. whether search_knowledge is worth offering.
func knowledgeOverflowsPrompt(files []knowledgeFile) bool {
	total := 0
	for _, f := range files {
		total += len(f.Text)
	}
	return total > knowledgeBudgetChars
}

// renderTaskPrompt substitutes the automation task prompt's {date} and {time}
// placeholders with the server-local now (2006-01-02 / 15:04).
func renderTaskPrompt(prompt string, now time.Time) string {
	prompt = strings.ReplaceAll(prompt, "{date}", now.Format("2006-01-02"))
	prompt = strings.ReplaceAll(prompt, "{time}", now.Format("15:04"))
	return prompt
}

// maxPinnedSkills bounds how many skills a client may pin per stream request.
const maxPinnedSkills = 5
