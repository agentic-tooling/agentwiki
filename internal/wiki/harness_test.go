package wiki

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/harness"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/scanner"
	"github.com/agentic-tooling/agentwiki/internal/update"
	"github.com/agentic-tooling/agentwiki/internal/verify"
)

const knownEmptyHash = "known-empty-hash"

// validatorIndex is a small in-memory index snapshot for validateHarnessMarkdown
// unit tests: one 10-line source file, one secret_like file, and one symbol.
func validatorIndex() index.Loaded {
	return index.Loaded{
		Files: []index.FileRecord{
			{Path: "main.go", Kind: index.FileKindSource, Language: "go", Lines: 10, Hash: "main-hash"},
			{Path: ".gitkeep", Kind: index.FileKindSource, Lines: 0, Hash: knownEmptyHash},
			{Path: "empty.txt", Kind: index.FileKindDocs, Lines: 0, Hash: knownEmptyHash},
			{Path: "large.go", Kind: index.FileKindSource, Language: "go", Lines: 0},
			{Path: ".env", Kind: index.FileKindSecretLike, SecretLike: true},
		},
		Symbols: []index.SymbolRecord{
			{Name: "main", Kind: "func", Language: "go", File: "main.go", StartLine: 1, EndLine: 10},
		},
	}
}

func TestArchitecturePromptOmitsKnownEmptyFiles(t *testing.T) {
	idx := validatorIndex()
	prompt := ArchitecturePrompt(idx)
	for _, forbidden := range []string{".gitkeep", "empty.txt"} {
		if strings.Contains(prompt, forbidden) {
			t.Fatalf("ArchitecturePrompt included known-empty file %q:\n%s", forbidden, prompt)
		}
	}
	for _, want := range []string{"- main.go\tsource\tgo\t10 lines", "- large.go\tsource\tgo\t0 lines"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("ArchitecturePrompt missing %q:\n%s", want, prompt)
		}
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

func TestValidateHarnessMarkdownRejectsKnownEmptyFileCitation(t *testing.T) {
	tests := []struct {
		name string
		md   string
	}{
		{
			name: "gitkeep",
			md:   "# Architecture\n\nSee `.gitkeep:1-1`.\n",
		},
		{
			name: "ordinary empty file",
			md:   "# Architecture\n\nSee `empty.txt:1-1`.\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateHarnessMarkdown(ArchitecturePage, tt.md, validatorIndex())
			if err == nil {
				t.Fatal("validateHarnessMarkdown accepted a known-empty file citation, want rejection")
			}
			for _, want := range []string{"empty", "cannot support ranged citation evidence", "replace or omit"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %v, want %q", err, want)
				}
			}
		})
	}
}

