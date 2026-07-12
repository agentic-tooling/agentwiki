package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/agentic-tooling/personalwiki/internal/update"
	"github.com/agentic-tooling/personalwiki/internal/wiki"
)

func TestE2EInstallPlanAndUpdateAcrossWorkingTreeStates(t *testing.T) {
	repo := newE2ERepo(t)
	repo.write(".gitignore", ".personalwiki/\n")
	repo.write("main.go", "package main\n\nfunc main() {}\n")
	repo.write("routes.ts", "import oldClient from \"./old\";\nrouter.get(\"/old\", handler);\n")
	repo.write("rename.go", "package rename\n\nfunc Old() {}\n")
	repo.write("delete.go", "package deleted\n\nfunc Gone() {}\n")
	repo.commit("initial fixture")

	repo.mustRun("init")
	repo.mustRun("agents", "install", "--target", "codex")
	repo.mustRun("generate", "--harness", "none")
	agentContent := repo.read("AGENTS.md")
	if !strings.Contains(agentContent, "personalwiki:start") || !strings.Contains(agentContent, ".personalwiki/index/") {
		t.Fatalf("AGENTS.md = %q, want managed wiki/index-first block", agentContent)
	}

	repo.write("main.go", "package main\n\nfunc main() {}\n\nfunc Added() {}\n")
	repo.write("routes.ts", "import newClient from \"./new\";\nrouter.post(\"/new\", handler);\n")
	repo.git("add", "routes.ts")
	repo.write("untracked.go", "package untracked\n")
	repo.git("mv", "rename.go", "moved.go")
	repo.git("rm", "delete.go")

	beforePlan := snapshotTree(t, filepath.Join(repo.root, ".personalwiki"))
	stdout, _ := repo.mustRun("update", "--plan", "--json")
	var plan update.Plan
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
		t.Fatalf("decode plan: %v\n%s", err, stdout)
	}
	wantChanged := []string{"delete.go", "main.go", "moved.go", "rename.go", "routes.ts", "untracked.go"}
	if !reflect.DeepEqual(plan.ChangedFiles, wantChanged) {
		t.Fatalf("changed files = %v, want %v", plan.ChangedFiles, wantChanged)
	}
	for _, code := range []string{"file_added", "file_deleted", "file_modified", "import_changed", "route_changed", "symbol_added"} {
		if !planHasChangeCode(plan, code) {
			t.Fatalf("plan changes missing %s: %#v", code, plan.Changes)
		}
	}
	if len(plan.Pages) != 2 || plan.AlreadyCurrent {
		t.Fatalf("plan pages = %#v, want both deterministic pages", plan.Pages)
	}
	for _, expected := range []struct {
		page  string
		code  string
		input string
	}{
		{page: "quickstart.md", code: "file_deleted", input: "delete.go"},
		{page: "quickstart.md", code: "index_input_hash_changed", input: "files"},
		{page: "source-map.md", code: "index_input_hash_changed", input: "imports"},
		{page: "source-map.md", code: "index_input_hash_changed", input: "routes"},
	} {
		if !planPageHasReason(plan, expected.page, expected.code, expected.input) {
			t.Fatalf("plan page %s missing %s:%s: %#v", expected.page, expected.code, expected.input, plan.Pages)
		}
	}
	if afterPlan := snapshotTree(t, filepath.Join(repo.root, ".personalwiki")); !treeEqual(beforePlan, afterPlan) {
		t.Fatal("update --plan changed PersonalWiki artifacts")
	}

	stdout, _ = repo.mustRun("update", "--json")
	var result wiki.UpdateResult
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode update result: %v\n%s", err, stdout)
	}
	if result.AlreadyCurrent || len(result.EvaluatedPages) != 2 || len(result.ChangedPages) == 0 || !result.Verification.OK {
		t.Fatalf("update result = %#v", result)
	}
	if _, err := update.LoadSuccessfulState(filepath.Join(repo.root, ".personalwiki")); err != nil {
		t.Fatalf("load successful state: %v", err)
	}

	beforeNoop := snapshotTree(t, filepath.Join(repo.root, ".personalwiki"))
	stdout, _ = repo.mustRun("update", "--json")
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode no-op result: %v\n%s", err, stdout)
	}
	if !result.AlreadyCurrent || len(result.EvaluatedPages) != 0 || len(result.ChangedPages) != 0 {
		t.Fatalf("no-op result = %#v", result)
	}
	if afterNoop := snapshotTree(t, filepath.Join(repo.root, ".personalwiki")); !treeEqual(beforeNoop, afterNoop) {
		t.Fatal("no-impact update changed PersonalWiki artifacts")
	}
}

