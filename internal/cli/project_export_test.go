package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectExport_RequiredArguments(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"missing docs root", []string{"--output", "review.docx", "invoice"}},
		{"missing output", []string{"--docs", ".", "invoice"}},
		{"output must be a Word file", []string{"--docs", ".", "--output", "review.md", "invoice"}},
		{"missing ID", []string{"--docs", ".", "--output", "review.docx"}},
		{"multiple IDs", []string{"--docs", ".", "--output", "review.docx", "invoice", "other"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requireProjectExportError(t, context.Background(), 2, "expected --docs DIR, --output FILE.docx, and one project ID", test.args...)
		})
	}
}

func TestProjectExport_InvalidSelection_RejectsTraversalAndSymlinks(t *testing.T) {
	docs := newExportDocs(t)
	output := filepath.Join(t.TempDir(), "review.docx")
	base := []string{"--docs", docs, "--output", output}
	requireProjectExportError(t, context.Background(), 1, "invalid project ID", append(base, "../invoice")...)
	if err := os.Symlink("invoice", filepath.Join(docs, "projects", "redirected")); err != nil {
		t.Fatal(err)
	}
	requireProjectExportError(t, context.Background(), 1, "without symlinks", append(base, "redirected")...)
	requireProjectExportError(t, context.Background(), 1, "must be the root of a Git worktree",
		"--docs", filepath.Join(docs, "projects"), "--output", output, "invoice")
	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		t.Fatalf("invalid project selection created an output: %v", err)
	}
}

func TestProjectExport_PandocUnavailable_ExplainsOptionalDependency(t *testing.T) {
	docs := newExportDocs(t)
	t.Setenv("PATH", t.TempDir())
	requireProjectExportError(t, context.Background(), 1, "install Pandoc locally",
		"--docs", docs, "--output", filepath.Join(t.TempDir(), "review.docx"), "invoice")
}

func TestProjectExport_CanceledContext_StopsBeforeConversion(t *testing.T) {
	docs := newExportDocs(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	requireProjectExportError(t, ctx, 1, "context canceled", "--docs", docs,
		"--output", filepath.Join(t.TempDir(), "review.docx"), "invoice")
}

func TestProjectExport_DocsOnlyFixture_ExportsOnlySelectedProject(t *testing.T) {
	if _, err := exec.LookPath("pandoc"); err != nil {
		t.Skip("local Pandoc unavailable")
	}
	docs := newExportDocs(t)
	const otherReview = "Unrelated project review should stay untouched.\n"
	writeProjectFixture(t, docs, "projects/other/review.md", otherReview)
	const approved = "projects/invoice/review.md"
	before := readProjectFixture(t, docs, approved)

	output := filepath.Join(t.TempDir(), "invoice.docx")
	if got := runProjectFixture(t, docs, "export", "--output", output, "invoice"); got != output+"\n" {
		t.Fatalf("export output path = %q, want %q", got, output)
	}
	document := readExportedDocument(t, output)
	if !strings.Contains(document, "Invoice processing") || !strings.Contains(document, "Revision appendix") ||
		strings.Contains(document, strings.TrimSpace(otherReview)) {
		t.Fatal("Word document does not reflect only the selected review")
	}
	if readProjectFixture(t, docs, approved) != before ||
		readProjectFixture(t, docs, "projects/other/review.md") != otherReview {
		t.Fatal("export modified reviewed Markdown")
	}
	if _, err := os.Lstat(filepath.Join(docs, ".agentwiki-local")); !os.IsNotExist(err) {
		t.Fatalf("docs-only export unexpectedly created local state: %v", err)
	}

	referencedOutput := filepath.Join(t.TempDir(), "invoice-referenced.docx")
	runProjectFixture(t, docs, "export", "--output", referencedOutput, "--reference", output, "invoice")
	if doc := readExportedDocument(t, referencedOutput); !strings.Contains(doc, "footerReference") {
		t.Fatal("export using a local reference is missing its page footer")
	}
	requireProjectExportError(t, context.Background(), 1, "locate reference DOCX", "--docs", docs,
		"--output", filepath.Join(t.TempDir(), "invoice.docx"), "--reference",
		filepath.Join(t.TempDir(), "missing-reference.docx"), "invoice")
}

func requireProjectExportError(t *testing.T, ctx context.Context, wantCode int, wantMessage string, args ...string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(ctx, append([]string{"project", "export"}, args...), &stdout, &stderr)
	if code != wantCode || !strings.Contains(stderr.String(), wantMessage) {
		t.Fatalf("expected exit %d and %q, got exit %d and %q", wantCode, wantMessage, code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("failed export reported success: %q", stdout.String())
	}
}

func newExportDocs(t *testing.T) string {
	t.Helper()
	docs := t.TempDir()
	if err := os.CopyFS(docs, os.DirFS("../../examples/review-docx")); err != nil {
		t.Fatal(err)
	}
	projectFixtureGit(t, docs, "init", "-q")
	return docs
}

func readExportedDocument(t *testing.T, output string) string {
	t.Helper()
	pkg, err := zip.OpenReader(output)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pkg.Close(); err != nil {
			t.Error(err)
		}
	})
	document, err := pkg.Open("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := document.Close(); err != nil {
			t.Error(err)
		}
	})
	content, err := io.ReadAll(document)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}
