package treesitter

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tree_sitter_go "github.com/tree-sitter/tree-sitter-go/bindings/go"
	tree_sitter_typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"

	"github.com/agentic-tooling/personalwiki/internal/index"
)

type Options struct {
	Root     string
	ReadFile func(string) ([]byte, error)
}

type Result struct {
	Symbols []index.SymbolRecord
	Imports []index.ImportRecord
	Routes  []index.RouteRecord
	Errors  []index.IndexError
}

func ParseFiles(ctx context.Context, opts Options, files []index.FileRecord) Result {
	readFile := opts.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	var result Result
	for _, file := range files {
		if ctx.Err() != nil {
			result.Errors = append(result.Errors, index.IndexError{File: file.Path, Stage: "parse", Detail: ctx.Err().Error()})
			return result
		}
		if !shouldParse(file) {
			continue
		}
		content, err := readFile(filepath.Join(opts.Root, filepath.FromSlash(file.Path)))
		if err != nil {
			result.Errors = append(result.Errors, index.IndexError{File: file.Path, Stage: "parse", Detail: err.Error()})
			continue
		}
		parsed := parseFile(ctx, file, content)
		result.Symbols = append(result.Symbols, parsed.Symbols...)
		result.Imports = append(result.Imports, parsed.Imports...)
		result.Routes = append(result.Routes, parsed.Routes...)
		result.Errors = append(result.Errors, parsed.Errors...)
	}
	return result
}

func shouldParse(file index.FileRecord) bool {
	if file.SecretLike || file.Hash == "" {
		return false
	}
	switch file.Language {
	case "go", "typescript", "javascript":
		return file.Kind == index.FileKindSource || file.Kind == index.FileKindTest
	default:
		return false
	}
}

func parseFile(ctx context.Context, file index.FileRecord, content []byte) Result {
	language := languageForFile(file)
	if language == nil {
		return Result{}
	}
	parser := sitter.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(language); err != nil {
		return fallback(file, content, err.Error())
	}
	tree := parser.ParseWithOptions(
		func(i int, _ sitter.Point) []byte {
			if i < len(content) {
				return content[i:]
			}
			return []byte{}
		},
		nil,
		&sitter.ParseOptions{
			ProgressCallback: func(_ sitter.ParseState) bool {
				return ctx.Err() != nil
			},
		},
	)
	if tree == nil {
		return fallback(file, content, "tree-sitter returned no tree")
	}
	defer tree.Close()

	root := tree.RootNode()
	if root == nil {
		return fallback(file, content, "tree-sitter returned no root")
	}

	var result Result
	switch file.Language {
	case "go":
		result = extractGo(file, content, root)
	case "typescript", "javascript":
		result = extractTypeScript(file, content, root)
	default:
		return Result{}
	}

	// Preserve tree-sitter output even when the parse contains errors: surface a
	// parse-stage error so it isn't silent, but keep the symbols/imports/routes
	// the extractor already recovered.
	if root.HasError() {
		result.Errors = append(result.Errors, index.IndexError{File: file.Path, Stage: "parse", Detail: "tree-sitter parse contains errors"})
	}

	// Only fall back to regex when the extractor produced no symbols at all. Do
	// not duplicate: keep extractor imports/routes when present, and only borrow
	// the regex ones for a category the extractor left empty.
	if len(result.Symbols) == 0 {
		fb := regexFallback(file, content)
		result.Symbols = fb.Symbols
		if len(result.Imports) == 0 {
			result.Imports = fb.Imports
		}
		if len(result.Routes) == 0 {
			result.Routes = fb.Routes
		}
	}
	return result
}

var (
	goLangOnce  sync.Once
	goLang      *sitter.Language
	tsLangOnce  sync.Once
	tsLang      *sitter.Language
	tsxLangOnce sync.Once
	tsxLang     *sitter.Language
)

func goLanguage() *sitter.Language {
	goLangOnce.Do(func() { goLang = sitter.NewLanguage(tree_sitter_go.Language()) })
	return goLang
}

func typescriptLanguage() *sitter.Language {
	tsLangOnce.Do(func() { tsLang = sitter.NewLanguage(tree_sitter_typescript.LanguageTypescript()) })
	return tsLang
}

