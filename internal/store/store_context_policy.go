package store

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Context policy setting (singleton): the fraction of a model's context
// window at which the chat loop compacts older history, stored as an
// integer percent. Default 80 (see DefaultCompactionThresholdPct).

const (
	DefaultCompactionThresholdPct = 80
	MinCompactionThresholdPct     = 50
	MaxCompactionThresholdPct     = 95
)

func (s *Store) ensureContextPolicyCollection() error {
	if _, err := s.App.FindCollectionByNameOrId(ContextPolicyCollection); err == nil {
		return nil
	}
	c := core.NewBaseCollection(ContextPolicyCollection)
	adminOnly := adminRule
	c.ListRule = new(adminOnly)
	c.ViewRule = new(adminOnly)
	c.CreateRule = new(adminOnly)
	c.UpdateRule = new(adminOnly)
	c.DeleteRule = new(adminOnly)
	c.Fields.Add(&core.NumberField{Name: "compaction_threshold_pct", OnlyInt: true})
	addSystemDateFields(c)
	return s.App.Save(c)
}

// GetCompactionThresholdPct returns the configured compaction threshold
// percent, or the default when none is configured.
func (s *Store) GetCompactionThresholdPct() (int, error) {
	record, err := s.latestSingletonRecord(ContextPolicyCollection)
	if err != nil {
		return DefaultCompactionThresholdPct, err
	}
	if record == nil {
		return DefaultCompactionThresholdPct, nil
	}
	pct := int(record.GetFloat("compaction_threshold_pct"))
	if pct < MinCompactionThresholdPct || pct > MaxCompactionThresholdPct {
		return DefaultCompactionThresholdPct, nil
	}
	return pct, nil
}

// SetCompactionThresholdPct persists the compaction threshold percent.
func (s *Store) SetCompactionThresholdPct(pct int) error {
	if pct < MinCompactionThresholdPct || pct > MaxCompactionThresholdPct {
		return ErrInvalid
	}
	record, err := s.latestSingletonRecord(ContextPolicyCollection)
	if err != nil {
		return err
	}
	if record == nil {
		collection, err := s.App.FindCollectionByNameOrId(ContextPolicyCollection)
		if err != nil {
			return err
		}
		record = core.NewRecord(collection)
	}
	record.Set("compaction_threshold_pct", pct)
	return s.App.Save(record)
}
