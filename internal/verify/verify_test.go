package verify_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/scanner"
	"github.com/agentic-tooling/agentwiki/internal/verify"
	"github.com/agentic-tooling/agentwiki/internal/wiki"
)

// TestParseMarkdownCitations feeds ACTUAL renderer output lines (not synthetic
// forms) and asserts: exactly one citation per symbol line capturing
// File+Symbol+range, range citations from route lines, and NO citations from
// bare backtick spans — import targets, file-list entries, commands, hashes,
// and globs are all non-citations.
func TestParseMarkdownCitations(t *testing.T) {
	content := []byte(strings.Join([]string{
		"- `internal/app/server.go` — `NewServer` func (`internal/app/server.go:3-9`)",
		"- `routes.ts` — `list` method parent `Users` confidence `low` (`routes.ts:4-4`)",
		"- `GET` `/users` - `routes.ts:12-12` (express)",
		"- `main.go` imports `gopkg.in/yaml.v3`",
		"- `main.go` - source file (go)",
		"- `go build ./...` command, `abc123` hash, and `.agentwiki/index/*.jsonl` glob are not citations",
		"- `README` is not treated as a citation just because it is backticked",
	}, "\n"))

	citations := verify.ParseMarkdown("source-map.md", content)

	if len(citations) != 3 {
		t.Fatalf("ParseMarkdown() returned %d citations, want 3: %#v", len(citations), citations)
	}
	assertCitation(t, citations[0], "internal/app/server.go", 3, 9, "NewServer")
	assertCitation(t, citations[1], "routes.ts", 4, 4, "list")
	assertCitation(t, citations[2], "routes.ts", 12, 12, "")
}

func TestParseMarkdownPreservesAllPathsInSymbolCitations(t *testing.T) {
	content := []byte("`a/a.go` — `One` func (`b/b.go:3-3`)\n" +
		"`a/a.go` — `One` func with `b/b.go:4-4` (`./a/a.go:3-3`)")
	const page = "modules/a.md"
	citations := verify.ParseMarkdown(page, content)
	if len(citations) != 4 {
		t.Fatalf("citations = %#v, want both cited paths on each line", citations)
	}
	assertCitation(t, citations[0], "a/a.go", 0, 0, "One")
	assertCitation(t, citations[1], "b/b.go", 3, 3, "")
	assertCitation(t, citations[2], "a/a.go", 3, 3, "One")
	assertCitation(t, citations[3], "b/b.go", 4, 4, "")
	report := verify.VerifyPages("wiki", index.Loaded{
		Files:   []index.FileRecord{{Path: "a/a.go", Lines: 4}, {Path: "b/b.go", Lines: 4}},
		Symbols: []index.SymbolRecord{{File: "a/a.go", Name: "One", StartLine: 3, EndLine: 3}},
	}, map[string][]byte{page: content, "index.md": []byte("[A](modules/a.md)")})
	assertFindingCode(t, report.Errors, "symbol_file_mismatch")
}

func TestVerifyPagesRejectsMalformedRangedSymbolFile(t *testing.T) {
	const page = "architecture.md"
	report := verify.VerifyPages("wiki", index.Loaded{
		Files:   []index.FileRecord{{Path: "a/a.go", Lines: 4}},
		Symbols: []index.SymbolRecord{{File: "a/a.go", Name: "One", StartLine: 3, EndLine: 3}},
	}, map[string][]byte{page: []byte("`a/a.go` — `One` func (`:1:3-3`)")})
	assertFindingCode(t, report.Errors, "symbol_file_mismatch")
}

func TestGenerateAndVerifySymbolsInLiteralTypeScriptPaths(t *testing.T) {
	for _, file := range []string{"src/[id]/page.tsx", "src/space dir/page.tsx"} {
		t.Run(file, func(t *testing.T) {
			root := t.TempDir()
			runGit(t, root, "init")
			writeFile(t, root, file, "export function Page() {\n  return null;\n}\n")
			cfg := config.Default()
			cfg.Modules.MinSymbols = 1
			if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: cfg}); err != nil {
				t.Fatal(err)
			}
			if _, err := wiki.GenerateNone(context.Background(), wiki.GenerateOptions{Root: root, Config: cfg}); err != nil {
				t.Fatal(err)
			}
			report, err := verify.Run(verify.Options{Root: root, Config: cfg})
			if err != nil || !report.OK {
				t.Fatalf("verify report = %+v, err = %v", report.Errors, err)
			}
			for _, page := range []string{"quickstart.md", "source-map.md"} {
				citations := verify.ParseMarkdown(page, []byte(readWikiPage(t, root, page)))
				if len(citations) != 1 {
					t.Fatalf("%s citations = %+v, want one verified symbol citation", page, citations)
				}
				assertCitation(t, citations[0], file, 1, 3, "Page")
			}
		})
	}
}

