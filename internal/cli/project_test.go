package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProjectWorkspace_TwoProjects_DocumentationClone(t *testing.T) {
	parent := t.TempDir()
	poison := filepath.Join(parent, "caller.git")
	t.Setenv("GIT_DIR", poison)
	t.Setenv("GIT_WORK_TREE", filepath.Join(parent, "caller"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(poison, "index"))
	docs := filepath.Join(parent, "docs")
	ledger := filepath.Join(parent, "ledger")
	const index = "original local source index\n"
	writeProjectFixture(t, ledger, ".agentwiki/index/files.jsonl", index)
	writeProjectFixture(t, ledger, "ledger.go", "package ledger\n")
	writeProjectFixture(t, docs, "README.md", "# Handwritten catalog\r\n\r\nKeep this introduction.\r\n")
	writeProjectFixture(t, docs, ".gitignore", "# Existing ignore rules\r\n*.user\r\n")
	projectFixtureGit(t, docs, "init", "-q")
	projectFixtureGit(t, ledger, "init", "-q")
	projectFixtureGit(t, ledger, "add", "ledger.go")
	projectFixtureGit(t, ledger, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "Ledger fixture")
	revision := strings.TrimSpace(projectFixtureGit(t, ledger, "rev-parse", "HEAD"))

	runProjectFixture(t, docs, "init")
	runProjectFixture(t, docs, "add", "invoicing")
	const review = "# Invoicing\n\nReviewed billing process.\n"
	approved := map[string]string{
		"projects/invoicing/review.md":           review,
		"projects/invoicing/context.md":          "## Deployment\n\nOwner verified the rollout.\n",
		"projects/invoicing/diagrams/ledger.mmd": "flowchart LR\n    api --> ledger\n",
		"projects/invoicing/project.yaml":        "version: 1\nproject: Invoicing\nrepositories:\n  - id: ledger\n    revision_url: https://example.invalid/ledger/tree/" + revision + "\n    role: Records invoices\n",
	}
	for path, content := range approved {
		writeProjectFixture(t, docs, path, content)
	}
	invoicingCatalog := strings.ReplaceAll(readProjectFixture(t, docs, "README.md"), "[invoicing]", "[Billing review]")
	writeProjectFixture(t, docs, "README.md", invoicingCatalog)
	writeProjectFixture(t, docs, ".agentwiki-local/invoicing/bindings.yaml", "repositories:\n  ledger: ../../../ledger\n  api: ../../../missing-api\n")
	writeProjectFixture(t, docs, ".agentwiki-local/invoicing/drafts/run-1/private.md", "private draft\n")
	writeProjectFixture(t, docs, ".agentwiki/index/files.jsonl", "private index\n")

	runProjectFixture(t, docs, "add", "statements")
	writeProjectFixture(t, docs, "projects/statements/project.yaml", "version: 1\nproject: Statements\nrepositories:\n  - id: ledger\n    revision_url: https://example.invalid/ledger/tree/"+revision+"\n    role: Reads invoice totals\n")
	writeProjectFixture(t, docs, ".agentwiki-local/statements/bindings.yaml", "repositories:\n  ledger: ../../../ledger\n")
	if out := runProjectFixture(t, docs, "show", "statements"); !strings.HasPrefix(out, "# statements\n") {
		t.Fatalf("selected review = %q", out)
	}
	if out := runProjectFixture(t, docs, "show", "invoicing"); out != review {
		t.Fatalf("approved review = %q, want %q", out, review)
	}
	catalog := strings.Replace(invoicingCatalog, "<!-- agentwiki:projects:end -->", "- [statements](projects/statements/review.md)\r\n<!-- agentwiki:projects:end -->", 1)
	runProjectFixture(t, docs, "init")
	if got := readProjectFixture(t, docs, "README.md"); got != catalog {
		t.Fatalf("catalog = %q, want %q", got, catalog)
	}
	ignore := readProjectFixture(t, docs, ".gitignore")
	if !strings.HasPrefix(ignore, "# Existing ignore rules\r\n*.user\r\n") || strings.Count(ignore, "/.agentwiki-local/") != 1 {
		t.Fatalf("unexpected .gitignore after reinitialization: %q", ignore)
	}
	if got := readProjectFixture(t, ledger, ".agentwiki/index/files.jsonl"); got != index {
		t.Fatalf("source index = %q, want %q", got, index)
	}

	projectFixtureGit(t, docs, "add", ".")
	projectFixtureGit(t, docs, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "Approved review baseline")
	clone := filepath.Join(t.TempDir(), "documentation-only")
	projectFixtureGit(t, parent, "clone", "-q", docs, clone)
	if got := readProjectFixture(t, clone, "README.md"); got != catalog {
		t.Fatalf("cloned catalog = %q, want %q", got, catalog)
	}
	for path, want := range approved {
		if got := readProjectFixture(t, clone, path); got != want {
			t.Errorf("cloned %s = %q, want %q", path, got, want)
		}
	}
	for _, path := range []string{".agentwiki-local", ".agentwiki", "ledger"} {
		if _, err := os.Lstat(filepath.Join(clone, path)); !os.IsNotExist(err) {
			t.Errorf("cloned %s: want absent, got %v", path, err)
		}
	}
	if got := runProjectFixture(t, clone, "show", "invoicing"); got != review {
		t.Fatalf("docs-only review = %q, want %q", got, review)
	}
	if _, err := os.Lstat(poison); !os.IsNotExist(err) {
		t.Errorf("fixture touched inherited Git directory: %v", err)
	}
}

func TestProjectFixtureGitEnv_RemovesInheritedGitVariables(t *testing.T) {
	inherited := []string{
		"PATH=preserve=this",
		"GIT_DIR=elsewhere",
		"gIt_WoRk_TrEe=elsewhere",
		"GIT_INDEX_FILE=index",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_GLOBAL=unsafe",
		"EDITOR=keep",
	}
	want := []string{"PATH=preserve=this", "EDITOR=keep", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	if got := projectFixtureGitEnv(inherited); !slices.Equal(got, want) {
		t.Fatalf("fixture Git environment = %q, want %q", got, want)
	}
}

func runProjectFixture(t *testing.T, docs, command string, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	args = append([]string{"project", command, "--docs", docs}, args...)
	if code := Run(context.Background(), args, &stdout, &stderr); code != 0 {
		t.Fatalf("agentwiki %v exited %d: %s", args, code, stderr.String())
	}
	return stdout.String()
}

func writeProjectFixture(t *testing.T, dir, path, data string) {
	t.Helper()
	name := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readProjectFixture(t *testing.T, dir, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func projectFixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = projectFixtureGitEnv(os.Environ())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func projectFixtureGitEnv(inherited []string) []string {
	filtered := make([]string, 0, len(inherited)+2)
	for _, variable := range inherited {
		name, _, _ := strings.Cut(variable, "=")
		if !strings.HasPrefix(strings.ToUpper(name), "GIT_") {
			filtered = append(filtered, variable)
		}
	}
	return append(filtered, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
}
