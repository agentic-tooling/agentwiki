package index

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type FileKind string

const (
	FileKindSource     FileKind = "source"
	FileKindTest       FileKind = "test"
	FileKindConfig     FileKind = "config"
	FileKindDocs       FileKind = "docs"
	FileKindInfra      FileKind = "infra"
	FileKindGenerated  FileKind = "generated"
	FileKindVendor     FileKind = "vendor"
	FileKindSecretLike FileKind = "secret_like"
)

type FileRecord struct {
	Path      string   `json:"path"`
	Kind      FileKind `json:"kind"`
	Language  string   `json:"language,omitempty"`
	SizeBytes int64    `json:"size_bytes"`
	// Lines is the 1-based inclusive line count of the file as captured at scan
	// time, computed in the same streaming pass that hashes the file. It is the
	// authoritative bound for verifying citation line ranges without re-reading
	// source. Hash distinguishes known-empty files from unknown line counts:
	// hashed empty files have Lines == 0 and Hash != ""; secret_like, too-large,
	// and otherwise-unhashed files have Lines == 0 and Hash == "". Semantics:
	// count('\n') + 1 when the file is non-empty and does not end in a newline;
	// an empty file is 0.
	Lines      int    `json:"lines,omitempty"`
	Hash       string `json:"hash"`
	Generated  bool   `json:"generated,omitempty"`
	SecretLike bool   `json:"secret_like,omitempty"`
}

// KnownEmptyFile reports whether the index has authoritative evidence that a
// file contains zero citable lines. Hash is the discriminator: Lines == 0 with
// Hash == "" means the line count is unknown, not known-empty.
func KnownEmptyFile(file FileRecord) bool {
	return file.Lines == 0 && file.Hash != ""
}

type SymbolRecord struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Language   string `json:"language"`
	File       string `json:"file"`
	StartLine  int    `json:"start_line"`
	EndLine    int    `json:"end_line"`
	Parent     string `json:"parent,omitempty"`
	Exported   bool   `json:"exported,omitempty"`
	Signature  string `json:"signature,omitempty"`
	Confidence string `json:"confidence,omitempty"`
}

