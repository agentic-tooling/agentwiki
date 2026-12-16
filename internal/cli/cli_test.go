package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/update"
)

func TestRunRequiresCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run(context.Background(), nil, &stdout, &stderr)

	if code != 2 {
		t.Fatalf("Run() code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "agentwiki init") {
		t.Fatalf("stderr = %q, want usage", stderr.String())
	}
}

func TestVersionCommandsAreIdenticalStdoutOnlyOutsideRepo(t *testing.T) {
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

	var longOut, longErr bytes.Buffer
	if code := Run(context.Background(), []string{"version"}, &longOut, &longErr); code != 0 {
		t.Fatalf("Run(version) code = %d, stderr = %q", code, longErr.String())
	}
	var flagOut, flagErr bytes.Buffer
	if code := Run(context.Background(), []string{"--version"}, &flagOut, &flagErr); code != 0 {
		t.Fatalf("Run(--version) code = %d, stderr = %q", code, flagErr.String())
	}
	if longErr.Len() != 0 || flagErr.Len() != 0 {
		t.Fatalf("stderr version=%q --version=%q, want empty", longErr.String(), flagErr.String())
	}
	if longOut.String() != flagOut.String() {
		t.Fatalf("version output mismatch:\nversion=%q\n--version=%q", longOut.String(), flagOut.String())
	}
	for _, want := range []string{"agentwiki ", "go:", "os/arch:"} {
		if !strings.Contains(longOut.String(), want) {
			t.Fatalf("version output = %q, want %q", longOut.String(), want)
		}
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
		".agentwiki/config.yaml",
		".agentwiki/index",
		".agentwiki/wiki",
		".agentwiki/runs",
	} {
		if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
			t.Fatalf("expected %s: %v", path, err)
		}
	}
	if !strings.Contains(stdout.String(), "next: agentwiki scan") {
		t.Fatalf("stdout = %q, want next command", stdout.String())
	}
}

