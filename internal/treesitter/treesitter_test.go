package treesitter

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/agentic-tooling/personalwiki/internal/index"
)

func TestParseFilesExtractsGoSymbolsImportsAndRoutes(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "service.go", `package service

import (
	"fmt"
	"net/http"
)

type Server struct{}
type Handler interface {
	ServeHTTP()
}

const Version = "v1"
var Count = 1

func NewServer() *Server {
	return &Server{}
}

func (s *Server) Serve() {
	http.HandleFunc("/health", s.health)
}
`)

	result := ParseFiles(context.Background(), Options{Root: root}, []index.FileRecord{sourceFile("service.go", "go")})
	if len(result.Errors) != 0 {
		t.Fatalf("ParseFiles() errors = %#v, want none", result.Errors)
	}

	assertSymbol(t, result.Symbols, "service.go", "NewServer", "func", "")
	assertSymbol(t, result.Symbols, "service.go", "Serve", "method", "(s *Server)")
	assertSymbol(t, result.Symbols, "service.go", "Server", "type", "")
	assertSymbol(t, result.Symbols, "service.go", "Handler", "interface", "")
	assertSymbol(t, result.Symbols, "service.go", "Version", "const", "")
	assertSymbol(t, result.Symbols, "service.go", "Count", "var", "")
	assertImport(t, result.Imports, "service.go", "fmt")
	assertImport(t, result.Imports, "service.go", "net/http")
	assertRoute(t, result.Routes, "service.go", "", "/health", "go/http")
}

func TestParseFilesExtractsTypeScriptSymbolsImportsAndRoutes(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "routes.ts", `import express from "express";
import "./side-effects";

const app = express();

export class UserController {
	list(req: Request, res: Response) {
		res.send("ok");
	}
}

export interface UserRepo {
	list(): string[];
}

export type UserID = string;

export function createRouter() {
	const router = express.Router();
	router.get("/users", () => {});
	return router;
}

const handler = async (req: Request, res: Response) => {};
`)

	result := ParseFiles(context.Background(), Options{Root: root}, []index.FileRecord{sourceFile("routes.ts", "typescript")})
	if len(result.Errors) != 0 {
		t.Fatalf("ParseFiles() errors = %#v, want none", result.Errors)
	}

	assertSymbol(t, result.Symbols, "routes.ts", "UserController", "class", "")
	assertSymbol(t, result.Symbols, "routes.ts", "list", "method", "UserController")
	assertSymbol(t, result.Symbols, "routes.ts", "UserRepo", "interface", "")
	assertSymbol(t, result.Symbols, "routes.ts", "UserID", "type", "")
	assertSymbol(t, result.Symbols, "routes.ts", "createRouter", "func", "")
	assertSymbol(t, result.Symbols, "routes.ts", "handler", "func", "")
	assertImport(t, result.Imports, "routes.ts", "express")
	assertImport(t, result.Imports, "routes.ts", "./side-effects")
	assertRoute(t, result.Routes, "routes.ts", "GET", "/users", "express")
}

func TestParseFilesExtractsJavaScriptSymbolsImportsAndRoutes(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "app.js", `import express from "express";

class AppController {
	index(req, res) {
		res.send("ok");
	}
}

function boot() {
	const app = express();
	app.post("/login", () => {});
}
`)

	result := ParseFiles(context.Background(), Options{Root: root}, []index.FileRecord{sourceFile("app.js", "javascript")})
	if len(result.Errors) != 0 {
		t.Fatalf("ParseFiles() errors = %#v, want none", result.Errors)
	}

	assertSymbol(t, result.Symbols, "app.js", "AppController", "class", "")
	assertSymbol(t, result.Symbols, "app.js", "index", "method", "AppController")
	assertSymbol(t, result.Symbols, "app.js", "boot", "func", "")
	assertImport(t, result.Imports, "app.js", "express")
	assertRoute(t, result.Routes, "app.js", "POST", "/login", "express")
}

func TestParseFilesFallsBackOnParseError(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "broken.ts", `import { x } from "./x";

export function Broken(
router.get("/fallback", () => {});
`)

	result := ParseFiles(context.Background(), Options{Root: root}, []index.FileRecord{sourceFile("broken.ts", "typescript")})
	if len(result.Errors) == 0 {
		t.Fatal("ParseFiles() errors = none, want parse error")
	}
	found := false
	for _, symbol := range result.Symbols {
		if symbol.Name == "Broken" && symbol.Confidence == "low" {
			found = true
		}
	}
	if !found {
		t.Fatalf("fallback symbols = %#v, want low-confidence Broken", result.Symbols)
	}
	assertImport(t, result.Imports, "broken.ts", "./x")
	assertRoute(t, result.Routes, "broken.ts", "GET", "/fallback", "express")
}