func tsxLanguage() *sitter.Language {
	tsxLangOnce.Do(func() { tsxLang = sitter.NewLanguage(tree_sitter_typescript.LanguageTSX()) })
	return tsxLang
}

func languageForFile(file index.FileRecord) *sitter.Language {
	if file.Language == "go" {
		return goLanguage()
	}
	switch strings.ToLower(path.Ext(file.Path)) {
	case ".tsx", ".jsx":
		return tsxLanguage()
	case ".ts", ".mts", ".cts", ".js", ".mjs", ".cjs":
		return typescriptLanguage()
	}
	// Fall back to the plain TypeScript grammar for TS/JS files with an
	// unrecognized extension; plain JS parses fine under the TS grammar.
	switch file.Language {
	case "typescript", "javascript":
		return typescriptLanguage()
	default:
		return nil
	}
}

// fallback handles the unusable-tree path (nil parser/tree/root or a
// SetLanguage failure): it records a parse error and returns whatever the regex
// scanners can recover.
func fallback(file index.FileRecord, content []byte, detail string) Result {
	result := regexFallback(file, content)
	result.Errors = append(result.Errors, index.IndexError{File: file.Path, Stage: "parse", Detail: detail})
	return result
}

// regexFallback runs the language-appropriate regex scanners without recording
// an error, so callers can decide whether the situation warrants one.
func regexFallback(file index.FileRecord, content []byte) Result {
	var result Result
	switch file.Language {
	case "go":
		result.Symbols = fallbackGoSymbols(file, content)
		result.Imports = fallbackGoImports(file, content)
	case "typescript", "javascript":
		result.Symbols = fallbackTSSymbols(file, content)
		result.Imports = fallbackTSImports(file, content)
		result.Routes = fallbackTSRoutes(file, content)
	}
	return result
}

func extractGo(file index.FileRecord, content []byte, root *sitter.Node) Result {
	var result Result
	walk(root, func(node *sitter.Node) {
		switch node.Kind() {
		case "function_declaration":
			if name := fieldText(node, "name", content); name != "" {
				result.Symbols = append(result.Symbols, symbol(file, node, name, "func", "", signature(node, content)))
			}
		case "method_declaration":
			if name := fieldText(node, "name", content); name != "" {
				parent := strings.TrimSpace(fieldText(node, "receiver", content))
				result.Symbols = append(result.Symbols, symbol(file, node, name, "method", parent, signature(node, content)))
			}
		case "type_spec":
			if name := fieldText(node, "name", content); name != "" {
				kind := "type"
				if typeNode := node.ChildByFieldName("type"); typeNode != nil && typeNode.Kind() == "interface_type" {
					kind = "interface"
				}
				result.Symbols = append(result.Symbols, symbol(file, node, name, kind, "", signature(node, content)))
			}
		case "const_spec":
			if !hasAncestorKind(node, "function_declaration", "method_declaration", "func_literal", "block") {
				result.Symbols = append(result.Symbols, goValueSymbols(file, node, content, "const")...)
			}
		case "var_spec":
			if !hasAncestorKind(node, "function_declaration", "method_declaration", "func_literal", "block") {
				result.Symbols = append(result.Symbols, goValueSymbols(file, node, content, "var")...)
			}
		case "import_spec":
			if target := unquoteLiteral(fieldText(node, "path", content)); target != "" {
				result.Imports = append(result.Imports, index.ImportRecord{File: file.Path, Source: file.Path, Target: target, Language: file.Language})
			}
		case "call_expression":
			if route, ok := goRoute(file, node, content); ok {
				result.Routes = append(result.Routes, route)
			}
		}
	})
	return result
}

func goValueSymbols(file index.FileRecord, node *sitter.Node, content []byte, kind string) []index.SymbolRecord {
	cursor := node.Walk()
	defer cursor.Close()
	var records []index.SymbolRecord
	for _, name := range node.ChildrenByFieldName("name", cursor) {
		text := strings.TrimSpace(name.Utf8Text(content))
		if text != "" {
			records = append(records, symbol(file, &name, text, kind, "", ""))
		}
	}
	return records
}

