package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/update"
	"github.com/agentic-tooling/agentwiki/internal/wiki"
)

func TestE2EInstallPlanAndUpdateAcrossWorkingTreeStates(t *testing.T) {
	repo := newE2ERepo(t)
	repo.write(".gitignore", ".agentwiki/\n")
	repo.write("main.go", "package main\n\nfunc main() {}\n")
	repo.write("routes.ts", "import oldClient from \"./old\";\nrouter.get(\"/old\", handler);\n")
	repo.write("rename.go", "package rename\n\nfunc Old() {}\n")
	repo.write("delete.go", "package deleted\n\nfunc Gone() {}\n")
	repo.commit("initial fixture")

	repo.mustRun("init")
	repo.mustRun("agents", "install", "--target", "codex")
	repo.mustRun("generate", "--harness", "none")
	agentContent := repo.read("AGENTS.md")
	if !strings.Contains(agentContent, "agentwiki:start") || !strings.Contains(agentContent, ".agentwiki/index/") {
		t.Fatalf("AGENTS.md = %q, want managed wiki/index-first block", agentContent)
	}

	repo.write("main.go", "package main\n\nfunc main() {}\n\nfunc Added() {}\n")
	repo.write("routes.ts", "import newClient from \"./new\";\nrouter.post(\"/new\", handler);\n")
	repo.git("add", "routes.ts")
	repo.write("untracked.go", "package untracked\n")
	repo.git("mv", "rename.go", "moved.go")
	repo.git("rm", "delete.go")

	beforePlan := snapshotTree(t, filepath.Join(repo.root, ".agentwiki"))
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
	if len(plan.Pages) != 3 || plan.AlreadyCurrent {
		t.Fatalf("plan pages = %#v, want every deterministic page", plan.Pages)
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
	if afterPlan := snapshotTree(t, filepath.Join(repo.root, ".agentwiki")); !treeEqual(beforePlan, afterPlan) {
		t.Fatal("update --plan changed AgentWiki artifacts")
	}

	stdout, _ = repo.mustRun("update", "--json")
	var result wiki.UpdateResult
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode update result: %v\n%s", err, stdout)
	}
	if result.AlreadyCurrent || len(result.EvaluatedPages) != 3 || len(result.ChangedPages) == 0 || !result.Verification.OK {
		t.Fatalf("update result = %#v", result)
	}
	if _, err := update.LoadSuccessfulState(filepath.Join(repo.root, ".agentwiki")); err != nil {
		t.Fatalf("load successful state: %v", err)
	}

	beforeNoop := snapshotTree(t, filepath.Join(repo.root, ".agentwiki"))
	stdout, _ = repo.mustRun("update", "--json")
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode no-op result: %v\n%s", err, stdout)
	}
	if !result.AlreadyCurrent || len(result.EvaluatedPages) != 0 || len(result.ChangedPages) != 0 {
		t.Fatalf("no-op result = %#v", result)
	}
	if afterNoop := snapshotTree(t, filepath.Join(repo.root, ".agentwiki")); !treeEqual(beforeNoop, afterNoop) {
		t.Fatal("no-impact update changed AgentWiki artifacts")
	}
}

