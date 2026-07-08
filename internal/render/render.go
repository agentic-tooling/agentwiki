package render

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/agentic-tooling/personalwiki/internal/index"
)

func SymbolTSV(idx index.Loaded) string {
	var b strings.Builder
	b.WriteString("name\tkind\tfile\tstart\tend\n")
	for _, symbol := range idx.Symbols {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%d\t%d\n", symbol.Name, symbol.Kind, symbol.File, symbol.StartLine, symbol.EndLine)
	}
	return b.String()
}

func SourceMapMarkdown(idx index.Loaded) string {
	var b strings.Builder
	b.WriteString("# Source Map\n\n")
	writeIndexSummary(&b, idx)
	writeLanguages(&b, idx)
	writeDirectories(&b, idx)
	writeEntrypoints(&b, idx)
	writeSymbols(&b, idx, 40)
	writeRoutes(&b, idx)
	writeImports(&b, idx, 40)
	writeConfigs(&b, idx)
	writeErrors(&b, idx)
	return b.String()
}

func QuickstartMarkdown(idx index.Loaded) string {
	var b strings.Builder
	b.WriteString("# Quickstart\n\n")
	writeIndexSummary(&b, idx)
	b.WriteString("## Start Here\n\n")
	entrypoints := entrypointFiles(idx.Files)
	if len(entrypoints) == 0 {
		b.WriteString("- No obvious entrypoint files were found in the index.\n")
	} else {
		for _, file := range entrypoints {
			fmt.Fprintf(&b, "- `%s` - %s file\n", file.Path, file.Kind)
		}
	}
	b.WriteString("\n")

	b.WriteString("## Key Symbols\n\n")
	if len(idx.Symbols) == 0 {
		b.WriteString("- No symbols were indexed.\n")
	} else {
		selected, eligible := selectKeySymbols(idx, 12)
		if len(selected) == 0 {
			b.WriteString("- No non-test symbols were indexed.\n")
		} else {
			for _, symbol := range selected {
				fmt.Fprintf(&b, "- `%s:%d-%d` - `%s` %s\n", symbol.File, symbol.StartLine, symbol.EndLine, symbol.Name, symbol.Kind)
			}
			if eligible > 12 {
				fmt.Fprintf(&b, "- %d more symbols omitted from this view.\n", eligible-12)
			}
		}
	}
	b.WriteString("\n")

	b.WriteString("## Routes\n\n")
	if len(idx.Routes) == 0 {
		b.WriteString("- No routes were indexed.\n")
	} else {
		for _, route := range idx.Routes {
			method := route.Method
			if method == "" {
				method = "ANY"
			}
			fmt.Fprintf(&b, "- `%s` `%s` - `%s:%d-%d`", method, route.Path, route.File, route.StartLine, route.StartLine)
			if route.Framework != "" {
				fmt.Fprintf(&b, " (%s)", route.Framework)
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\n")

	b.WriteString("## Generated Artifacts\n\n")
	b.WriteString("- `.personalwiki/index/*.jsonl` - deterministic machine-readable index files\n")
	b.WriteString("- `.personalwiki/wiki/source-map.md` - grouped source overview generated from the index\n")
	b.WriteString("- `.personalwiki/wiki/quickstart.md` - this no-harness quickstart generated from the index\n")
	return b.String()
}

func writeIndexSummary(b *strings.Builder, idx index.Loaded) {
	fmt.Fprintf(b, "Index hash: `%s`\n\n", idx.State.IndexHash)
	fmt.Fprintf(b, "Indexed %d files, %d symbols, %d imports, %d routes, and %d config files.\n\n",
		len(idx.Files), len(idx.Symbols), len(idx.Imports), len(idx.Routes), len(idx.Configs))
}

func writeLanguages(b *strings.Builder, idx index.Loaded) {
	b.WriteString("## Languages\n\n")
	if len(idx.Languages) == 0 {
		b.WriteString("- No language counts were recorded.\n\n")
		return
	}
	for _, language := range sortedKeys(idx.Languages) {
		fmt.Fprintf(b, "- %s: %d files\n", language, idx.Languages[language])
	}
	b.WriteString("\n")
}

func writeDirectories(b *strings.Builder, idx index.Loaded) {
	b.WriteString("## Directories\n\n")
	counts := map[string]int{}
	for _, file := range idx.Files {
		counts[topDir(file.Path)]++
	}
	for _, dir := range sortedKeys(counts) {
		fmt.Fprintf(b, "- `%s` - %d files\n", dir, counts[dir])
	}
	b.WriteString("\n")
}

func writeEntrypoints(b *strings.Builder, idx index.Loaded) {
	b.WriteString("## Entrypoints\n\n")
	entrypoints := entrypointFiles(idx.Files)
	if len(entrypoints) == 0 {
		b.WriteString("- No obvious entrypoint files were found.\n\n")
		return
	}
	for _, file := range entrypoints {
		fmt.Fprintf(b, "- `%s` - %s file", file.Path, file.Kind)
		if file.Language != "" {
			fmt.Fprintf(b, " (%s)", file.Language)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
}

func writeSymbols(b *strings.Builder, idx index.Loaded, limit int) {
	b.WriteString("## Key Symbols\n\n")
	if len(idx.Symbols) == 0 {
		b.WriteString("- No symbols were indexed.\n\n")
		return
	}
	selected, eligible := selectKeySymbols(idx, limit)
	if len(selected) == 0 {
		b.WriteString("- No non-test symbols were indexed.\n\n")
		return
	}
	for _, symbol := range selected {
		parent := ""
		if symbol.Parent != "" {
			parent = fmt.Sprintf(" parent `%s`", symbol.Parent)
		}
		confidence := ""
		if symbol.Confidence != "" {
			confidence = fmt.Sprintf(" confidence `%s`", symbol.Confidence)
		}
		fmt.Fprintf(b, "- `%s:%d-%d` - `%s` %s%s%s\n", symbol.File, symbol.StartLine, symbol.EndLine, symbol.Name, symbol.Kind, parent, confidence)
	}
	if eligible > limit {
		fmt.Fprintf(b, "- %d more symbols omitted from this view.\n", eligible-limit)
	}
	b.WriteString("\n")
}

func writeRoutes(b *strings.Builder, idx index.Loaded) {
	b.WriteString("## Routes\n\n")
	if len(idx.Routes) == 0 {
		b.WriteString("- No routes were indexed.\n\n")
		return
	}
	for _, route := range idx.Routes {
		method := route.Method
		if method == "" {
			method = "ANY"
		}
		fmt.Fprintf(b, "- `%s` `%s` - `%s:%d-%d`", method, route.Path, route.File, route.StartLine, route.StartLine)
		if route.Framework != "" {
			fmt.Fprintf(b, " (%s)", route.Framework)
		}
		if route.Handler != "" {
			fmt.Fprintf(b, " handler `%s`", route.Handler)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
}

func writeImports(b *strings.Builder, idx index.Loaded, limit int) {
	b.WriteString("## Imports\n\n")
	if len(idx.Imports) == 0 {
		b.WriteString("- No imports were indexed.\n\n")
		return
	}
	count := min(len(idx.Imports), limit)
	for _, imported := range idx.Imports[:count] {
		fmt.Fprintf(b, "- `%s` imports `%s`\n", imported.File, imported.Target)
	}
	if len(idx.Imports) > limit {
		fmt.Fprintf(b, "- %d more imports omitted from this view.\n", len(idx.Imports)-limit)
	}
	b.WriteString("\n")
}

func writeConfigs(b *strings.Builder, idx index.Loaded) {
	b.WriteString("## Config Files\n\n")
	if len(idx.Configs) == 0 {
		b.WriteString("- No config files were indexed.\n\n")
		return
	}
	for _, config := range idx.Configs {
		fmt.Fprintf(b, "- `%s`\n", config.Path)
	}
	b.WriteString("\n")
}

func writeErrors(b *strings.Builder, idx index.Loaded) {
	b.WriteString("## Index Warnings\n\n")
	if len(idx.Errors) == 0 {
		b.WriteString("- No non-fatal index errors were recorded.\n")
		return
	}
	for _, indexedError := range idx.Errors {
		if indexedError.File == "" {
			fmt.Fprintf(b, "- %s: %s\n", indexedError.Stage, indexedError.Detail)
			continue
		}
		fmt.Fprintf(b, "- `%s` %s: %s\n", indexedError.File, indexedError.Stage, indexedError.Detail)
	}
}

func entrypointFiles(files []index.FileRecord) []index.FileRecord {
	var entrypoints []index.FileRecord
	for _, file := range files {
		base := path.Base(file.Path)
		if base == "main.go" || base == "package.json" || base == "go.mod" || strings.HasPrefix(file.Path, "cmd/") {
			entrypoints = append(entrypoints, file)
		}
	}
	sort.Slice(entrypoints, func(i, j int) bool { return entrypoints[i].Path < entrypoints[j].Path })
	return entrypoints
}

// selectKeySymbols filters out symbols that live in test files, then chooses up
// to limit "key" symbols using a deterministic, stable order. It returns the
// selected symbols along with the total number of eligible (non-test) symbols so
// callers can report how many were omitted.
//
// Selection round-robins across package directories so every package surfaces
// rather than only the alphabetically-first ones, and within each directory it
// prefers exported, top-level symbols ahead of unexported helpers. All ordering
// is total and deterministic (ties broken by file, start line, then name).
//
// Grouping uses the full package directory (path.Dir) rather than topDir: in
// this repo every package lives under internal/, which topDir collapses into a
// single bucket, so topDir grouping would leave whole packages absent.
func selectKeySymbols(idx index.Loaded, limit int) ([]index.SymbolRecord, int) {
	testPaths := testFilePaths(idx.Files)

	groups := map[string][]index.SymbolRecord{}
	eligible := 0
	for _, symbol := range idx.Symbols {
		if testPaths[symbol.File] {
			continue
		}
		eligible++
		dir := path.Dir(symbol.File)
		groups[dir] = append(groups[dir], symbol)
	}

	dirs := make([]string, 0, len(groups))
	for dir := range groups {
		dirs = append(dirs, dir)
		sort.Slice(groups[dir], func(i, j int) bool {
			return lessKeySymbol(groups[dir][i], groups[dir][j])
		})
	}
	sort.Strings(dirs)

	if limit < 0 {
		limit = 0
	}
	selected := make([]index.SymbolRecord, 0, min(limit, eligible))
	offsets := make(map[string]int, len(dirs))
	for len(selected) < limit {
		progressed := false
		for _, dir := range dirs {
			if len(selected) >= limit {
				break
			}
			offset := offsets[dir]
			if offset >= len(groups[dir]) {
				continue
			}
			selected = append(selected, groups[dir][offset])
			offsets[dir] = offset + 1
			progressed = true
		}
		if !progressed {
			break
		}
	}
	return selected, eligible
}

// testFilePaths returns the set of index file paths whose kind is test. It is
// only used for lookups, never ranged, so its map construction stays
// deterministic-safe.
func testFilePaths(files []index.FileRecord) map[string]bool {
	paths := make(map[string]bool)
	for _, file := range files {
		if file.Kind == index.FileKindTest {
			paths[file.Path] = true
		}
	}
	return paths
}

// symbolRank tiers symbols so exported, top-level declarations sort ahead of
// unexported helpers. Lower is more important.
func symbolRank(symbol index.SymbolRecord) int {
	switch {
	case symbol.Exported && symbol.Parent == "":
		return 0
	case symbol.Exported:
		return 1
	case symbol.Parent == "":
		return 2
	default:
		return 3
	}
}

func lessKeySymbol(a, b index.SymbolRecord) bool {
	if ra, rb := symbolRank(a), symbolRank(b); ra != rb {
		return ra < rb
	}
	if a.File != b.File {
		return a.File < b.File
	}
	if a.StartLine != b.StartLine {
		return a.StartLine < b.StartLine
	}
	return a.Name < b.Name
}

func topDir(filePath string) string {
	dir := path.Dir(filePath)
	if dir == "." {
		return "."
	}
	first, _, found := strings.Cut(dir, "/")
	if !found {
		return first + "/"
	}
	return first + "/"
}

func sortedKeys(values map[string]int) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