func goRoute(file index.FileRecord, node *sitter.Node, content []byte) (index.RouteRecord, bool) {
	fn := node.ChildByFieldName("function")
	args := node.ChildByFieldName("arguments")
	if fn == nil || args == nil {
		return index.RouteRecord{}, false
	}
	fnText := strings.TrimSpace(fn.Utf8Text(content))
	if !strings.HasSuffix(fnText, ".HandleFunc") && fnText != "HandleFunc" && !strings.HasSuffix(fnText, ".Handle") && fnText != "Handle" {
		return index.RouteRecord{}, false
	}
	pathValue := firstStringArgument(args, content)
	if pathValue == "" {
		return index.RouteRecord{}, false
	}
	return index.RouteRecord{Path: pathValue, File: file.Path, StartLine: startLine(node), Framework: "go/http"}, true
}

func extractTypeScript(file index.FileRecord, content []byte, root *sitter.Node) Result {
	var result Result
	walk(root, func(node *sitter.Node) {
		switch node.Kind() {
		case "function_declaration", "generator_function_declaration":
			if name := fieldText(node, "name", content); name != "" {
				result.Symbols = append(result.Symbols, symbol(file, node, name, "func", "", signature(node, content)))
			}
		case "class_declaration", "abstract_class_declaration":
			if name := fieldText(node, "name", content); name != "" {
				result.Symbols = append(result.Symbols, symbol(file, node, name, "class", "", signature(node, content)))
			}
		case "interface_declaration":
			if name := fieldText(node, "name", content); name != "" {
				result.Symbols = append(result.Symbols, symbol(file, node, name, "interface", "", signature(node, content)))
			}
		case "type_alias_declaration":
			if name := fieldText(node, "name", content); name != "" {
				result.Symbols = append(result.Symbols, symbol(file, node, name, "type", "", signature(node, content)))
			}
		case "method_definition":
			if name := fieldText(node, "name", content); name != "" {
				result.Symbols = append(result.Symbols, symbol(file, node, name, "method", nearestClassName(node, content), signature(node, content)))
			}
		case "public_field_definition":
			if name := fieldText(node, "name", content); name != "" {
				kind := "field"
				if value := node.ChildByFieldName("value"); value != nil && (value.Kind() == "arrow_function" || value.Kind() == "function") {
					kind = "method"
				}
				result.Symbols = append(result.Symbols, symbol(file, node, name, kind, nearestClassName(node, content), signature(node, content)))
			}
		case "variable_declarator":
			// Only record top-level (module-scope) const/var bindings; block-scoped
			// locals inside function/method/arrow bodies are noise.
			if !hasAncestorKind(node, "statement_block", "function", "arrow_function", "method_definition") {
				if name := fieldText(node, "name", content); name != "" {
					kind := "var"
					if value := node.ChildByFieldName("value"); value != nil && (value.Kind() == "arrow_function" || value.Kind() == "function") {
						kind = "func"
					}
					result.Symbols = append(result.Symbols, symbol(file, node, name, kind, "", signature(node, content)))
				}
			}
		case "import_statement":
			if target := unquoteLiteral(fieldText(node, "source", content)); target != "" {
				result.Imports = append(result.Imports, index.ImportRecord{File: file.Path, Source: file.Path, Target: target, Language: file.Language})
			}
		case "call_expression":
			if route, ok := tsRoute(file, node, content); ok {
				result.Routes = append(result.Routes, route)
			}
		}
	})
	return result
}

func tsRoute(file index.FileRecord, node *sitter.Node, content []byte) (index.RouteRecord, bool) {
	fn := node.ChildByFieldName("function")
	args := node.ChildByFieldName("arguments")
	if fn == nil || args == nil || fn.Kind() != "member_expression" {
		return index.RouteRecord{}, false
	}
	// Only treat calls whose receiver is exactly `app` or `router` as routes;
	// this mirrors the regex fallback and avoids false positives such as
	// axios.get("/x") or db.get("k"), and middleware like app.use(...).
	object := fn.ChildByFieldName("object")
	property := fn.ChildByFieldName("property")
	if object == nil || property == nil {
		return index.RouteRecord{}, false
	}
	receiver := strings.TrimSpace(object.Utf8Text(content))
	if receiver != "app" && receiver != "router" {
		return index.RouteRecord{}, false
	}
	method := routeMethod(strings.TrimSpace(property.Utf8Text(content)))
	if method == "" {
		return index.RouteRecord{}, false
	}
	pathValue := firstStringArgument(args, content)
	if pathValue == "" {
		return index.RouteRecord{}, false
	}
	return index.RouteRecord{Method: strings.ToUpper(method), Path: pathValue, File: file.Path, StartLine: startLine(node), Framework: "express"}, true
}

