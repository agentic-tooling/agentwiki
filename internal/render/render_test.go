package render

import (
	"testing"

	"github.com/agentic-tooling/personalwiki/internal/index"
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

- ` + "`go.mod`" + ` - config file
- ` + "`main.go`" + ` - source file (go)

## Key Symbols

- ` + "`main.go:3-5`" + ` - ` + "`main`" + ` func
- ` + "`src/routes.ts:4-8`" + ` - ` + "`createRouter`" + ` func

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
	got := QuickstartMarkdown(goldenIndex())
	want := `# Quickstart

Index hash: ` + "`abc123`" + `

Indexed 3 files, 2 symbols, 1 imports, 1 routes, and 1 config files.

## Start Here

- ` + "`go.mod`" + ` - config file
- ` + "`main.go`" + ` - source file

## Key Symbols

- ` + "`main.go:3-5`" + ` - ` + "`main`" + ` func
- ` + "`src/routes.ts:4-8`" + ` - ` + "`createRouter`" + ` func

## Routes

- ` + "`GET`" + ` ` + "`/users`" + ` - ` + "`src/routes.ts:6-6`" + ` (express)

## Generated Artifacts

- ` + "`.personalwiki/index/*.jsonl`" + ` - deterministic machine-readable index files
- ` + "`.personalwiki/wiki/source-map.md`" + ` - grouped source overview generated from the index
- ` + "`.personalwiki/wiki/quickstart.md`" + ` - this no-harness quickstart generated from the index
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