type ImportRecord struct {
	File     string `json:"file"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	Language string `json:"language"`
	Kind     string `json:"kind,omitempty"`
}

type RouteRecord struct {
	Method    string `json:"method,omitempty"`
	Path      string `json:"path"`
	Handler   string `json:"handler,omitempty"`
	File      string `json:"file"`
	StartLine int    `json:"start_line"`
	Framework string `json:"framework,omitempty"`
}

type ConfigRecord struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

type IndexError struct {
	File   string `json:"file"`
	Stage  string `json:"stage"`
	Detail string `json:"detail"`
}

type RepoInfo struct {
	Root string `json:"root"`
	// ReadmeSummary is the first paragraph of the repo's root README, captured
	// at scan time so generate can surface a "what is this repo" blurb without
	// reading working-tree files. Lives in repo.json, which is excluded from
	// index_hash, so populating it does not change the determinism hash.
	ReadmeSummary string `json:"readme_summary,omitempty"`
	// GoModule is the module path declared by a root go.mod. Import resolution
	// needs it to tell a local package from a third-party one whose path
	// happens to end in the same directory name. Also lives in repo.json, so it
	// is outside index_hash.
	GoModule string `json:"go_module,omitempty"`
}

// Head returns the head commit recorded in git evidence, or an empty string
// when the evidence is absent or unreadable. The argument is either a decoded
// value or raw JSON.
func Head(value any) string {
	raw, ok := value.(json.RawMessage)
	if !ok {
		encoded, err := json.Marshal(value)
		if err != nil {
			return ""
		}
		raw = encoded
	}
	var evidence struct {
		Head string `json:"head"`
	}
	if err := json.Unmarshal(raw, &evidence); err != nil {
		return ""
	}
	return evidence.Head
}

type State struct {
	IndexHash   string `json:"index_hash"`
	GeneratedAt string `json:"generated_at"`
}

type Snapshot struct {
	Repo      RepoInfo
	Git       any
	Languages map[string]int
	Files     []FileRecord
	Symbols   []SymbolRecord
	Imports   []ImportRecord
	Routes    []RouteRecord
	Configs   []ConfigRecord
	Errors    []IndexError
}

func WriteSnapshot(baseDir string, snapshot Snapshot, generatedAt time.Time) (State, error) {
	indexDir := filepath.Join(baseDir, "index")
	if err := os.MkdirAll(indexDir, 0o755); err != nil {
		return State{}, err
	}

	snapshot = CanonicalSnapshot(snapshot)

	if err := writeJSON(filepath.Join(indexDir, "repo.json"), snapshot.Repo); err != nil {
		return State{}, err
	}
	if err := writeJSON(filepath.Join(indexDir, "git.json"), snapshot.Git); err != nil {
		return State{}, err
	}
	if err := writeJSON(filepath.Join(indexDir, "languages.json"), snapshot.Languages); err != nil {
		return State{}, err
	}
	jsonlFiles := []struct {
		name string
		rows any
	}{
		{name: "files.jsonl", rows: snapshot.Files},
		{name: "symbols.jsonl", rows: snapshot.Symbols},
		{name: "imports.jsonl", rows: snapshot.Imports},
		{name: "routes.jsonl", rows: snapshot.Routes},
		{name: "configs.jsonl", rows: snapshot.Configs},
		{name: "errors.jsonl", rows: snapshot.Errors},
	}
	for _, file := range jsonlFiles {
		if err := writeJSONL(filepath.Join(indexDir, file.name), file.rows); err != nil {
			return State{}, err
		}
	}

	indexHash, err := SnapshotHash(snapshot)
	if err != nil {
		return State{}, err
	}
	state := State{
		IndexHash:   indexHash,
		GeneratedAt: generatedAt.UTC().Format(time.RFC3339),
	}
	if err := writeJSON(filepath.Join(baseDir, "state.json"), state); err != nil {
		return State{}, err
	}
	return state, nil
}

// CanonicalSnapshot returns a sorted copy using the same record ordering as
// persisted index files. The input snapshot and its slices are not mutated.
func CanonicalSnapshot(snapshot Snapshot) Snapshot {
	snapshot.Files = append([]FileRecord(nil), snapshot.Files...)
	snapshot.Symbols = append([]SymbolRecord(nil), snapshot.Symbols...)
	snapshot.Imports = append([]ImportRecord(nil), snapshot.Imports...)
	snapshot.Routes = append([]RouteRecord(nil), snapshot.Routes...)
	snapshot.Configs = append([]ConfigRecord(nil), snapshot.Configs...)
	snapshot.Errors = append([]IndexError(nil), snapshot.Errors...)
	sortFileRecords(snapshot.Files)
	sortSymbolRecords(snapshot.Symbols)
	sortImportRecords(snapshot.Imports)
	sortRouteRecords(snapshot.Routes)
	sortConfigRecords(snapshot.Configs)
	sort.Slice(snapshot.Errors, func(i, j int) bool {
		if snapshot.Errors[i].File != snapshot.Errors[j].File {
			return snapshot.Errors[i].File < snapshot.Errors[j].File
		}
		if snapshot.Errors[i].Stage != snapshot.Errors[j].Stage {
			return snapshot.Errors[i].Stage < snapshot.Errors[j].Stage
		}
		return snapshot.Errors[i].Detail < snapshot.Errors[j].Detail
	})
	return snapshot
}

// SnapshotHash hashes the canonical JSONL sections that define index_hash.
func SnapshotHash(snapshot Snapshot) (string, error) {
	snapshot = CanonicalSnapshot(snapshot)
	hash := sha256.New()
	for _, rows := range []any{snapshot.Files, snapshot.Symbols, snapshot.Imports, snapshot.Routes, snapshot.Configs, snapshot.Errors} {
		data, err := json.Marshal(rows)
		if err != nil {
			return "", err
		}
		var rawRows []json.RawMessage
		if err := json.Unmarshal(data, &rawRows); err != nil {
			return "", err
		}
		for _, row := range rawRows {
			if _, err := hash.Write(row); err != nil {
				return "", err
			}
			if _, err := hash.Write([]byte{'\n'}); err != nil {
				return "", err
			}
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func sortFileRecords(records []FileRecord) {
	sort.Slice(records, func(i, j int) bool {
		return records[i].Path < records[j].Path
	})
}

func sortSymbolRecords(records []SymbolRecord) {
	sort.Slice(records, func(i, j int) bool {
		if records[i].File != records[j].File {
			return records[i].File < records[j].File
		}
		if records[i].StartLine != records[j].StartLine {
			return records[i].StartLine < records[j].StartLine
		}
		return records[i].Name < records[j].Name
	})
}

func sortImportRecords(records []ImportRecord) {
	sort.Slice(records, func(i, j int) bool {
		if records[i].File != records[j].File {
			return records[i].File < records[j].File
		}
		if records[i].Source != records[j].Source {
			return records[i].Source < records[j].Source
		}
		return records[i].Target < records[j].Target
	})
}

func sortRouteRecords(records []RouteRecord) {
	sort.Slice(records, func(i, j int) bool {
		if records[i].File != records[j].File {
			return records[i].File < records[j].File
		}
		if records[i].StartLine != records[j].StartLine {
			return records[i].StartLine < records[j].StartLine
		}
		if records[i].Method != records[j].Method {
			return records[i].Method < records[j].Method
		}
		return records[i].Path < records[j].Path
	})
}

func sortConfigRecords(records []ConfigRecord) {
	sort.Slice(records, func(i, j int) bool {
		return records[i].Path < records[j].Path
	})
}

func writeJSON(path string, value any) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func writeJSONL(path string, rows any) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	writer := bufio.NewWriter(file)
	defer writer.Flush()

	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	var rawRows []json.RawMessage
	if err := json.Unmarshal(data, &rawRows); err != nil {
		return err
	}
	for _, row := range rawRows {
		if _, err := fmt.Fprintln(writer, string(row)); err != nil {
			return err
		}
	}
	return nil
}
