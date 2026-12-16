package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestReadCommand_IsolatedCheckoutDisablesOptionalLocks(t *testing.T) {
	t.Setenv("GIT_OPTIONAL_LOCKS", "1")
	t.Setenv("GIT_DIR", "unrelated-fixture")
	cmd := readCommand(WithIsolatedEnvironment(context.Background()), t.TempDir(), "status")
	if !slices.Contains(cmd.Env, "GIT_OPTIONAL_LOCKS=0") || slices.Contains(cmd.Env, "GIT_OPTIONAL_LOCKS=1") || slices.Contains(cmd.Env, "GIT_DIR=unrelated-fixture") {
		t.Fatal("isolated source commands did not disable optional locks or retained an inherited Git override")
	}
}

func TestCollectExcludesCustomLocationStatePointer(t *testing.T) {
	root := t.TempDir()
	runGitCommand(t, root, "init")
	runGitCommand(t, root, "config", "user.email", "agentwiki-test@example.invalid")
	runGitCommand(t, root, "config", "user.name", "AgentWiki Test")
	writeFile(t, root, "README.md", "# fixture\n")
	runGitCommand(t, root, "add", "README.md")
	runGitCommand(t, root, "commit", "-m", "fixture")

	writeFile(t, root, ".agentwiki/location", "pwdata\n")
	writeFile(t, root, "pwdata/config.yaml", "wiki_dir: \"pwdata\"\n")

	evidence, err := Collect(context.Background(), root, "pwdata")
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Dirty {
		t.Fatalf("Dirty = true with only AgentWiki state changes; Changed = %#v", evidence.Changed)
	}
	if len(evidence.Changed) != 0 {
		t.Fatalf("Changed = %#v, want no source drift", evidence.Changed)
	}
}

func runGitCommand(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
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