func TestValidateHarnessMarkdownAllowsUnknownLineCountCitation(t *testing.T) {
	md := "# Architecture\n\nSee `large.go:1-99`.\n"
	if err := validateHarnessMarkdown(ArchitecturePage, md, validatorIndex()); err != nil {
		t.Fatalf("validateHarnessMarkdown rejected unknown line count citation: %v", err)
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
	page, err := os.ReadFile(filepath.Join(root, ".agentwiki", "wiki", ArchitecturePage))
	if err != nil {
		t.Fatal(err)
	}
	if string(page) != "# Architecture\n\n## Summary\n\nThe entrypoint is `main.go:1-3`.\n" {
		t.Fatalf("page = %q, want fake harness markdown", page)
	}
	promptMatches, err := filepath.Glob(filepath.Join(root, ".agentwiki", "runs", "*", "prompt.md"))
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
	resultMatches, err := filepath.Glob(filepath.Join(root, ".agentwiki", "runs", "*", "result.json"))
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
	if !strings.Contains(string(record), `"harness": "fake"`) || !strings.Contains(string(record), `"page": "architecture.md"`) ||
		!strings.Contains(string(record), `"purpose": "initial"`) || !strings.Contains(string(record), `"attempt": 1`) {
		t.Fatalf("result record = %q, want run metadata", record)
	}
}

func TestGenerateHarnessRepairsInvalidRangeAgainstIndexedEvidence(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "lib", "db.ts"), []byte(fourteenLineTypeScript()), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	invalid := "# Architecture\n\n## Summary\n\nThe database layer is invented at `lib/db.ts:18-58`.\n"
	valid := "# Architecture\n\n## Summary\n\nThe database helper is indexed at `lib/db.ts:10-14`.\n"
	fake := &sequenceHarness{markdown: []string{invalid, valid}}

	_, err := GenerateHarness(context.Background(), HarnessOptions{Root: root, Config: cfg, Harness: fake})
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls != 2 {
		t.Fatalf("harness calls = %d, want initial plus repair", fake.calls)
	}
	if !strings.Contains(fake.prompts[1], "outside indexed line bounds 1-14") ||
		!strings.Contains(fake.prompts[1], "INVALID_DRAFT_UNTRUSTED-----") ||
		!strings.Contains(fake.prompts[1], invalid) ||
		!strings.Contains(fake.prompts[1], "lib/db.ts") ||
		!strings.Contains(fake.prompts[1], "14 lines") {
		t.Fatalf("repair prompt did not include bounded evidence/error/draft:\n%s", fake.prompts[1])
	}
	page, err := os.ReadFile(filepath.Join(root, ".agentwiki", "wiki", ArchitecturePage))
	if err != nil {
		t.Fatal(err)
	}
	if string(page) != valid {
		t.Fatalf("page = %q, want repaired markdown", page)
	}
	results := harnessResultFiles(t, filepath.Join(root, ".agentwiki"))
	if len(results) != 2 {
		t.Fatalf("run results = %v, want initial and repair", results)
	}
	first := readFileString(t, results[0])
	second := readFileString(t, results[1])
	if !strings.Contains(first, `"purpose": "initial"`) || !strings.Contains(first, `"attempt": 1`) || !strings.Contains(first, "[redacted: raw harness output is not persisted]") {
		t.Fatalf("initial record = %q, want redacted failed attempt", first)
	}
	if !strings.Contains(second, `"purpose": "repair"`) || !strings.Contains(second, `"attempt": 2`) || !strings.Contains(second, "The database helper is indexed") {
		t.Fatalf("repair record = %q, want successful repair attempt", second)
	}
	prompts := harnessPromptFiles(t, filepath.Join(root, ".agentwiki"))
	if len(prompts) != 2 {
		t.Fatalf("prompts = %v, want two audit prompts", prompts)
	}
	repairAuditPrompt := readFileString(t, prompts[1])
	if strings.Contains(repairAuditPrompt, invalid) || !strings.Contains(repairAuditPrompt, redactedInvalidDraft) {
		t.Fatalf("repair audit prompt = %q, want prior invalid draft redacted", repairAuditPrompt)
	}
}

func TestGenerateHarnessRepairsKnownEmptyCitation(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".gitkeep", "empty.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	invalid := "# Architecture\n\n## Summary\n\nThe placeholder proves structure at `.gitkeep:1-1`.\n"
	valid := "# Architecture\n\n## Summary\n\nThe entrypoint is indexed at `main.go:1-3`.\n"
	fake := &sequenceHarness{markdown: []string{invalid, valid}}

	_, err := GenerateHarness(context.Background(), HarnessOptions{Root: root, Config: cfg, Harness: fake})
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls != 2 {
		t.Fatalf("harness calls = %d, want initial plus repair", fake.calls)
	}
	for _, forbidden := range []string{".gitkeep", "empty.txt"} {
		if strings.Contains(fake.prompts[0], forbidden) {
			t.Fatalf("initial prompt included known-empty file %q:\n%s", forbidden, fake.prompts[0])
		}
	}
	for _, want := range []string{"empty", "cannot support ranged citation evidence", "replace or omit"} {
		if !strings.Contains(fake.prompts[1], want) {
			t.Fatalf("repair prompt missing %q:\n%s", want, fake.prompts[1])
		}
	}
	page, err := os.ReadFile(filepath.Join(root, ".agentwiki", "wiki", ArchitecturePage))
	if err != nil {
		t.Fatal(err)
	}
	if string(page) != valid {
		t.Fatalf("page = %q, want repaired markdown", page)
	}
	state, err := update.LoadDependencies(filepath.Join(root, cfg.WikiDir))
	if err != nil {
		t.Fatal(err)
	}
	architecture := dependencyByPage(t, state, ArchitecturePage)
	if len(architecture.Citations) != 1 || architecture.Citations[0].File != "main.go" {
		t.Fatalf("architecture citations = %#v, want repaired main.go citation only", architecture.Citations)
	}
}

