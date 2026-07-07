package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRequiresCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := Run(context.Background(), nil, &stdout, &stderr)

	if code != 2 {
		t.Fatalf("Run() code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "personalwiki init") {
		t.Fatalf("stderr = %q, want usage", stderr.String())
	}
}

func TestInitWritesConfigAndDirs(t *testing.T) {
	dir := t.TempDir()
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldwd); err != nil {
			t.Fatalf("restore wd: %v", err)
		}
	})
	if err := os.WriteFile(filepath.Join(dir, ".git"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"init"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run(init) code = %d, stderr = %q", code, stderr.String())
	}
	for _, path := range []string{
		".personalwiki/config.yaml",
		".personalwiki/index",
		".personalwiki/wiki",
		".personalwiki/runs",
	} {
		if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
			t.Fatalf("expected %s: %v", path, err)
		}
	}
	if !strings.Contains(stdout.String(), "next: personalwiki scan") {
		t.Fatalf("stdout = %q, want next command", stdout.String())
	}
}

func TestCommandStubsParseFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "scan", args: []string{"scan", "--json", "--changed-only", "--language", "go"}, want: `"command":"scan"`},
		{name: "generate", args: []string{"generate", "--harness", "none", "--dry-run", "--no-scan"}, want: "generate: stub harness=none"},
		{name: "verify", args: []string{"verify", "--json", "--strict"}, want: `"command":"verify"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run(context.Background(), tt.args, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("Run(%v) code = %d, stderr = %q", tt.args, code, stderr.String())
			}
			if !strings.Contains(stdout.String(), tt.want) {
				t.Fatalf("stdout = %q, want %q", stdout.String(), tt.want)
			}
		})
	}
}
