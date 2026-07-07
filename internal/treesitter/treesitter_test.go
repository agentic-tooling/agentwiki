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
