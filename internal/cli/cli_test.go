package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRequiresCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run(context.Background(), nil, &stdout, &stderr)

	if code != 2 {
		t.Fatalf("Run() code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "personalwiki init") {
		t.Fatalf("stderr = %q, want usage", stderr.String())
	}
}

func TestInitWritesConfigAndDirs(t *testing.T) {
	dir := t.TempDir()
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldwd); err != nil {
			t.Fatalf("restore wd: %v", err)
		}
	})
	if err := os.WriteFile(filepath.Join(dir, ".git"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"init"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run(init) code = %d, stderr = %q", code, stderr.String())
	}
	for _, path := range []string{
		".personalwiki/config.yaml",
		".personalwiki/index",
		".personalwiki/wiki",
		".personalwiki/runs",
	} {
		if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
			t.Fatalf("expected %s: %v", path, err)
		}
	}
	if !strings.Contains(stdout.String(), "next: personalwiki scan") {
		t.Fatalf("stdout = %q, want next command", stdout.String())
	}
}

func TestGenerateHarnessNoneWritesWiki(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldwd); err != nil {
			t.Fatalf("restore wd: %v", err)
		}
	})

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"generate", "--harness", "none"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run(generate) code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "quickstart.md") || !strings.Contains(stdout.String(), "source-map.md") {
		t.Fatalf("stdout = %q, want generated page names", stdout.String())
	}
	for _, path := range []string{
		".personalwiki/wiki/quickstart.md",
		".personalwiki/wiki/source-map.md",
	} {
		content, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatalf("expected %s: %v", path, err)
		}
		if !strings.Contains(string(content), "main.go") {
			t.Fatalf("%s = %q, want main.go citation", path, content)
		}
	}
}

func TestVerifyCLIReportsJSONAndStrictExit(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldwd); err != nil {
			t.Fatalf("restore wd: %v", err)
		}
	})

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"generate", "--harness", "none"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run(generate) code = %d, stderr = %q", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{"verify", "--json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run(verify --json) code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"command": "verify"`) || !strings.Contains(stdout.String(), `"ok": true`) {
		t.Fatalf("stdout = %q, want verify JSON ok report", stdout.String())
	}

	brokenPath := filepath.Join(dir, ".personalwiki", "wiki", "broken.md")
	if err := os.WriteFile(brokenPath, []byte("- `missing.go:1-2`\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{"verify"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run(verify) code = %d, want 0; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "file is not in the index") {
		t.Fatalf("stdout = %q, want missing file diagnostic", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{"verify", "--strict"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Run(verify --strict) code = %d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "file is not in the index") {
		t.Fatalf("stdout = %q, want missing file diagnostic", stdout.String())
	}
}

func TestScanWritesIndex(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldwd); err != nil {
			t.Fatalf("restore wd: %v", err)
		}
	})

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"scan", "--json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run(scan) code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"command":"scan"`) || !strings.Contains(stdout.String(), `"index_hash"`) {
		t.Fatalf("stdout = %q, want scan JSON", stdout.String())
	}
	for _, path := range []string{
		".personalwiki/index/files.jsonl",
		".personalwiki/index/git.json",
		".personalwiki/index/languages.json",
		".personalwiki/index/errors.jsonl",
		".personalwiki/state.json",
	} {
		if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
			t.Fatalf("expected %s: %v", path, err)
		}
	}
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