func TestE2EHarnessFailuresAreRedactedAndNonDestructive(t *testing.T) {
	repo := newE2ERepo(t)
	repo.write(".gitignore", ".agentwiki/\n")
	repo.write("main.go", "package main\n\nfunc main() {}\n")
	repo.commit("initial fixture")
	repo.installFakeCodex()
	t.Setenv("PW_FAKE_CODEX_MODE", "initial")
	repo.mustRun("init", "--harness", "codex")
	repo.mustRun("generate")

	repo.write("main.go", "package main\n\nfunc main() {}\n\nfunc Changed() {}\n")
	beforeFailure := finalArtifacts(t, filepath.Join(repo.root, ".agentwiki"))

	t.Setenv("PW_FAKE_CODEX_MODE", "fail")
	_, stderr, code := repo.run("update")
	if code != 1 || !strings.Contains(stderr, "codex harness") {
		t.Fatalf("failed update code=%d stderr=%q", code, stderr)
	}
	if after := finalArtifacts(t, filepath.Join(repo.root, ".agentwiki")); !reflect.DeepEqual(beforeFailure, after) {
		t.Fatal("harness command failure changed final AgentWiki artifacts")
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
	if after := finalArtifacts(t, filepath.Join(repo.root, ".agentwiki")); !reflect.DeepEqual(beforeFailure, after) {
		t.Fatal("invalid harness citation changed final AgentWiki artifacts")
	}
	invalidResult := repo.latestRunResult()
	if strings.Contains(invalidResult, "Invented behavior") || strings.Contains(invalidResult, `"markdown": "# Architecture`) || !strings.Contains(invalidResult, "[redacted:") {
		t.Fatalf("invalid-citation run leaked markdown: %s", invalidResult)
	}
	if _, err := update.LoadSuccessfulState(filepath.Join(repo.root, ".agentwiki")); !os.IsNotExist(err) {
		t.Fatalf("successful state error = %v, want failures not to create it", err)
	}

	t.Setenv("PW_FAKE_CODEX_MODE", "success")
	stdout, _ := repo.mustRun("update")
	if !strings.Contains(stdout, "architecture.md") || !strings.Contains(stdout, "update: verified") {
		t.Fatalf("recovery stdout = %q", stdout)
	}
	if _, err := update.LoadSuccessfulState(filepath.Join(repo.root, ".agentwiki")); err != nil {
		t.Fatalf("load successful state after recovery: %v", err)
	}
	if page := repo.read(".agentwiki/wiki/architecture.md"); !strings.Contains(page, "main.go:1-5") {
		t.Fatalf("architecture after recovery = %q", page)
	}
}

const moduleA = "package a\n\nfunc One() {}\nfunc Two() {}\nfunc Three() {}\nfunc Four() {}\nfunc hidden() {}\n"
const moduleB = "package b\n\nfunc One() {}\nfunc Two() {}\nfunc Three() {}\nfunc Four() {}\nfunc Five() {}\nfunc Six() {}\n"

func moduleRepo(t *testing.T, withB bool) *e2eRepo {
	t.Helper()
	repo := newE2ERepo(t)
	repo.write(".gitignore", ".agentwiki/\n")
	repo.write("a/a.go", moduleA)
	if withB {
		repo.write("b/b.go", moduleB)
	}
	repo.commit("module fixture")
	repo.mustRun("init")
	repo.mustRun("generate", "--harness", "none")
	return repo
}

func TestE2EManagedModuleUpdateRefusesUnmanagedPages(t *testing.T) {
	for _, args := range [][]string{{"generate", "--no-scan"}, {"update"}} {
		for _, file := range []string{"modules/notes.md", "modules/b.md"} {
			t.Run(args[0]+"/"+file, func(t *testing.T) {
				repo := moduleRepo(t, false)
				repo.write(".agentwiki/wiki/"+file, "# A handwritten page\n")
				repo.write("b/b.go", moduleB)
				if args[0] == "generate" {
					repo.mustRun("scan")
				}
				baseDir := filepath.Join(repo.root, ".agentwiki")
				before := snapshotTree(t, baseDir)
				_, stderr, code := repo.run(args...)
				if code != 1 || !strings.Contains(stderr, "unmanaged") || !strings.Contains(stderr, file) {
					t.Errorf("Run(%v) code=%d stderr=%q, want named unmanaged page conflict", args, code, stderr)
				}
				if after := snapshotTree(t, baseDir); !treeEqual(before, after) {
					t.Error("module conflict changed AgentWiki artifacts")
				}
			})
		}
	}
}

func TestE2EModuleUpdateKeepsUnchangedDependencyCurrent(t *testing.T) {
	repo := moduleRepo(t, true)
	repo.write("a/a.go", moduleA+"\nfunc Added() {}\n")
	stdout, _ := repo.mustRun("update", "--json")
	var result wiki.UpdateResult
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(result.ChangedPages, "modules/a.md") || slices.Contains(result.EvaluatedPages, "modules/b.md") {
		t.Fatalf("update result = %+v, want a changed and b unevaluated", result)
	}
	stdout, _ = repo.mustRun("update", "--plan", "--json")
	var plan update.Plan
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
		t.Fatal(err)
	}
	if !plan.AlreadyCurrent || len(plan.Pages) != 0 {
		t.Fatalf("second plan = %+v, want already current", plan.Pages)
	}
}

