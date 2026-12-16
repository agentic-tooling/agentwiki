package render

import (
	"fmt"
	"sort"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/markup"
	"github.com/agentic-tooling/agentwiki/internal/modules"
)

// PageOptions carries the few page inputs that are not index records.
type PageOptions struct {
	IncludeUnexported bool
	HasArchitecture   bool
	Version           string
}

// OverviewPlaceholder is the fixed line a module page carries until harness
// prose replaces it. It is part of the deterministic bytes.
const OverviewPlaceholder = "_No overview prose yet. Run `agentwiki generate --harness claude` to write one._"

// IndexMarkdown renders the wiki table of contents. It is a pure function of
// the loaded index, the module selection, and opts.
func IndexMarkdown(idx index.Loaded, selection modules.Selection, opts PageOptions) string {
	var b strings.Builder
	b.WriteString("# Wiki Index\n\n")
	if summary := markup.WithoutImages(idx.Repo.ReadmeSummary); summary != "" {
		b.WriteString(summary + "\n\n")
	} else {
		b.WriteString("No README summary was found.\n\n")
	}

	b.WriteString("## Pages\n\n")
	b.WriteString("- [Quickstart](quickstart.md)\n")
	b.WriteString("- [Source Map](source-map.md)\n")
	if opts.HasArchitecture {
		b.WriteString("- [Architecture](architecture.md)\n")
	}
	b.WriteString("\n")

	b.WriteString("## Modules\n\n")
	if len(selection.Modules) == 0 {
		b.WriteString("- No directory met the module thresholds.\n\n")
	} else {
		b.WriteString("| Module | Directory | Files | Symbols | Description |\n")
		b.WriteString("| --- | --- | --- | --- | --- |\n")
		for _, module := range selection.Modules {
			fmt.Fprintf(&b, "| [%s](%s) | `%s` | %d | %d | |\n",
				module.Slug, module.Page, module.Dir, len(module.Files), len(module.Symbols))
		}
		b.WriteString("\n")
	}

	if len(idx.Routes) > 0 {
		b.WriteString("## Routes\n\n")
		writeRouteTable(&b, idx.Routes)
	}

	b.WriteString("## Other Source\n\n")
	if len(selection.Other) == 0 {
		b.WriteString("- Every qualifying directory has its own page.\n\n")
	} else {
		for _, dir := range selection.Other {
			fmt.Fprintf(&b, "- `%s` - see [Source Map](source-map.md)\n", dir)
		}
		b.WriteString("\n")
	}

	b.WriteString("## Generation\n\n")
	fmt.Fprintf(&b, "- Index hash: `%s`\n", idx.State.IndexHash)
	fmt.Fprintf(&b, "- Source head: `%s`\n", orNone(index.Head(idx.Git)))
	fmt.Fprintf(&b, "- AgentWiki version: `%s`\n", orNone(opts.Version))
	return b.String()
}

// ModuleMarkdown renders one module page. Every section is a pure function of
// the index, the module, and the selection it belongs to.
func ModuleMarkdown(idx index.Loaded, module modules.Module, selection modules.Selection, opts PageOptions, overview string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", moduleTitle(module.Dir))
	b.WriteString("[Wiki index](../index.md)\n\n")
	if overview == "" {
		overview = OverviewPlaceholder
	}
	b.WriteString(overview + "\n\n")

	b.WriteString("## Files\n\n")
	if len(module.Files) == 0 {
		b.WriteString("- No files are indexed for this module.\n\n")
	} else {
		b.WriteString("| File | Language | Lines | Generated |\n")
		b.WriteString("| --- | --- | --- | --- |\n")
		for _, file := range module.Files {
			fmt.Fprintf(&b, "| %s | %s | %d | %s |\n",
				fileCitation(file), orDash(file.Language), file.Lines, yesNo(file.Generated))
		}
		b.WriteString("\n")
	}

	listed, unexported, allSymbols := splitExported(module.Symbols)
	if allSymbols {
		b.WriteString("## Symbols\n\n")
	} else {
		b.WriteString("## Exported Symbols\n\n")
	}
	if len(listed) == 0 {
		b.WriteString("- No exported symbols are indexed for this module.\n\n")
	} else {
		writeSymbolTable(&b, listed)
	}
	if opts.IncludeUnexported && len(unexported) > 0 {
		fmt.Fprintf(&b, "<details>\n<summary>Unexported symbols (%d)</summary>\n\n", len(unexported))
		writeSymbolTable(&b, unexported)
		b.WriteString("</details>\n\n")
	}

	dependsOn, dependedOnBy := moduleNeighbors(selection, module, idx.Imports)
	external := selection.ExternalImports(module, idx.Imports)
	b.WriteString("## Depends On\n\n")
	if len(dependsOn) == 0 && len(external) == 0 {
		b.WriteString("- No imports are indexed for this module.\n\n")
	} else {
		for _, slug := range dependsOn {
			fmt.Fprintf(&b, "- [%s](%s.md)\n", slug, slug)
		}
		for _, target := range external {
			fmt.Fprintf(&b, "- `%s`\n", target)
		}
		b.WriteString("\n")
	}

	b.WriteString("## Depended On By\n\n")
	if len(dependedOnBy) == 0 {
		b.WriteString("- No indexed module imports this one.\n\n")
	} else {
		for _, slug := range dependedOnBy {
			fmt.Fprintf(&b, "- [%s](%s.md)\n", slug, slug)
		}
		b.WriteString("\n")
	}

	if len(module.Routes) > 0 {
		b.WriteString("## Routes\n\n")
		writeRouteTable(&b, module.Routes)
	}
	return b.String()
}

