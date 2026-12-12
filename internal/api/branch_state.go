package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
)

// BranchState and BranchSnapshot are the typed envelope of the persisted
// chat branches JSON (chats.branches). Individual messages inside a
// snapshot stay opaque json.RawMessage values, persisted verbatim exactly
// as the client/server produced them.
//
// MarshalJSON emits keys in alphabetical order (encoding/json sorts map
// keys), byte-identical to the map[string]any encoding this replaces.
// Unknown fields present in stored JSON are preserved verbatim on
// round-trip via extra.
type BranchState struct {
	RootMessageID     string           `json:"rootMessageId"`
	IncludeRoot       bool             `json:"includeRoot"`
	CurrentSnapshotID string           `json:"currentSnapshotId"`
	Snapshots         []BranchSnapshot `json:"snapshots"`

	extra map[string]json.RawMessage
}

// BranchSnapshot is a saved conversation branch state (messages + selection).
type BranchSnapshot struct {
	ID        string            `json:"id"`
	Label     string            `json:"label"`
	CreatedAt string            `json:"createdAt"`
	Messages  []json.RawMessage `json:"messages"`

	extra map[string]json.RawMessage
}

// UnmarshalJSON implements json.Unmarshaler for BranchState.
func (s *BranchState) UnmarshalJSON(data []byte) error {
	fields, err := decodeObjectFields(data)
	if err != nil {
		return fmt.Errorf("branch state: %w", err)
	}
	if raw, ok := takeField(fields, "rootMessageId"); ok {
		if err := json.Unmarshal(raw, &s.RootMessageID); err != nil {
			return fmt.Errorf("branch state rootMessageId: %w", err)
		}
	}
	if raw, ok := takeField(fields, "includeRoot"); ok {
		if err := json.Unmarshal(raw, &s.IncludeRoot); err != nil {
			return fmt.Errorf("branch state includeRoot: %w", err)
		}
	}
	if raw, ok := takeField(fields, "currentSnapshotId"); ok {
		if err := json.Unmarshal(raw, &s.CurrentSnapshotID); err != nil {
			return fmt.Errorf("branch state currentSnapshotId: %w", err)
		}
	}
	if raw, ok := takeField(fields, "snapshots"); ok {
		if err := json.Unmarshal(raw, &s.Snapshots); err != nil {
			return fmt.Errorf("branch state snapshots: %w", err)
		}
	}
	if s.Snapshots == nil {
		s.Snapshots = []BranchSnapshot{}
	}
	s.extra = fields
	return nil
}

// MarshalJSON implements json.Marshaler for BranchState.
func (s BranchState) MarshalJSON() ([]byte, error) {
	fields := make(map[string]json.RawMessage, len(s.extra)+4)
	maps.Copy(fields, s.extra)
	snapshots := s.Snapshots
	if snapshots == nil {
		snapshots = []BranchSnapshot{}
	}
	known := map[string]any{
		"rootMessageId":     s.RootMessageID,
		"includeRoot":       s.IncludeRoot,
		"currentSnapshotId": s.CurrentSnapshotID,
		"snapshots":         snapshots,
	}
	for k, v := range known {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("branch state %s: %w", k, err)
		}
		fields[k] = raw
	}
	return json.Marshal(fields)
}

// UnmarshalJSON implements json.Unmarshaler for BranchSnapshot.
func (s *BranchSnapshot) UnmarshalJSON(data []byte) error {
	fields, err := decodeObjectFields(data)
	if err != nil {
		return fmt.Errorf("branch snapshot: %w", err)
	}
	if raw, ok := takeField(fields, "id"); ok {
		if err := json.Unmarshal(raw, &s.ID); err != nil {
			return fmt.Errorf("branch snapshot id: %w", err)
		}
	}
	if raw, ok := takeField(fields, "label"); ok {
		if err := json.Unmarshal(raw, &s.Label); err != nil {
			return fmt.Errorf("branch snapshot label: %w", err)
		}
	}
	if raw, ok := takeField(fields, "createdAt"); ok {
		if err := json.Unmarshal(raw, &s.CreatedAt); err != nil {
			return fmt.Errorf("branch snapshot createdAt: %w", err)
		}
	}
	if raw, ok := takeField(fields, "messages"); ok {
		if err := json.Unmarshal(raw, &s.Messages); err != nil {
			return fmt.Errorf("branch snapshot messages: %w", err)
		}
	}
	for _, msg := range s.Messages {
		trimmed := bytes.TrimSpace(msg)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			return fmt.Errorf("branch snapshot message must be a JSON object, got %s", trimmed)
		}
	}
	if s.Messages == nil {
		s.Messages = []json.RawMessage{}
	}
	s.extra = fields
	return nil
}