func TestParseMarkdownKeepsMismatchedLiteralRangeAsIndependentCitation(t *testing.T) {
	const leading = "src/[id]/page.tsx"
	const trailing = "src/space dir/page.tsx"
	const page = "architecture.md"
	content := []byte("`" + leading + "` — `Page` func (`" + trailing + ":2-4`)")
	citations := verify.ParseMarkdown(page, content)
	if len(citations) != 2 || citations[0].MismatchedRangeFile != trailing {
		t.Fatalf("citations = %+v, want both literal paths and a mismatch", citations)
	}
	assertCitation(t, citations[0], leading, 0, 0, "Page")
	assertCitation(t, citations[1], trailing, 2, 4, "")
}

func TestRunCleanGeneratedWikiPasses(t *testing.T) {
	root := fixtureRepo(t)

	report, err := verify.Run(verify.Options{Root: root, Config: config.Default()})
	if err != nil {
		t.Fatal(err)
	}

	if !report.OK {
		t.Fatalf("clean generated wiki failed: %#v", report)
	}
	if len(report.Errors) != 0 || len(report.Warnings) != 0 {
		t.Fatalf("clean generated wiki findings: errors=%#v warnings=%#v", report.Errors, report.Warnings)
	}
	if len(report.Citations) == 0 {
		t.Fatal("clean generated wiki had no citations")
	}

	// Guard finding 1's regression input is actually present: the generated wiki
	// must contain the dotted import target, which must NOT be a citation.
	sourceMap := readWikiPage(t, root, "source-map.md")
	if !strings.Contains(sourceMap, "imports `gopkg.in/yaml.v3`") {
		t.Fatalf("source-map.md missing dotted import target; regression input absent:\n%s", sourceMap)
	}
	for _, citation := range report.Citations {
		if citation.File == "gopkg.in/yaml.v3" || citation.File == "yaml.v3" {
			t.Fatalf("import target parsed as a citation: %#v", citation)
		}
	}
}

func TestVerifyPagesChecksVirtualReplacements(t *testing.T) {
	root := fixtureRepo(t)
	idx, err := index.Load(filepath.Join(root, ".agentwiki"))
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string][]byte{
		"quickstart.md": []byte(readWikiPage(t, root, "quickstart.md")),
		"source-map.md": []byte("# Source Map\n\nBroken: `missing.go:1-2`\n"),
	}
	report := verify.VerifyPages(".agentwiki/wiki", idx, pages)
	if report.OK || report.Pages != 2 {
		t.Fatalf("virtual report = %#v, want two pages with an error", report)
	}
	assertFindingCode(t, report.Errors, "file_missing")
}

func TestRunReportsBrokenCitations(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, ".agentwiki/wiki/broken.md", strings.Join([]string{
		"# Broken",
		"",
		"- Missing file: `missing.go:1-2`",
		"- Bad range: `main.go:1-99`",
		"- Missing symbol: `main.go` — `MissingSymbol` func (`main.go:1-1`)",
	}, "\n"))

	report, err := verify.Run(verify.Options{Root: root, Config: config.Default()})
	if err != nil {
		t.Fatal(err)
	}

	assertFindingCode(t, report.Errors, "file_missing")
	assertFindingCode(t, report.Errors, "range_out_of_bounds")
	assertFindingCode(t, report.Errors, "symbol_missing")
	if report.OK {
		t.Fatalf("report.OK = true, want false: %#v", report)
	}
}

