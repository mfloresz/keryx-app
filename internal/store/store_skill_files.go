package store

import (
	"strings"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// Skill files: reference resources bundled with a skill (templates,
// examples, docs). The model reads them on demand through load_skill with a
// path, keeping the base prompt lean.

type SkillFile struct {
	ID      string `json:"id"`
	SkillID string `json:"skillId"`
	Path    string `json:"path"`
	Content string `json:"content,omitempty"`
}

func (s *Store) ensureSkillFilesCollection() (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(SkillFilesCollection); err == nil {
		return existing, nil
	}
	skills, err := s.App.FindCollectionByNameOrId(SkillsCollection)
	if err != nil {
		return nil, err
	}
	c := core.NewBaseCollection(SkillFilesCollection)
	adminOnly := "@request.auth.id != '' && @collection.users.id = @request.auth.id && @collection.users.role = 'admin'"
	c.ListRule = new(adminOnly)
	c.ViewRule = new(adminOnly)
	c.CreateRule = new(adminOnly)
	c.UpdateRule = new(adminOnly)
	c.DeleteRule = new(adminOnly)
	c.Fields.Add(&core.RelationField{Name: "skill", Required: true, CollectionId: skills.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "path", Required: true, Max: 300})
	c.Fields.Add(&core.TextField{Name: "content", Max: maxLongTextChars})
	addSystemDateFields(c)
	c.AddIndex("idx_skill_files_unique", true, "skill", "path")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// CleanSkillFilePath rejects traversal and absolute paths.
func CleanSkillFilePath(p string) (string, error) {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	p = strings.TrimPrefix(p, "/")
	if p == "" || p == "." || strings.HasPrefix(p, "../") || strings.Contains(p, "/../") || strings.HasSuffix(p, "/..") {
		return "", ErrInvalid
	}
	return p, nil
}

func skillFileFromRecord(r *core.Record) *SkillFile {
	return &SkillFile{
		ID:      r.Id,
		SkillID: r.GetString("skill"),
		Path:    r.GetString("path"),
		Content: r.GetString("content"),
	}
}

// ListSkillFiles returns a skill's resource paths (content included; admin
// and tool use only — the user-facing listing strips content).
func (s *Store) ListSkillFiles(skillID string) ([]SkillFile, error) {
	records, err := s.App.FindRecordsByFilter(
		SkillFilesCollection, "skill = {:s}", "path", 0, 0,
		dbx.Params{"s": skillID},
	)
	if err != nil {
		return nil, err
	}
	out := make([]SkillFile, 0, len(records))
	for _, r := range records {
		out = append(out, *skillFileFromRecord(r))
	}
	return out, nil
}

// GetSkillFileContent resolves a skill file by skill name + path.
func (s *Store) GetSkillFileContent(skillName, path string) (string, error) {
	clean, err := CleanSkillFilePath(path)
	if err != nil {
		return "", err
	}
	skill, err := s.GetSkillByName(skillName)
	if err != nil {
		return "", err
	}
	rec, err := s.App.FindFirstRecordByFilter(
		SkillFilesCollection,
		"skill = {:s} && path = {:p}",
		dbx.Params{"s": skill.ID, "p": clean},
	)
	if err != nil {
		return "", ErrNotFound
	}
	return rec.GetString("content"), nil
}

// UpsertSkillFile creates or replaces one resource file of a skill.
func (s *Store) UpsertSkillFile(skillID, path, content string) (*SkillFile, error) {
	clean, err := CleanSkillFilePath(path)
	if err != nil {
		return nil, err
	}
	if len(content) > 1_000_000 {
		return nil, ErrInvalid
	}
	rec, err := s.App.FindFirstRecordByFilter(
		SkillFilesCollection,
		"skill = {:s} && path = {:p}",
		dbx.Params{"s": skillID, "p": clean},
	)
	if err != nil {
		collection, cErr := s.App.FindCollectionByNameOrId(SkillFilesCollection)
		if cErr != nil {
			return nil, cErr
		}
		rec = core.NewRecord(collection)
		rec.Set("skill", skillID)
		rec.Set("path", clean)
	}
	rec.Set("content", content)
	if err := s.App.Save(rec); err != nil {
		return nil, err
	}
	return skillFileFromRecord(rec), nil
}

func (s *Store) DeleteSkillFile(id string) error {
	rec, err := s.App.FindRecordById(SkillFilesCollection, id)
	if err != nil {
		return ErrNotFound
	}
	return s.App.Delete(rec)
}
