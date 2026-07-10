package wiki

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentic-tooling/personalwiki/internal/config"
	"github.com/agentic-tooling/personalwiki/internal/harness"
	"github.com/agentic-tooling/personalwiki/internal/scanner"
)

func TestGenerateHarnessWritesPageAndRunMetadata(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}

	result, err := GenerateHarness(context.Background(), HarnessOptions{
		Root:    root,
		Config:  cfg,
		Harness: fakeHarness{markdown: "# Architecture\n\n## Summary\n\nThe entrypoint is `main.go:1-3`.\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !contains(result.Pages, ArchitecturePage) {
		t.Fatalf("pages = %v, want architecture page", result.Pages)
	}
	page, err := os.ReadFile(filepath.Join(root, ".personalwiki", "wiki", ArchitecturePage))
	if err != nil {
		t.Fatal(err)
	}
	if string(page) != "# Architecture\n\n## Summary\n\nThe entrypoint is `main.go:1-3`.\n" {
		t.Fatalf("page = %q, want fake harness markdown", page)
	}
	promptMatches, err := filepath.Glob(filepath.Join(root, ".personalwiki", "runs", "*", "prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(promptMatches) != 1 {
		t.Fatalf("prompt matches = %v, want one run prompt", promptMatches)
	}
	prompt, err := os.ReadFile(promptMatches[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prompt), "Use only the index excerpt") || !strings.Contains(string(prompt), "Do NOT read secrets") {
		t.Fatalf("prompt = %q, want prompt contract", prompt)
	}
	resultMatches, err := filepath.Glob(filepath.Join(root, ".personalwiki", "runs", "*", "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(resultMatches) != 1 {
		t.Fatalf("result matches = %v, want one run result", resultMatches)
	}
	record, err := os.ReadFile(resultMatches[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(record), `"harness": "fake"`) || !strings.Contains(string(record), `"page": "architecture.md"`) {
		t.Fatalf("result record = %q, want run metadata", record)
	}
}

func TestGenerateHarnessRejectsInvalidCitationBeforeWritingPage(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}

	_, err := GenerateHarness(context.Background(), HarnessOptions{
		Root:    root,
		Config:  cfg,
		Harness: fakeHarness{markdown: "# Architecture\n\nThis cites missing source `missing.go:1-2`.\n"},
	})
	if err == nil {
		t.Fatal("GenerateHarness succeeded with invalid citation, want error")
	}
	if _, statErr := os.Stat(filepath.Join(root, ".personalwiki", "wiki", ArchitecturePage)); !os.IsNotExist(statErr) {
		t.Fatalf("architecture page stat err = %v, want not exist", statErr)
	}
	resultMatches, globErr := filepath.Glob(filepath.Join(root, ".personalwiki", "runs", "*", "result.json"))
	if globErr != nil {
		t.Fatal(globErr)
	}
	if len(resultMatches) != 1 {
		t.Fatalf("result matches = %v, want one failed run result", resultMatches)
	}
	record, readErr := os.ReadFile(resultMatches[0])
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Contains(string(record), "missing source") || !strings.Contains(string(record), "[redacted: raw harness output is not persisted]") {
		t.Fatalf("result record = %q, want redacted failed output", record)
	}
}

type fakeHarness struct {
	markdown string
}

func (h fakeHarness) Name() string {
	return "fake"
}

func (h fakeHarness) Detect(context.Context) (harness.Info, error) {
	return harness.Info{Name: h.Name(), Found: true}, nil
}

func (h fakeHarness) Generate(_ context.Context, req harness.RunRequest) (harness.RunResult, error) {
	return harness.RunResult{
		Harness:  h.Name(),
		Page:     req.Page,
		Markdown: h.markdown,
		ExitCode: 0,
		Raw:      h.markdown,
		Command:  "fake",
	}, nil
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
