package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/index"
)

func TestBindings_ResolveRelativeToDocumentationWorkspace(t *testing.T) {
	base := t.TempDir()
	docs := filepath.Join(base, "workspace", "docs")
	project := filepath.Join(docs, localDir, "invoices")
	for _, dir := range []string{filepath.Join(docs, ".git"), project} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	absolute := filepath.Join(base, "worker")
	input := "repositories:\n  api: ../../../api\n  worker: " + filepath.ToSlash(absolute) + "\n"
	if err := os.WriteFile(filepath.Join(project, "bindings.yaml"), []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	physicalParent, err := filepath.EvalSymlinks(filepath.Dir(docs))
	if err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{Repositories: []Repository{{ID: "api"}, {ID: "worker"}}}
	assertBindings := func(t *testing.T, w *Workspace) {
		t.Helper()
		defer func() {
			if err := w.Close(); err != nil {
				t.Error(err)
			}
		}()
		bindings, err := w.bindings("invoices", manifest)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(physicalParent, "api"); bindings["api"] != want {
			t.Errorf("relative binding = %q, want %q", bindings["api"], want)
		}
		if want := filepath.ToSlash(absolute); bindings["worker"] != want {
			t.Errorf("absolute binding = %q, want %q", bindings["worker"], want)
		}
	}
	t.Run("relative open survives working directory change", func(t *testing.T) {
		t.Chdir(base)
		w, err := Open(filepath.Join("workspace", "docs"))
		if err != nil {
			t.Fatal(err)
		}
		t.Chdir(t.TempDir())
		assertBindings(t, w)
	})
	t.Run("workspace symlink resolves from its target", func(t *testing.T) {
		alias := filepath.Join(base, "linked-docs")
		if err := os.Symlink(docs, alias); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		w, err := Open(alias)
		if err != nil {
			t.Fatal(err)
		}
		assertBindings(t, w)
	})
}

func TestCheckScanErrors_GitDiscoveryCannotVerifyIncompleteEvidence(t *testing.T) {
	failures := []index.IndexError{{Stage: "git", Detail: "sensitive local Git diagnostic"}}
	if err := checkScanErrors(failures, nil); err == nil || !strings.Contains(err.Error(), "Git discovery failed") || strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("checkScanErrors() = %v, want redacted Git discovery failure", err)
	}
}
