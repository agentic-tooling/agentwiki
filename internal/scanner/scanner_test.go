package scanner

import (
	"bufio"
	"context"
	"encoding/json"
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
	writeFile(t, root, "ignored.log", "ignore me\n")

	cfg := config.Default()
	secretOpened := false
	openFile := func(path string) (*os.File, error) {
		if filepath.Base(path) == ".env" {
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
	secret, ok := paths[".env"]
	if !ok {
		t.Fatal("secret-like file was not indexed")
	}
	if !secret.SecretLike || secret.Hash != "" || secret.Kind != index.FileKindSecretLike {
		t.Fatalf("secret record = %#v, want secret_like with empty hash", secret)
	}
	if paths["main.go"].Language != "go" || paths["main.go"].Kind != index.FileKindSource {
		t.Fatalf("main.go record = %#v", paths["main.go"])
	}
	if paths["README.md"].Kind != index.FileKindDocs {
		t.Fatalf("README.md record = %#v", paths["README.md"])
	}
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
