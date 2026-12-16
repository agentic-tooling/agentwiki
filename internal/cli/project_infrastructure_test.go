package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestProjectInfrastructure_StagesExplicitAbsenceBeforeCollection(t *testing.T) {
	docs := t.TempDir()
	writeProjectFixture(t, docs, ".git/HEAD", "ref: refs/heads/main\n")
	runProjectFixture(t, docs, "init")
	runProjectFixture(t, docs, "add", "invoices")
	var stdout, stderr bytes.Buffer
	args := []string{"project", "infrastructure", "--docs", docs, "invoices"}
	if code := Run(context.Background(), args, &stdout, &stderr); code != 0 || !strings.Contains(stderr.String(), "No reviewed infrastructure attestation") {
		t.Fatalf("absence exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	if got := readProjectFixture(t, docs, strings.TrimSpace(stdout.String())); !strings.Contains(got, "<!-- agentwiki:infrastructure:start -->") || !strings.Contains(got, "Open infrastructure questions") {
		t.Fatalf("staged review does not report absent infrastructure: %s", got)
	}
}