func writeRouteTable(b *strings.Builder, routes []index.RouteRecord) {
	b.WriteString("| Method | Path | Handler |\n")
	b.WriteString("| --- | --- | --- |\n")
	for _, route := range routes {
		method := route.Method
		if method == "" {
			method = "ANY"
		}
		handler := fmt.Sprintf("`%s:%d-%d`", route.File, route.StartLine, route.StartLine)
		if route.Handler != "" {
			handler = fmt.Sprintf("%s %s", tableCell(route.Handler), handler)
		}
		fmt.Fprintf(b, "| %s | %s | %s |\n", method, tableCell(route.Path), handler)
	}
	b.WriteString("\n")
}

func writeSymbolTable(b *strings.Builder, symbols []index.SymbolRecord) {
	b.WriteString("| Symbol | Kind | Signature | Citation |\n")
	b.WriteString("| --- | --- | --- | --- |\n")
	for _, symbol := range symbols {
		fmt.Fprintf(b, "| `%s` | %s | %s | `%s:%d-%d` |\n",
			tableCell(symbol.Name), orDash(symbol.Kind), codeCell(symbol.Signature),
			symbol.File, symbol.StartLine, symbol.EndLine)
	}
	b.WriteString("\n")
}

// moduleNeighbors returns the slugs this module imports and the slugs that
// import it, both sorted.
func moduleNeighbors(selection modules.Selection, module modules.Module, imports []index.ImportRecord) ([]string, []string) {
	var dependsOn, dependedOnBy []string
	seenOut, seenIn := map[string]struct{}{}, map[string]struct{}{}
	for _, edge := range selection.InternalEdges(imports) {
		if edge.From == module.Slug {
			if _, ok := seenOut[edge.To]; !ok {
				seenOut[edge.To] = struct{}{}
				dependsOn = append(dependsOn, edge.To)
			}
		}
		if edge.To == module.Slug {
			if _, ok := seenIn[edge.From]; !ok {
				seenIn[edge.From] = struct{}{}
				dependedOnBy = append(dependedOnBy, edge.From)
			}
		}
	}
	sort.Strings(dependsOn)
	sort.Strings(dependedOnBy)
	return dependsOn, dependedOnBy
}

// splitExported separates a module's symbols. The index derives Exported from
// Go-style capitalization, so a TypeScript module marks nothing exported; when
// no symbol is marked, every symbol is the module's visible surface and the
// third result tells the caller to title the table "Symbols" instead.
func splitExported(symbols []index.SymbolRecord) (listed, unexported []index.SymbolRecord, allSymbols bool) {
	var exported []index.SymbolRecord
	for _, symbol := range symbols {
		if symbol.Exported {
			exported = append(exported, symbol)
			continue
		}
		unexported = append(unexported, symbol)
	}
	if len(exported) == 0 && len(unexported) > 0 {
		return unexported, nil, true
	}
	return exported, unexported, false
}

// fileCitation emits a ranged citation only when the index knows the line
// count; a bare span keeps verify from flagging an unprovable range.
func fileCitation(file index.FileRecord) string {
	if file.Lines > 0 {
		return fmt.Sprintf("`%s:1-%d`", file.Path, file.Lines)
	}
	return fmt.Sprintf("`%s`", file.Path)
}

// tableCell flattens a value into one Markdown cell: backticks would open code
// spans verify then parses, and pipes would split the row.
func tableCell(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	value = strings.ReplaceAll(value, "`", "'")
	value = strings.ReplaceAll(value, "|", "\\|")
	if runes := []rune(value); len(runes) > 160 {
		value = string(runes[:160]) + "..."
	}
	return value
}

// codeCell wraps a sanitized signature in a code span, or a dash when empty.
func codeCell(value string) string {
	value = tableCell(value)
	if value == "" {
		return "-"
	}
	return "`" + value + "`"
}

func moduleTitle(dir string) string {
	if dir == "." || dir == "" {
		return "Repository root"
	}
	return dir
}

func orDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}

func orNone(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(none)"
	}
	return value
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}
