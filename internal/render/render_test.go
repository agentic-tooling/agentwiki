package render

import (
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/index"
)

func TestSourceMapMarkdownGolden(t *testing.T) {
	got := SourceMapMarkdown(goldenIndex())
	want := `# Source Map

Index hash: ` + "`abc123`" + `

Indexed 3 files, 2 symbols, 1 imports, 1 routes, and 1 config files.

## Languages

- go: 1 files
- typescript: 1 files

## Directories

- ` + "`." + "`" + ` - 2 files
- ` + "`src/`" + ` - 1 files

## Entrypoints

- ` + "`main.go`" + ` - source file (go)

## Project Manifests

- ` + "`go.mod`" + ` - config file

## Key Symbols

- ` + "`main.go`" + ` — ` + "`main`" + ` func (` + "`main.go:3-5`" + `)
- ` + "`src/routes.ts`" + ` — ` + "`createRouter`" + ` func (` + "`src/routes.ts:4-8`" + `)

## Routes

- ` + "`GET`" + ` ` + "`/users`" + ` - ` + "`src/routes.ts:6-6`" + ` (express)

## Imports

- ` + "`src/routes.ts`" + ` imports ` + "`express`" + `

## Config Files

- ` + "`go.mod`" + `

## Index Warnings

- No non-fatal index errors were recorded.
`
	if got != want {
		t.Fatalf("SourceMapMarkdown() mismatch\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestQuickstartMarkdownGolden(t *testing.T) {
	got := QuickstartMarkdown(goldenIndex(), ".agentwiki")
	want := `# Quickstart

Index hash: ` + "`abc123`" + `

Indexed 3 files, 2 symbols, 1 imports, 1 routes, and 1 config files.

## What is this repo

No README summary was found.

0 test files indexed.

## Getting Started

- This is a Go module - build with ` + "`go build ./...`" + ` and run with ` + "`go run ./...`" + `.

## Start Here

- ` + "`main.go`" + ` - source file

## Project Manifests

- ` + "`go.mod`" + ` - config file

## Key Symbols

- ` + "`main.go`" + ` — ` + "`main`" + ` func (` + "`main.go:3-5`" + `)
- ` + "`src/routes.ts`" + ` — ` + "`createRouter`" + ` func (` + "`src/routes.ts:4-8`" + `)

## Routes

- ` + "`GET`" + ` ` + "`/users`" + ` - ` + "`src/routes.ts:6-6`" + ` (express)

## Generated Artifacts

- ` + "`.agentwiki/index/*.jsonl`" + ` - deterministic machine-readable index files
- ` + "`.agentwiki/wiki/source-map.md`" + ` - grouped source overview generated from the index
- ` + "`.agentwiki/wiki/quickstart.md`" + ` - this no-harness quickstart generated from the index
`
	if got != want {
		t.Fatalf("QuickstartMarkdown() mismatch\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSymbolTSVGolden(t *testing.T) {
	got := SymbolTSV(goldenIndex())
	want := "name\tkind\tfile\tstart\tend\nmain\tfunc\tmain.go\t3\t5\ncreateRouter\tfunc\tsrc/routes.ts\t4\t8\n"
	if got != want {
		t.Fatalf("SymbolTSV() = %q, want %q", got, want)
	}
}

func TestSelectKeySymbols_ExcludesTestFilesAndRoundRobinsPackages(t *testing.T) {
	idx := multiPackageIndex()

	selected, eligible := selectKeySymbols(idx, 3)

	if eligible != 4 {
		t.Fatalf("eligible count = %d, want 4 (test-file symbols excluded)", eligible)
	}
	if len(selected) != 3 {
		t.Fatalf("selected %d symbols, want 3", len(selected))
	}

	names := make([]string, len(selected))
	dirs := map[string]bool{}
	for i, symbol := range selected {
		names[i] = symbol.Name
		if strings.HasSuffix(symbol.File, "_test.go") {
			t.Fatalf("selected a test-file symbol %q from %s", symbol.Name, symbol.File)
		}
		dirs[symbol.File] = true
	}
	// Round-robin over packages: exactly one exported symbol from each of the
	// three source packages, unexported helper a2 pushed past the limit.
	if got, want := strings.Join(names, ","), "A1,B1,C1"; got != want {
		t.Fatalf("selected names = %q, want %q", got, want)
	}
	if len(dirs) != 3 {
		t.Fatalf("selected symbols span %d packages, want 3", len(dirs))
	}
}

func TestWriteSymbols_EmitsOmittedNoteAndExcludesTests(t *testing.T) {
	var b strings.Builder
	writeSymbols(&b, multiPackageIndex(), 3)
	got := b.String()

	for _, want := range []string{
		"`internal/a/a.go",
		"`internal/b/b.go",
		"`internal/c/c.go",
		"- 1 more symbols omitted from this view.\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("writeSymbols output missing %q\n%s", want, got)
		}
	}
	if strings.Contains(got, "a_test.go") {
		t.Fatalf("writeSymbols leaked a test-file symbol\n%s", got)
	}
}

func TestWriteSymbols_EmptyIndex(t *testing.T) {
	var b strings.Builder
	writeSymbols(&b, index.Loaded{}, 40)
	if got := b.String(); !strings.Contains(got, "No symbols were indexed.") {
		t.Fatalf("writeSymbols on empty index = %q", got)
	}
}

func TestWriteSymbols_AllTestSymbols(t *testing.T) {
	idx := index.Loaded{
		Files:   []index.FileRecord{{Path: "internal/a/a_test.go", Kind: index.FileKindTest}},
		Symbols: []index.SymbolRecord{{Name: "TestA", Kind: "func", File: "internal/a/a_test.go", StartLine: 1, EndLine: 2, Exported: true}},
	}
	var b strings.Builder
	writeSymbols(&b, idx, 40)
	if got := b.String(); !strings.Contains(got, "No non-test symbols were indexed.") {
		t.Fatalf("writeSymbols with only test symbols = %q", got)
	}
}

func TestWriteGitSummary_PresentAndAbsent(t *testing.T) {
	t.Run("present dirty", func(t *testing.T) {
		var b strings.Builder
		idx := index.Loaded{Git: []byte(`{"head":"abcdef1234567890","branch":"feat/x","dirty":true}`)}
		writeGitSummary(&b, idx)
		if got, want := b.String(), "Branch `feat/x` at `abcdef1` (dirty working tree).\n\n"; got != want {
			t.Fatalf("git summary = %q, want %q", got, want)
		}
	})
	t.Run("branch only clean", func(t *testing.T) {
		var b strings.Builder
		idx := index.Loaded{Git: []byte(`{"branch":"main","dirty":false}`)}
		writeGitSummary(&b, idx)
		if got, want := b.String(), "Branch `main` (clean working tree).\n\n"; got != want {
			t.Fatalf("git summary = %q, want %q", got, want)
		}
	})
	t.Run("absent", func(t *testing.T) {
		var b strings.Builder
		writeGitSummary(&b, index.Loaded{})
		if got := b.String(); got != "" {
			t.Fatalf("git summary for empty git = %q, want empty", got)
		}
	})
	t.Run("empty fields omitted", func(t *testing.T) {
		var b strings.Builder
		writeGitSummary(&b, index.Loaded{Git: []byte(`{"head":"","branch":"","dirty":false}`)})
		if got := b.String(); got != "" {
			t.Fatalf("git summary for empty fields = %q, want empty", got)
		}
	})
	t.Run("invalid json ignored", func(t *testing.T) {
		var b strings.Builder
		writeGitSummary(&b, index.Loaded{Git: []byte(`not json`)})
		if got := b.String(); got != "" {
			t.Fatalf("git summary for invalid json = %q, want empty", got)
		}
	})
}

func TestQuickstart_ReadmeSummaryAndTestCount(t *testing.T) {
	idx := index.Loaded{
		Repo: index.RepoInfo{ReadmeSummary: "A local-first Go CLI that indexes a repo."},
		Files: []index.FileRecord{
			{Path: "main.go", Kind: index.FileKindSource, Language: "go"},
			{Path: "main_test.go", Kind: index.FileKindTest, Language: "go"},
			{Path: "internal/a/a_test.go", Kind: index.FileKindTest, Language: "go"},
		},
	}
	got := QuickstartMarkdown(idx, ".agentwiki")
	if !strings.Contains(got, "A local-first Go CLI that indexes a repo.") {
		t.Fatalf("quickstart missing README blurb:\n%s", got)
	}
	if !strings.Contains(got, "2 test files indexed.") {
		t.Fatalf("quickstart missing test count:\n%s", got)
	}
}

func TestEntrypointAndManifestSplit(t *testing.T) {
	files := []index.FileRecord{
		{Path: "cmd/app/main.go", Kind: index.FileKindSource, Language: "go"},
		{Path: "main.go", Kind: index.FileKindSource, Language: "go"},
		{Path: "go.mod", Kind: index.FileKindConfig},
		{Path: "package.json", Kind: index.FileKindConfig},
	}
	entrypoints := entrypointFiles(files)
	manifests := manifestFiles(files)

	var entPaths, manPaths []string
	for _, f := range entrypoints {
		entPaths = append(entPaths, f.Path)
	}
	for _, f := range manifests {
		manPaths = append(manPaths, f.Path)
	}
	if got, want := strings.Join(entPaths, ","), "cmd/app/main.go,main.go"; got != want {
		t.Fatalf("entrypoints = %q, want %q", got, want)
	}
	if got, want := strings.Join(manPaths, ","), "go.mod,package.json"; got != want {
		t.Fatalf("manifests = %q, want %q", got, want)
	}
}

func TestRunHints_GoAndJS(t *testing.T) {
	goIdx := index.Loaded{
		Languages: map[string]int{"go": 3},
		Files:     []index.FileRecord{{Path: "go.mod", Kind: index.FileKindConfig}},
	}
	hints := runHints(goIdx)
	if len(hints) != 1 || !strings.Contains(hints[0], "go build ./...") {
		t.Fatalf("go run hints = %#v", hints)
	}

	jsIdx := index.Loaded{
		Languages: map[string]int{"typescript": 5},
		Files:     []index.FileRecord{{Path: "package.json", Kind: index.FileKindConfig}},
	}
	hints = runHints(jsIdx)
	if len(hints) != 1 || !strings.Contains(hints[0], "pnpm install") {
		t.Fatalf("js run hints = %#v", hints)
	}

	// go.mod present but Go is not the top language: no Go hint.
	notGo := index.Loaded{
		Languages: map[string]int{"go": 1, "python": 5},
		Files:     []index.FileRecord{{Path: "go.mod", Kind: index.FileKindConfig}},
	}
	if hints := runHints(notGo); len(hints) != 0 {
		t.Fatalf("run hints when Go is not dominant = %#v, want none", hints)
	}
}

func TestTopLanguage_TieBreakByName(t *testing.T) {
	if got := topLanguage(map[string]int{"go": 2, "python": 2}); got != "go" {
		t.Fatalf("topLanguage tie = %q, want go", got)
	}
	if got := topLanguage(map[string]int{}); got != "" {
		t.Fatalf("topLanguage empty = %q, want empty", got)
	}
}

// multiPackageIndex has 4 eligible symbols across 3 source packages plus a
// test-file symbol that must be excluded from Key Symbols selection.
func multiPackageIndex() index.Loaded {
	return index.Loaded{
		Files: []index.FileRecord{
			{Path: "internal/a/a.go", Kind: index.FileKindSource, Language: "go"},
			{Path: "internal/a/a_test.go", Kind: index.FileKindTest, Language: "go"},
			{Path: "internal/b/b.go", Kind: index.FileKindSource, Language: "go"},
			{Path: "internal/c/c.go", Kind: index.FileKindSource, Language: "go"},
		},
		Symbols: []index.SymbolRecord{
			{Name: "A1", Kind: "func", File: "internal/a/a.go", StartLine: 3, EndLine: 5, Exported: true},
			{Name: "a2", Kind: "func", File: "internal/a/a.go", StartLine: 7, EndLine: 9},
			{Name: "TestA", Kind: "func", File: "internal/a/a_test.go", StartLine: 3, EndLine: 6, Exported: true},
			{Name: "B1", Kind: "func", File: "internal/b/b.go", StartLine: 3, EndLine: 5, Exported: true},
			{Name: "C1", Kind: "func", File: "internal/c/c.go", StartLine: 3, EndLine: 5, Exported: true},
		},
	}
}

func goldenIndex() index.Loaded {
	return index.Loaded{
		Languages: map[string]int{"go": 1, "typescript": 1},
		Files: []index.FileRecord{
			{Path: "go.mod", Kind: index.FileKindConfig},
			{Path: "main.go", Kind: index.FileKindSource, Language: "go"},
			{Path: "src/routes.ts", Kind: index.FileKindSource, Language: "typescript"},
		},
		Symbols: []index.SymbolRecord{
			{Name: "main", Kind: "func", Language: "go", File: "main.go", StartLine: 3, EndLine: 5},
			{Name: "createRouter", Kind: "func", Language: "typescript", File: "src/routes.ts", StartLine: 4, EndLine: 8},
		},
		Imports: []index.ImportRecord{
			{File: "src/routes.ts", Source: "src/routes.ts", Target: "express", Language: "typescript"},
		},
		Routes: []index.RouteRecord{
			{Method: "GET", Path: "/users", File: "src/routes.ts", StartLine: 6, Framework: "express"},
		},
		Configs: []index.ConfigRecord{
			{Path: "go.mod", Kind: "config"},
		},
		State: index.State{IndexHash: "abc123"},
	}
}
