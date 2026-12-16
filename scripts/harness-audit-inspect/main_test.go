package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectCustomWikiLocationParsesCompactJSONAndRedactsSensitiveFields(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".agentwiki"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".agentwiki", "location"), []byte("pwdata\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(repo, "pwdata", "runs", "run-1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	record := `{"harness":"opencode","page":"architecture.md","section":"Data Flow","purpose":"repair","attempt":2,"exit_code":0,"validation":"failed","prompt_bytes":2013,"duration_ms":412,"stdout":"SECRET_STDOUT","stderr":"SECRET_STDERR","raw":"SECRET_RAW","markdown":"SECRET_MARKDOWN","error":"architecture.md cites \"lib/db.ts\" outside indexed line bounds 1-14","started_at":"2026-07-14T12:00:00Z"}`
	if err := os.WriteFile(filepath.Join(runDir, "result.json"), []byte(record), 0o644); err != nil {
		t.Fatal(err)
	}

	lines, err := inspect(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 {
		t.Fatalf("lines = %v, want one audit summary", lines)
	}
	line := lines[0]
	for _, want := range []string{
		`harness="opencode"`,
		`page="architecture.md"`,
		`purpose="repair"`,
		"attempt=2",
		`section="Data Flow"`,
		"prompt_bytes=2013",
		"duration_ms=412",
		"validation=failed",
		"failure=strict-validation",
		"error=[redacted]",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("summary = %q, want %q", line, want)
		}
	}
	for _, forbidden := range []string{"SECRET_STDOUT", "SECRET_STDERR", "SECRET_RAW", "SECRET_MARKDOWN", "lib/db.ts", "outside indexed line bounds"} {
		if strings.Contains(line, forbidden) {
			t.Fatalf("summary = %q, must not include %q", line, forbidden)
		}
	}
}

func TestFormatRecordRedactsErrorAndEscapesControlCharacters(t *testing.T) {
	line := formatRecord(runRecord{
		Harness:  "open\ncode",
		Page:     "architecture.md\rspoofed",
		Purpose:  "repair\tsecond",
		Attempt:  2,
		ExitCode: 0,
		Error:    "provider text\nSECRET\r\t\x1b[31m",
		Started:  "2026-07-14T12:00:00Z",
	})
	if strings.ContainsAny(line, "\n\r\t\x1b") {
		t.Fatalf("summary contains raw control characters: %q", line)
	}
	for _, forbidden := range []string{"provider text", "SECRET"} {
		if strings.Contains(line, forbidden) {
			t.Fatalf("summary = %q, must not include %q", line, forbidden)
		}
	}
	for _, want := range []string{`harness="open\ncode"`, `page="architecture.md\rspoofed"`, `purpose="repair\tsecond"`, "error=[redacted]"} {
		if !strings.Contains(line, want) {
			t.Fatalf("summary = %q, want %q", line, want)
		}
	}
}

func TestInspectRejectsMalformedJSONWithActionableError(t *testing.T) {
	repo := t.TempDir()
	runDir := filepath.Join(repo, ".agentwiki", "runs", "run-1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "result.json"), []byte(`{"harness":`), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := inspect(repo)
	if err == nil {
		t.Fatal("inspect succeeded with malformed JSON")
	}
	if !strings.Contains(err.Error(), "parse audit record") || !strings.Contains(err.Error(), "result.json") {
		t.Fatalf("error = %v, want actionable malformed-record diagnostic", err)
	}
}

func TestInspectReadsLegacyStateWhenItIsOnlyActiveState(t *testing.T) {
	repo := t.TempDir()
	runDir := filepath.Join(repo, ".personalwiki", "runs", "run-1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	record := `{"harness":"opencode","page":"architecture.md","purpose":"initial","attempt":1,"exit_code":0,"started_at":"2026-07-14T12:00:00Z"}`
	if err := os.WriteFile(filepath.Join(runDir, "result.json"), []byte(record), 0o644); err != nil {
		t.Fatal(err)
	}

	lines, err := inspect(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], `harness="opencode"`) {
		t.Fatalf("lines = %v, want legacy audit summary", lines)
	}
}

func TestInspectRejectsBothStateRoots(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".agentwiki"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".personalwiki"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := inspect(repo)
	if err == nil {
		t.Fatal("inspect accepted both state roots")
	}
	if !strings.Contains(err.Error(), ".agentwiki") || !strings.Contains(err.Error(), ".personalwiki") {
		t.Fatalf("error = %v, want both-root ambiguity", err)
	}
}

func TestInspectRejectsUnsafeWikiLocation(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".agentwiki"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".agentwiki", "location"), []byte("../outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := inspect(repo)
	if err == nil {
		t.Fatal("inspect accepted escaping wiki location")
	}
	if !strings.Contains(err.Error(), "invalid wiki location") || !strings.Contains(err.Error(), "escapes repository root") {
		t.Fatalf("error = %v, want unsafe location diagnostic", err)
	}
}

func TestInspectRejectsSymlinkedAgentWikiDirectory(t *testing.T) {
	repo := t.TempDir()
	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, "location"), []byte("pwdata\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(repo, ".agentwiki")); err != nil {
		t.Fatal(err)
	}

	_, err := inspect(repo)
	if err == nil || !strings.Contains(err.Error(), "must not contain symlinks") {
		t.Fatalf("inspect error = %v, want symlink rejection", err)
	}
}

func TestInspectRejectsSymlinkedCustomWikiPathComponent(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".agentwiki"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".agentwiki", "location"), []byte("linked/pwdata\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	if err := os.MkdirAll(filepath.Join(external, "pwdata", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(repo, "linked")); err != nil {
		t.Fatal(err)
	}

	_, err := inspect(repo)
	if err == nil || !strings.Contains(err.Error(), "must not contain symlinks") {
		t.Fatalf("inspect error = %v, want intermediate symlink rejection", err)
	}
}