func routeMethod(name string) string {
	switch name {
	case "get", "post", "put", "delete", "patch":
		return name
	}
	return ""
}

func symbol(file index.FileRecord, node *sitter.Node, name, kind, parent, sig string) index.SymbolRecord {
	return index.SymbolRecord{
		Name:      name,
		Kind:      kind,
		Language:  file.Language,
		File:      file.Path,
		StartLine: startLine(node),
		EndLine:   endLine(node),
		Parent:    parent,
		Exported:  isExported(name),
		Signature: sig,
	}
}

func walk(node *sitter.Node, visit func(*sitter.Node)) {
	if node == nil {
		return
	}
	visit(node)
	for i := uint(0); i < node.NamedChildCount(); i++ {
		walk(node.NamedChild(i), visit)
	}
}

func fieldText(node *sitter.Node, field string, content []byte) string {
	child := node.ChildByFieldName(field)
	if child == nil {
		return ""
	}
	return strings.TrimSpace(child.Utf8Text(content))
}

func hasAncestorKind(node *sitter.Node, kinds ...string) bool {
	for parent := node.Parent(); parent != nil; parent = parent.Parent() {
		if slices.Contains(kinds, parent.Kind()) {
			return true
		}
	}
	return false
}

func firstStringArgument(args *sitter.Node, content []byte) string {
	for i := uint(0); i < args.NamedChildCount(); i++ {
		child := args.NamedChild(i)
		switch child.Kind() {
		case "interpreted_string_literal", "raw_string_literal", "string", "string_fragment":
			return unquoteLiteral(strings.TrimSpace(child.Utf8Text(content)))
		case "template_string":
			if value := templateLiteralPrefix(child, content); value != "" {
				return value
			}
		}
	}
	return ""
}

// templateLiteralPrefix returns the literal text of a template string, stripped
// of its backticks. If the template contains an interpolation (`${...}`), only
// the literal prefix before the first interpolation is returned so the result
// stays deterministic.
func templateLiteralPrefix(node *sitter.Node, content []byte) string {
	raw := strings.TrimSpace(node.Utf8Text(content))
	raw = strings.Trim(raw, "`")
	if idx := strings.Index(raw, "${"); idx >= 0 {
		raw = raw[:idx]
	}
	return raw
}

func signature(node *sitter.Node, content []byte) string {
	end := node.EndByte()
	if body := node.ChildByFieldName("body"); body != nil {
		end = body.StartByte()
	}
	if end <= node.StartByte() || int(end) > len(content) {
		end = node.EndByte()
	}
	if int(end) > len(content) {
		return ""
	}
	return compactWhitespace(string(content[node.StartByte():end]))
}

func nearestClassName(node *sitter.Node, content []byte) string {
	for parent := node.Parent(); parent != nil; parent = parent.Parent() {
		switch parent.Kind() {
		case "class_declaration", "abstract_class_declaration":
			return fieldText(parent, "name", content)
		}
	}
	return ""
}

func startLine(node *sitter.Node) int {
	return int(node.StartPosition().Row) + 1
}

func endLine(node *sitter.Node) int {
	return int(node.EndPosition().Row) + 1
}

func unquoteLiteral(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if parsed, err := strconv.Unquote(value); err == nil {
		return parsed
	}
	return strings.Trim(value, "`\"'")
}

func compactWhitespace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func isExported(name string) bool {
	for _, r := range name {
		return unicode.IsUpper(r)
	}
	return false
}

