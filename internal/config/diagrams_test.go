package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiagramsConfigDefaultsValidationAndRoundTrip(t *testing.T) {
	for _, test := range []struct {
		name, yaml string
		want       Diagrams
		valid      bool
	}{
		{name: "legacy", yaml: "wiki_dir: .agentwiki\n", want: Diagrams{Enabled: true, MaxNodes: 30}, valid: true},
		{name: "disabled", yaml: "diagrams:\n  enabled: false\n  max_nodes: 12\n", want: Diagrams{Enabled: false, MaxNodes: 12}, valid: true},
		{name: "zero cap", yaml: "diagrams:\n  max_nodes: 0\n"},
		{name: "invalid flag", yaml: "diagrams:\n  enabled: bogus\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(file, []byte(test.yaml), 0o644); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(file)
			if (err == nil) != test.valid {
				t.Fatalf("Load() error = %v, want valid=%t", err, test.valid)
			}
			if !test.valid {
				return
			}
			if got := cfg.ResolvedDiagrams(); got != test.want {
				t.Fatalf("settings = %+v, want %+v", got, test.want)
			}
			if err := Write(file, cfg); err != nil {
				t.Fatal(err)
			}
			cfg, err = Load(file)
			if err != nil || cfg.ResolvedDiagrams() != test.want {
				t.Fatalf("round-tripped settings = %+v, err=%v", cfg.ResolvedDiagrams(), err)
			}
		})
	}
}