func TestE2EModuleUpdateRecoveryPlansNewModuleAndProtectsConflicts(t *testing.T) {
	repo := moduleRepo(t, false)
	baseDir := filepath.Join(repo.root, ".agentwiki")
	if err := os.Remove(filepath.Join(baseDir, update.DependenciesFileName)); err != nil {
		t.Fatal(err)
	}
	repo.write("b/b.go", moduleB)
	stdout, _ := repo.mustRun("update", "--plan", "--json")
	var plan update.Plan
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
		t.Fatal(err)
	}
	if !planPageHasReason(plan, "modules/b.md", "missing_dependency_metadata", "modules/b.md") {
		t.Errorf("recovery plan = %+v, want new module b", plan.Pages)
	}
	repo.write(".agentwiki/wiki/modules/b.md", "# A handwritten page\n")
	before := snapshotTree(t, baseDir)
	_, stderr, code := repo.run("update")
	if code != 1 || !strings.Contains(stderr, "unmanaged") || !strings.Contains(stderr, "modules/b.md") {
		t.Errorf("Run(update) code=%d stderr=%q, want named unmanaged page conflict", code, stderr)
	}
	if after := snapshotTree(t, baseDir); !treeEqual(before, after) {
		t.Error("recovery conflict changed AgentWiki artifacts")
	}
	if err := os.Remove(filepath.Join(baseDir, "wiki", "modules", "b.md")); err != nil {
		t.Fatal(err)
	}
	repo.mustRun("update")
	repo.mustRun("verify", "--strict")
}

func TestE2EModuleUpdateReflectsRenderingConfig(t *testing.T) {
	for _, test := range []struct {
		name    string
		before  string
		after   string
		check   string
		present bool
		writes  []string
	}{
		{name: "threshold expansion", before: "  min_symbols: 5", after: "  min_symbols: 6", check: "modules/a.md", writes: []string{"index.md"}},
		{name: "unexported symbols", before: "  include_unexported: false", after: "  include_unexported: true", check: "Unexported symbols (1)", present: true, writes: []string{"modules/a.md"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := moduleRepo(t, true)
			const configPath = ".agentwiki/config.yaml"
			cfg := repo.read(configPath)
			if !strings.Contains(cfg, test.before) {
				t.Fatalf("fixture config lacks %q", test.before)
			}
			repo.write(configPath, strings.Replace(cfg, test.before, test.after, 1))
			stdout, _ := repo.mustRun("update", "--json")
			var result wiki.UpdateResult
			if err := json.Unmarshal([]byte(stdout), &result); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(result.ChangedPages, test.writes) {
				t.Fatalf("changed pages = %v, want %v", result.ChangedPages, test.writes)
			}
			page := ".agentwiki/wiki/index.md"
			if test.present {
				page = ".agentwiki/wiki/modules/a.md"
			}
			if got := strings.Contains(repo.read(page), test.check); got != test.present {
				t.Fatalf("%s contains %q = %t, want %t", page, test.check, got, test.present)
			}
			stdout, _ = repo.mustRun("update", "--plan")
			if !strings.Contains(stdout, "already current") {
				t.Fatalf("plan after config update = %q", stdout)
			}
			repo.mustRun("verify", "--strict")
		})
	}
}

