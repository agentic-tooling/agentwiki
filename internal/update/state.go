package update

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/diagram"
	"github.com/agentic-tooling/agentwiki/internal/modules"
)

const (
	SchemaVersion        = 1
	DependenciesFileName = "page-dependencies.json"
	SuccessfulStateFile  = "update-state.json"
)

type CitationDependency struct {
	File      string `json:"file"`
	Symbol    string `json:"symbol,omitempty"`
	StartLine int    `json:"start_line,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
}

type SymbolDependency struct {
	File string `json:"file"`
	Name string `json:"name"`
}

type ModuleProse struct {
	InputHash      string `json:"input_hash"`
	Harness        string `json:"harness"`
	Model          string `json:"model,omitempty"`
	EffectiveModel string `json:"effective_model,omitempty"`
	Markdown       string `json:"markdown,omitempty"`
	Discarded      string `json:"discarded,omitempty"`
}

type PageDependency struct {
	Page            string               `json:"page"`
	Kind            string               `json:"kind"`
	Generator       string               `json:"generator"`
	Harness         string               `json:"harness,omitempty"`
	Model           string               `json:"model,omitempty"`
	EffectiveModel  string               `json:"effective_model,omitempty"`
	IndexHash       string               `json:"index_hash"`
	SourceHead      string               `json:"source_head,omitempty"`
	IndexInputs     []string             `json:"index_inputs"`
	Files           []string             `json:"files,omitempty"`
	Symbols         []SymbolDependency   `json:"symbols,omitempty"`
	Citations       []CitationDependency `json:"citations,omitempty"`
	ModuleOptions   *modules.Options     `json:"module_options,omitempty"`
	DiagramOptions  *config.Diagrams     `json:"diagram_options,omitempty"`
	DiagramImage    string               `json:"diagram_image,omitempty"`
	RendererHash    string               `json:"renderer_hash,omitempty"`
	Prose           *ModuleProse         `json:"prose,omitempty"`
	InputHash       string               `json:"input_hash"`
	SourceInputHash string               `json:"source_input_hash,omitempty"`
	SourceMarkdown  string               `json:"source_markdown,omitempty"`
	Links           config.Links         `json:"links,omitzero"`
	OutputHash      string               `json:"output_hash"`
}

type DependencyState struct {
	SchemaVersion int              `json:"schema_version"`
	Pages         []PageDependency `json:"pages"`
}

type SuccessfulState struct {
	SchemaVersion      int               `json:"schema_version"`
	SourceHead         string            `json:"source_head,omitempty"`
	IndexHash          string            `json:"index_hash"`
	PageDependencyHash string            `json:"page_dependency_hash"`
	PageOutputs        map[string]string `json:"page_outputs"`
	UpdatedAt          string            `json:"updated_at"`
}

func MergeDependencies(baseDir string, pages []PageDependency) (DependencyState, error) {
	state, err := PrepareMergedDependencies(baseDir, pages)
	if err != nil {
		return DependencyState{}, err
	}
	if err := WriteDependencies(baseDir, state); err != nil {
		return DependencyState{}, err
	}
	return state, nil
}

func PrepareMergedDependencies(baseDir string, pages []PageDependency) (DependencyState, error) {
	state := DependencyState{SchemaVersion: SchemaVersion}
	current, err := LoadDependencies(baseDir)
	if err == nil {
		state = current
	} else if !errors.Is(err, os.ErrNotExist) {
		return DependencyState{}, err
	}

	return MergeDependencyState(state, pages)
}

// MergeDependencyState returns a canonical copy with the supplied page records
// replacing records of the same name.
func MergeDependencyState(state DependencyState, pages []PageDependency) (DependencyState, error) {
	if state.SchemaVersion == 0 {
		state.SchemaVersion = SchemaVersion
	}
	byPage := make(map[string]PageDependency, len(state.Pages)+len(pages))
	for _, page := range state.Pages {
		byPage[page.Page] = page
	}
	for _, page := range pages {
		byPage[page.Page] = page
	}
	state.Pages = make([]PageDependency, 0, len(byPage))
	for _, page := range byPage {
		state.Pages = append(state.Pages, page)
	}
	if err := canonicalizeDependencies(&state); err != nil {
		return DependencyState{}, err
	}
	return state, nil
}

// RemovePages returns a copy of state without the named pages.
func RemovePages(state DependencyState, pages []string) DependencyState {
	if len(pages) == 0 {
		return state
	}
	drop := make(map[string]struct{}, len(pages))
	for _, page := range pages {
		drop[page] = struct{}{}
	}
	kept := make([]PageDependency, 0, len(state.Pages))
	for _, page := range state.Pages {
		if _, ok := drop[page.Page]; ok {
			continue
		}
		kept = append(kept, page)
	}
	state.Pages = kept
	return state
}

func WriteDependencies(baseDir string, state DependencyState) error {
	if err := canonicalizeDependencies(&state); err != nil {
		return err
	}
	return writeJSONAtomic(filepath.Join(baseDir, DependenciesFileName), state)
}

func LoadDependencies(baseDir string) (DependencyState, error) {
	var state DependencyState
	if err := readJSON(filepath.Join(baseDir, DependenciesFileName), &state); err != nil {
		return DependencyState{}, err
	}
	if err := canonicalizeDependencies(&state); err != nil {
		return DependencyState{}, err
	}
	return state, nil
}

func WriteSuccessfulState(baseDir string, state SuccessfulState) error {
	if state.SchemaVersion == 0 {
		state.SchemaVersion = SchemaVersion
	}
	if err := validateSuccessfulState(state); err != nil {
		return err
	}
	return writeJSONAtomic(filepath.Join(baseDir, SuccessfulStateFile), state)
}

func LoadSuccessfulState(baseDir string) (SuccessfulState, error) {
	var state SuccessfulState
	if err := readJSON(filepath.Join(baseDir, SuccessfulStateFile), &state); err != nil {
		return SuccessfulState{}, err
	}
	if err := validateSuccessfulState(state); err != nil {
		return SuccessfulState{}, err
	}
	return state, nil
}

func DependencyHash(state DependencyState) (string, error) {
	canonical, err := cloneDependencyState(state)
	if err != nil {
		return "", err
	}
	if err := canonicalizeDependencies(&canonical); err != nil {
		return "", err
	}
	return HashJSON(canonical)
}

func HashJSON(value any) (string, error) {
	content, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return HashBytes(content), nil
}

func HashBytes(content []byte) string {
	digest := sha256.Sum256(content)
	return hex.EncodeToString(digest[:])
}

func canonicalizeDependencies(state *DependencyState) error {
	if state.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported page dependency schema version %d", state.SchemaVersion)
	}
	seen := make(map[string]struct{}, len(state.Pages))
	for i := range state.Pages {
		page := &state.Pages[i]
		if err := validateRelativePath("page", page.Page); err != nil {
			return err
		}
		if _, ok := seen[page.Page]; ok {
			return fmt.Errorf("duplicate page dependency for %s", page.Page)
		}
		seen[page.Page] = struct{}{}
		if page.Kind == "" || page.Generator == "" || page.IndexHash == "" || page.InputHash == "" || page.OutputHash == "" {
			return fmt.Errorf("page dependency %s is missing required metadata", page.Page)
		}
		if page.Kind == KindDiagram && !diagram.IsArtifactPath(page.Page) {
			return fmt.Errorf("invalid diagram dependency path %s", page.Page)
		}
		if page.Prose != nil && (page.Kind != KindModule || page.Prose.InputHash == "" || page.Prose.Harness == "" ||
			(page.Prose.Markdown == "") == (page.Prose.Discarded == "")) {
			return fmt.Errorf("page dependency %s has invalid module prose metadata", page.Page)
		}
		page.IndexInputs = sortedUnique(page.IndexInputs)
		page.Files = sortedUnique(page.Files)
		sort.Slice(page.Symbols, func(a, b int) bool {
			if page.Symbols[a].File != page.Symbols[b].File {
				return page.Symbols[a].File < page.Symbols[b].File
			}
			return page.Symbols[a].Name < page.Symbols[b].Name
		})
		page.Symbols = uniqueSymbols(page.Symbols)
		for _, file := range page.Files {
			if err := validateRelativePath("dependency", file); err != nil {
				return fmt.Errorf("page %s: %w", page.Page, err)
			}
		}
		for _, symbol := range page.Symbols {
			if err := validateRelativePath("symbol", symbol.File); err != nil {
				return fmt.Errorf("page %s: %w", page.Page, err)
			}
			if strings.TrimSpace(symbol.Name) == "" {
				return fmt.Errorf("page %s has a symbol dependency with an empty name", page.Page)
			}
		}
		for j := range page.Citations {
			citation := &page.Citations[j]
			if err := validateRelativePath("citation", citation.File); err != nil {
				return fmt.Errorf("page %s: %w", page.Page, err)
			}
			if citation.StartLine < 0 || citation.EndLine < 0 || (citation.StartLine == 0) != (citation.EndLine == 0) || citation.EndLine < citation.StartLine {
				return fmt.Errorf("page %s has invalid citation range for %s", page.Page, citation.File)
			}
		}
		sort.Slice(page.Citations, func(a, b int) bool {
			left, right := page.Citations[a], page.Citations[b]
			if left.File != right.File {
				return left.File < right.File
			}
			if left.StartLine != right.StartLine {
				return left.StartLine < right.StartLine
			}
			if left.EndLine != right.EndLine {
				return left.EndLine < right.EndLine
			}
			return left.Symbol < right.Symbol
		})
		page.Citations = uniqueCitations(page.Citations)
	}
	sort.Slice(state.Pages, func(i, j int) bool { return state.Pages[i].Page < state.Pages[j].Page })
	return nil
}

func validateSuccessfulState(state SuccessfulState) error {
	if state.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported successful update schema version %d", state.SchemaVersion)
	}
	if state.IndexHash == "" || state.PageDependencyHash == "" || state.UpdatedAt == "" {
		return errors.New("successful update state is missing required metadata")
	}
	if _, err := time.Parse(time.RFC3339, state.UpdatedAt); err != nil {
		return fmt.Errorf("successful update state has invalid updated_at: %w", err)
	}
	for page, hash := range state.PageOutputs {
		if err := validateRelativePath("page output", page); err != nil {
			return err
		}
		if hash == "" {
			return fmt.Errorf("page output %s has an empty hash", page)
		}
	}
	return nil
}

func cloneDependencyState(state DependencyState) (DependencyState, error) {
	content, err := json.Marshal(state)
	if err != nil {
		return DependencyState{}, err
	}
	var clone DependencyState
	if err := json.Unmarshal(content, &clone); err != nil {
		return DependencyState{}, err
	}
	return clone, nil
}

func validateRelativePath(kind, value string) error {
	if value == "" || strings.Contains(value, "\\") || strings.HasPrefix(value, "/") || path.Clean(value) != value || value == "." || strings.HasPrefix(value, "../") {
		return fmt.Errorf("invalid %s path %q", kind, value)
	}
	return nil
}

func sortedUnique(values []string) []string {
	result := append([]string(nil), values...)
	sort.Strings(result)
	if len(result) == 0 {
		return nil
	}
	write := 1
	for read := 1; read < len(result); read++ {
		if result[read] == result[write-1] {
			continue
		}
		result[write] = result[read]
		write++
	}
	return result[:write]
}

func uniqueCitations(values []CitationDependency) []CitationDependency {
	if len(values) == 0 {
		return nil
	}
	result := values[:1]
	for _, value := range values[1:] {
		last := result[len(result)-1]
		if value != last {
			result = append(result, value)
		}
	}
	return result
}

func uniqueSymbols(values []SymbolDependency) []SymbolDependency {
	if len(values) == 0 {
		return nil
	}
	result := values[:1]
	for _, value := range values[1:] {
		if value != result[len(result)-1] {
			result = append(result, value)
		}
	}
	return result
}

func readJSON(file string, target any) error {
	info, err := os.Lstat(file)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("read %s: expected a real regular file", file)
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(content, target); err != nil {
		return fmt.Errorf("read %s: %w", file, err)
	}
	return nil
}

func writeJSONAtomic(file string, value any) error {
	content, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	content = append(content, '\n')
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(file), ".agentwiki-state-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(0o644); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(content); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempName, file)
}
