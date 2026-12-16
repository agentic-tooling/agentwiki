package wiki

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/diagram"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/scanner"
	"github.com/agentic-tooling/agentwiki/internal/update"
)

func TestGenerateNoneWritesDeterministicPageDependencies(t *testing.T) {
	root, cfg := scannedDependencyFixture(t)
	if _, err := GenerateNone(context.Background(), GenerateOptions{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}

	state, err := update.LoadDependencies(filepath.Join(root, cfg.WikiDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Pages) != 4 || state.Pages[0].Page != diagram.ImportsPath || state.Pages[1].Page != "index.md" || state.Pages[2].Page != "quickstart.md" || state.Pages[3].Page != "source-map.md" {
		t.Fatalf("pages = %#v, want deterministic page records", state.Pages)
	}
	for _, dependency := range state.Pages {
		page, err := os.ReadFile(filepath.Join(root, cfg.WikiDir, "wiki", dependency.Page))
		if err != nil {
			t.Fatal(err)
		}
		if dependency.InputHash == "" || dependency.OutputHash != update.HashBytes(page) {
			t.Fatalf("dependency = %#v, want deterministic hashes", dependency)
		}
		if dependency.Kind != update.KindDiagram && !containsString(dependency.Files, "main.go") {
			t.Fatalf("dependency = %#v, want main.go", dependency)
		}
	}
}

func TestGenerateHarnessMergesCitationsAndOmitsSecretPromptFiles(t *testing.T) {
	root, cfg := scannedDependencyFixture(t)
	idx, err := index.Load(filepath.Join(root, cfg.WikiDir))
	if err != nil {
		t.Fatal(err)
	}
	secretIndexed := false
	for _, file := range idx.Files {
		if file.Path == ".env" && file.SecretLike {
			secretIndexed = true
		}
	}
	if !secretIndexed {
		t.Fatal("fixture .env was not indexed as secret-like")
	}
	if _, err := GenerateHarness(context.Background(), HarnessOptions{
		Root:    root,
		Config:  cfg,
		Harness: fakeHarness{markdown: "# Architecture\n\n## Summary\n\nThe entrypoint is `main.go:1-3`.\n"},
	}); err != nil {
		t.Fatal(err)
	}

	state, err := update.LoadDependencies(filepath.Join(root, cfg.WikiDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Pages) != 5 {
		t.Fatalf("pages = %#v, want four page records and one diagram", state.Pages)
	}
	architecture := dependencyByPage(t, state, ArchitecturePage)
	if architecture.Kind != "harness" || architecture.Harness != "fake" || architecture.Generator != architectureGenerator {
		t.Fatalf("architecture dependency = %#v", architecture)
	}
	if containsString(architecture.Files, ".env") {
		t.Fatalf("architecture files = %v, secret-like file was omitted from prompt and must not be a dependency", architecture.Files)
	}
	wantCitation := update.CitationDependency{File: "main.go", StartLine: 1, EndLine: 3}
	if !reflect.DeepEqual(architecture.Citations, []update.CitationDependency{wantCitation}) {
		t.Fatalf("citations = %#v, want %#v", architecture.Citations, wantCitation)
	}
}

func TestGenerateNoneDoesNotWritePagesWhenDependencyStateIsInvalid(t *testing.T) {
	root, cfg := scannedDependencyFixture(t)
	if _, err := GenerateNone(context.Background(), GenerateOptions{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	baseDir := filepath.Join(root, cfg.WikiDir)
	before := map[string][]byte{}
	for _, page := range []string{"quickstart.md", "source-map.md"} {
		content, err := os.ReadFile(filepath.Join(baseDir, "wiki", page))
		if err != nil {
			t.Fatal(err)
		}
		before[page] = content
	}
	if err := os.WriteFile(filepath.Join(baseDir, update.DependenciesFileName), []byte(`{"schema_version":99,"pages":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := GenerateNone(context.Background(), GenerateOptions{Root: root, Config: cfg}); err == nil {
		t.Fatal("GenerateNone succeeded with unsupported dependency state")
	}
	for page, want := range before {
		got, err := os.ReadFile(filepath.Join(baseDir, "wiki", page))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s changed despite dependency preflight failure", page)
		}
	}
}

func TestGenerateHarnessRecordsFinalizationFailureWithoutReplacingPage(t *testing.T) {
	root, cfg := scannedDependencyFixture(t)
	baseDir := filepath.Join(root, cfg.WikiDir)
	oldMarkdown := "# Architecture\n\n## Summary\n\nThe old entrypoint is `main.go:1-3`.\n"
	if _, err := GenerateHarness(context.Background(), HarnessOptions{
		Root: root, Config: cfg, Harness: fakeHarness{markdown: oldMarkdown},
	}); err != nil {
		t.Fatal(err)
	}
	newMarkdown := "# Architecture\n\n## Summary\n\nThe new entrypoint is `main.go:1-3`.\n"
	_, err := GenerateHarness(context.Background(), HarnessOptions{
		Root:   root,
		Config: cfg,
		Harness: fakeHarness{
			markdown: newMarkdown,
			beforeReturn: func() {
				if err := os.WriteFile(filepath.Join(baseDir, update.DependenciesFileName), []byte(`{"schema_version":99,"pages":[]}`), 0o644); err != nil {
					t.Errorf("corrupt dependency fixture: %v", err)
				}
			},
		},
	})
	if err == nil {
		t.Fatal("GenerateHarness succeeded with invalid dependency state")
	}
	page, readErr := os.ReadFile(filepath.Join(baseDir, "wiki", ArchitecturePage))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(page) != oldMarkdown {
		t.Fatalf("architecture page = %q, want previous validated page", page)
	}
	results, globErr := filepath.Glob(filepath.Join(baseDir, "runs", "*", "result.json"))
	if globErr != nil {
		t.Fatal(globErr)
	}
	if len(results) != 2 {
		t.Fatalf("run results = %v, want successful and failed finalization records", results)
	}
	failed, readErr := os.ReadFile(results[1])
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(string(failed), `"error":`) || strings.Contains(string(failed), "The new entrypoint") {
		t.Fatalf("failed run record = %q, want finalization error and redacted markdown", failed)
	}
}

func TestCommitRollsBackPageWhenDependencyWriteFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory mode failure injection is Unix-specific")
	}
	baseDir := t.TempDir()
	wikiDir := filepath.Join(baseDir, "wiki")
	if err := os.MkdirAll(wikiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(wikiDir, "quickstart.md")
	if err := os.WriteFile(pagePath, []byte("old page\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldDependency := update.PageDependency{
		Page: "quickstart.md", Kind: "deterministic", Generator: "quickstart/v1",
		IndexHash: "old-index", IndexInputs: []string{"files"}, InputHash: "old-input", OutputHash: "old-output",
	}
	if _, err := update.MergeDependencies(baseDir, []update.PageDependency{oldDependency}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(baseDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(baseDir, 0o755) })
	newDependency := oldDependency
	newDependency.IndexHash = "new-index"
	newDependency.InputHash = "new-input"
	newDependency.OutputHash = "new-output"
	_, err := commitPagesAndDependencies(baseDir, map[string]string{"quickstart.md": "new page\n"}, []update.PageDependency{newDependency}, nil)
	if err == nil {
		t.Skip("filesystem permitted temp-file creation despite read-only directory mode")
	}
	page, readErr := os.ReadFile(pagePath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(page) != "old page\n" {
		t.Fatalf("page = %q, want rollback to previous content", page)
	}
	state, readErr := update.LoadDependencies(baseDir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if got := dependencyByPage(t, state, "quickstart.md").IndexHash; got != "old-index" {
		t.Fatalf("dependency index hash = %q, want old-index", got)
	}
}

func TestGenerateHarnessRollsBackWhenSuccessRunCannotBeRecorded(t *testing.T) {
	root, cfg := scannedDependencyFixture(t)
	baseDir := filepath.Join(root, cfg.WikiDir)
	if err := os.WriteFile(filepath.Join(baseDir, "runs"), []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := GenerateHarness(context.Background(), HarnessOptions{
		Root: root, Config: cfg,
		Harness: fakeHarness{markdown: "# Architecture\n\n## Summary\n\nThe entrypoint is `main.go:1-3`.\n"},
	})
	if err == nil {
		t.Fatal("GenerateHarness succeeded when run metadata could not be recorded")
	}
	if _, statErr := os.Stat(filepath.Join(baseDir, "wiki", ArchitecturePage)); !os.IsNotExist(statErr) {
		t.Fatalf("architecture page stat error = %v, want rollback removal", statErr)
	}
	state, readErr := update.LoadDependencies(baseDir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(state.Pages) != 4 {
		t.Fatalf("dependency pages = %#v, want deterministic pages and diagram after architecture rollback", state.Pages)
	}
	for _, page := range []string{"quickstart.md", "source-map.md"} {
		if _, statErr := os.Stat(filepath.Join(baseDir, "wiki", page)); statErr != nil {
			t.Fatalf("%s stat error = %v, want deterministic page preserved", page, statErr)
		}
	}
}

func scannedDependencyFixture(t *testing.T) (string, config.Config) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("TOKEN=secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	return root, cfg
}

func dependencyByPage(t *testing.T, state update.DependencyState, page string) update.PageDependency {
	t.Helper()
	for _, dependency := range state.Pages {
		if dependency.Page == page {
			return dependency
		}
	}
	t.Fatalf("dependency for %s not found", page)
	return update.PageDependency{}
}
