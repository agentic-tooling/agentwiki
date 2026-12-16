package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspace_Open_ResolvesSymlinkBeforeParentTraversal(t *testing.T) {
	for _, tt := range []struct {
		name     string
		relative bool
	}{
		{name: "absolute path includes symlink"},
		{name: "relative path with symlink in PWD", relative: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			base := t.TempDir()
			linkParent := filepath.Join(base, "link-parent")
			targetParent := filepath.Join(base, "target-parent")
			target := filepath.Join(targetParent, "child")
			for _, dir := range []string{filepath.Join(linkParent, ".git"), filepath.Join(targetParent, ".git"), target} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			link := filepath.Join(linkParent, "link")
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			docs := link + string(filepath.Separator) + ".."
			if tt.relative {
				t.Chdir(target)
				t.Setenv("PWD", link)
				docs = ".."
			}
			w, err := Open(docs)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := w.Close(); err != nil {
					t.Error(err)
				}
			})
			if err := w.Init(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(targetParent, catalogFile)); err != nil {
				t.Errorf("expected catalog in the symlink target's parent: %v", err)
			}
			if _, err := os.Stat(filepath.Join(linkParent, catalogFile)); !os.IsNotExist(err) {
				t.Errorf("unexpected catalog in the symlink's parent: %v", err)
			}
		})
	}
}

func TestWorkspace_Add_RejectsInvalidIDs(t *testing.T) {
	w := workspaceFixture(t)
	for _, id := range []string{"../escape", "a/b", "a\\b", "..", "", "UPPER", "two--hyphens", "nul", "com1", strings.Repeat("a", 65)} {
		t.Run(id, func(t *testing.T) {
			if err := w.Add(id); err == nil || !strings.Contains(err.Error(), "invalid project ID") {
				t.Fatalf("Add(%q) = %v, want invalid ID", id, err)
			}
		})
	}
	if _, err := w.root.Lstat(localDir); !os.IsNotExist(err) {
		t.Fatalf("invalid IDs wrote workspace state: %v", err)
	}
}

func TestWorkspace_Add_RejectsCaseInsensitiveCollision(t *testing.T) {
	w := workspaceFixture(t)
	if err := w.Init(); err != nil {
		t.Fatal(err)
	}
	if err := w.root.MkdirAll("projects/OPS", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := w.Add("ops"); err == nil || !strings.Contains(err.Error(), "conflicts with existing") {
		t.Fatalf("Add(ops) = %v, want portable path collision", err)
	}
	if _, err := w.root.Stat("projects/OPS/review.md"); !os.IsNotExist(err) {
		t.Fatalf("existing project was modified: %v", err)
	}
}

func TestWorkspace_RejectsSymlinkedLayout(t *testing.T) {
	for _, pathname := range []string{"projects", catalogFile, ".gitignore", localDir, "projects/invoicing/review.md"} {
		t.Run(pathname, func(t *testing.T) {
			w := workspaceFixture(t)
			const original = "original target\n"
			if pathname == "projects" || pathname == localDir {
				if err := w.root.Mkdir("target", 0o755); err != nil {
					t.Fatal(err)
				}
			} else if err := w.root.WriteFile("target", []byte(original), 0o644); err != nil {
				t.Fatal(err)
			}
			target := "target"
			if pathname == "projects/invoicing/review.md" {
				if err := w.root.MkdirAll("projects/invoicing", 0o755); err != nil {
					t.Fatal(err)
				}
				target = "../../target"
			}
			if err := w.root.Symlink(target, pathname); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			var err error
			if pathname == "projects/invoicing/review.md" {
				_, err = w.ReadReview("invoicing")
			} else {
				err = w.Init()
			}
			if err == nil || !strings.Contains(err.Error(), "without symlinks") {
				t.Fatalf("operation on %s = %v, want symlink refusal", pathname, err)
			}
			if pathname != "projects" && pathname != localDir {
				got, err := w.root.ReadFile("target")
				if err != nil || string(got) != original {
					t.Fatalf("symlink target changed: %q, %v", got, err)
				}
			}
		})
	}
}

func TestWorkspace_Add_RejectsMalformedCatalog(t *testing.T) {
	w := workspaceFixture(t)
	broken := "# Existing catalog\n\n" + catalogEnd + "\n"
	if err := w.root.WriteFile(catalogFile, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.Add("invoicing"); err == nil || !strings.Contains(err.Error(), "incomplete project catalog") {
		t.Fatalf("Add() = %v, want incomplete catalog rejection", err)
	}
	if _, err := w.root.Stat("projects/invoicing"); !os.IsNotExist(err) {
		t.Fatalf("invalid catalog created a project: %v", err)
	}
}

func TestWorkspace_Init_RespectsCatalogLock(t *testing.T) {
	w := workspaceFixture(t)
	if err := w.root.MkdirAll(lockDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := w.Init(); err == nil || !strings.Contains(err.Error(), "catalog is locked") {
		t.Fatalf("Init() = %v, want existing lock rejection", err)
	}
	if _, err := w.root.Stat(lockDir); err != nil {
		t.Fatalf("existing lock was removed: %v", err)
	}
}

func TestReplaceText_ConcurrentEdit_PreservesAuthoredBytes(t *testing.T) {
	w := workspaceFixture(t)
	if err := w.lock(); err != nil {
		t.Fatal(err)
	}
	if err := w.root.WriteFile(catalogFile, []byte("initial"), 0o644); err != nil {
		t.Fatal(err)
	}
	previous, err := readText(w.root, catalogFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.root.WriteFile(catalogFile, []byte("manual edit"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := replaceText(w.root, catalogFile, previous, "proposed update"); err == nil {
		t.Fatal("replaceText succeeded after a manual edit")
	}
	got, err := w.root.ReadFile(catalogFile)
	if err != nil || string(got) != "manual edit" {
		t.Fatalf("catalog = %q, %v, want manual edit", got, err)
	}
}

func workspaceFixture(t *testing.T) *Workspace {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})
	return w
}
