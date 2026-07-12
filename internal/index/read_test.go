package index

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestLoad_LongJSONLLineExceeds64KB pins the fix for readJSONL's scanner buffer:
// a single JSONL record larger than bufio.Scanner's 64KB default (here a symbol
// with a ~200KB Signature) must load without a bufio.ErrTooLong failure.
func TestLoad_LongJSONLLineExceeds64KB(t *testing.T) {
	baseDir := t.TempDir()
	bigSignature := strings.Repeat("x", 200*1024)

	snapshot := Snapshot{
		Repo:      RepoInfo{Root: "/repo"},
		Languages: map[string]int{"go": 1},
		Files:     []FileRecord{{Path: "main.go", Kind: FileKindSource, Language: "go"}},
		Symbols: []SymbolRecord{
			{Name: "Big", Kind: "func", Language: "go", File: "main.go", StartLine: 1, EndLine: 2, Signature: bigSignature},
		},
	}
	if _, err := WriteSnapshot(baseDir, snapshot, time.Unix(0, 0).UTC()); err != nil {
		t.Fatalf("WriteSnapshot: %v", err)
	}

	loaded, err := Load(baseDir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(loaded.Symbols) != 1 {
		t.Fatalf("loaded %d symbols, want 1", len(loaded.Symbols))
	}
	if loaded.Symbols[0].Signature != bigSignature {
		t.Fatalf("oversized signature did not round-trip: got %d bytes, want %d", len(loaded.Symbols[0].Signature), len(bigSignature))
	}
}

func TestSnapshotHashMatchesPersistedHashWithoutMutatingInput(t *testing.T) {
	baseDir := t.TempDir()
	snapshot := Snapshot{
		Files: []FileRecord{
			{Path: "z.go", Kind: FileKindSource, Hash: "z"},
			{Path: "a.go", Kind: FileKindSource, Hash: "a"},
		},
		Symbols: []SymbolRecord{
			{Name: "Z", File: "z.go", StartLine: 2},
			{Name: "A", File: "a.go", StartLine: 1},
		},
	}
	original := append([]FileRecord(nil), snapshot.Files...)
	hash, err := SnapshotHash(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	state, err := WriteSnapshot(baseDir, snapshot, time.Unix(0, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if hash != state.IndexHash {
		t.Fatalf("SnapshotHash = %s, persisted hash = %s", hash, state.IndexHash)
	}
	if !reflect.DeepEqual(snapshot.Files, original) {
		t.Fatalf("SnapshotHash or WriteSnapshot mutated input: %#v", snapshot.Files)
	}
}
