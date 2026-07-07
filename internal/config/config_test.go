package config

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestWriteAndLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg := Default()
	cfg.Harness = "codex"
	cfg.NoAgentFiles = true
	cfg.Include = []string{"cmd/**", "internal/**"}
	cfg.Exclude = []string{".git/**", ".personalwiki/**", "vendor/**"}

	if err := Write(path, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("Load() = %#v, want %#v", got, cfg)
	}
}

func TestInitDoesNotOverwriteWithoutForce(t *testing.T) {
	root := t.TempDir()
	cfg := Default()
	if err := Init(t.Context(), root, cfg, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := Init(t.Context(), root, cfg, InitOptions{}); err == nil {
		t.Fatal("second Init() succeeded without force, want error")
	}
	if err := Init(t.Context(), root, cfg, InitOptions{Force: true}); err != nil {
		t.Fatalf("Init(force) = %v, want nil", err)
	}
}
