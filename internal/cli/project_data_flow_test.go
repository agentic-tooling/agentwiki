package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectDataFlow_RenderFailureReportsStagedDraft(t *testing.T) {
	fixture := newEvidenceFixture(t)
	bindings := fmt.Sprintf("repositories:\n  api: %q\n  worker: %q\n", fixture.api, fixture.worker)
	writeProjectFixture(t, fixture.docs, ".agentwiki-local/invoices/bindings.yaml", bindings)
	collected := strings.TrimSpace(runProjectFixture(t, fixture.docs, "collect", "invoices"))
	var stdout, stderr bytes.Buffer
	draft := filepath.Base(filepath.Dir(collected))
	args := []string{"project", "data-flow", "--docs", fixture.docs, "--draft", draft, "--renderer", filepath.Join(t.TempDir(), "unavailable"), "invoices"}
	if code := Run(context.Background(), args, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "Word export still needs") {
		t.Fatalf("render fallback exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	review := strings.TrimSpace(stdout.String())
	if got := readProjectFixture(t, fixture.docs, review); !strings.Contains(got, "```mermaid") || !strings.Contains(got, "| From | To |") {
		t.Fatalf("staged review lacks both representations: %s", got)
	}
	if _, err := os.Stat(filepath.Join(fixture.docs, filepath.Dir(review), "diagrams/data-flow.png")); !os.IsNotExist(err) {
		t.Fatalf("render failure produced an image: %v", err)
	}
}