var (
	goFuncRE   = regexp.MustCompile(`(?m)^\s*func\s+(?:\([^)]*\)\s*)?([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	goImportRE = regexp.MustCompile(`(?m)^\s*(?:[A-Za-z_][A-Za-z0-9_]*\s+)?(?:"([^"]+)"|` + "`" + `([^` + "`" + `]+)` + "`" + `)`)
	tsFuncRE   = regexp.MustCompile(`(?m)^\s*(?:export\s+)?(?:async\s+)?function\s+([A-Za-z_$][A-Za-z0-9_$]*)`)
	tsClassRE  = regexp.MustCompile(`(?m)^\s*(?:export\s+)?class\s+([A-Za-z_$][A-Za-z0-9_$]*)`)
	tsVarRE    = regexp.MustCompile(`(?m)^\s*(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*=\s*(?:async\s*)?(?:\([^)]*\)|[A-Za-z_$][A-Za-z0-9_$]*)\s*=>`)
	tsImportRE = regexp.MustCompile(`(?m)\bfrom\s+["']([^"']+)["']|^\s*import\s+["']([^"']+)["']`)
	tsRouteRE  = regexp.MustCompile(`(?m)\b(?:app|router)\.(get|post|put|delete|patch)\s*\(\s*["']([^"']+)["']`)
)

func fallbackGoSymbols(file index.FileRecord, content []byte) []index.SymbolRecord {
	var records []index.SymbolRecord
	for _, match := range goFuncRE.FindAllSubmatchIndex(content, -1) {
		name := string(content[match[2]:match[3]])
		records = append(records, lowConfidenceSymbol(file, name, "func", lineForOffset(content, match[0])))
	}
	return records
}

func fallbackGoImports(file index.FileRecord, content []byte) []index.ImportRecord {
	var records []index.ImportRecord
	for _, match := range goImportRE.FindAllSubmatchIndex(content, -1) {
		target := fallbackGroup(content, match, 2, 3)
		if target == "" {
			target = fallbackGroup(content, match, 4, 5)
		}
		if target != "" {
			records = append(records, index.ImportRecord{File: file.Path, Source: file.Path, Target: target, Language: file.Language})
		}
	}
	return records
}

func fallbackTSSymbols(file index.FileRecord, content []byte) []index.SymbolRecord {
	var records []index.SymbolRecord
	for _, re := range []*regexp.Regexp{tsFuncRE, tsClassRE, tsVarRE} {
		kind := "func"
		if re == tsClassRE {
			kind = "class"
		}
		for _, match := range re.FindAllSubmatchIndex(content, -1) {
			name := string(content[match[2]:match[3]])
			records = append(records, lowConfidenceSymbol(file, name, kind, lineForOffset(content, match[0])))
		}
	}
	return records
}

func fallbackTSImports(file index.FileRecord, content []byte) []index.ImportRecord {
	var records []index.ImportRecord
	for _, match := range tsImportRE.FindAllSubmatchIndex(content, -1) {
		target := fallbackGroup(content, match, 2, 3)
		if target == "" {
			target = fallbackGroup(content, match, 4, 5)
		}
		if target != "" {
			records = append(records, index.ImportRecord{File: file.Path, Source: file.Path, Target: target, Language: file.Language})
		}
	}
	return records
}

func fallbackTSRoutes(file index.FileRecord, content []byte) []index.RouteRecord {
	var records []index.RouteRecord
	for _, match := range tsRouteRE.FindAllSubmatchIndex(content, -1) {
		records = append(records, index.RouteRecord{
			Method:    strings.ToUpper(string(content[match[2]:match[3]])),
			Path:      string(content[match[4]:match[5]]),
			File:      file.Path,
			StartLine: lineForOffset(content, match[0]),
			Framework: "express",
		})
	}
	return records
}

func lowConfidenceSymbol(file index.FileRecord, name, kind string, line int) index.SymbolRecord {
	return index.SymbolRecord{
		Name:       name,
		Kind:       kind,
		Language:   file.Language,
		File:       file.Path,
		StartLine:  line,
		EndLine:    line,
		Exported:   isExported(name),
		Confidence: "low",
	}
}

func fallbackGroup(content []byte, match []int, startIdx, endIdx int) string {
	if len(match) <= endIdx || match[startIdx] < 0 || match[endIdx] < 0 {
		return ""
	}
	return string(content[match[startIdx]:match[endIdx]])
}

func lineForOffset(content []byte, offset int) int {
	line := 1
	for _, b := range content[:offset] {
		if b == '\n' {
			line++
		}
	}
	return line
}
