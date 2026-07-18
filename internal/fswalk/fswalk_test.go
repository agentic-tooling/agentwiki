package fswalk

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/index"
)

const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// TestWalkCountsLines verifies FileRecord.Lines is computed in the same
// streaming pass as the hash and follows 1-based inclusive citation semantics:
// trailing-newline and no-trailing-newline files count the same, an empty file
// is 0, and a secret-like file is never opened and carries Lines == 0.
func TestWalkCountsLines(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("trailing.go", "package a\nfunc F() {}\n")
	write("notrailing.go", "package a\nfunc F() {}")
	write("oneline.go", "x")
	write("empty.go", "")
	write(".gitkeep", "")
	write("empty.txt", "")
	write(".env", "TOKEN=abc\nAPI=def\n")

	secretOpened := false
	openFile := func(path string) (*os.File, error) {
		if filepath.Base(path) == ".env" {
			secretOpened = true
		}
		return os.Open(path)
	}

	result, err := Walk(Options{Root: root, Config: config.Default(), OpenFile: openFile})
	if err != nil {
		t.Fatal(err)
	}
	if secretOpened {
		t.Fatal("Walk opened a secret-like file")
	}

	byPath := map[string]index.FileRecord{}
	for _, file := range result.Files {
		byPath[file.Path] = file
	}
	for name, want := range map[string]int{
		"trailing.go":   2,
		"notrailing.go": 2,
		"oneline.go":    1,
		"empty.go":      0,
		".gitkeep":      0,
		"empty.txt":     0,
	} {
		if got := byPath[name].Lines; got != want {
			t.Fatalf("%s Lines = %d, want %d", name, got, want)
		}
	}
	for _, name := range []string{"empty.go", ".gitkeep", "empty.txt"} {
		if got := byPath[name].Hash; got != emptySHA256 {
			t.Fatalf("%s Hash = %q, want empty SHA-256", name, got)
		}
		if !index.KnownEmptyFile(byPath[name]) {
			t.Fatalf("%s record = %#v, want known-empty file", name, byPath[name])
		}
	}
	if gitkeep := byPath[".gitkeep"]; gitkeep.Kind != index.FileKindSource || gitkeep.Language != "" {
		t.Fatalf(".gitkeep record = %#v, want source kind with no language", gitkeep)
	}
	if txt := byPath["empty.txt"]; txt.Kind != index.FileKindDocs || txt.Language != "" {
		t.Fatalf("empty.txt record = %#v, want docs kind with no language", txt)
	}

	env := byPath[".env"]
	if env.Lines != 0 || env.Hash != "" || index.KnownEmptyFile(env) || !env.SecretLike || env.Kind != index.FileKindSecretLike {
		t.Fatalf(".env record = %#v, want Lines=0, empty hash, secret_like", env)
	}
}

func TestWalkExcludesNewAndLegacyStateRoots(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"main.go", ".agentwiki/index/files.jsonl", ".personalwiki/index/files.jsonl"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte("content\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	result, err := Walk(Options{Root: root, Config: config.Default()})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || result.Files[0].Path != "main.go" {
		t.Fatalf("indexed files = %#v, want only main.go", result.Files)
	}
}

func TestMatchGlob(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		path    string
		want    bool
	}{
		// bare ** and **/* match everything, at any depth.
		{"doublestar matches top-level", "**", "main.go", true},
		{"doublestar matches nested", "**", "a/b/c.go", true},
		{"doublestar-slash-star matches top-level", "**/*", "main.go", true},
		{"doublestar-slash-star matches nested", "**/*", "a/b/c.go", true},

		// interior ** spans multiple segments.
		{"interior doublestar deep match", "src/**/*.go", "src/a/b/x.go", true},
		{"interior doublestar shallow match", "src/**/*.go", "src/x.go", true},
		{"interior doublestar zero segments", "src/**/*.go", "src/x.go", true},
		{"interior doublestar wrong root", "src/**/*.go", "other/x.go", false},
		{"interior doublestar wrong ext", "src/**/*.go", "src/a/b/x.ts", false},

		// leading ** before an extension pattern, nested depth.
		{"leading doublestar test.js nested", "**/*.test.js", "a/b/x.test.js", true},
		{"leading doublestar test.js top", "**/*.test.js", "x.test.js", true},
		{"leading doublestar test.js non-match", "**/*.test.js", "a/b/x.js", false},

		// trailing dir/** matches the dir itself and everything beneath it.
		{"trailing doublestar matches dir", "dir/**", "dir", true},
		{"trailing doublestar matches child", "dir/**", "dir/x", true},
		{"trailing doublestar matches deep child", "dir/**", "dir/a/b/x", true},
		{"trailing doublestar non-match sibling", "dir/**", "other/x", false},
		{"trailing doublestar non-match prefix", "dir/**", "directory/x", false},

		// slash-free patterns match against the basename at any depth.
		{"basename md top-level", "*.md", "readme.md", true},
		{"basename md nested", "*.md", "docs/guide.md", true},
		{"basename md non-match", "*.md", "docs/guide.txt", false},
		{"basename literal nested dir", "node_modules", "a/node_modules", true},

		// single-segment * must not cross a slash.
		{"single star no cross slash", "src/*.go", "src/a/x.go", false},
		{"single star same segment", "src/*.go", "src/x.go", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := matchGlob(tc.pattern, tc.path); got != tc.want {
				t.Fatalf("matchGlob(%q, %q) = %v, want %v", tc.pattern, tc.path, got, tc.want)
			}
		})
	}
}
