package index

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Loaded struct {
	Repo      RepoInfo
	Git       json.RawMessage
	Languages map[string]int
	Files     []FileRecord
	Symbols   []SymbolRecord
	Imports   []ImportRecord
	Routes    []RouteRecord
	Configs   []ConfigRecord
	Errors    []IndexError
	State     State
}

// Snapshot returns the persisted index records in the collection form used by
// the scanner and update planner.
func (loaded Loaded) Snapshot() Snapshot {
	return Snapshot{
		Repo:      loaded.Repo,
		Git:       loaded.Git,
		Languages: loaded.Languages,
		Files:     loaded.Files,
		Symbols:   loaded.Symbols,
		Imports:   loaded.Imports,
		Routes:    loaded.Routes,
		Configs:   loaded.Configs,
		Errors:    loaded.Errors,
	}
}

func Load(baseDir string) (Loaded, error) {
	indexDir := filepath.Join(baseDir, "index")
	var loaded Loaded
	if err := readJSON(filepath.Join(indexDir, "repo.json"), &loaded.Repo); err != nil {
		return Loaded{}, err
	}
	if err := readJSON(filepath.Join(indexDir, "git.json"), &loaded.Git); err != nil {
		return Loaded{}, err
	}
	if err := readJSON(filepath.Join(indexDir, "languages.json"), &loaded.Languages); err != nil {
		return Loaded{}, err
	}
	if err := readJSONL(filepath.Join(indexDir, "files.jsonl"), &loaded.Files); err != nil {
		return Loaded{}, err
	}
	if err := readJSONL(filepath.Join(indexDir, "symbols.jsonl"), &loaded.Symbols); err != nil {
		return Loaded{}, err
	}
	if err := readJSONL(filepath.Join(indexDir, "imports.jsonl"), &loaded.Imports); err != nil {
		return Loaded{}, err
	}
	if err := readJSONL(filepath.Join(indexDir, "routes.jsonl"), &loaded.Routes); err != nil {
		return Loaded{}, err
	}
	if err := readJSONL(filepath.Join(indexDir, "configs.jsonl"), &loaded.Configs); err != nil {
		return Loaded{}, err
	}
	if err := readJSONL(filepath.Join(indexDir, "errors.jsonl"), &loaded.Errors); err != nil {
		return Loaded{}, err
	}
	if err := readJSON(filepath.Join(baseDir, "state.json"), &loaded.State); err != nil {
		return Loaded{}, err
	}
	return loaded, nil
}

func readJSON(path string, target any) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("load index %s: %w", path, err)
	}
	if err := json.Unmarshal(content, target); err != nil {
		return fmt.Errorf("load index %s: %w", path, err)
	}
	return nil
}

func readJSONL(path string, target any) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("load index %s: %w", path, err)
	}
	defer file.Close()

	var rows []json.RawMessage
	scanner := bufio.NewScanner(file)
	// Raise the line cap above bufio.Scanner's 64KB default: a single JSONL
	// record (e.g. a SymbolRecord with an uncapped Signature slice from a
	// minified/bundled source line) can legitimately exceed it.
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		rows = append(rows, json.RawMessage(line))
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("load index %s: %w", path, err)
	}
	content, err := json.Marshal(rows)
	if err != nil {
		return fmt.Errorf("load index %s: %w", path, err)
	}
	if err := json.Unmarshal(content, target); err != nil {
		return fmt.Errorf("load index %s: %w", path, err)
	}
	return nil
}