func TestGenerateHarnessReusesTimeoutAndModelOnRepair(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	fake := &sequenceHarness{markdown: []string{
		"# Architecture\n\nUnsupported `missing.go:1-2`.\n",
		"# Architecture\n\nThe entrypoint is `main.go:1-3`.\n",
	}}

	_, err := GenerateHarness(context.Background(), HarnessOptions{
		Root: root, Config: cfg, Harness: fake, Model: "test-model", Timeout: 11 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls != 2 {
		t.Fatalf("calls = %d, want initial plus repair", fake.calls)
	}
	for i := 0; i < 2; i++ {
		if fake.models[i] != "test-model" {
			t.Fatalf("models = %#v, want test-model for both attempts", fake.models)
		}
		if fake.timeouts[i] != 11*time.Second {
			t.Fatalf("timeouts = %#v, want 11s for both attempts", fake.timeouts)
		}
	}
	results := harnessResultFiles(t, filepath.Join(root, ".agentwiki"))
	if len(results) != 2 {
		t.Fatalf("run results = %v, want two attempts", results)
	}
	for _, result := range results {
		record := readFileString(t, result)
		if !strings.Contains(record, `"requested_model": "test-model"`) || !strings.Contains(record, `"timeout": "11s"`) {
			t.Fatalf("run record = %s, want model and timeout", record)
		}
	}
}

func TestRepairPromptChoosesDelimiterAbsentFromUntrustedData(t *testing.T) {
	invalid := strings.Join([]string{
		"# Architecture",
		"prior draft includes old marker <<<AGENTWIKI_INVALID_DRAFT_UNTRUSTED>>>",
		"prior draft also includes AGENTWIKI-REPAIR-BOUNDARY-0001",
	}, "\n")
	actual, audit, err := repairPrompt("original prompt", errors.New("validation failed"), invalid)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(actual, "-----BEGIN AGENTWIKI-REPAIR-BOUNDARY-0001 INVALID_DRAFT_UNTRUSTED-----") {
		t.Fatalf("repair prompt used a delimiter present in untrusted draft:\n%s", actual)
	}
	if !strings.Contains(actual, "-----BEGIN AGENTWIKI-REPAIR-BOUNDARY-0002 INVALID_DRAFT_UNTRUSTED-----") {
		t.Fatalf("repair prompt did not choose next collision-free delimiter:\n%s", actual)
	}
	if strings.Contains(audit, invalid) || !strings.Contains(audit, redactedInvalidDraft) {
		t.Fatalf("audit prompt = %q, want invalid draft redacted", audit)
	}
}

func TestGenerateHarnessRepeatedInvalidOutputFailsAfterOneRepair(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	fake := &sequenceHarness{markdown: []string{
		"# Architecture\n\nSee `missing.go:1-2`.\n",
		"# Architecture\n\nStill unsupported `missing.go:1-2`.\n",
		"# Architecture\n\nWould be too late `main.go:1-3`.\n",
	}}

	_, err := GenerateHarness(context.Background(), HarnessOptions{Root: root, Config: cfg, Harness: fake})
	if err == nil {
		t.Fatal("GenerateHarness succeeded after repeated invalid output, want failure")
	}
	if !strings.Contains(err.Error(), "repair failed strict validation after 1 repair attempt") {
		t.Fatalf("GenerateHarness error = %v, want exhausted repair context", err)
	}
	if fake.calls != 2 {
		t.Fatalf("harness calls = %d, want exactly one repair", fake.calls)
	}
	if _, statErr := os.Stat(filepath.Join(root, ".agentwiki", "wiki", ArchitecturePage)); !os.IsNotExist(statErr) {
		t.Fatalf("architecture page stat err = %v, want not exist", statErr)
	}
	for _, page := range []string{"quickstart.md", "source-map.md"} {
		if _, statErr := os.Stat(filepath.Join(root, ".agentwiki", "wiki", page)); statErr != nil {
			t.Fatalf("%s stat err = %v, want deterministic page preserved despite failed repair", page, statErr)
		}
	}
	if got := len(harnessResultFiles(t, filepath.Join(root, ".agentwiki"))); got != 2 {
		t.Fatalf("run result count = %d, want two attempts", got)
	}
}

func TestGenerateHarnessDoesNotRepairHarnessProcessFailure(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	fake := &sequenceHarness{
		markdown: []string{"# Architecture\n\nWould be valid `main.go:1-3`.\n"},
		errs:     []error{errors.New("exit status 9")},
	}

	_, err := GenerateHarness(context.Background(), HarnessOptions{Root: root, Config: cfg, Harness: fake})
	if err == nil {
		t.Fatal("GenerateHarness succeeded after process failure, want error")
	}
	if fake.calls != 1 {
		t.Fatalf("harness calls = %d, want no repair after process failure", fake.calls)
	}
	if got := len(harnessResultFiles(t, filepath.Join(root, ".agentwiki"))); got != 1 {
		t.Fatalf("run result count = %d, want only failed initial attempt", got)
	}
}

func TestGenerateHarnessDoesNotRepairTimeoutFailure(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	fake := &sequenceHarness{
		markdown: []string{"# Architecture\n\nWould be valid `main.go:1-3`.\n"},
		errs:     []error{context.DeadlineExceeded},
	}

	_, err := GenerateHarness(context.Background(), HarnessOptions{Root: root, Config: cfg, Harness: fake, Timeout: time.Second})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("GenerateHarness error = %v, want context deadline", err)
	}
	if fake.calls != 1 {
		t.Fatalf("harness calls = %d, want no repair after timeout", fake.calls)
	}
	if got := len(harnessResultFiles(t, filepath.Join(root, ".agentwiki"))); got != 1 {
		t.Fatalf("run result count = %d, want only timed-out initial attempt", got)
	}
}

func TestRunValidatedHarnessOversizedRepairPromptFailsWithoutRepairCall(t *testing.T) {
	fake := &sequenceHarness{markdown: []string{"# Architecture\n\nUnsupported `missing.go:1-2`.\n"}}
	req := harness.RunRequest{
		RepoRoot: t.TempDir(),
		WorkDir:  t.TempDir(),
		Page:     ArchitecturePage,
		Prompt:   strings.Repeat("original indexed evidence\n", 7000),
		Timeout:  0,
	}

	_, _, err := runValidatedHarness(context.Background(), fake, req, validatorIndex(), nil)
	if err == nil || !strings.Contains(err.Error(), "repair prompt is") {
		t.Fatalf("runValidatedHarness error = %v, want oversized repair prompt failure", err)
	}
	if fake.calls != 1 {
		t.Fatalf("harness calls = %d, want no repair call after prompt bound failure", fake.calls)
	}
}

func TestGenerateHarnessRejectsRepeatedKnownEmptyCitationBeforeWritingPage(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitkeep"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	fake := &sequenceHarness{markdown: []string{
		"# Architecture\n\nUnsupported empty citation `.gitkeep:1-1`.\n",
		"# Architecture\n\nStill unsupported empty citation `.gitkeep:1-1`.\n",
	}}

	_, err := GenerateHarness(context.Background(), HarnessOptions{Root: root, Config: cfg, Harness: fake})
	if err == nil {
		t.Fatal("GenerateHarness succeeded with repeated known-empty citation, want failure")
	}
	for _, want := range []string{"repair failed strict validation after 1 repair attempt", "empty", "replace or omit"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("GenerateHarness error = %v, want %q", err, want)
		}
	}
	if _, statErr := os.Stat(filepath.Join(root, ".agentwiki", "wiki", ArchitecturePage)); !os.IsNotExist(statErr) {
		t.Fatalf("architecture page stat err = %v, want not exist", statErr)
	}
	state, loadErr := update.LoadDependencies(filepath.Join(root, cfg.WikiDir))
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	for _, dependency := range state.Pages {
		if dependency.Page == ArchitecturePage {
			t.Fatalf("architecture dependency persisted after rejected output: %#v", dependency)
		}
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
	if _, statErr := os.Stat(filepath.Join(root, ".agentwiki", "wiki", ArchitecturePage)); !os.IsNotExist(statErr) {
		t.Fatalf("architecture page stat err = %v, want not exist", statErr)
	}
	for _, page := range []string{"quickstart.md", "source-map.md"} {
		if _, statErr := os.Stat(filepath.Join(root, ".agentwiki", "wiki", page)); statErr != nil {
			t.Fatalf("%s stat err = %v, want deterministic page preserved despite harness validation failure", page, statErr)
		}
	}
	resultMatches, globErr := filepath.Glob(filepath.Join(root, ".agentwiki", "runs", "*", "result.json"))
	if globErr != nil {
		t.Fatal(globErr)
	}
	if len(resultMatches) != 2 {
		t.Fatalf("result matches = %v, want initial and repair failed run results", resultMatches)
	}
	record, readErr := os.ReadFile(resultMatches[1])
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
	if _, statErr := os.Stat(filepath.Join(root, ".agentwiki", "wiki", ArchitecturePage)); !os.IsNotExist(statErr) {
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

type sequenceHarness struct {
	markdown []string
	errs     []error
	prompts  []string
	models   []string
	timeouts []time.Duration
	calls    int
}

func (h *sequenceHarness) Name() string {
	return "fake"
}

func (h *sequenceHarness) Detect(context.Context) (harness.Info, error) {
	return harness.Info{Name: h.Name(), Found: true}, nil
}

func (h *sequenceHarness) Generate(_ context.Context, req harness.RunRequest) (harness.RunResult, error) {
	h.prompts = append(h.prompts, req.Prompt)
	h.models = append(h.models, req.Model)
	h.timeouts = append(h.timeouts, req.Timeout)
	call := h.calls
	h.calls++
	markdown := ""
	if call < len(h.markdown) {
		markdown = h.markdown[call]
	}
	var err error
	if call < len(h.errs) {
		err = h.errs[call]
	}
	return harness.RunResult{
		Harness:  h.Name(),
		Page:     req.Page,
		Markdown: markdown,
		ExitCode: exitCodeForTest(err),
		Raw:      markdown,
		Command:  "fake",
	}, err
}

func exitCodeForTest(err error) int {
	if err != nil {
		return 9
	}
	return 0
}

func fourteenLineTypeScript() string {
	return strings.Join([]string{
		"export type Row = {",
		"  id: string",
		"}",
		"",
		"export interface DB {",
		"  query(sql: string): Promise<Row[]>",
		"}",
		"",
		"export function connect(): DB {",
		"  return {",
		"    async query() {",
		"      return []",
		"    },",
		"  }",
	}, "\n") + "\n"
}

func harnessResultFiles(t *testing.T, baseDir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(baseDir, "runs", "*", "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func harnessPromptFiles(t *testing.T, baseDir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(baseDir, "runs", "*", "prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func readFileString(t *testing.T, file string) string {
	t.Helper()
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