func TestE2EHarnessFailuresAreRedactedAndNonDestructive(t *testing.T) {
	repo := newE2ERepo(t)
	repo.write(".gitignore", ".personalwiki/\n")
	repo.write("main.go", "package main\n\nfunc main() {}\n")
	repo.commit("initial fixture")
	repo.installFakeCodex()
	t.Setenv("PW_FAKE_CODEX_MODE", "initial")
	repo.mustRun("init", "--harness", "codex")
	repo.mustRun("generate")

	repo.write("main.go", "package main\n\nfunc main() {}\n\nfunc Changed() {}\n")
	beforeFailure := finalArtifacts(t, filepath.Join(repo.root, ".personalwiki"))

	t.Setenv("PW_FAKE_CODEX_MODE", "fail")
	_, stderr, code := repo.run("update")
	if code != 1 || !strings.Contains(stderr, "codex harness") {
		t.Fatalf("failed update code=%d stderr=%q", code, stderr)
	}
	if after := finalArtifacts(t, filepath.Join(repo.root, ".personalwiki")); !reflect.DeepEqual(beforeFailure, after) {
		t.Fatal("harness command failure changed final PersonalWiki artifacts")
	}
	failedResult := repo.latestRunResult()
	if strings.Contains(failedResult, "LEAK_TOKEN") || !strings.Contains(failedResult, "[redacted:") || !strings.Contains(failedResult, `"error"`) {
		t.Fatalf("failed run result was not redacted: %s", failedResult)
	}

	t.Setenv("PW_FAKE_CODEX_MODE", "invalid")
	_, stderr, code = repo.run("update")
	if code != 1 || !strings.Contains(stderr, "not in the index") {
		t.Fatalf("invalid-citation update code=%d stderr=%q", code, stderr)
	}
	if after := finalArtifacts(t, filepath.Join(repo.root, ".personalwiki")); !reflect.DeepEqual(beforeFailure, after) {
		t.Fatal("invalid harness citation changed final PersonalWiki artifacts")
	}
	invalidResult := repo.latestRunResult()
	if strings.Contains(invalidResult, "Invented behavior") || strings.Contains(invalidResult, `"markdown": "# Architecture`) || !strings.Contains(invalidResult, "[redacted:") {
		t.Fatalf("invalid-citation run leaked markdown: %s", invalidResult)
	}
	if _, err := update.LoadSuccessfulState(filepath.Join(repo.root, ".personalwiki")); !os.IsNotExist(err) {
		t.Fatalf("successful state error = %v, want failures not to create it", err)
	}

	t.Setenv("PW_FAKE_CODEX_MODE", "success")
	stdout, _ := repo.mustRun("update")
	if !strings.Contains(stdout, "architecture.md") || !strings.Contains(stdout, "update: verified") {
		t.Fatalf("recovery stdout = %q", stdout)
	}
	if _, err := update.LoadSuccessfulState(filepath.Join(repo.root, ".personalwiki")); err != nil {
		t.Fatalf("load successful state after recovery: %v", err)
	}
	if page := repo.read(".personalwiki/wiki/architecture.md"); !strings.Contains(page, "main.go:1-5") {
		t.Fatalf("architecture after recovery = %q", page)
	}
}

type e2eRepo struct {
	t    *testing.T
	root string
}

func newE2ERepo(t *testing.T) *e2eRepo {
	t.Helper()
	root := t.TempDir()
	runGit(t, root, "init")
	runGit(t, root, "config", "user.email", "test@example.com")
	runGit(t, root, "config", "user.name", "Test User")
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldwd); err != nil {
			t.Fatalf("restore wd: %v", err)
		}
	})
	return &e2eRepo{t: t, root: root}
}