func TestVerifyPagesReportsKnownEmptyRangedCitationAsError(t *testing.T) {
	idx := index.Loaded{
		State: index.State{IndexHash: "test-index"},
		Files: []index.FileRecord{
			{Path: ".gitkeep", Kind: index.FileKindSource, Lines: 0, Hash: "empty-hash"},
			{Path: "empty.txt", Kind: index.FileKindDocs, Lines: 0, Hash: "empty-hash"},
			{Path: "large.go", Kind: index.FileKindSource, Language: "go", Lines: 0},
			{Path: "main.go", Kind: index.FileKindSource, Language: "go", Lines: 1, Hash: "main-hash"},
		},
	}
	page := strings.Join([]string{
		"# Architecture",
		"",
		"Known-empty placeholders are not evidence: `.gitkeep:1-1` and `empty.txt:1-1`.",
		"Unknown line counts still warn: `large.go:1-99`.",
		"Ordinary citations remain valid: `main.go:1-1`.",
	}, "\n")

	report := verify.VerifyPages(".agentwiki/wiki", idx, map[string][]byte{"architecture.md": []byte(page)})
	if report.OK {
		t.Fatalf("report.OK = true, want false: %#v", report)
	}
	if got := countFindingCode(report.Errors, "empty_file"); got != 2 {
		t.Fatalf("empty_file errors = %d, want 2: %#v", got, report.Errors)
	}
	if got := countFindingCode(report.Warnings, "unknown_line_count"); got != 1 {
		t.Fatalf("unknown_line_count warnings = %d, want 1: %#v", got, report.Warnings)
	}
	for _, finding := range report.Errors {
		if finding.Code == "range_out_of_bounds" {
			t.Fatalf("known-empty citation used generic range error: %#v", finding)
		}
	}
}

// TestRunReportsSecretFileCitation covers the secrets-never-read invariant:
// a wiki page cites an indexed secret_like .env with a line range, and verify
// must flag it secret_file, derive no line information from it (no
// range_out_of_bounds leak), and — structurally — never open the file.
func TestRunReportsSecretFileCitation(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, ".env", "TOKEN=super-secret\nAPI_KEY=abcdef\n")
	secretOpened := false
	openFile := func(name string) (*os.File, error) {
		if filepath.Base(name) == ".env" {
			secretOpened = true
		}
		return os.Open(name)
	}
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: config.Default(), OpenFile: openFile}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, ".agentwiki/wiki/handedit.md", strings.Join([]string{
		"# Hand edited",
		"",
		"- Secret: `.env:1-99`",
	}, "\n"))

	report, err := verify.Run(verify.Options{Root: root, Config: config.Default()})
	if err != nil {
		t.Fatal(err)
	}
	if secretOpened {
		t.Fatal("a secret-like file was opened during scan/verify")
	}

	assertFindingCode(t, report.Errors, "secret_file")
	for _, finding := range report.Errors {
		if finding.File == ".env" && finding.Code == "range_out_of_bounds" {
			t.Fatalf("verify leaked line information for a secret file: %#v", finding)
		}
	}
	if report.OK {
		t.Fatalf("report.OK = true, want false: %#v", report)
	}
}

func TestRunRejectsSymlinkedWikiPage(t *testing.T) {
	root := fixtureRepo(t)
	target := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(target, []byte("outside secret content\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, ".agentwiki", "wiki", "leak.md")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := verify.Run(verify.Options{Root: root, Config: config.Default()}); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("verify.Run error = %v, want symlink refusal", err)
	}
}

func TestRunChecksGeneratedSymbolCitations(t *testing.T) {
	root := fixtureRepo(t)
	rewriteSymbols(t, root, []index.SymbolRecord{
		{Name: "renamedMain", Kind: "func", Language: "go", File: "main.go", StartLine: 3, EndLine: 3},
	})

	report, err := verify.Run(verify.Options{Root: root, Config: config.Default()})
	if err != nil {
		t.Fatal(err)
	}

	assertFindingCode(t, report.Errors, "symbol_missing")
	if report.OK {
		t.Fatalf("report.OK = true, want false: %#v", report)
	}
}

func TestRunWarnsForGeneratedVendorAndSymbolRangeMismatch(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "generated.pb.go", "package main\n\nfunc GeneratedThing() {}\n")
	writeFile(t, root, "vendor/lib/lib.go", "package lib\n")
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: config.Default()}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, ".agentwiki/wiki/warnings.md", strings.Join([]string{
		"# Warnings",
		"",
		"- Generated: `generated.pb.go:1-1`",
		"- Vendor: `vendor/lib/lib.go:1-1`",
		"- Mismatch: `main.go` — `main` func (`main.go:1-1`)",
	}, "\n"))

	report, err := verify.Run(verify.Options{Root: root, Config: config.Default()})
	if err != nil {
		t.Fatal(err)
	}

	if len(report.Errors) != 0 {
		t.Fatalf("warnings fixture errors = %#v, want none", report.Errors)
	}
	assertFindingCode(t, report.Warnings, "unsupported_file_kind")
	assertFindingCode(t, report.Warnings, "symbol_range_mismatch")
}