// MarshalJSON implements json.Marshaler for BranchSnapshot.
func (s BranchSnapshot) MarshalJSON() ([]byte, error) {
	fields := make(map[string]json.RawMessage, len(s.extra)+4)
	maps.Copy(fields, s.extra)
	messages := s.Messages
	if messages == nil {
		messages = []json.RawMessage{}
	}
	known := map[string]any{
		"id":        s.ID,
		"label":     s.Label,
		"createdAt": s.CreatedAt,
		"messages":  messages,
	}
	for k, v := range known {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("branch snapshot %s: %w", k, err)
		}
		fields[k] = raw
	}
	return json.Marshal(fields)
}

// decodeObjectFields unmarshals data into a field map, rejecting anything
// that is not a JSON object (including null).
func decodeObjectFields(data []byte) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, fmt.Errorf("must be a JSON object")
	}
	return fields, nil
}

func takeField(fields map[string]json.RawMessage, key string) (json.RawMessage, bool) {
	raw, ok := fields[key]
	if ok {
		delete(fields, key)
	}
	return raw, ok
}

// decodeBranches decodes the persisted chats.branches blob. Empty or null
// input yields an empty (non-nil) map. Any malformed content is an error:
// callers must not overwrite the stored branches in that case.
func decodeBranches(raw json.RawMessage) (map[string]BranchState, error) {
	branches := make(map[string]BranchState)
	if len(bytes.TrimSpace(raw)) == 0 {
		return branches, nil
	}
	if err := json.Unmarshal(raw, &branches); err != nil {
		return nil, fmt.Errorf("decode chat branches: %w", err)
	}
	if branches == nil {
		branches = make(map[string]BranchState)
	}
	return branches, nil
}

// decodeBranchesLenient is decodeBranches for user-initiated branch
// operations (edit / regenerate / switch): entries that fail to decode
// are dropped (and logged) instead of failing the whole operation, so a
// single corrupt legacy branch cannot permanently block editing a chat.
// Healthy entries are preserved. Persist paths keep using the strict
// decodeBranches so corrupt stored bytes are never silently overwritten.
func decodeBranchesLenient(raw json.RawMessage) map[string]BranchState {
	branches, err := decodeBranches(raw)
	if err == nil {
		return branches
	}
	slog.Warn("decode chat branches failed; dropping corrupt branch entries", "err", err)
	out := make(map[string]BranchState)
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		return out
	}
	for key, rawState := range rawMap {
		var state BranchState
		if err := json.Unmarshal(rawState, &state); err != nil {
			slog.Warn("decode chat branch entry failed; dropping it", "err", err, "root", key)
			continue
		}
		out[key] = state
	}
	return out
}

func encodeBranches(branches map[string]BranchState) (json.RawMessage, error) {
	data, err := json.Marshal(branches)
	if err != nil {
		return nil, fmt.Errorf("encode chat branches: %w", err)
	}
	return data, nil
}

// rawMessages converts message maps to their verbatim JSON form for
// storage inside a snapshot.
func rawMessages(msgs []map[string]any) ([]json.RawMessage, error) {
	out := make([]json.RawMessage, 0, len(msgs))
	for _, m := range msgs {
		data, err := json.Marshal(m)
		if err != nil {
			return nil, fmt.Errorf("marshal branch snapshot message: %w", err)
		}
		out = append(out, json.RawMessage(data))
	}
	return out, nil
}

// messageMaps converts snapshot messages back to message maps for the
// store layer, whose signatures stay map-based.
func messageMaps(raws []json.RawMessage) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(raws))
	for _, raw := range raws {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("decode branch snapshot message: %w", err)
		}
		out = append(out, m)
	}
	return out, nil
}

// syncBranchSnapshots updates the current snapshot of each branch state to
// reflect the current live messages tail. This keeps branch history
// consistent after appends/truncations.
func syncBranchSnapshots(messages []map[string]any, branches map[string]BranchState) error {
	for key, state := range branches {
		if state.RootMessageID == "" || state.CurrentSnapshotID == "" {
			continue
		}
		rootIndex := -1
		for i, msg := range messages {
			if id, _ := msg["id"].(string); id == state.RootMessageID {
				rootIndex = i
				break
			}
		}
		if rootIndex == -1 {
			continue
		}
		startIndex := rootIndex
		if !state.IncludeRoot {
			startIndex = rootIndex + 1
		}
		if startIndex > len(messages) {
			startIndex = len(messages)
		}
		for idx := range state.Snapshots {
			if state.Snapshots[idx].ID == state.CurrentSnapshotID {
				raws, err := rawMessages(messages[startIndex:])
				if err != nil {
					return err
				}
				state.Snapshots[idx].Messages = raws
				break
			}
		}
		branches[key] = state
	}
	return nil
}
