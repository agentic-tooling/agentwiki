package wiki

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentic-tooling/personalwiki/internal/config"
	"github.com/agentic-tooling/personalwiki/internal/harness"
	"github.com/agentic-tooling/personalwiki/internal/index"
	"github.com/agentic-tooling/personalwiki/internal/scanner"
	"github.com/agentic-tooling/personalwiki/internal/verify"
)

// validatorIndex is a small in-memory index snapshot for validateHarnessMarkdown
// unit tests: one 10-line source file, one secret_like file, and one symbol.
func validatorIndex() index.Loaded {
	return index.Loaded{
		Files: []index.FileRecord{
			{Path: "main.go", Kind: index.FileKindSource, Language: "go", Lines: 10},
			{Path: ".env", Kind: index.FileKindSecretLike, SecretLike: true},
		},
		Symbols: []index.SymbolRecord{
			{Name: "main", Kind: "func", Language: "go", File: "main.go", StartLine: 1, EndLine: 10},
		},
	}
}

func TestValidateHarnessMarkdownRejectsOverflowRange(t *testing.T) {
	// Finding #1: a line number ≥ 2⁶⁴ must not wrap into bounds; fail closed.
	md := "# Architecture\n\nSee `main.go:1-99999999999999999999`.\n"
	if err := validateHarnessMarkdown(ArchitecturePage, md, validatorIndex()); err == nil {
		t.Fatal("validateHarnessMarkdown accepted an overflowing line range, want rejection")
	}
}

func TestValidateHarnessMarkdownRejectsOutOfBoundsRange(t *testing.T) {
	md := "# Architecture\n\nSee `main.go:1-99`.\n"
	if err := validateHarnessMarkdown(ArchitecturePage, md, validatorIndex()); err == nil {
		t.Fatal("validateHarnessMarkdown accepted an out-of-bounds range, want rejection")
	}
}

func TestValidateHarnessMarkdownRejectsSecretFileCitation(t *testing.T) {
	md := "# Architecture\n\nSee `.env:1-1`.\n"
	if err := validateHarnessMarkdown(ArchitecturePage, md, validatorIndex()); err == nil {
		t.Fatal("validateHarnessMarkdown accepted a secret-file citation, want rejection")
	}
}

func TestValidateHarnessMarkdownRejectsNotInIndexCitation(t *testing.T) {
	md := "# Architecture\n\nSee `missing.go:1-2`.\n"
	if err := validateHarnessMarkdown(ArchitecturePage, md, validatorIndex()); err == nil {
		t.Fatal("validateHarnessMarkdown accepted a not-in-index citation, want rejection")
	}
}

func TestValidateHarnessMarkdownRejectsBadSymbolForm(t *testing.T) {
	// Finding #5: a symbol-form citation naming a symbol absent from the index
	// must be rejected by the validator (not just caught later by verify).
	md := "# Architecture\n\n- `main.go` — `GhostSymbol` func (`main.go:1-1`)\n"
	if err := validateHarnessMarkdown(ArchitecturePage, md, validatorIndex()); err == nil {
		t.Fatal("validateHarnessMarkdown accepted a hallucinated symbol-form citation, want rejection")
	}
}

func TestValidateHarnessMarkdownRejectsSymbolFormBadRange(t *testing.T) {
	md := "# Architecture\n\n- `main.go` — `main` func (`main.go:1-99999999999999999999`)\n"
	if err := validateHarnessMarkdown(ArchitecturePage, md, validatorIndex()); err == nil {
		t.Fatal("validateHarnessMarkdown accepted a symbol-form citation with an overflowing range, want rejection")
	}
}

// TestValidateHarnessMarkdownSupersetOfVerify asserts finding #5's contract: a
// page the validator accepts is also accepted (no errors) by verify, using the
// same citation grammar for both the ranged and symbol-citation forms.
func TestValidateHarnessMarkdownSupersetOfVerify(t *testing.T) {
	idx := validatorIndex()
	md := strings.Join([]string{
		"# Architecture",
		"",
		"## Summary",
		"",
		"The entrypoint is `main.go:1-3`.",
		"",
		"- `main.go` — `main` func (`main.go:1-10`)",
		"",
	}, "\n")
	if err := validateHarnessMarkdown(ArchitecturePage, md, idx); err != nil {
		t.Fatalf("validateHarnessMarkdown rejected a valid page: %v", err)
	}
	// verify parses the same grammar; on this validated page it must find no
	// errors (validator is a superset of verify's error checks).
	files := map[string]index.FileRecord{}
	for _, f := range idx.Files {
		files[f.Path] = f
	}
	symbols := map[string][]index.SymbolRecord{}
	for _, s := range idx.Symbols {
		symbols[s.File] = append(symbols[s.File], s)
	}
	for _, citation := range verify.ParseMarkdown(ArchitecturePage, []byte(md)) {
		if err := validateCitation(ArchitecturePage, citation, files, symbols); err != nil {
			t.Fatalf("citation %#v rejected post-hoc, validator/verify disagree: %v", citation, err)
		}
	}
}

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

func TestGenerateHarnessRejectsOverflowCitationBeforeWritingPage(t *testing.T) {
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
		Harness: fakeHarness{markdown: "# Architecture\n\nSee `main.go:1-99999999999999999999`.\n"},
	})
	if err == nil {
		t.Fatal("GenerateHarness succeeded with an overflowing citation range, want error")
	}
	if _, statErr := os.Stat(filepath.Join(root, ".personalwiki", "wiki", ArchitecturePage)); !os.IsNotExist(statErr) {
		t.Fatalf("architecture page stat err = %v, want not exist", statErr)
	}
}

type fakeHarness struct {
	markdown     string
	beforeReturn func()
}

func (h fakeHarness) Name() string {
	return "fake"
}

func (h fakeHarness) Detect(context.Context) (harness.Info, error) {
	return harness.Info{Name: h.Name(), Found: true}, nil
}

func (h fakeHarness) Generate(_ context.Context, req harness.RunRequest) (harness.RunResult, error) {
	if h.beforeReturn != nil {
		h.beforeReturn()
	}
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
