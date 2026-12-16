package modules

import (
	"reflect"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/index"
)

func TestSlug(t *testing.T) {
	tests := []struct {
		dir  string
		want string
	}{
		{dir: ".", want: "root"},
		{dir: "", want: "root"},
		{dir: "internal/cli", want: "internal-cli"},
		{dir: "src/Components/UI", want: "src-components-ui"},
		{dir: "a//b", want: "a-b"},
		{dir: "pkg/v1.2_beta", want: "pkg-v1-2-beta"},
		{dir: "_private", want: "private"},
		{dir: "___", want: "root"},
	}
	for _, test := range tests {
		if got := Slug(test.dir); got != test.want {
			t.Errorf("Slug(%q) = %q, want %q", test.dir, got, test.want)
		}
	}
}

func TestSelectAppliesSymbolFloorAndDepthCeiling(t *testing.T) {
	snapshot := index.Snapshot{
		Files: []index.FileRecord{
			{Path: "deep/a/b/c/x.go"},
			{Path: "thin/x.go"},
			{Path: "fat/x.go"},
		},
		Symbols: append(
			symbolsIn("deep/a/b/c/x.go", 5),
			append(symbolsIn("thin/x.go", 2), symbolsIn("fat/x.go", 5)...)...,
		),
	}
	selection := Select(snapshot, Options{MinSymbols: 5, MaxDepth: 3, MaxPages: 40})
	if got := dirsOf(selection); !reflect.DeepEqual(got, []string{"fat"}) {
		t.Fatalf("modules = %v, want only fat (thin is under the floor, deep is past the ceiling)", got)
	}
}

func TestSelectFoldsCappedModulesIntoNearestAncestor(t *testing.T) {
	snapshot := index.Snapshot{
		Files: []index.FileRecord{
			{Path: "app/x.go"},
			{Path: "app/sub/y.go"},
			{Path: "lonely/z.go"},
		},
		Symbols: append(
			symbolsIn("app/x.go", 9),
			append(symbolsIn("app/sub/y.go", 3), symbolsIn("lonely/z.go", 2)...)...,
		),
	}
	selection := Select(snapshot, Options{MinSymbols: 2, MaxDepth: 3, MaxPages: 1})
	if got := dirsOf(selection); !reflect.DeepEqual(got, []string{"app"}) {
		t.Fatalf("modules = %v, want the highest-symbol directory only", got)
	}
	if got := selection.Modules[0].FilePaths(); !reflect.DeepEqual(got, []string{"app/sub/y.go", "app/x.go"}) {
		t.Fatalf("app files = %v, want app/sub folded in", got)
	}
	if !reflect.DeepEqual(selection.Other, []string{"lonely"}) {
		t.Fatalf("other = %v, want lonely listed with no qualifying ancestor", selection.Other)
	}
}

func TestSelectSkipsSecretLikeFilesAndDisambiguatesSlugs(t *testing.T) {
	snapshot := index.Snapshot{
		Files: []index.FileRecord{
			{Path: "a/b/x.go"},
			{Path: "a-b/x.go"},
			{Path: "a/b/.env", SecretLike: true},
		},
		Symbols: append(symbolsIn("a/b/x.go", 2), symbolsIn("a-b/x.go", 2)...),
	}
	selection := Select(snapshot, Options{MinSymbols: 2, MaxDepth: 3, MaxPages: 40})
	if got := slugsOf(selection); !reflect.DeepEqual(got, []string{"a-b", "a-b-2"}) {
		t.Fatalf("slugs = %v, want a disambiguated pair", got)
	}
	for _, module := range selection.Modules {
		for _, file := range module.Files {
			if file.SecretLike {
				t.Fatalf("module %s listed a secret-like file", module.Slug)
			}
		}
	}
}

