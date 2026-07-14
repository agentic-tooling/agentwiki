package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHarnessTroubleshootInspectModeRedactsAuditData(t *testing.T) {
	script := "./harness-troubleshoot.sh"
	if out, err := exec.Command("sh", "-n", script).CombinedOutput(); err != nil {
		t.Fatalf("shell syntax failed: %v\n%s", err, out)
	}
	scriptContent, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(scriptContent), "mktemp -d") || strings.Contains(string(scriptContent), "personalwiki-harness-smoke.$$") {
		t.Fatalf("script must use mktemp -d without predictable PID temp paths:\n%s", scriptContent)
	}

	repo := t.TempDir()
	runDir := filepath.Join(repo, ".personalwiki", "runs", "20260714T120000.000000000Z-architecture-md-repair-attempt-02")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "prompt.md"), []byte("SECRET_PROMPT_CONTENT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result := `{
  "harness": "opencode",
  "page": "architecture.md",
  "purpose": "repair",
  "attempt": 2,
  "index_dir": ".personalwiki/index",
  "exit_code": 0,
  "stdout": "[redacted: raw harness output is not persisted]",
  "stderr": "[redacted: raw harness output is not persisted]",
  "raw": "[redacted: raw harness output is not persisted]",
  "markdown": "[redacted: raw harness output is not persisted]",
  "error": "architecture.md cites lib/db.ts:18-58 outside indexed line bounds 1-14",
  "started_at": "2026-07-14T12:00:00Z"
}
`
	if err := os.WriteFile(filepath.Join(runDir, "result.json"), []byte(result), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", script, "inspect", "--repo", repo)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("inspect failed: %v\n%s", err, out)
	}
	output := string(out)
	for _, want := range []string{
		`harness="opencode"`,
		`page="architecture.md"`,
		`purpose="repair"`,
		"attempt=2",
		"exit=0",
		"validation=failed",
		"failure=strict-validation",
		"error=[redacted]",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("inspect output = %q, want %q", output, want)
		}
	}
	for _, forbidden := range []string{
		"SECRET_PROMPT_CONTENT",
		"[redacted: raw harness output is not persisted]",
		"lib/db.ts",
		"outside indexed line bounds",
	} {
		if strings.Contains(output, forbidden) {
			t.Fatalf("inspect output = %q, must not include %q", output, forbidden)
		}
	}
}

func TestHarnessTroubleshootLiveReportsAuditsOnFailureAndReturnsOriginalStatus(t *testing.T) {
	script := "./harness-troubleshoot.sh"
	tempRecord := filepath.Join(t.TempDir(), "live-temp-path.txt")
	fake := filepath.Join(t.TempDir(), "personalwiki-fake")
	fakeScript := `#!/bin/sh
case "$1" in
  init)
    mkdir -p .personalwiki/runs
    exit 0
    ;;
  generate)
    pwd > "$PW_FAKE_LIVE_TMP_RECORD"
    mkdir -p .personalwiki/runs/20260714T120000.000000000Z-architecture-md-initial-attempt-01
    cat > .personalwiki/runs/20260714T120000.000000000Z-architecture-md-initial-attempt-01/result.json <<'JSON'
{"harness":"opencode","page":"architecture.md","purpose":"initial","attempt":1,"exit_code":7,"stdout":"SECRET_STDOUT","stderr":"SECRET_STDERR","raw":"SECRET_RAW","markdown":"SECRET_MARKDOWN","error":"provider failed","started_at":"2026-07-14T12:00:00Z"}
JSON
    exit 7
    ;;
  verify)
    exit 0
    ;;
esac
exit 2
`
	if err := os.WriteFile(fake, []byte(fakeScript), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", script, "live", "--harness", "opencode", "--yes")
	cmd.Env = append(os.Environ(), "PERSONALWIKI_BIN="+fake, "PW_FAKE_LIVE_TMP_RECORD="+tempRecord)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("live succeeded, want fake generate failure\n%s", out)
	}
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("err = %T %v, want ExitError", err, err)
	}
	if got := exitErr.ExitCode(); got != 7 {
		t.Fatalf("exit code = %d, want original generate status 7\n%s", got, out)
	}
	output := string(out)
	for _, want := range []string{
		"live smoke failed during personalwiki generate with status 7",
		`harness="opencode"`,
		`purpose="initial"`,
		"attempt=1",
		"exit=7",
		"validation=not-run",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("live output = %q, want %q", output, want)
		}
	}
	for _, forbidden := range []string{"SECRET_STDOUT", "SECRET_STDERR", "SECRET_RAW", "SECRET_MARKDOWN"} {
		if strings.Contains(output, forbidden) {
			t.Fatalf("live output = %q, must not include %q", output, forbidden)
		}
	}
	tempPathBytes, err := os.ReadFile(tempRecord)
	if err != nil {
		t.Fatal(err)
	}
	tempPath := strings.TrimSpace(string(tempPathBytes))
	if tempPath == "" {
		t.Fatal("fake did not record live temp path")
	}
	if _, err := os.Stat(tempPath); !os.IsNotExist(err) {
		t.Fatalf("live temp path %s still exists after trap cleanup: %v", tempPath, err)
	}
}
