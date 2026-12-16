package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadLinkStylesAndValidateGitHubURL(t *testing.T) {
	for _, test := range []struct {
		style, repository string
		valid             bool
	}{
		{"none", "", true},
		{"relative", "", true},
		{"obsidian", "", true},
		{"github", "https://git.example/team/repo/", true},
		{"unknown", "", false},
		{"github", "", false},
		{"github", "javascript:alert(1)", false},
		{"github", "https://account:password@git.example/team/repo", false},
		{"github", "https://git.example/team/repo?token=value", false},
		{"github", "https://git.example/team/repo#anchor", false},
		{"github", "https://git.example/team/%2e%2e/repo", false},
		{"github", "https://git.example/team/repo%2Fother", false},
	} {
		t.Run(test.style+"/"+test.repository, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "config.yaml")
			content := "links:\n  style: " + quoteYAMLString(test.style) + "\n  repo_url: " + quoteYAMLString(test.repository) + "\n"
			if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(file)
			if (err == nil) != test.valid {
				t.Fatalf("Load error = %v, want valid=%t", err, test.valid)
			}
			if test.valid && cfg.Links.Style != test.style {
				t.Fatalf("style = %q, want %q", cfg.Links.Style, test.style)
			}
		})
	}
}
