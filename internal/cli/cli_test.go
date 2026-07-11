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

func TestAgentsInstallCreatesManagedBlocksAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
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
	if code := Run(context.Background(), []string{"init"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(init) code = %d, stderr = %q", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"agents", "install", "--target", "all"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(agents install) code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "updated AGENTS.md") || !strings.Contains(stdout.String(), "updated CLAUDE.md") {
		t.Fatalf("stdout = %q, want both updated targets", stdout.String())
	}
	for _, file := range []string{"AGENTS.md", "CLAUDE.md"} {
		content, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), "personalwiki:start") || !strings.Contains(string(content), "quickstart.md") {
			t.Fatalf("%s = %q, want managed block", file, content)
		}
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"agents", "install", "--target", "opencode"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(second agents install) code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "already installed in AGENTS.md") {
		t.Fatalf("stdout = %q, want idempotent status", stdout.String())
	}
}

func TestAgentsInstallHonorsNoAgentFiles(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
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
	if code := Run(context.Background(), []string{"init", "--no-agent-files"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(init) code = %d, stderr = %q", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"agents", "install"}, &stdout, &stderr); code != 1 {
		t.Fatalf("Run(agents install) code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "disabled by no_agent_files") {
		t.Fatalf("stderr = %q, want disabled diagnostic", stderr.String())
	}
	for _, file := range []string{"AGENTS.md", "CLAUDE.md"} {
		if _, err := os.Stat(filepath.Join(dir, file)); !os.IsNotExist(err) {
			t.Fatalf("%s stat error = %v, want not created", file, err)
		}
	}

}

func TestAgentsInstallLoadsCustomWikiDirectoryConfig(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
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
	if code := Run(context.Background(), []string{"init", "--wiki-dir", "pwdata", "--no-agent-files"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(init) code = %d, stderr = %q", code, stderr.String())
	}
	location, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(configLocationFile)))
	if err != nil {
		t.Fatal(err)
	}
	if string(location) != "pwdata\n" {
		t.Fatalf("config location = %q, want pwdata", location)
	}

	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"agents", "install"}, &stdout, &stderr); code != 1 {
		t.Fatalf("Run(agents install) code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "disabled by no_agent_files") {
		t.Fatalf("stderr = %q, want custom config diagnostic", stderr.String())
	}
	for _, file := range []string{"AGENTS.md", "CLAUDE.md"} {
		if _, err := os.Stat(filepath.Join(dir, file)); !os.IsNotExist(err) {
			t.Fatalf("%s stat error = %v, want not created", file, err)
		}
	}

	configPath := filepath.Join(dir, "pwdata", "config.yaml")
	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	content = []byte(strings.Replace(string(content), "no_agent_files: true", "no_agent_files: false", 1))
	if err := os.WriteFile(configPath, content, 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"agents", "install", "--target", "codex"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(agents install custom path) code = %d, stderr = %q", code, stderr.String())
	}
	agentContent, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(agentContent), "pwdata/wiki/quickstart.md") || strings.Contains(string(agentContent), ".personalwiki/wiki/quickstart.md") {
		t.Fatalf("AGENTS.md = %q, want custom wiki path", agentContent)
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

func TestGenerateClaudeUsesFakeCLIAndWritesArchitecture(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeBin := filepath.Join(t.TempDir(), "claude")
	// The prompt is delivered via STDIN (not argv), so the fake reads it with cat
	// and asserts the contract there rather than in $2.
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "claude fake 1.0"
  exit 0
fi
if [ "$1" = "-p" ]; then
  prompt=$(cat)
  case "$prompt" in
    *"Do NOT read secrets"*) ;;
    *) echo "missing prompt contract" >&2; exit 2 ;;
  esac
  printf '%s\n' '{"type":"result","result":"# Architecture\n\n## Summary\n\nThe entrypoint is ` + "`main.go:1-3`" + `.\n"}'
  exit 0
fi
echo "unexpected args: $*" >&2
exit 2
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(fakeBin)+string(os.PathListSeparator)+os.Getenv("PATH"))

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
	code := Run(context.Background(), []string{"init", "--harness", "claude"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run(init --harness claude) code = %d, stdout = %q stderr = %q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{"generate"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run(generate with configured claude) code = %d, stdout = %q stderr = %q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "architecture.md") {
		t.Fatalf("stdout = %q, want architecture page", stdout.String())
	}
	page, err := os.ReadFile(filepath.Join(dir, ".personalwiki", "wiki", "architecture.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "`main.go:1-3`") {
		t.Fatalf("architecture page = %q, want fake claude citation", page)
	}
	matches, err := filepath.Glob(filepath.Join(dir, ".personalwiki", "runs", "*", "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Fatalf("run result matches = %v, want one result", matches)
	}
}

func TestGenerateStdoutHarnessesUseFakeCLIAndWriteArchitecture(t *testing.T) {
	tests := []struct {
		name    string
		harness string
		script  string
	}{
		{
			name:    "codex",
			harness: "codex",
			script: `#!/bin/sh
if [ "$1" = "--version" ]; then echo "codex fake 1.0"; exit 0; fi
if [ "$1" = "exec" ]; then
  prompt=$(cat)
  case "$prompt" in *"Do NOT read secrets"*) ;; *) exit 2 ;; esac
  printf '%b\n' '# Architecture' '' '## Summary' '' 'The entrypoint is \140main.go:1-3\140.'
  exit 0
fi
exit 2
`,
		},
		{
			name:    "opencode",
			harness: "opencode",
			script: `#!/bin/sh
if [ "$1" = "--version" ]; then echo "opencode fake 1.0"; exit 0; fi
if [ "$1" = "run" ]; then
  prompt=$3
  case "$prompt" in *"Do NOT read secrets"*) ;; *) exit 2 ;; esac
  printf '%b\n' '\140\140\140markdown' '# Architecture' '' '## Summary' '' 'The entrypoint is \140main.go:1-3\140.' '\140\140\140'
  exit 0
fi
exit 2
`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			runGit(t, dir, "init")
			if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			fakeBin := filepath.Join(t.TempDir(), tt.harness)
			if err := os.WriteFile(fakeBin, []byte(tt.script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", filepath.Dir(fakeBin)+string(os.PathListSeparator)+os.Getenv("PATH"))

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
			code := Run(context.Background(), []string{"init", "--harness", tt.harness}, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("Run(init) code = %d, stderr = %q", code, stderr.String())
			}
			stdout.Reset()
			stderr.Reset()
			code = Run(context.Background(), []string{"generate"}, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("Run(generate) code = %d, stdout = %q stderr = %q", code, stdout.String(), stderr.String())
			}
			page, err := os.ReadFile(filepath.Join(dir, ".personalwiki", "wiki", "architecture.md"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(page), "`main.go:1-3`") || strings.HasPrefix(string(page), "```") {
				t.Fatalf("architecture page = %q, want unfenced cited markdown", page)
			}
		})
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
