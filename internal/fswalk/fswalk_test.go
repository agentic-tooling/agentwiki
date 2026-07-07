package fswalk

import "testing"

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