func TestInitPersistsModelAndTimeout(t *testing.T) {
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
	code := Run(context.Background(), []string{"init", "--harness", "codex", "--model", "gpt custom", "--timeout", "45s"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run(init) code = %d, stderr = %q", code, stderr.String())
	}
	cfg, err := config.Load(filepath.Join(dir, ".agentwiki", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model != "gpt custom" || cfg.HarnessTimeout != 45*time.Second {
		t.Fatalf("config = %#v, want model and timeout persisted", cfg)
	}
}

func TestInitRejectsModelWithHarnessNone(t *testing.T) {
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
	code := Run(context.Background(), []string{"init", "--model", "gpt custom"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("Run(init --model) code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "--model requires") {
		t.Fatalf("stderr = %q, want model/harness diagnostic", stderr.String())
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
		if !strings.Contains(string(content), "agentwiki:start") || !strings.Contains(string(content), "quickstart.md") {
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
	if !strings.Contains(string(agentContent), "pwdata/wiki/quickstart.md") || strings.Contains(string(agentContent), ".agentwiki/wiki/quickstart.md") {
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
		".agentwiki/wiki/quickstart.md",
		".agentwiki/wiki/source-map.md",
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

func TestGenerateRejectsModelWhenResolvedHarnessNone(t *testing.T) {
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
	if code := Run(context.Background(), []string{"init"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(init) code = %d, stderr = %q", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	code := Run(context.Background(), []string{"generate", "--model", "gpt custom"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("Run(generate --model) code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "--model requires") {
		t.Fatalf("stderr = %q, want model/harness diagnostic", stderr.String())
	}
}

func TestGenerateRejectsInvalidTimeoutBeforeScan(t *testing.T) {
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
	if code := Run(context.Background(), []string{"init"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(init) code = %d, stderr = %q", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	code := Run(context.Background(), []string{"generate", "--timeout", "0s"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("Run(generate --timeout 0s) code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "--timeout") || !strings.Contains(stderr.String(), "greater than 0") {
		t.Fatalf("stderr = %q, want timeout diagnostic", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, ".agentwiki", "index", "files.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("files.jsonl stat error = %v, want no scan after invalid timeout", err)
	}
}

func TestUpdateRejectsInvalidTimeout(t *testing.T) {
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
	if code := Run(context.Background(), []string{"init"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(init) code = %d, stderr = %q", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	code := Run(context.Background(), []string{"update", "--plan", "--timeout", "90m"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("Run(update --timeout 90m) code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "1h0m0s or less") {
		t.Fatalf("stderr = %q, want max timeout diagnostic", stderr.String())
	}
}

func TestLegacyDefaultStateRemainsUsableWithoutRelocation(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.WikiDir = config.LegacyWikiDir
	if err := config.Init(t.Context(), dir, cfg, config.InitOptions{}); err != nil {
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
	if code := Run(context.Background(), []string{"generate", "--harness", "none"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(generate legacy) code = %d, stderr = %q", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, ".personalwiki", "wiki", "quickstart.md")); err != nil {
		t.Fatalf("legacy quickstart missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agentwiki")); !os.IsNotExist(err) {
		t.Fatalf(".agentwiki stat error = %v, want no silent relocation", err)
	}
}

func TestLegacyCustomLocationPointerRemainsUsableWithoutRelocation(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
	cfg := config.Default()
	cfg.WikiDir = "pwdata"
	if err := config.Init(t.Context(), dir, cfg, config.InitOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, config.LegacyWikiDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(legacyConfigLocationFile)), []byte("pwdata\n"), 0o644); err != nil {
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
	if code := Run(context.Background(), []string{"agents", "install", "--target", "codex"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(agents install legacy custom) code = %d, stderr = %q", code, stderr.String())
	}
	content, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "pwdata/wiki/quickstart.md") || strings.Contains(string(content), ".agentwiki/wiki/quickstart.md") {
		t.Fatalf("AGENTS.md = %q, want legacy custom location", content)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agentwiki")); !os.IsNotExist(err) {
		t.Fatalf(".agentwiki stat error = %v, want no silent relocation", err)
	}
}

func TestBothStateRootsReturnActionableAmbiguity(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
	if err := os.MkdirAll(filepath.Join(dir, config.DefaultWikiDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, config.LegacyWikiDir), 0o755); err != nil {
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
	code := Run(context.Background(), []string{"scan"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Run(scan) code = %d, want 1", code)
	}
	message := stderr.String()
	for _, want := range []string{config.DefaultWikiDir, config.LegacyWikiDir, "choosing which state to keep"} {
		if !strings.Contains(message, want) {
			t.Fatalf("stderr = %q, want %q", message, want)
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
	page, err := os.ReadFile(filepath.Join(dir, ".agentwiki", "wiki", "architecture.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "`main.go:1-3`") {
		t.Fatalf("architecture page = %q, want fake claude citation", page)
	}
	matches, err := filepath.Glob(filepath.Join(dir, ".agentwiki", "runs", "*", "result.json"))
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
			page, err := os.ReadFile(filepath.Join(dir, ".agentwiki", "wiki", "architecture.md"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(page), "`main.go:1-3`") || strings.HasPrefix(string(page), "```") {
				t.Fatalf("architecture page = %q, want unfenced cited markdown", page)
			}
		})
	}
}

func TestGenerateModelFlagOverridesConfiguredModelAndRecordsMetadata(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeBin := filepath.Join(t.TempDir(), "codex")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then echo "codex fake 1.0"; exit 0; fi
if [ "$1" = "exec" ]; then
  saw_model=
  saw_configured=
  prev=
  for arg in "$@"; do
    if [ "$prev" = "-m" ] && [ "$arg" = "override-model" ]; then saw_model=1; fi
    if [ "$arg" = "configured-model" ]; then saw_configured=1; fi
    prev=$arg
  done
  [ "$saw_model" = "1" ] || { echo "missing override model" >&2; exit 3; }
  [ -z "$saw_configured" ] || { echo "configured model leaked into argv" >&2; exit 4; }
  prompt=$(cat)
  case "$prompt" in *"Do NOT read secrets"*) ;; *) exit 2 ;; esac
  printf '%b\n' '# Architecture' '' '## Summary' '' 'The entrypoint is \140main.go:1-3\140.'
  exit 0
fi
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
	if code := Run(context.Background(), []string{"init", "--harness", "codex", "--model", "configured-model"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(init) code = %d, stderr = %q", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"generate", "--model", "override-model", "--timeout", "7s"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(generate) code = %d, stdout = %q stderr = %q", code, stdout.String(), stderr.String())
	}
	dependencies, err := update.LoadDependencies(filepath.Join(dir, ".agentwiki"))
	if err != nil {
		t.Fatal(err)
	}
	var architecture update.PageDependency
	for _, dependency := range dependencies.Pages {
		if dependency.Page == "architecture.md" {
			architecture = dependency
		}
	}
	if architecture.Model != "override-model" {
		t.Fatalf("architecture dependency model = %q, want override-model", architecture.Model)
	}
	matches, err := filepath.Glob(filepath.Join(dir, ".agentwiki", "runs", "*", "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Fatalf("run result matches = %v, want one result", matches)
	}
	record, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(record), `"requested_model": "override-model"`) || !strings.Contains(string(record), `"timeout": "7s"`) {
		t.Fatalf("run record = %s, want requested model and timeout", record)
	}
}

func TestUpdateFailsClosedAfterOneRunModelOverrideWithoutPersistentModel(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "main.go")
	runGit(t, dir, "commit", "-m", "initial")
	fakeBin := filepath.Join(t.TempDir(), "codex")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then echo "codex fake 1.0"; exit 0; fi
if [ "$1" = "exec" ]; then
  printf '%b\n' '# Architecture' '' '## Summary' '' 'The entrypoint is \140main.go:1-3\140.'
  exit 0
fi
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
	if code := Run(context.Background(), []string{"init", "--harness", "codex"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(init) code = %d, stderr = %q", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"generate", "--model", "one-run-model"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(generate) code = %d, stdout = %q stderr = %q", code, stdout.String(), stderr.String())
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n\nfunc extra() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stdout.Reset()
	stderr.Reset()
	code := Run(context.Background(), []string{"update"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Run(update) code = %d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	for _, want := range []string{"one-run model", "one-run-model", "config.yaml"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want %q", stderr.String(), want)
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

	brokenPath := filepath.Join(dir, ".agentwiki", "wiki", "broken.md")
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

func TestUpdatePlanIsReadOnlyAndReportsAffectedPages(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "Test User")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "main.go")
	runGit(t, dir, "commit", "-m", "initial")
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
	if code := Run(context.Background(), []string{"generate", "--harness", "none"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(generate) code = %d, stderr = %q", code, stderr.String())
	}
	beforeNoImpact := snapshotTree(t, filepath.Join(dir, ".agentwiki"))
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"update"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(no-impact update) code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "update: already current") {
		t.Fatalf("stdout = %q, want already current", stdout.String())
	}
	if afterNoImpact := snapshotTree(t, filepath.Join(dir, ".agentwiki")); !treeEqual(beforeNoImpact, afterNoImpact) {
		t.Fatal("no-impact update changed AgentWiki artifacts")
	}
	if _, err := os.Stat(filepath.Join(dir, ".agentwiki", update.SuccessfulStateFile)); !os.IsNotExist(err) {
		t.Fatalf("successful state error = %v, want no-impact update not to create it", err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"update", "--plan"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(current update --plan) code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "update plan: already current") {
		t.Fatalf("stdout = %q, want already current", stdout.String())
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() { println(\"changed\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotTree(t, filepath.Join(dir, ".agentwiki"))

	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"update", "--plan", "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(update --plan) code = %d, stderr = %q", code, stderr.String())
	}
	var plan update.Plan
	if err := json.Unmarshal(stdout.Bytes(), &plan); err != nil {
		t.Fatalf("decode plan: %v\n%s", err, stdout.String())
	}
	if plan.Command != "update" || plan.Mode != "plan" || plan.AlreadyCurrent {
		t.Fatalf("plan header = %#v", plan)
	}
	if len(plan.ChangedFiles) != 1 || plan.ChangedFiles[0] != "main.go" || len(plan.Pages) == 0 {
		t.Fatalf("plan impact = %#v", plan)
	}
	firstJSON := stdout.String()
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"update", "--plan", "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(second update --plan) code = %d, stderr = %q", code, stderr.String())
	}
	if stdout.String() != firstJSON {
		t.Fatalf("repeated JSON plan changed\nfirst:\n%s\nsecond:\n%s", firstJSON, stdout.String())
	}
	after := snapshotTree(t, filepath.Join(dir, ".agentwiki"))
	if len(after) != len(before) {
		t.Fatalf("artifact count changed: before=%d after=%d", len(before), len(after))
	}
	for path, want := range before {
		if got, ok := after[path]; !ok || got != want {
			t.Fatalf("artifact %s changed during plan\nbefore=%#v\nafter=%#v", path, want, got)
		}
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"update"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(update) code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "update: wrote") || !strings.Contains(stdout.String(), "update: verified") {
		t.Fatalf("stdout = %q, want write and verify summary", stdout.String())
	}
	if _, err := update.LoadSuccessfulState(filepath.Join(dir, ".agentwiki")); err != nil {
		t.Fatalf("load successful update state: %v", err)
	}
	statePath := filepath.Join(dir, ".agentwiki", update.SuccessfulStateFile)
	goodState, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte("not json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"update", "--plan", "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(update --plan invalid baseline) code = %d, stderr = %q", code, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &plan); err != nil {
		t.Fatalf("decode invalid-baseline plan: %v\n%s", err, stdout.String())
	}
	if len(plan.Pages) != 3 || plan.Pages[0].Reasons[0].Code != "invalid_successful_state" {
		t.Fatalf("invalid-baseline pages = %#v, want conservative recovery", plan.Pages)
	}
	if err := os.WriteFile(statePath, goodState, 0o644); err != nil {
		t.Fatal(err)
	}

	dependencyPath := filepath.Join(dir, ".agentwiki", update.DependenciesFileName)
	if err := os.WriteFile(dependencyPath, []byte("not json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	beforeFallback := snapshotTree(t, filepath.Join(dir, ".agentwiki"))
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"update", "--plan", "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(update --plan corrupt metadata) code = %d, stderr = %q", code, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &plan); err != nil {
		t.Fatalf("decode fallback plan: %v\n%s", err, stdout.String())
	}
	if len(plan.Pages) != 3 {
		t.Fatalf("fallback pages = %#v, want every existing deterministic page", plan.Pages)
	}
	for _, page := range plan.Pages {
		if len(page.Reasons) != 1 || page.Reasons[0].Code != "invalid_dependency_metadata" {
			t.Fatalf("fallback page = %#v, want invalid metadata reason", page)
		}
	}
	if afterFallback := snapshotTree(t, filepath.Join(dir, ".agentwiki")); !treeEqual(beforeFallback, afterFallback) {
		t.Fatal("corrupt-metadata planning changed AgentWiki artifacts")
	}

	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"update", "unexpected"}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "unexpected positional") {
		t.Fatalf("Run(update unexpected) code=%d stderr=%q, want usage error", code, stderr.String())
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
		".agentwiki/index/files.jsonl",
		".agentwiki/index/git.json",
		".agentwiki/index/languages.json",
		".agentwiki/index/errors.jsonl",
		".agentwiki/state.json",
	} {
		if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
			t.Fatalf("expected %s: %v", path, err)
		}
	}
}

func TestUpdateRegeneratesAfterExplicitScanAdvancesPersistedIndex(t *testing.T) {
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
	if code := Run(context.Background(), []string{"init"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(init) code = %d, stderr = %q", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"generate", "--harness", "none"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(generate) code = %d, stderr = %q", code, stderr.String())
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n\nfunc changed() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"scan"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(scan) code = %d, stderr = %q", code, stderr.String())
	}
	persisted, err := index.Load(filepath.Join(dir, ".agentwiki"))
	if err != nil {
		t.Fatal(err)
	}
	dependencies, err := update.LoadDependencies(filepath.Join(dir, ".agentwiki"))
	if err != nil {
		t.Fatal(err)
	}
	if dependencies.Pages[0].IndexHash == persisted.State.IndexHash {
		t.Fatal("fixture did not create dependency/index drift")
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"update"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Run(update) code = %d, stderr = %q", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "already current") || !strings.Contains(stdout.String(), "update: wrote") {
		t.Fatalf("stdout = %q, want stale pages regenerated", stdout.String())
	}
	updated, err := update.LoadDependencies(filepath.Join(dir, ".agentwiki"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dependency := range updated.Pages {
		if dependency.IndexHash != persisted.State.IndexHash {
			t.Fatalf("dependency %s hash = %s, want %s", dependency.Page, dependency.IndexHash, persisted.State.IndexHash)
		}
	}
}

func TestCurrentPageOutputsRejectsSymlink(t *testing.T) {
	baseDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(baseDir, "wiki"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(target, []byte("outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(baseDir, "wiki", "quickstart.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, _, err := currentPageOutputs(baseDir, []update.PageDependency{{Page: "quickstart.md"}}); err == nil || !strings.Contains(err.Error(), "real regular file") {
		t.Fatalf("currentPageOutputs error = %v, want symlink refusal", err)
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

type treeEntry struct {
	Content string
	Mode    fs.FileMode
	ModTime time.Time
}

func snapshotTree(t *testing.T, root string) map[string]treeEntry {
	t.Helper()
	result := map[string]treeEntry{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		result[filepath.ToSlash(rel)] = treeEntry{Content: string(content), Mode: info.Mode(), ModTime: info.ModTime()}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func treeEqual(left, right map[string]treeEntry) bool {
	if len(left) != len(right) {
		return false
	}
	for path, entry := range left {
		if right[path] != entry {
			return false
		}
	}
	return true
}