func TestE2EModuleUpdateTracksAnImportIntoAFoldedDirectory(t *testing.T) {
	repo := newE2ERepo(t)
	repo.write(".gitignore", ".agentwiki/\n")
	repo.write("go.mod", "module example.com/wiki-fixture\n")
	repo.write("a/a.go", moduleA)
	repo.write("a/sub/sub.go", "package sub\n\nfunc One() {}\nfunc Two() {}\nfunc Three() {}\nfunc Four() {}\n")
	repo.write("b/b.go", strings.Replace(moduleB, "package b\n", `package b

import (
	_ "example.com/wiki-fixture/a"
	_ "example.com/wiki-fixture/a/sub"
)
`, 1))
	repo.commit("folded module fixture")
	repo.mustRun("init")
	const cfgPath = ".agentwiki/config.yaml"
	cfg := strings.Replace(repo.read(cfgPath), "  max_pages: 40", "  max_pages: 2", 1)
	repo.write(cfgPath, cfg)
	repo.mustRun("generate", "--harness", "none")
	const page = ".agentwiki/wiki/modules/b.md"
	const childImport = "example.com/wiki-fixture/a/sub"
	if content := repo.read(page); !strings.Contains(content, "[a](a.md)") || !strings.Contains(content, childImport) {
		t.Fatalf("initial b page should list an internal import of a and an external import of %s", childImport)
	}
	repo.write(cfgPath, strings.Replace(cfg, "  min_symbols: 5", "  min_symbols: 4", 1))
	stdout, _ := repo.mustRun("update", "--plan", "--json")
	var plan update.Plan
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
		t.Fatal(err)
	}
	if !planPageHasReason(plan, "modules/b.md", "import_edges_changed", "b") {
		t.Fatalf("plan pages = %+v, want b's import change", plan.Pages)
	}
	repo.mustRun("update")
	if content := repo.read(page); !strings.Contains(content, "[a](a.md)") || strings.Contains(content, childImport) {
		t.Fatalf("updated b page should list only the internal import of a")
	}
	repo.mustRun("verify", "--strict")
}

func TestE2EModuleIndexRefreshesAfterGitOnlyHeadChange(t *testing.T) {
	repo := moduleRepo(t, true)
	repo.git("commit", "--allow-empty", "-m", "advance source head")
	stdout, _ := repo.mustRun("update", "--plan", "--json")
	var plan update.Plan
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.BaseHead == "" || plan.CurrentHead == "" || plan.BaseHead == plan.CurrentHead || len(plan.ChangedFiles) != 0 {
		t.Fatalf("plan reports heads %q -> %q and changed files %v, want only a source head change", plan.BaseHead, plan.CurrentHead, plan.ChangedFiles)
	}
	if !planPageHasReason(plan, wiki.IndexPage, "index_input_hash_changed", "git") {
		t.Errorf("plan pages = %+v, want the wiki index to track Git", plan.Pages)
	}
	repo.mustRun("update")
	page := repo.read(".agentwiki/wiki/index.md")
	if !strings.Contains(page, "- Source head: `"+plan.CurrentHead+"`") {
		t.Errorf("wiki index footer does not show the new source head %s", plan.CurrentHead)
	}
	stdout, _ = repo.mustRun("update", "--plan")
	if !strings.Contains(stdout, "already current") {
		t.Fatalf("plan after updating source head = %q", stdout)
	}
}

func TestE2EModuleIndexRefreshesLegacySourceHeadFooter(t *testing.T) {
	repo := moduleRepo(t, true)
	baseDir := filepath.Join(repo.root, ".agentwiki")
	dependencies, err := update.LoadDependencies(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	const page = ".agentwiki/wiki/index.md"
	current := repo.read(page)
	for i := range dependencies.Pages {
		dependency := &dependencies.Pages[i]
		if dependency.Page != wiki.IndexPage {
			continue
		}
		// Reproduce an older update that advanced dependency metadata but
		// left the source head footer stale on disk.
		stale := strings.Replace(current, "- Source head: `"+dependency.SourceHead+"`", "- Source head: `obsolete`", 1)
		if stale == current {
			t.Fatal("expected initial source head footer")
		}
		repo.write(page, stale)
		dependency.Generator = "index/v1"
		dependency.IndexInputs = slices.DeleteFunc(dependency.IndexInputs, func(input string) bool { return input == "git" })
		dependency.OutputHash = update.HashBytes([]byte(stale))
	}
	if err := update.WriteDependencies(baseDir, dependencies); err != nil {
		t.Fatal(err)
	}
	repo.mustRun("update")
	if got := repo.read(page); got != current {
		t.Fatal("wiki index footer was not refreshed")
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
	matches, err := filepath.Glob(filepath.Join(repo.root, ".agentwiki", "runs", "*", "result.json"))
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