// fixtureRepo scans and generates a clean no-harness wiki. Its main.go
// deliberately imports a dotted target (gopkg.in/yaml.v3) so the wiki's Imports
// section is non-empty — the exact input finding 1 regressed on, where an
// import target with a dotted basename was misparsed as a file citation.
func fixtureRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	runGit(t, root, "init")
	writeFile(t, root, "go.mod", "module example.com/app\n\ngo 1.25.0\n")
	writeFile(t, root, "Makefile", "test:\n\tgo test ./...\n")
	writeFile(t, root, "main.go", "package main\n\nimport (\n\t\"fmt\"\n\n\t\"gopkg.in/yaml.v3\"\n)\n\nfunc main() {\n\tfmt.Println(yaml.Version)\n}\n")
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: config.Default()}); err != nil {
		t.Fatal(err)
	}
	if _, err := wiki.GenerateNone(context.Background(), wiki.GenerateOptions{Root: root, Config: config.Default()}); err != nil {
		t.Fatal(err)
	}
	return root
}

func readWikiPage(t *testing.T, root, page string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, ".agentwiki", "wiki", filepath.FromSlash(page)))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func rewriteSymbols(t *testing.T, root string, symbols []index.SymbolRecord) {
	t.Helper()
	var b strings.Builder
	encoder := json.NewEncoder(&b)
	for _, symbol := range symbols {
		if err := encoder.Encode(symbol); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".agentwiki", "index", "symbols.jsonl"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertCitation(t *testing.T, citation verify.Citation, file string, start, end int, symbol string) {
	t.Helper()
	if citation.File != file || citation.StartLine != start || citation.EndLine != end || citation.Symbol != symbol {
		t.Fatalf("citation = %#v, want file=%q start=%d end=%d symbol=%q", citation, file, start, end, symbol)
	}
}

func assertFindingCode(t *testing.T, findings []verify.Finding, code string) {
	t.Helper()
	for _, finding := range findings {
		if finding.Code == code {
			return
		}
	}
	t.Fatalf("findings missing code %q: %#v", code, findings)
}

func countFindingCode(findings []verify.Finding, code string) int {
	count := 0
	for _, finding := range findings {
		if finding.Code == code {
			count++
		}
	}
	return count
}

func writeFile(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

// TestVerifyPagesChecksInternalLinksAndModuleAgreement covers the two strict
// structural checks: links resolve to real pages, and index.md and modules/
// list the same set.
func TestVerifyPagesChecksInternalLinksAndModuleAgreement(t *testing.T) {
	tests := []struct {
		name     string
		contents map[string][]byte
		wantCode string
	}{
		{
			name: "resolving links and agreeing index",
			contents: map[string][]byte{
				"index.md":      []byte("# I\n\n- [Quickstart](quickstart.md)\n- [a](modules/a.md)\n"),
				"quickstart.md": []byte("# Q\n"),
				"modules/a.md":  []byte("# A\n\n[Wiki index](../index.md)\n"),
			},
		},
		{
			name: "dangling link",
			contents: map[string][]byte{
				"index.md": []byte("# I\n\n- [Gone](architecture.md)\n"),
			},
			wantCode: "link_unresolved",
		},
		{
			// README prose is embedded verbatim, so its links point at repo
			// files verify does not generate and must not report.
			name: "readme link in the embedded summary",
			contents: map[string][]byte{
				"index.md":      []byte("# I\n\nSee the [guide](CONTRIBUTING.md) and [docs](docs/usage.md).\n\n- [Quickstart](quickstart.md)\n"),
				"quickstart.md": []byte("# Q\n\nSee the [guide](CONTRIBUTING.md).\n"),
			},
		},
		{
			name: "module page missing from index",
			contents: map[string][]byte{
				"index.md":     []byte("# I\n"),
				"modules/a.md": []byte("# A\n"),
			},
			wantCode: "module_index_mismatch",
		},
		{
			name: "module pages without an index",
			contents: map[string][]byte{
				"modules/a.md": []byte("# A\n"),
			},
			wantCode: "module_index_mismatch",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			report := verify.VerifyPages(".agentwiki/wiki", index.Loaded{}, test.contents)
			if test.wantCode == "" {
				if !report.OK {
					t.Fatalf("errors = %#v, want none", report.Errors)
				}
				return
			}
			found := false
			for _, finding := range report.Errors {
				if finding.Code == test.wantCode {
					found = true
				}
			}
			if !found {
				t.Fatalf("errors = %#v, want %s", report.Errors, test.wantCode)
			}
		})
	}
}
