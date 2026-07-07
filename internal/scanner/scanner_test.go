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

	"github.com/agentic-tooling/personalwiki/internal/config"
	"github.com/agentic-tooling/personalwiki/internal/index"
)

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
	firstFiles := readFile(t, root, ".personalwiki/index/files.jsonl")
	firstErrors := readFile(t, root, ".personalwiki/index/errors.jsonl")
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
	if got := readFile(t, root, ".personalwiki/index/files.jsonl"); got != firstFiles {
		t.Fatalf("files.jsonl changed between scans\nfirst:\n%s\nsecond:\n%s", firstFiles, got)
	}
	if got := readFile(t, root, ".personalwiki/index/errors.jsonl"); got != firstErrors {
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

// TestRunProducesByteIdenticalIndexTree asserts the whole .personalwiki/index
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

// readIndexTree returns a map of index-relative path -> file contents for every
// *.json and *.jsonl file under .personalwiki/index.
func readIndexTree(t *testing.T, root string) map[string]string {
	t.Helper()
	indexDir := filepath.Join(root, ".personalwiki", "index")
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

func readFileRecords(t *testing.T, root string) []index.FileRecord {
	t.Helper()
	file, err := os.Open(filepath.Join(root, ".personalwiki/index/files.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	var records []index.FileRecord
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var record index.FileRecord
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
