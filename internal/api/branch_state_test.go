package api

import (
	"encoding/json"
	"testing"
)

// canonicalBranches is the exact byte shape the previous map[string]any
// encoding produced (encoding/json sorts map keys alphabetically).
const canonicalBranches = `{"root1":{"currentSnapshotId":"snap1","includeRoot":false,"rootMessageId":"root1","snapshots":[{"createdAt":"2026-01-01T00:00:00Z","id":"snap1","label":"Original","messages":[{"id":"m1","parts":[{"text":"hi","type":"text"}],"role":"user"}]}]}}`

func TestBranchStateRoundTripByteIdentical(t *testing.T) {
	branches, err := decodeBranches(json.RawMessage(canonicalBranches))
	if err != nil {
		t.Fatalf("decodeBranches: %v", err)
	}
	state, ok := branches["root1"]
	if !ok {
		t.Fatalf("expected branch root1, got %v", branches)
	}
	if state.RootMessageID != "root1" || state.IncludeRoot || state.CurrentSnapshotID != "snap1" {
		t.Fatalf("unexpected branch state: %+v", state)
	}
	if len(state.Snapshots) != 1 || state.Snapshots[0].ID != "snap1" || len(state.Snapshots[0].Messages) != 1 {
		t.Fatalf("unexpected snapshots: %+v", state.Snapshots)
	}

	encoded, err := encodeBranches(branches)
	if err != nil {
		t.Fatalf("encodeBranches: %v", err)
	}
	if string(encoded) != canonicalBranches {
		t.Fatalf("round-trip changed persisted bytes:\n got: %s\nwant: %s", encoded, canonicalBranches)
	}
}

func TestBranchStateRoundTripPreservesUnknownFields(t *testing.T) {
	in := `{"root1":{"currentSnapshotId":"snap1","futureField":42,"includeRoot":true,"rootMessageId":"root1","snapshots":[{"createdAt":"t","id":"snap1","label":"Original","messages":[],"newSnapshotField":"x"}]}}`
	branches, err := decodeBranches(json.RawMessage(in))
	if err != nil {
		t.Fatalf("decodeBranches: %v", err)
	}
	encoded, err := encodeBranches(branches)
	if err != nil {
		t.Fatalf("encodeBranches: %v", err)
	}
	if string(encoded) != in {
		t.Fatalf("round-trip changed bytes:\n got: %s\nwant: %s", encoded, in)
	}
}

func TestDecodeBranchesCorrupt(t *testing.T) {
	cases := map[string]string{
		"invalid JSON":            `{"root1":`,
		"branch not an object":    `{"root1":"nope"}`,
		"snapshot message scalar": `{"root1":{"currentSnapshotId":"s1","includeRoot":false,"rootMessageId":"root1","snapshots":[{"createdAt":"t","id":"s1","label":"Original","messages":[42]}]}}`,
		"snapshot message array":  `{"root1":{"currentSnapshotId":"s1","includeRoot":false,"rootMessageId":"root1","snapshots":[{"createdAt":"t","id":"s1","label":"Original","messages":[["x"]]}]}}`,
		"snapshots not an array":  `{"root1":{"currentSnapshotId":"s1","includeRoot":false,"rootMessageId":"root1","snapshots":"nope"}}`,
		"includeRoot not a bool":  `{"root1":{"currentSnapshotId":"s1","includeRoot":"yes","rootMessageId":"root1","snapshots":[]}}`,
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			branches, err := decodeBranches(json.RawMessage(in))
			if err == nil {
				t.Fatalf("expected error, got branches=%v", branches)
			}
			if branches != nil {
				t.Fatalf("expected nil branches on error (callers must not overwrite stored bytes), got %v", branches)
			}
		})
	}
}

func TestDecodeBranchesLenientDropsCorruptEntries(t *testing.T) {
	in := `{"root1":{"currentSnapshotId":"snap1","includeRoot":false,"rootMessageId":"root1","snapshots":[{"createdAt":"t","id":"snap1","label":"Original","messages":[]}]},"bad1":{"currentSnapshotId":"s","includeRoot":"yes","rootMessageId":"bad1","snapshots":[]},"bad2":{"currentSnapshotId":"s","includeRoot":false,"rootMessageId":"bad2","snapshots":[{"createdAt":"t","id":"s","label":"Original","messages":[42]}]}}`
	branches := decodeBranchesLenient(json.RawMessage(in))
	if len(branches) != 1 {
		t.Fatalf("expected only the healthy entry to survive, got %v", branches)
	}
	if _, ok := branches["root1"]; !ok {
		t.Fatalf("healthy entry root1 dropped: %v", branches)
	}
	// A wholly unparseable blob degrades to an empty map, not a crash.
	if got := decodeBranchesLenient(json.RawMessage(`{"root1":`)); len(got) != 0 {
		t.Fatalf("unparseable blob = %v, want empty", got)
	}
}

func TestDecodeBranchesEmpty(t *testing.T) {
	for _, in := range []string{"", "null", "{}"} {
		branches, err := decodeBranches(json.RawMessage(in))
		if err != nil {
			t.Fatalf("decodeBranches(%q): %v", in, err)
		}
		if branches == nil || len(branches) != 0 {
			t.Fatalf("decodeBranches(%q) = %v, want empty non-nil map", in, branches)
		}
	}
}

func TestSyncBranchSnapshotsTyped(t *testing.T) {
	branches, err := decodeBranches(json.RawMessage(canonicalBranches))
	if err != nil {
		t.Fatalf("decodeBranches: %v", err)
	}
	messages := []map[string]any{
		{"id": "root1", "role": "user"},
		{"id": "a1", "role": "assistant"},
	}
	if err := syncBranchSnapshots(messages, branches); err != nil {
		t.Fatalf("syncBranchSnapshots: %v", err)
	}
	snap := branches["root1"].Snapshots[0]
	if len(snap.Messages) != 1 {
		t.Fatalf("expected current snapshot synced to tail after root (includeRoot=false), got %s", snap.Messages)
	}
	var msg map[string]any
	if err := json.Unmarshal(snap.Messages[0], &msg); err != nil {
		t.Fatalf("snapshot message not an object: %v", err)
	}
	if msg["id"] != "a1" {
		t.Fatalf("expected snapshot message a1, got %v", msg)
	}
}