func TestParseFilesUsesTSXGrammarForTsxFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "Button.tsx", `export function Button() {
	return <button className="btn">Click</button>;
}
`)

	// fswalk classifies .tsx as language "typescript"; grammar selection must be
	// driven off the extension so JSX parses cleanly instead of tripping HasError.
	result := ParseFiles(context.Background(), Options{Root: root}, []index.FileRecord{sourceFile("Button.tsx", "typescript")})
	if len(result.Errors) != 0 {
		t.Fatalf("ParseFiles() errors = %#v, want none (TSX grammar should parse JSX)", result.Errors)
	}
	button := findSymbol(t, result.Symbols, "Button.tsx", "Button", "func")
	if button.Confidence != "" {
		t.Fatalf("Button confidence = %q, want high-confidence (empty)", button.Confidence)
	}
	if button.StartLine != 1 || button.EndLine != 3 {
		t.Fatalf("Button range = %d-%d, want 1-3", button.StartLine, button.EndLine)
	}
}

func TestParseFilesClassFieldsUseFieldKind(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "model.ts", `export class Model {
	name: string = "x";
	handler = () => {};
}
`)

	result := ParseFiles(context.Background(), Options{Root: root}, []index.FileRecord{sourceFile("model.ts", "typescript")})
	assertSymbol(t, result.Symbols, "model.ts", "name", "field", "Model")
	assertSymbol(t, result.Symbols, "model.ts", "handler", "method", "Model")
}

func TestParseFilesRestrictsRoutesToAppOrRouter(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "routes.ts", `import axios from "axios";

const app = express();
app.get("/real", () => {});
app.use(logger);
axios.get("/external");
db.get("key");

const router = express.Router();
router.get(`+"`"+`/tmpl`+"`"+`, () => {});
`)

	result := ParseFiles(context.Background(), Options{Root: root}, []index.FileRecord{sourceFile("routes.ts", "typescript")})
	assertRoute(t, result.Routes, "routes.ts", "GET", "/real", "express")
	// Template-literal path must be recognized (fix #9).
	assertRoute(t, result.Routes, "routes.ts", "GET", "/tmpl", "express")
	// Negative cases: non-app/router receivers and middleware must not be routes.
	assertNoRoute(t, result.Routes, "/external")
	assertNoRoute(t, result.Routes, "/key")
	for _, route := range result.Routes {
		if route.Method == "USE" {
			t.Fatalf("app.use recorded as route: %#v", route)
		}
	}
}

func TestParseFilesOnlyEmitsTopLevelConstAndVar(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "scope.ts", `const topLevel = 2;

export function wrap() {
	const inner = 1;
	return inner;
}
`)
	writeFile(t, root, "scope.go", `package scope

const TopConst = 2

func Wrap() int {
	const innerConst = 1
	return innerConst
}
`)

	tsResult := ParseFiles(context.Background(), Options{Root: root}, []index.FileRecord{sourceFile("scope.ts", "typescript")})
	assertSymbol(t, tsResult.Symbols, "scope.ts", "topLevel", "var", "")
	assertNoSymbol(t, tsResult.Symbols, "scope.ts", "inner")

	goResult := ParseFiles(context.Background(), Options{Root: root}, []index.FileRecord{sourceFile("scope.go", "go")})
	assertSymbol(t, goResult.Symbols, "scope.go", "TopConst", "const", "")
	assertNoSymbol(t, goResult.Symbols, "scope.go", "innerConst")
}

func TestParseFilesEmitsGroupedTopLevelVarAndConst(t *testing.T) {
	root := t.TempDir()
	// Grouped top-level var/const are wrapped in var_spec_list/const_spec_list
	// (not "block"), so the hasAncestorKind block check must not drop them.
	writeFile(t, root, "grouped.go", `package grouped

var (
	TopA = 1
	TopB = 2
)

const (
	TopC = 3
)

func Wrap() int {
	var (
		localVar = 10
	)
	const localConst = 20
	return localVar + localConst
}
`)

	result := ParseFiles(context.Background(), Options{Root: root}, []index.FileRecord{sourceFile("grouped.go", "go")})
	if len(result.Errors) != 0 {
		t.Fatalf("ParseFiles() errors = %#v, want none", result.Errors)
	}

	// Grouped top-level declarations are emitted at module scope (Parent == "").
	assertSymbol(t, result.Symbols, "grouped.go", "TopA", "var", "")
	assertSymbol(t, result.Symbols, "grouped.go", "TopB", "var", "")
	assertSymbol(t, result.Symbols, "grouped.go", "TopC", "const", "")

	// Function-local var/const (grouped or single) must not be emitted.
	assertNoSymbol(t, result.Symbols, "grouped.go", "localVar")
	assertNoSymbol(t, result.Symbols, "grouped.go", "localConst")
}

