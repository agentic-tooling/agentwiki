package repo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindRootFromAncestor(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".git"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := FindRootFrom(nested, os.Getwd)
	if err != nil {
		t.Fatal(err)
	}
	if got != root {
		t.Fatalf("FindRootFrom() = %q, want %q", got, root)
	}
}

func TestFindRootFromMissing(t *testing.T) {
	_, err := FindRootFrom(t.TempDir(), os.Getwd)
	if err != ErrNotFound {
		t.Fatalf("FindRootFrom() error = %v, want %v", err, ErrNotFound)
	}
}
