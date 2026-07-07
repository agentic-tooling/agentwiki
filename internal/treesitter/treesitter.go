package treesitter

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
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
	tree := parser.ParseCtx(ctx, content, nil)
	if tree == nil {
		return fallback(file, content, "tree-sitter returned no tree")
	}
	defer tree.Close()

	root := tree.RootNode()
	if root == nil {
		return fallback(file, content, "tree-sitter returned no root")
	}
	if root.HasError() {
		return fallback(file, content, "tree-sitter parse contains errors")
	}
	switch file.Language {
	case "go":
		return extractGo(file, content, root)
	case "typescript", "javascript":
		return extractTypeScript(file, content, root)
	default:
		return Result{}
	}
}

func languageForFile(file index.FileRecord) *sitter.Language {
	switch file.Language {
	case "go":
		return sitter.NewLanguage(tree_sitter_go.Language())
	case "typescript", "javascript":
		return sitter.NewLanguage(tree_sitter_typescript.LanguageTypescript())
	default:
		return nil
	}
}

func fallback(file index.FileRecord, content []byte, detail string) Result {
	var result Result
	result.Errors = append(result.Errors, index.IndexError{File: file.Path, Stage: "parse", Detail: detail})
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
	packageName := ""
	walk(root, func(node *sitter.Node) {
		switch node.Kind() {
		case "package_clause":
			if name := firstNamedChildText(node, content); name != "" {
				packageName = name
			}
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
			result.Symbols = append(result.Symbols, goValueSymbols(file, node, content, "const")...)
		case "var_spec":
			result.Symbols = append(result.Symbols, goValueSymbols(file, node, content, "var")...)
		case "import_spec":
			if target := unquoteLiteral(fieldText(node, "path", content)); target != "" {
				source := packageName
				if source == "" {
					source = file.Path
				}
				result.Imports = append(result.Imports, index.ImportRecord{File: file.Path, Source: source, Target: target, Language: file.Language})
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
		case "method_definition", "public_field_definition":
			if name := fieldText(node, "name", content); name != "" {
				result.Symbols = append(result.Symbols, symbol(file, node, name, "method", nearestClassName(node, content), signature(node, content)))
			}
		case "variable_declarator":
			if name := fieldText(node, "name", content); name != "" {
				kind := "var"
				if value := node.ChildByFieldName("value"); value != nil && (value.Kind() == "arrow_function" || value.Kind() == "function") {
					kind = "func"
				}
				result.Symbols = append(result.Symbols, symbol(file, node, name, kind, "", signature(node, content)))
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
	if fn == nil || args == nil {
		return index.RouteRecord{}, false
	}
	fnText := strings.TrimSpace(fn.Utf8Text(content))
	method := routeMethod(fnText)
	if method == "" {
		return index.RouteRecord{}, false
	}
	pathValue := firstStringArgument(args, content)
	if pathValue == "" {
		return index.RouteRecord{}, false
	}
	return index.RouteRecord{Method: strings.ToUpper(method), Path: pathValue, File: file.Path, StartLine: startLine(node), Framework: "express"}, true
}

func routeMethod(fnText string) string {
	for _, method := range []string{"get", "post", "put", "delete", "patch", "use"} {
		if strings.HasSuffix(fnText, "."+method) || fnText == method {
			return method
		}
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

func firstNamedChildText(node *sitter.Node, content []byte) string {
	if node.NamedChildCount() == 0 {
		return ""
	}
	return strings.TrimSpace(node.NamedChild(0).Utf8Text(content))
}

func firstStringArgument(args *sitter.Node, content []byte) string {
	for i := uint(0); i < args.NamedChildCount(); i++ {
		child := args.NamedChild(i)
		switch child.Kind() {
		case "interpreted_string_literal", "raw_string_literal", "string", "string_fragment":
			return unquoteLiteral(strings.TrimSpace(child.Utf8Text(content)))
		}
	}
	return ""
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
	tsRouteRE  = regexp.MustCompile(`(?m)\b(?:app|router)\.(get|post|put|delete|patch|use)\s*\(\s*["']([^"']+)["']`)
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
