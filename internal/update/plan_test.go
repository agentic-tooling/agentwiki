package update

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/index"
)

func TestBuildPlanMapsChangedInputsToAffectedPages(t *testing.T) {
	previousSnapshot := index.Snapshot{
		Git:       map[string]any{"head": "old"},
		Languages: map[string]int{"go": 2},
		Files: []index.FileRecord{
			{Path: "a.go", Kind: index.FileKindSource, Hash: "old"},
			{Path: "unrelated.go", Kind: index.FileKindSource, Hash: "same"},
		},
		Symbols: []index.SymbolRecord{{File: "a.go", Name: "Run", StartLine: 1, EndLine: 2}},
	}
	currentSnapshot := previousSnapshot
	currentSnapshot.Git = map[string]any{"head": "new"}
	currentSnapshot.Files = append([]index.FileRecord(nil), previousSnapshot.Files...)
	currentSnapshot.Files[0].Hash = "new"
	currentSnapshot.Symbols = []index.SymbolRecord{{File: "a.go", Name: "Run", StartLine: 1, EndLine: 3}}
	previous := loadedIndex(t, previousSnapshot)

	plan, err := BuildPlan(PlanOptions{
		Previous: previous,
		Current:  currentSnapshot,
		Dependencies: []PageDependency{
			{
				Page: "architecture.md", Kind: "harness", Generator: "architecture/v1", Harness: "codex",
				IndexHash: previous.State.IndexHash, IndexInputs: []string{"symbols"}, Files: []string{"a.go"},
				Symbols:   []SymbolDependency{{File: "a.go", Name: "Run"}},
				Citations: []CitationDependency{{File: "a.go", StartLine: 1, EndLine: 2}}, InputHash: "input", OutputHash: "output",
			},
			{
				Page: "unrelated.md", Kind: "deterministic", Generator: "unrelated/v1",
				IndexHash: previous.State.IndexHash, InputHash: "input", OutputHash: "output",
			},
		},
		CurrentGenerators: map[string]string{"architecture.md": "architecture/v1", "unrelated.md": "unrelated/v1"},
		CurrentHarness:    "codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.AlreadyCurrent || len(plan.Pages) != 1 || plan.Pages[0].Page != "architecture.md" {
		t.Fatalf("plan pages = %#v, want architecture only", plan.Pages)
	}
	wantReasons := []Reason{
		{Code: "citation_target_changed", Input: "a.go"},
		{Code: "file_modified", Input: "a.go"},
		{Code: "index_input_hash_changed", Input: "symbols"},
		{Code: "symbol_changed", Input: "a.go:Run"},
	}
	if !reflect.DeepEqual(plan.Pages[0].Reasons, wantReasons) {
		t.Fatalf("reasons = %#v, want %#v", plan.Pages[0].Reasons, wantReasons)
	}
	if !reflect.DeepEqual(plan.ChangedFiles, []string{"a.go"}) || plan.BaseHead != "old" || plan.CurrentHead != "new" {
		t.Fatalf("plan summary = %#v", plan)
	}
}

func TestBuildPlanUsesConservativeFallback(t *testing.T) {
	snapshot := index.Snapshot{Files: []index.FileRecord{{Path: "main.go", Hash: "same"}}}
	plan, err := BuildPlan(PlanOptions{
		Previous:       loadedIndex(t, snapshot),
		Current:        snapshot,
		FallbackPages:  []string{"source-map.md", "quickstart.md", "quickstart.md"},
		FallbackReason: "missing_dependency_metadata",
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.AlreadyCurrent || len(plan.Pages) != 2 || plan.Pages[0].Page != "quickstart.md" || plan.Pages[1].Page != "source-map.md" {
		t.Fatalf("fallback pages = %#v", plan.Pages)
	}
}

func TestBuildPlanTreatsRenameAsDeleteAndAdd(t *testing.T) {
	previousSnapshot := index.Snapshot{Files: []index.FileRecord{{Path: "old.go", Kind: index.FileKindSource, Hash: "same"}}}
	currentSnapshot := index.Snapshot{Files: []index.FileRecord{{Path: "new.go", Kind: index.FileKindSource, Hash: "same"}}}
	previous := loadedIndex(t, previousSnapshot)
	dependency := validPage("architecture.md")
	dependency.IndexHash = previous.State.IndexHash
	dependency.IndexInputs = nil
	dependency.Files = []string{"old.go"}
	dependency.Citations = []CitationDependency{{File: "old.go", StartLine: 1, EndLine: 1}}

	plan, err := BuildPlan(PlanOptions{Previous: previous, Current: currentSnapshot, Dependencies: []PageDependency{dependency}})
	if err != nil {
		t.Fatal(err)
	}
	if !hasChange(plan.Changes, "file_deleted", "old.go") || !hasChange(plan.Changes, "file_added", "new.go") {
		t.Fatalf("changes = %#v, want rename normalized as delete plus add", plan.Changes)
	}
	wantReasons := []Reason{
		{Code: "citation_target_deleted", Input: "old.go"},
		{Code: "file_deleted", Input: "old.go"},
	}
	if len(plan.Pages) != 1 || !reflect.DeepEqual(plan.Pages[0].Reasons, wantReasons) {
		t.Fatalf("pages = %#v, want deleted citation impact", plan.Pages)
	}
}

func TestBuildPlanIgnoresUnrelatedFileAndDetectsHarnessToNoneDrift(t *testing.T) {
	previousSnapshot := index.Snapshot{Files: []index.FileRecord{
		{Path: "main.go", Hash: "same"},
		{Path: "unrelated.go", Hash: "old"},
	}}
	currentSnapshot := previousSnapshot
	currentSnapshot.Files = append([]index.FileRecord(nil), previousSnapshot.Files...)
	currentSnapshot.Files[1].Hash = "new"
	dependency := validPage("architecture.md")
	previous := loadedIndex(t, previousSnapshot)
	dependency.IndexHash = previous.State.IndexHash
	dependency.Kind = "harness"
	dependency.Harness = "codex"
	dependency.IndexInputs = nil
	dependency.Files = []string{"main.go"}

	plan, err := BuildPlan(PlanOptions{Previous: previous, Current: currentSnapshot, Dependencies: []PageDependency{dependency}})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.AlreadyCurrent {
		t.Fatalf("unrelated change selected pages: %#v", plan.Pages)
	}
	plan, err = BuildPlan(PlanOptions{
		Previous: previous, Current: previousSnapshot, Dependencies: []PageDependency{dependency}, CurrentHarness: "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Reason{{Code: "harness_changed", Input: "none"}}
	if len(plan.Pages) != 1 || !reflect.DeepEqual(plan.Pages[0].Reasons, want) {
		t.Fatalf("harness drift pages = %#v, want %#v", plan.Pages, want)
	}
}

func TestBuildPlanModelChangesAffectOnlyHarnessPages(t *testing.T) {
	snapshot := index.Snapshot{Files: []index.FileRecord{{Path: "main.go", Hash: "same"}}}
	previous := loadedIndex(t, snapshot)
	architecture := validPage("architecture.md")
	architecture.Kind = "harness"
	architecture.Harness = "codex"
	architecture.Model = "old-model"
	architecture.IndexHash = previous.State.IndexHash
	quickstart := validPage("quickstart.md")
	quickstart.Kind = "deterministic"
	quickstart.IndexHash = previous.State.IndexHash

	plan, err := BuildPlan(PlanOptions{
		Previous:       previous,
		Current:        snapshot,
		Dependencies:   []PageDependency{architecture, quickstart},
		CurrentHarness: "codex",
		CurrentModel:   "new-model",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Reason{{Code: "model_changed", Input: "new-model"}}
	if len(plan.Pages) != 1 || plan.Pages[0].Page != "architecture.md" || !reflect.DeepEqual(plan.Pages[0].Reasons, want) {
		t.Fatalf("plan pages = %#v, want only architecture model_changed", plan.Pages)
	}
}

func TestBuildPlanReportsUnsetCurrentModel(t *testing.T) {
	snapshot := index.Snapshot{Files: []index.FileRecord{{Path: "main.go", Hash: "same"}}}
	previous := loadedIndex(t, snapshot)
	dependency := validPage("architecture.md")
	dependency.Kind = "harness"
	dependency.Harness = "codex"
	dependency.Model = "one-run-model"
	dependency.IndexHash = previous.State.IndexHash

	plan, err := BuildPlan(PlanOptions{
		Previous: previous, Current: snapshot, Dependencies: []PageDependency{dependency}, CurrentHarness: "codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Reason{{Code: "model_changed", Input: "(unset)"}}
	if len(plan.Pages) != 1 || !reflect.DeepEqual(plan.Pages[0].Reasons, want) {
		t.Fatalf("plan pages = %#v, want unset model_changed", plan.Pages)
	}
}

func TestBuildPlanReportsAlreadyCurrentAndRejectsStaleIndexState(t *testing.T) {
	snapshot := index.Snapshot{Files: []index.FileRecord{{Path: "main.go", Hash: "same"}}}
	previous := loadedIndex(t, snapshot)
	dependency := validPage("quickstart.md")
	dependency.IndexHash = previous.State.IndexHash
	plan, err := BuildPlan(PlanOptions{Previous: previous, Current: snapshot, Dependencies: []PageDependency{dependency}})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.AlreadyCurrent || len(plan.Pages) != 0 || len(plan.Changes) != 0 {
		t.Fatalf("plan = %#v, want already current", plan)
	}
	previous.State.IndexHash = "stale"
	if _, err := BuildPlan(PlanOptions{Previous: previous, Current: snapshot}); err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatalf("err = %v, want hash mismatch", err)
	}
}

func TestBuildPlanDetectsMissingAndChangedPageOutputs(t *testing.T) {
	snapshot := index.Snapshot{Files: []index.FileRecord{{Path: "main.go", Hash: "same"}}}
	dependency := validPage("quickstart.md")
	dependency.IndexHash = loadedIndex(t, snapshot).State.IndexHash
	plan, err := BuildPlan(PlanOptions{
		Previous: loadedIndex(t, snapshot), Current: snapshot, Dependencies: []PageDependency{dependency}, CurrentPageOutputs: map[string]string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Pages) != 1 || plan.Pages[0].Reasons[0].Code != "page_output_missing" {
		t.Fatalf("missing output plan = %#v", plan.Pages)
	}
	plan, err = BuildPlan(PlanOptions{
		Previous: loadedIndex(t, snapshot), Current: snapshot, Dependencies: []PageDependency{dependency}, CurrentPageOutputs: map[string]string{"quickstart.md": "drifted"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Pages) != 1 || plan.Pages[0].Reasons[0].Code != "page_output_changed" {
		t.Fatalf("changed output plan = %#v", plan.Pages)
	}
}

func TestBuildPlanDetectsDependencyBaselineDriftAfterPersistedScan(t *testing.T) {
	snapshot := index.Snapshot{Git: map[string]any{"head": "new-head"}, Files: []index.FileRecord{{Path: "main.go", Hash: "new"}}}
	previous := loadedIndex(t, snapshot)
	dependency := validPage("quickstart.md")
	dependency.IndexHash = "old-index"
	dependency.SourceHead = "old-head"
	plan, err := BuildPlan(PlanOptions{Previous: previous, Current: snapshot, Dependencies: []PageDependency{dependency}})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Pages) != 1 || !hasReason(plan.Pages[0].Reasons, "dependency_index_changed") || !hasReason(plan.Pages[0].Reasons, "source_head_changed") {
		t.Fatalf("baseline drift plan = %#v", plan.Pages)
	}
}

func loadedIndex(t *testing.T, snapshot index.Snapshot) index.Loaded {
	t.Helper()
	hash, err := index.SnapshotHash(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return index.Loaded{
		Repo: snapshot.Repo, Git: mustRawJSON(t, snapshot.Git), Languages: snapshot.Languages,
		Files: snapshot.Files, Symbols: snapshot.Symbols, Imports: snapshot.Imports, Routes: snapshot.Routes,
		Configs: snapshot.Configs, Errors: snapshot.Errors, State: index.State{IndexHash: hash},
	}
}

func mustRawJSON(t *testing.T, value any) []byte {
	t.Helper()
	content, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func hasChange(changes []Change, code, input string) bool {
	for _, change := range changes {
		if change.Code == code && change.Input == input {
			return true
		}
	}
	return false
}

func hasReason(reasons []Reason, code string) bool {
	for _, reason := range reasons {
		if reason.Code == code {
			return true
		}
	}
	return false
}
