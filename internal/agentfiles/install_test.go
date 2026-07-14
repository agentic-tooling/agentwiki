package agentfiles

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
)

func TestInstallCreatesTargetsAndIsIdempotent(t *testing.T) {
	root := t.TempDir()
	result, err := Install(context.Background(), Options{Root: root, Config: config.Default(), Target: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 2 || !result.Files[0].Changed || !result.Files[1].Changed {
		t.Fatalf("result = %#v, want two changed targets", result)
	}
	for _, file := range []string{"AGENTS.md", "CLAUDE.md"} {
		content, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), startMarker) || !strings.Contains(string(content), ".agentwiki/wiki/quickstart.md") || !strings.Contains(string(content), "agentwiki verify --strict") {
			t.Fatalf("%s = %q, want managed wiki-first block", file, content)
		}
	}

	knownTime := time.Date(2026, 7, 11, 12, 0, 0, 0, time.UTC)
	agentsPath := filepath.Join(root, "AGENTS.md")
	if err := os.Chtimes(agentsPath, knownTime, knownTime); err != nil {
		t.Fatal(err)
	}
	result, err = Install(context.Background(), Options{Root: root, Config: config.Default(), Target: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || result.Files[0].Changed {
		t.Fatalf("second result = %#v, want unchanged", result)
	}
	info, err := os.Stat(agentsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(knownTime) {
		t.Fatalf("mtime = %v, want unchanged %v", info.ModTime(), knownTime)
	}
}

func TestInstallPreservesContentAndReplacesManagedBlock(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "AGENTS.md")
	original := "# Existing\n\nKeep this.\n\n" + startMarker + "\nold block\n" + endMarker + "\n\nAfter.\n"
	if err := os.WriteFile(file, []byte(original), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(context.Background(), Options{Root: root, Config: config.Default(), Target: "opencode"}); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got := string(content)
	if !strings.HasPrefix(got, "# Existing\n\nKeep this.\n\n") || !strings.HasSuffix(got, "\nAfter.\n") || strings.Contains(got, "old block") {
		t.Fatalf("updated file did not preserve surrounding content:\n%s", got)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %o, want 640", info.Mode().Perm())
	}
}

func TestInstallDuplicateBlocksRequireForce(t *testing.T) {
	block := managedBlock(".agentwiki", false)
	content := "before\n" + block + "between\n" + block + "after\n"
	if _, err := renderFile(content, block, false); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("err = %v, want duplicate block error", err)
	}
	updated, err := renderFile(content, block, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(updated, startMarker) != 1 || !strings.Contains(updated, "before\n") || !strings.Contains(updated, "between\n") || !strings.Contains(updated, "after\n") {
		t.Fatalf("forced update = %q, want one block and preserved unrelated content", updated)
	}
}

func TestInstallRejectsMalformedMarkers(t *testing.T) {
	block := managedBlock(".agentwiki", false)
	tests := []string{
		startMarker + "\nmissing end\n",
		endMarker + "\n",
		startMarker + " inline\n" + endMarker + "\n",
		startMarker + "\n" + startMarker + "\n" + endMarker + "\n" + endMarker + "\n",
	}
	for _, content := range tests {
		if _, err := renderFile(content, block, true); err == nil {
			t.Fatalf("renderFile(%q) accepted malformed markers", content)
		}
	}
}

func TestInstallMigratesLegacyManagedBlockAndIsIdempotent(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "AGENTS.md")
	legacy := "# Existing\n\n" + legacyStartMarker + "\n## PersonalWiki\nold block\n" + legacyEndMarker + "\n"
	if err := os.WriteFile(file, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Install(context.Background(), Options{Root: root, Config: config.Default(), Target: "codex"}); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(first), legacyStartMarker) || strings.Contains(string(first), legacyEndMarker) ||
		!strings.Contains(string(first), startMarker) || !strings.Contains(string(first), "## AgentWiki") {
		t.Fatalf("migrated content = %q, want only AgentWiki markers", first)
	}

	if _, err := Install(context.Background(), Options{Root: root, Config: config.Default(), Target: "codex"}); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(second) != string(first) {
		t.Fatalf("second install changed migrated block:\nfirst=%q\nsecond=%q", first, second)
	}
}

func TestInstallAddsArchitectureGuidanceWhenAvailable(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".agentwiki", "wiki"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".agentwiki", "wiki", "architecture.md"), []byte("# Architecture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(context.Background(), Options{Root: root, Config: config.Default(), Target: "codex"}); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), ".agentwiki/wiki/architecture.md") {
		t.Fatalf("AGENTS.md = %q, want architecture guidance", content)
	}
}

func TestInstallRejectsSymlinkAndDisabledConfig(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "outside.md")
	if err := os.WriteFile(target, []byte("outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "AGENTS.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := Install(context.Background(), Options{Root: root, Config: config.Default(), Target: "codex"}); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("err = %v, want symlink refusal", err)
	}
	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "outside\n" {
		t.Fatalf("symlink target changed: %q", content)
	}

	cfg := config.Default()
	cfg.NoAgentFiles = true
	if _, err := Install(context.Background(), Options{Root: t.TempDir(), Config: cfg, Target: "claude"}); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("err = %v, want no_agent_files refusal", err)
	}
}

func TestInstallAllPreflightsTargetsBeforeWriting(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "outside.md")
	if err := os.WriteFile(target, []byte("outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "CLAUDE.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := Install(context.Background(), Options{Root: root, Config: config.Default(), Target: "all"}); err == nil {
		t.Fatal("Install(all) succeeded with symlink target")
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("AGENTS.md stat error = %v, want no partial installation", err)
	}
}

func TestRestoreFilesRestoresExistingAndRemovesCreated(t *testing.T) {
	root := t.TempDir()
	existing := filepath.Join(root, "AGENTS.md")
	created := filepath.Join(root, "CLAUDE.md")
	if err := os.WriteFile(existing, []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(created, []byte("created\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	states := []fileState{
		{path: existing, exists: true, content: []byte("original\n"), mode: 0o640},
		{path: created},
	}
	if err := restoreFiles(states); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(existing)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "original\n" {
		t.Fatalf("restored content = %q, want original", content)
	}
	info, err := os.Stat(existing)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("restored mode = %o, want 640", info.Mode().Perm())
	}
	if _, err := os.Stat(created); !os.IsNotExist(err) {
		t.Fatalf("created file stat error = %v, want removed", err)
	}
}

func TestInstallValidatesScopeTargetAndWikiDir(t *testing.T) {
	tests := []Options{
		{Root: t.TempDir(), Config: config.Default(), Target: "unknown"},
		{Root: t.TempDir(), Config: config.Default(), Target: "all", Scope: "user"},
	}
	unsafe := config.Default()
	unsafe.WikiDir = "../outside"
	tests = append(tests, Options{Root: t.TempDir(), Config: unsafe, Target: "all"})
	tests = append(tests, Options{Root: "relative", Config: config.Default(), Target: "all"})
	for _, opts := range tests {
		if _, err := Install(context.Background(), opts); err == nil {
			t.Fatalf("Install(%#v) succeeded, want validation error", opts)
		}
	}
}