func TestParseFilesRecordsSymbolRanges(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "ranges.go", `package ranges

var Alpha, Beta = 1, 2

func Multi(
	a int,
	b int,
) int {
	return a + b
}
`)
	writeFile(t, root, "ranges.ts", `export class Widget {
	render(
		props: object,
	): string {
		return "x";
	}
}
`)

	goResult := ParseFiles(context.Background(), Options{Root: root}, []index.FileRecord{sourceFile("ranges.go", "go")})
	// Multi-name var: both names emitted, sharing the declaration's line.
	alpha := findSymbol(t, goResult.Symbols, "ranges.go", "Alpha", "var")
	beta := findSymbol(t, goResult.Symbols, "ranges.go", "Beta", "var")
	if alpha.StartLine != 3 || beta.StartLine != 3 {
		t.Fatalf("multi-name var lines = Alpha:%d Beta:%d, want 3/3", alpha.StartLine, beta.StartLine)
	}
	// Multi-line function spans its full body.
	multi := findSymbol(t, goResult.Symbols, "ranges.go", "Multi", "func")
	if multi.StartLine != 5 || multi.EndLine != 10 {
		t.Fatalf("Multi range = %d-%d, want 5-10", multi.StartLine, multi.EndLine)
	}

	tsResult := ParseFiles(context.Background(), Options{Root: root}, []index.FileRecord{sourceFile("ranges.ts", "typescript")})
	widget := findSymbol(t, tsResult.Symbols, "ranges.ts", "Widget", "class")
	if widget.StartLine != 1 || widget.EndLine != 7 {
		t.Fatalf("Widget range = %d-%d, want 1-7", widget.StartLine, widget.EndLine)
	}
	render := findSymbol(t, tsResult.Symbols, "ranges.ts", "render", "method")
	if render.StartLine != 2 || render.EndLine != 6 {
		t.Fatalf("render range = %d-%d, want 2-6", render.StartLine, render.EndLine)
	}
}

func TestParseFilesImportSourceIsFilePath(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "svc.go", `package svc

import "net/http"

var _ = http.StatusOK
`)

	result := ParseFiles(context.Background(), Options{Root: root}, []index.FileRecord{sourceFile("svc.go", "go")})
	found := false
	for _, imported := range result.Imports {
		if imported.Target == "net/http" {
			found = true
			if imported.Source != "svc.go" {
				t.Fatalf("import source = %q, want file path %q", imported.Source, "svc.go")
			}
		}
	}
	if !found {
		t.Fatalf("missing net/http import in %#v", result.Imports)
	}
}

func sourceFile(path, language string) index.FileRecord {
	return index.FileRecord{Path: path, Kind: index.FileKindSource, Language: language, Hash: "present"}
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

func assertSymbol(t *testing.T, symbols []index.SymbolRecord, file, name, kind, parent string) {
	t.Helper()
	for _, symbol := range symbols {
		if symbol.File == file && symbol.Name == name && symbol.Kind == kind && symbol.Parent == parent && symbol.Confidence == "" {
			return
		}
	}
	t.Fatalf("missing symbol file=%s name=%s kind=%s parent=%s in %#v", file, name, kind, parent, symbols)
}

func findSymbol(t *testing.T, symbols []index.SymbolRecord, file, name, kind string) index.SymbolRecord {
	t.Helper()
	for _, symbol := range symbols {
		if symbol.File == file && symbol.Name == name && symbol.Kind == kind {
			return symbol
		}
	}
	t.Fatalf("missing symbol file=%s name=%s kind=%s in %#v", file, name, kind, symbols)
	return index.SymbolRecord{}
}

func assertNoSymbol(t *testing.T, symbols []index.SymbolRecord, file, name string) {
	t.Helper()
	for _, symbol := range symbols {
		if symbol.File == file && symbol.Name == name {
			t.Fatalf("unexpected symbol file=%s name=%s in %#v", file, name, symbols)
		}
	}
}

func assertNoRoute(t *testing.T, routes []index.RouteRecord, path string) {
	t.Helper()
	for _, route := range routes {
		if route.Path == path {
			t.Fatalf("unexpected route path=%s in %#v", path, routes)
		}
	}
}

func assertImport(t *testing.T, imports []index.ImportRecord, file, target string) {
	t.Helper()
	for _, imported := range imports {
		if imported.File == file && imported.Target == target {
			return
		}
	}
	t.Fatalf("missing import file=%s target=%s in %#v", file, target, imports)
}

func assertRoute(t *testing.T, routes []index.RouteRecord, file, method, path, framework string) {
	t.Helper()
	for _, route := range routes {
		if route.File == file && route.Method == method && route.Path == path && route.Framework == framework {
			return
		}
	}
	t.Fatalf("missing route file=%s method=%s path=%s framework=%s in %#v", file, method, path, framework, routes)
}
