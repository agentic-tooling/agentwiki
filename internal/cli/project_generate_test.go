package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectGenerate_RejectsExplicitZeroPromptBudget(t *testing.T) {
	// Validate all options before opening the (deliberately absent) workspace.
	var stdout, stderr bytes.Buffer
	args := []string{"project", "generate", "--harness", "codex", "--preview", "--max-prompt-bytes", "0", "--docs", filepath.Join(t.TempDir(), "absent"), "invoices"}
	if code := Run(context.Background(), args, &stdout, &stderr); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "prompt budget must be between") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}

func TestProjectGenerate_DefaultAndPreviewNeedNoSourceCheckout(t *testing.T) {
	fixture := newEvidenceFixture(t)
	collected := strings.TrimSpace(runProjectFixture(t, fixture.docs, "collect", "invoices"))
	draft := filepath.Base(filepath.Dir(collected))
	if err := os.RemoveAll(fixture.api); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(fixture.worker); err != nil {
		t.Fatal(err)
	}
	preview := runProjectFixture(t, fixture.docs, "generate", "--draft", draft, "--harness", "codex", "--preview", "invoices")
	if !strings.Contains(preview, "BEGIN APPROVED EVIDENCE JSONL") || !strings.Contains(preview, "worker:main.go:3-5") {
		t.Fatalf("preview = %q", preview)
	}
	out := strings.TrimSpace(runProjectFixture(t, fixture.docs, "generate", "--draft", draft, "invoices"))
	generated := readProjectFixture(t, fixture.docs, out)
	if !strings.HasPrefix(generated, projectReview) || !strings.Contains(generated, "<!-- agentwiki:review:start -->") || strings.Count(generated, "# Invoices\n") != 1 {
		t.Fatalf("draft did not keep the authored review and a single title: %q", generated)
	}
	newRun := filepath.Base(filepath.Dir(out))
	if report := verifyEvidenceFixture(t, fixture.docs, 0, "--draft", newRun); !report.OK {
		t.Fatalf("verify returned %+v", report)
	}
}