func (repo *e2eRepo) write(name, content string) {
	repo.t.Helper()
	file := filepath.Join(repo.root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		repo.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		repo.t.Fatal(err)
	}
}

func (repo *e2eRepo) read(name string) string {
	repo.t.Helper()
	content, err := os.ReadFile(filepath.Join(repo.root, filepath.FromSlash(name)))
	if err != nil {
		repo.t.Fatal(err)
	}
	return string(content)
}

func (repo *e2eRepo) git(args ...string) {
	repo.t.Helper()
	runGit(repo.t, repo.root, args...)
}

func (repo *e2eRepo) commit(message string) {
	repo.t.Helper()
	repo.git("add", ".")
	cmd := exec.Command("git", "commit", "-m", message)
	cmd.Dir = repo.root
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_DATE=2026-07-12T12:00:00Z",
		"GIT_COMMITTER_DATE=2026-07-12T12:00:00Z",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		repo.t.Fatalf("git commit: %v\n%s", err, output)
	}
}

func (repo *e2eRepo) run(args ...string) (string, string, int) {
	repo.t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), args, &stdout, &stderr)
	return stdout.String(), stderr.String(), code
}

func (repo *e2eRepo) mustRun(args ...string) (string, string) {
	repo.t.Helper()
	stdout, stderr, code := repo.run(args...)
	if code != 0 {
		repo.t.Fatalf("Run(%v) code=%d\nstdout=%s\nstderr=%s", args, code, stdout, stderr)
	}
	return stdout, stderr
}

func (repo *e2eRepo) installFakeCodex() {
	repo.t.Helper()
	binDir := repo.t.TempDir()
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "codex fake 1.0"
  exit 0
fi
if [ "$1" != "exec" ]; then
  exit 2
fi
cat >/dev/null
case "$PW_FAKE_CODEX_MODE" in
  initial)
    printf '%b\n' '# Architecture' '' '## Summary' '' 'Initial behavior: \140main.go:1-3\140.'
    ;;
  success)
    printf '%b\n' '# Architecture' '' '## Summary' '' 'Updated behavior: \140main.go:1-5\140.'
    ;;
  invalid)
    printf '%b\n' '# Architecture' '' '## Summary' '' 'Invented behavior: \140missing.go:1-2\140.'
    ;;
  fail)
    echo 'LEAK_TOKEN'
    echo 'provider failed' >&2
    exit 9
    ;;
  *)
    exit 2
    ;;
esac
`
	fake := filepath.Join(binDir, "codex")
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		repo.t.Fatal(err)
	}
	repo.t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func (repo *e2eRepo) latestRunResult() string {
	repo.t.Helper()
	matches, err := filepath.Glob(filepath.Join(repo.root, ".personalwiki", "runs", "*", "result.json"))
	if err != nil {
		repo.t.Fatal(err)
	}
	if len(matches) == 0 {
		repo.t.Fatal("no harness run results")
	}
	sort.Strings(matches)
	content, err := os.ReadFile(matches[len(matches)-1])
	if err != nil {
		repo.t.Fatal(err)
	}
	return string(content)
}

func finalArtifacts(t *testing.T, baseDir string) map[string]treeEntry {
	t.Helper()
	artifacts := snapshotTree(t, baseDir)
	for name := range artifacts {
		if strings.HasPrefix(name, "runs/") || strings.HasPrefix(name, ".update-stage-") {
			delete(artifacts, name)
		}
	}
	return artifacts
}

func planHasChangeCode(plan update.Plan, code string) bool {
	for _, change := range plan.Changes {
		if change.Code == code {
			return true
		}
	}
	return false
}

func planPageHasReason(plan update.Plan, page, code, input string) bool {
	for _, planned := range plan.Pages {
		if planned.Page != page {
			continue
		}
		for _, reason := range planned.Reasons {
			if reason.Code == code && reason.Input == input {
				return true
			}
		}
	}
	return false
}
