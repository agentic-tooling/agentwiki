package update

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMergeDependenciesCanonicalizesAndPreservesPages(t *testing.T) {
	base := t.TempDir()
	first := validPage("source-map.md")
	first.Files = []string{"z.go", "a.go", "a.go"}
	first.IndexInputs = []string{"symbols", "files", "files"}
	first.Citations = []CitationDependency{
		{File: "z.go", StartLine: 9, EndLine: 10},
		{File: "a.go", Symbol: "A", StartLine: 1, EndLine: 2},
		{File: "a.go", Symbol: "A", StartLine: 1, EndLine: 2},
	}
	if _, err := MergeDependencies(base, []PageDependency{first}); err != nil {
		t.Fatal(err)
	}
	if _, err := MergeDependencies(base, []PageDependency{validPage("quickstart.md")}); err != nil {
		t.Fatal(err)
	}

	state, err := LoadDependencies(base)
	if err != nil {
		t.Fatal(err)
	}
	if got := []string{state.Pages[0].Page, state.Pages[1].Page}; !reflect.DeepEqual(got, []string{"quickstart.md", "source-map.md"}) {
		t.Fatalf("page order = %v, want canonical order", got)
	}
	got := state.Pages[1]
	if !reflect.DeepEqual(got.Files, []string{"a.go", "z.go"}) || !reflect.DeepEqual(got.IndexInputs, []string{"files", "symbols"}) {
		t.Fatalf("canonical page = %#v", got)
	}
	if len(got.Citations) != 2 || got.Citations[0].File != "a.go" {
		t.Fatalf("citations = %#v, want sorted unique citations", got.Citations)
	}
}

func TestDependencyHashIsCanonicalAndDoesNotMutateInput(t *testing.T) {
	state := DependencyState{
		SchemaVersion: SchemaVersion,
		Pages:         []PageDependency{validPage("z.md"), validPage("a.md")},
	}
	original := []string{state.Pages[0].Page, state.Pages[1].Page}
	first, err := DependencyHash(state)
	if err != nil {
		t.Fatal(err)
	}
	if got := []string{state.Pages[0].Page, state.Pages[1].Page}; !reflect.DeepEqual(got, original) {
		t.Fatalf("DependencyHash mutated page order: %v", got)
	}
	state.Pages[0], state.Pages[1] = state.Pages[1], state.Pages[0]
	second, err := DependencyHash(state)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("hashes differ for equivalent state: %s != %s", first, second)
	}
}

func TestMergeDependencyStateReplacesPagesWithoutWriting(t *testing.T) {
	old := validPage("quickstart.md")
	old.OutputHash = "old"
	replacement := old
	replacement.OutputHash = "new"
	state, err := MergeDependencyState(DependencyState{SchemaVersion: SchemaVersion, Pages: []PageDependency{old}}, []PageDependency{replacement, validPage("source-map.md")})
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Pages) != 2 || state.Pages[0].OutputHash != "new" || state.Pages[1].Page != "source-map.md" {
		t.Fatalf("merged state = %#v", state)
	}
}

func TestDependencyModelMetadataRoundTripAndLegacyMissingFields(t *testing.T) {
	base := t.TempDir()
	page := validPage("architecture.md")
	page.Kind = "harness"
	page.Harness = "codex"
	page.Model = "requested-model"
	page.EffectiveModel = "effective-model"
	if _, err := MergeDependencies(base, []PageDependency{page}); err != nil {
		t.Fatal(err)
	}
	state, err := LoadDependencies(base)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Pages) != 1 || state.Pages[0].Model != "requested-model" || state.Pages[0].EffectiveModel != "effective-model" {
		t.Fatalf("state = %#v, want model metadata preserved", state)
	}

	legacy := []byte(`{"schema_version":1,"pages":[{"page":"architecture.md","kind":"harness","generator":"architecture/v1","harness":"codex","index_hash":"index","index_inputs":["files"],"input_hash":"input","output_hash":"output"}]}`)
	if err := os.WriteFile(filepath.Join(base, DependenciesFileName), legacy, 0o644); err != nil {
		t.Fatal(err)
	}
	state, err = LoadDependencies(base)
	if err != nil {
		t.Fatal(err)
	}
	if state.Pages[0].Model != "" || state.Pages[0].EffectiveModel != "" {
		t.Fatalf("legacy page = %#v, want empty model fields", state.Pages[0])
	}
}

func TestDependencyStateRejectsUnsupportedVersionAndUnsafePath(t *testing.T) {
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, DependenciesFileName), []byte(`{"schema_version":2,"pages":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDependencies(base); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("err = %v, want unsupported schema error", err)
	}
	unsafe := validPage("../outside.md")
	if _, err := MergeDependencies(t.TempDir(), []PageDependency{unsafe}); err == nil || !strings.Contains(err.Error(), "invalid page path") {
		t.Fatalf("err = %v, want unsafe page path error", err)
	}
	unsafeSymbol := validPage("architecture.md")
	unsafeSymbol.Symbols = []SymbolDependency{{File: "../outside.go", Name: "Run"}}
	if _, err := MergeDependencies(t.TempDir(), []PageDependency{unsafeSymbol}); err == nil || !strings.Contains(err.Error(), "invalid symbol path") {
		t.Fatalf("err = %v, want unsafe symbol path error", err)
	}
}

func TestSuccessfulStateRoundTripAndValidation(t *testing.T) {
	base := t.TempDir()
	want := SuccessfulState{
		SchemaVersion:      SchemaVersion,
		SourceHead:         "abc123",
		IndexHash:          "index",
		PageDependencyHash: "deps",
		PageOutputs:        map[string]string{"quickstart.md": "output"},
		UpdatedAt:          "2026-07-11T15:00:00Z",
	}
	if err := WriteSuccessfulState(base, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSuccessfulState(base)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("state = %#v, want %#v", got, want)
	}
	want.UpdatedAt = "not-a-time"
	if err := WriteSuccessfulState(base, want); err == nil || !strings.Contains(err.Error(), "invalid updated_at") {
		t.Fatalf("err = %v, want timestamp validation error", err)
	}
}

func TestLoadDependenciesReportsMissingFile(t *testing.T) {
	_, err := LoadDependencies(t.TempDir())
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v, want os.ErrNotExist", err)
	}
}

func TestLoadDependenciesRejectsSymlink(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(target, []byte(`{"schema_version":1,"pages":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(base, DependenciesFileName)); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := LoadDependencies(base); err == nil || !strings.Contains(err.Error(), "real regular file") {
		t.Fatalf("LoadDependencies error = %v, want symlink refusal", err)
	}
}

func validPage(page string) PageDependency {
	return PageDependency{
		Page:        page,
		Kind:        "deterministic",
		Generator:   "test/v1",
		IndexHash:   "index",
		IndexInputs: []string{"files"},
		Files:       []string{"main.go"},
		InputHash:   "input",
		OutputHash:  "output",
	}
}
