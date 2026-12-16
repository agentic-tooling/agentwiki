package scanner

import (
	"bufio"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/index"
)

func TestCollect_ParserUsesGuardedFileOpener(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "main.go", "package main\n\nfunc Readable() {}\n")
	opens := 0
	snapshot, err := Collect(context.Background(), Options{Root: root, Config: config.Default(), OpenFile: func(name string) (*os.File, error) {
		if filepath.Base(name) == "main.go" {
			opens++
			if opens == 2 {
				return nil, fs.ErrPermission
			}
		}
		return os.Open(name)
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, failure := range snapshot.Errors {
		if opens == 2 && len(snapshot.Symbols) == 0 && failure.File == "main.go" && failure.Stage == "parse" {
			return
		}
	}
	t.Fatalf("file was parsed outside the guarded opener: opens=%d, symbols=%v, errors=%v", opens, snapshot.Symbols, snapshot.Errors)
}

func TestCollect_RejectsParserBytesThatDifferFromIndexedHash(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "main.go", "package main\n\nfunc Original() {}\n")
	replacement := t.TempDir()
	writeFile(t, replacement, "replacement.go", "package main\n\nfunc Modified() {}\n")
	opens := 0
	snapshot, err := Collect(context.Background(), Options{Root: root, Config: config.Default(), OpenFile: func(name string) (*os.File, error) {
		if filepath.Base(name) == "main.go" {
			opens++
			if opens == 2 {
				return os.Open(filepath.Join(replacement, "replacement.go"))
			}
		}
		return os.Open(name)
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Symbols) != 0 {
		t.Fatalf("parser reported symbols from bytes different from the indexed hash: %+v", snapshot.Symbols)
	}
	for _, failure := range snapshot.Errors {
		if opens == 2 && failure.File == "main.go" && failure.Stage == "parse" && strings.Contains(failure.Detail, "changed between indexing and parsing") {
			return
		}
	}
	t.Fatalf("missing parser hash mismatch: %+v", snapshot.Errors)
}

func TestRunWritesDeterministicIndexAndSkipsSecrets(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	writeFile(t, root, ".gitignore", "ignored.log\n")
	writeFile(t, root, "main.go", "package main\n")
	writeFile(t, root, "README.md", "# fixture\n")
	writeFile(t, root, ".env", "TOKEN=secret\n")
	writeFile(t, root, "server.key", "PRIVATE KEY\n")
	writeFile(t, root, "cert.pem", "CERTIFICATE\n")
	writeFile(t, root, "id_rsa", "PRIVATE KEY\n")
	writeFile(t, root, "internal/private/foo.go", "package private\n")
	writeFile(t, root, "ignored.log", "ignore me\n")

	cfg := config.Default()
	secretNames := map[string]bool{".env": true, "server.key": true, "cert.pem": true, "id_rsa": true}
	secretOpened := false
	openFile := func(path string) (*os.File, error) {
		if secretNames[filepath.Base(path)] {
			secretOpened = true
		}
		return os.Open(path)
	}

	first, err := Run(context.Background(), Options{Root: root, Config: cfg, OpenFile: openFile})
	if err != nil {
		t.Fatal(err)
	}
	if secretOpened {
		t.Fatal("scanner opened a secret-like file")
	}
	firstFiles := readFile(t, root, ".agentwiki/index/files.jsonl")
	firstErrors := readFile(t, root, ".agentwiki/index/errors.jsonl")
	firstHash := first.State.IndexHash

	second, err := Run(context.Background(), Options{Root: root, Config: cfg, OpenFile: openFile})
	if err != nil {
		t.Fatal(err)
	}
	if firstHash == "" {
		t.Fatal("first index hash is empty")
	}
	if second.State.IndexHash != firstHash {
		t.Fatalf("second index hash = %q, want %q", second.State.IndexHash, firstHash)
	}
	if got := readFile(t, root, ".agentwiki/index/files.jsonl"); got != firstFiles {
		t.Fatalf("files.jsonl changed between scans\nfirst:\n%s\nsecond:\n%s", firstFiles, got)
	}
	if got := readFile(t, root, ".agentwiki/index/errors.jsonl"); got != firstErrors {
		t.Fatalf("errors.jsonl changed between scans\nfirst:\n%s\nsecond:\n%s", firstErrors, got)
	}

	files := readFileRecords(t, root)
	paths := map[string]index.FileRecord{}
	for _, file := range files {
		paths[file.Path] = file
	}
	if _, ok := paths["ignored.log"]; ok {
		t.Fatal("ignored file was indexed")
	}
	for _, name := range []string{".env", "server.key", "cert.pem", "id_rsa"} {
		secret, ok := paths[name]
		if !ok {
			t.Fatalf("secret-like file %q was not indexed", name)
		}
		if !secret.SecretLike || secret.Hash != "" || secret.Kind != index.FileKindSecretLike {
			t.Fatalf("secret record %q = %#v, want secret_like with empty hash", name, secret)
		}
		if secret.Language != "" {
			t.Fatalf("secret record %q carries language %q, want empty", name, secret.Language)
		}
	}
	// Regression: a file under a directory named "private" must NOT be treated
	// as a secret; it is real source and must be hashed/indexed.
	privateSrc, ok := paths["internal/private/foo.go"]
	if !ok {
		t.Fatal("internal/private/foo.go was not indexed")
	}
	if privateSrc.SecretLike || privateSrc.Kind != index.FileKindSource {
		t.Fatalf("internal/private/foo.go record = %#v, want non-secret source", privateSrc)
	}
	if privateSrc.Hash == "" || privateSrc.Language != "go" {
		t.Fatalf("internal/private/foo.go record = %#v, want hashed go source", privateSrc)
	}
	if paths["main.go"].Language != "go" || paths["main.go"].Kind != index.FileKindSource {
		t.Fatalf("main.go record = %#v", paths["main.go"])
	}
	if paths["README.md"].Kind != index.FileKindDocs {
		t.Fatalf("README.md record = %#v", paths["README.md"])
	}
}

func TestCollectDoesNotWriteAndExcludesConfiguredWikiDirectory(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	writeFile(t, root, "main.go", "package main\n")
	writeFile(t, root, "pwdata/index/files.jsonl", "generated artifact\n")
	cfg := config.Default()
	cfg.WikiDir = "pwdata"

	snapshot, err := Collect(context.Background(), Options{Root: root, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Files) != 1 || snapshot.Files[0].Path != "main.go" {
		t.Fatalf("collected files = %#v, want only main.go", snapshot.Files)
	}
	if _, err := os.Stat(filepath.Join(root, ".agentwiki")); !os.IsNotExist(err) {
		t.Fatalf("default artifact directory stat error = %v, want no writes", err)
	}
}

// TestRunProducesByteIdenticalIndexTree asserts the whole .agentwiki/index
// tree (every *.json and *.jsonl) is byte-for-byte identical across two scans
// of the same repo state. This is the determinism contract, and it covers
// git.json (which is excluded from index_hash) — so it fails if git evidence
// leaks the tool's own output dir between scans.
func TestRunProducesByteIdenticalIndexTree(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	runGit(t, root, "config", "user.email", "test@example.com")
	runGit(t, root, "config", "user.name", "test")
	writeFile(t, root, ".gitignore", "ignored.log\n")
	writeFile(t, root, "main.go", "package main\n")
	writeFile(t, root, "README.md", "# fixture\n")
	// Populate symbols/imports/routes so the determinism contract is exercised
	// with real records (Go + TS), and include a file that trips tree-sitter's
	// error recovery so the regex fallback path is covered too.
	writeFile(t, root, "service.go", `package service

import "net/http"

func NewServer() {}

func Serve() {
	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {})
}
`)
	writeFile(t, root, "routes.ts", `import express from "express";

export class Users {
	list() {}
}

export function createRouter() {
	const router = express.Router();
	router.get("/users", () => {});
	return router;
}
`)
	writeFile(t, root, "broken.ts", `import { x } from "./x";

export function Broken(
router.get("/fallback", () => {});
`)
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "-m", "init")

	cfg := config.Default()
	if _, err := Run(context.Background(), Options{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	firstTree := readIndexTree(t, root)

	if _, err := Run(context.Background(), Options{Root: root, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	secondTree := readIndexTree(t, root)

	if len(firstTree) == 0 {
		t.Fatal("index tree is empty")
	}
	// Guard: the determinism contract must be exercised with real records, not an
	// empty index. If these are empty the byte-identical check is meaningless.
	for _, name := range []string{"symbols.jsonl", "imports.jsonl", "routes.jsonl"} {
		if strings.TrimSpace(firstTree[name]) == "" {
			t.Fatalf("%s is empty; determinism fixture must populate records", name)
		}
	}
	for name, first := range firstTree {
		second, ok := secondTree[name]
		if !ok {
			t.Fatalf("index file %q disappeared on second scan", name)
		}
		if first != second {
			t.Fatalf("index file %q changed between scans\nfirst:\n%s\nsecond:\n%s", name, first, second)
		}
	}
	for name := range secondTree {
		if _, ok := firstTree[name]; !ok {
			t.Fatalf("index file %q appeared only on second scan", name)
		}
	}
}

func TestRunWritesSourceIndexRecords(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	writeFile(t, root, "service.go", `package service

import "net/http"

func NewServer() {}

func Serve() {
	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {})
}
`)
	writeFile(t, root, "routes.ts", `import express from "express";

export class Users {
	list() {}
}

export function createRouter() {
	const router = express.Router();
	router.get("/users", () => {});
	return router;
}
`)
	writeFile(t, root, "broken.ts", `import { x } from "./x";

export function Broken(
router.get("/fallback", () => {});
`)

	if _, err := Run(context.Background(), Options{Root: root, Config: config.Default()}); err != nil {
		t.Fatal(err)
	}

	symbols := readJSONL[index.SymbolRecord](t, root, ".agentwiki/index/symbols.jsonl")
	imports := readJSONL[index.ImportRecord](t, root, ".agentwiki/index/imports.jsonl")
	routes := readJSONL[index.RouteRecord](t, root, ".agentwiki/index/routes.jsonl")
	errors := readJSONL[index.IndexError](t, root, ".agentwiki/index/errors.jsonl")

	assertSymbol(t, symbols, "service.go", "NewServer", "func", "")
	assertSymbol(t, symbols, "routes.ts", "Users", "class", "")
	assertSymbol(t, symbols, "routes.ts", "list", "method", "Users")
	assertSymbol(t, symbols, "routes.ts", "createRouter", "func", "")
	assertLowConfidenceSymbol(t, symbols, "broken.ts", "Broken")
	assertImport(t, imports, "service.go", "net/http")
	assertImport(t, imports, "routes.ts", "express")
	assertImport(t, imports, "broken.ts", "./x")
	assertRoute(t, routes, "service.go", "", "/health", "go/http")
	assertRoute(t, routes, "routes.ts", "GET", "/users", "express")
	assertRoute(t, routes, "broken.ts", "GET", "/fallback", "express")

	foundParseError := false
	for _, indexedError := range errors {
		if indexedError.File == "broken.ts" && indexedError.Stage == "parse" {
			foundParseError = true
		}
	}
	if !foundParseError {
		t.Fatalf("errors = %#v, want parse error for broken.ts", errors)
	}
}

func TestRunCapturesReadmeSummary(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	writeFile(t, root, "main.go", "package main\n")
	writeFile(t, root, "README.md", "# My Project\n\nThis project does things.\nSecond line of the paragraph.\n\nNot in the summary.\n")

	if _, err := Run(context.Background(), Options{Root: root, Config: config.Default()}); err != nil {
		t.Fatal(err)
	}
	repo := readRepoInfo(t, root)
	want := "This project does things. Second line of the paragraph."
	if repo.ReadmeSummary != want {
		t.Fatalf("readme summary = %q, want %q", repo.ReadmeSummary, want)
	}

	// Determinism: repo.json is byte-identical on a second scan of the same state.
	first := readFile(t, root, ".agentwiki/index/repo.json")
	if _, err := Run(context.Background(), Options{Root: root, Config: config.Default()}); err != nil {
		t.Fatal(err)
	}
	if second := readFile(t, root, ".agentwiki/index/repo.json"); second != first {
		t.Fatalf("repo.json changed between scans\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

func TestReadmeSummaryHelpers(t *testing.T) {
	t.Run("skips heading and stops at blank line", func(t *testing.T) {
		got := firstParagraph("# Title\n\nFirst paragraph line.\nStill first.\n\nSecond paragraph.\n")
		if want := "First paragraph line. Still first."; got != want {
			t.Fatalf("firstParagraph = %q, want %q", got, want)
		}
	})
	t.Run("no readme returns empty", func(t *testing.T) {
		if got := pickReadme([]index.FileRecord{{Path: "main.go"}}); got != "" {
			t.Fatalf("pickReadme = %q, want empty", got)
		}
	})
	t.Run("prefers README.md and skips secret-like", func(t *testing.T) {
		files := []index.FileRecord{
			{Path: "README.rst", Kind: index.FileKindDocs},
			{Path: "README.md", Kind: index.FileKindDocs},
			{Path: "docs/README.md", Kind: index.FileKindDocs},
		}
		if got := pickReadme(files); got != "README.md" {
			t.Fatalf("pickReadme = %q, want README.md", got)
		}
		secret := []index.FileRecord{{Path: "README.md", SecretLike: true}}
		if got := pickReadme(secret); got != "" {
			t.Fatalf("pickReadme skipped secret? got %q, want empty", got)
		}
	})
}

func readRepoInfo(t *testing.T, root string) index.RepoInfo {
	t.Helper()
	var repo index.RepoInfo
	if err := json.Unmarshal([]byte(readFile(t, root, ".agentwiki/index/repo.json")), &repo); err != nil {
		t.Fatal(err)
	}
	return repo
}

// readIndexTree returns a map of index-relative path -> file contents for every
// *.json and *.jsonl file under .agentwiki/index.
func readIndexTree(t *testing.T, root string) map[string]string {
	t.Helper()
	indexDir := filepath.Join(root, ".agentwiki", "index")
	tree := map[string]string{}
	err := filepath.WalkDir(indexDir, func(absPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		ext := filepath.Ext(absPath)
		if ext != ".json" && ext != ".jsonl" {
			return nil
		}
		rel, err := filepath.Rel(indexDir, absPath)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(absPath)
		if err != nil {
			return err
		}
		tree[filepath.ToSlash(rel)] = string(content)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func readJSONL[T any](t *testing.T, root, name string) []T {
	t.Helper()
	file, err := os.Open(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	var records []T
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var record T
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("unmarshal %q: %v", line, err)
		}
		records = append(records, record)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return records
}

func readFileRecords(t *testing.T, root string) []index.FileRecord {
	t.Helper()
	return readJSONL[index.FileRecord](t, root, ".agentwiki/index/files.jsonl")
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

func readFile(t *testing.T, root, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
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

func assertSymbol(t *testing.T, symbols []index.SymbolRecord, file, name, kind, parent string) {
	t.Helper()
	for _, symbol := range symbols {
		if symbol.File == file && symbol.Name == name && symbol.Kind == kind && symbol.Parent == parent && symbol.Confidence == "" {
			return
		}
	}
	t.Fatalf("missing symbol file=%s name=%s kind=%s parent=%s in %#v", file, name, kind, parent, symbols)
}

func assertLowConfidenceSymbol(t *testing.T, symbols []index.SymbolRecord, file, name string) {
	t.Helper()
	for _, symbol := range symbols {
		if symbol.File == file && symbol.Name == name && symbol.Confidence == "low" {
			return
		}
	}
	t.Fatalf("missing low-confidence symbol file=%s name=%s in %#v", file, name, symbols)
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
