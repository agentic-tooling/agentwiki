package verify

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentic-tooling/personalwiki/internal/config"
	"github.com/agentic-tooling/personalwiki/internal/index"
	"github.com/agentic-tooling/personalwiki/internal/scanner"
	"github.com/agentic-tooling/personalwiki/internal/wiki"
)

func TestParseMarkdownCitations(t *testing.T) {
	content := []byte(strings.Join([]string{
		"- `main.go` file citation",
		"- `internal/app/server.go:3-9` range citation",
		"- `internal/app/server.go` — `NewServer` symbol citation",
		"- `internal/app/server.go:3-9` — `NewServer` ranged symbol citation",
		"- `Makefile` and `Dockerfile:1-2` are known extensionless file citations",
		"- `go build ./...` command, `abc123` hash, and `.personalwiki/index/*.jsonl` glob are not citations",
		"- `README` is not treated as a citation just because it is backticked",
	}, "\n"))

	citations := ParseMarkdown("quickstart.md", content)

	if len(citations) != 6 {
		t.Fatalf("ParseMarkdown() returned %d citations, want 6: %#v", len(citations), citations)
	}
	assertCitation(t, citations[0], "main.go", 0, 0, "")
	assertCitation(t, citations[1], "internal/app/server.go", 3, 9, "")
	assertCitation(t, citations[2], "internal/app/server.go", 0, 0, "NewServer")
	assertCitation(t, citations[3], "internal/app/server.go", 3, 9, "NewServer")
	assertCitation(t, citations[4], "Makefile", 0, 0, "")
	assertCitation(t, citations[5], "Dockerfile", 1, 2, "")
}

func TestRunCleanGeneratedWikiPasses(t *testing.T) {
	root := fixtureRepo(t)

	report, err := Run(Options{Root: root, Config: config.Default()})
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
}

func TestRunReportsBrokenCitations(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, ".personalwiki/wiki/broken.md", strings.Join([]string{
		"# Broken",
		"",
		"- Missing file: `missing.go`",
		"- Bad range: `main.go:1-99`",
		"- Missing symbol: `main.go` — `MissingSymbol`",
	}, "\n"))

	report, err := Run(Options{Root: root, Config: config.Default()})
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

func TestRunChecksGeneratedSymbolCitations(t *testing.T) {
	root := fixtureRepo(t)
	rewriteSymbols(t, root, []index.SymbolRecord{
		{Name: "renamedMain", Kind: "func", Language: "go", File: "main.go", StartLine: 3, EndLine: 3},
	})

	report, err := Run(Options{Root: root, Config: config.Default()})
	if err != nil {
		t.Fatal(err)
	}

	assertFindingCode(t, report.Errors, "symbol_missing")
	if report.OK {
		t.Fatalf("report.OK = true, want false: %#v", report)
	}
}

func TestRunChecksGeneratedExtensionlessFileCitations(t *testing.T) {
	root := fixtureRepo(t)
	if err := os.Remove(filepath.Join(root, "Makefile")); err != nil {
		t.Fatal(err)
	}

	report, err := Run(Options{Root: root, Config: config.Default()})
	if err != nil {
		t.Fatal(err)
	}

	assertFindingCode(t, report.Errors, "file_missing")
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
	writeFile(t, root, ".personalwiki/wiki/warnings.md", strings.Join([]string{
		"# Warnings",
		"",
		"- Generated: `generated.pb.go`",
		"- Vendor: `vendor/lib/lib.go`",
		"- Mismatch: `main.go:1-1` — `main`",
	}, "\n"))

	report, err := Run(Options{Root: root, Config: config.Default()})
	if err != nil {
		t.Fatal(err)
	}

	if len(report.Errors) != 0 {
		t.Fatalf("warnings fixture errors = %#v, want none", report.Errors)
	}
	assertFindingCode(t, report.Warnings, "unsupported_file_kind")
	assertFindingCode(t, report.Warnings, "symbol_range_mismatch")
}

func fixtureRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	runGit(t, root, "init")
	writeFile(t, root, "go.mod", "module example.com/app\n\ngo 1.25.0\n")
	writeFile(t, root, "Makefile", "test:\n\tgo test ./...\n")
	writeFile(t, root, "main.go", "package main\n\nfunc main() {}\n")
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: root, Config: config.Default()}); err != nil {
		t.Fatal(err)
	}
	if _, err := wiki.GenerateNone(context.Background(), wiki.GenerateOptions{Root: root, Config: config.Default()}); err != nil {
		t.Fatal(err)
	}
	return root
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
	if err := os.WriteFile(filepath.Join(root, ".personalwiki", "index", "symbols.jsonl"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertCitation(t *testing.T, citation Citation, file string, start, end int, symbol string) {
	t.Helper()
	if citation.File != file || citation.StartLine != start || citation.EndLine != end || citation.Symbol != symbol {
		t.Fatalf("citation = %#v, want file=%q start=%d end=%d symbol=%q", citation, file, start, end, symbol)
	}
}

func assertFindingCode(t *testing.T, findings []Finding, code string) {
	t.Helper()
	for _, finding := range findings {
		if finding.Code == code {
			return
		}
	}
	t.Fatalf("findings missing code %q: %#v", code, findings)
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