func TestSelectReservesEveryAssignedSlug(t *testing.T) {
	var snapshot index.Snapshot
	for _, file := range []string{"a/x.go", "a-2/x.go", "a_/x.go"} {
		snapshot.Files = append(snapshot.Files, index.FileRecord{Path: file})
		snapshot.Symbols = append(snapshot.Symbols, symbolsIn(file, 2)...)
	}
	selection := Select(snapshot, Options{MinSymbols: 2, MaxDepth: 3, MaxPages: 40})
	if got, want := slugsOf(selection), []string{"a", "a-2", "a-3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("slugs = %v, want %v", got, want)
	}
}

func TestResolveMapsGoAndRelativeImportsToModules(t *testing.T) {
	snapshot := index.Snapshot{
		Repo:    index.RepoInfo{GoModule: "example.com/demo"},
		Files:   []index.FileRecord{{Path: "internal/store/s.go"}, {Path: "src/lib/t.ts"}, {Path: "src/i.ts"}},
		Symbols: append(symbolsIn("internal/store/s.go", 2), append(symbolsIn("src/lib/t.ts", 2), symbolsIn("src/i.ts", 2)...)...),
	}
	selection := Select(snapshot, Options{MinSymbols: 2, MaxDepth: 3, MaxPages: 40})
	tests := []struct {
		file, target, want string
		ok                 bool
	}{
		{file: "main.go", target: "example.com/demo/internal/store", want: "internal-store", ok: true},
		{file: "src/i.ts", target: "./lib/t", want: "src-lib", ok: true},
		{file: "src/i.ts", target: "react", ok: false},
		// A third-party path whose tail matches a local directory is external.
		{file: "main.go", target: "github.com/thirdparty/lib/internal/store", ok: false},
		{file: "main.go", target: "internal/store", ok: false},
	}
	for _, test := range tests {
		got, ok := selection.Resolve(test.file, test.target)
		if ok != test.ok || got != test.want {
			t.Errorf("Resolve(%q, %q) = %q, %v; want %q, %v", test.file, test.target, got, ok, test.want, test.ok)
		}
	}
}

// Without a go.mod the module path is unknown, so only an exact directory match
// counts and a scoped bare specifier stays external.
func TestResolveWithoutAModulePathOnlyMatchesExactDirectories(t *testing.T) {
	snapshot := index.Snapshot{
		Files:   []index.FileRecord{{Path: "styles/a.ts"}, {Path: "src/i.ts"}},
		Symbols: append(symbolsIn("styles/a.ts", 2), symbolsIn("src/i.ts", 2)...),
	}
	selection := Select(snapshot, Options{MinSymbols: 2, MaxDepth: 3, MaxPages: 40})
	tests := []struct {
		file, target, want string
		ok                 bool
	}{
		{file: "src/i.ts", target: "@mui/material/styles", ok: false},
		{file: "src/i.ts", target: "lodash/fp", ok: false},
		{file: "src/i.ts", target: "styles", want: "styles", ok: true},
	}
	for _, test := range tests {
		got, ok := selection.Resolve(test.file, test.target)
		if ok != test.ok || got != test.want {
			t.Errorf("Resolve(%q, %q) = %q, %v; want %q, %v", test.file, test.target, got, ok, test.want, test.ok)
		}
	}
}

func symbolsIn(file string, count int) []index.SymbolRecord {
	symbols := make([]index.SymbolRecord, 0, count)
	for i := 0; i < count; i++ {
		symbols = append(symbols, index.SymbolRecord{File: file, Name: string(rune('A' + i)), StartLine: i + 1, EndLine: i + 1})
	}
	return symbols
}

func dirsOf(selection Selection) []string {
	dirs := make([]string, 0, len(selection.Modules))
	for _, module := range selection.Modules {
		dirs = append(dirs, module.Dir)
	}
	return dirs
}

func slugsOf(selection Selection) []string {
	slugs := make([]string, 0, len(selection.Modules))
	for _, module := range selection.Modules {
		slugs = append(slugs, module.Slug)
	}
	return slugs
}
