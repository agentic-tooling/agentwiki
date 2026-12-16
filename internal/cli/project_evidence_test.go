package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/project"
	"github.com/agentic-tooling/agentwiki/internal/scanner"
)

const projectReview = "# Invoices\n\n## Flow\n\nAccepts the request (`api:main.go:3-5`), queues it (`worker:main.go:3-5`), and deploys weekly (`owner:Deployment`).\n"

func TestProjectEvidence_CollectVerify_DocsOnlyAndLive(t *testing.T) {
	fixture := newEvidenceFixture(t)
	mtime := time.Unix(1234567890, 0)
	if err := os.Chtimes(filepath.Join(fixture.api, "main.go"), mtime, mtime); err != nil {
		t.Fatal(err)
	}
	gitIndex := readProjectFixture(t, fixture.api, ".git/index")
	state := readProjectFixture(t, fixture.api, ".agentwiki/state.json")
	staged := strings.TrimSpace(runProjectFixture(t, fixture.docs, "collect", "projects/invoices/project.yaml"))
	data := readProjectFixture(t, fixture.docs, staged)
	for _, value := range []string{"api", "worker", "main.go", "Accept", "Consume", "Deployment", "snapshot_hash", fixture.apiHead, fixture.workerHead} {
		if !strings.Contains(data, value) {
			t.Errorf("snapshot missing %q", value)
		}
	}
	for _, value := range []string{fixture.api, fixture.worker, "SECRET_FIXTURE_VALUE", ".env", "private.example.invalid", "signature", "package main", "Invoices deploy weekly."} {
		if strings.Contains(data, value) {
			t.Errorf("snapshot exposed %q", value)
		}
	}
	second := strings.TrimSpace(runProjectFixture(t, fixture.docs, "collect", "invoices"))
	if second == staged || readProjectFixture(t, fixture.docs, second) != data {
		t.Fatal("repeated collection must create a new draft with identical snapshot bytes")
	}
	if _, err := os.Stat(filepath.Join(fixture.docs, "projects/invoices/evidence.yaml")); !os.IsNotExist(err) {
		t.Fatalf("collect changed approved evidence: %v", err)
	}
	if got := readProjectFixture(t, fixture.docs, "projects/invoices/review.md"); got != projectReview {
		t.Fatalf("collect changed the approved review: %q", got)
	}
	draft := filepath.Base(filepath.Dir(staged))
	report := verifyEvidenceFixture(t, fixture.docs, 0, "--draft", draft, "--live")
	if !report.OK || report.ValidCitations != 6 || len(report.Repositories) != 2 || report.Repositories[0].Status != "verified" || report.Repositories[1].Status != "verified" {
		t.Fatalf("live evidence = %+v", report)
	}
	if got := readProjectFixture(t, fixture.api, ".git/index"); got != gitIndex {
		t.Fatal("collection or live verification changed the source Git index")
	}
	if got := readProjectFixture(t, fixture.api, ".agentwiki/state.json"); got != state {
		t.Fatal("collection or live verification changed the source AgentWiki index state")
	}

	writeProjectFixture(t, fixture.docs, "projects/invoices/evidence.yaml", data)
	projectFixtureGit(t, fixture.docs, "add", ".")
	projectFixtureGit(t, fixture.docs, "commit", "-qm", "Approve invoice review and evidence")
	clone := filepath.Join(t.TempDir(), "docs-only")
	projectFixtureGit(t, fixture.docs, "clone", "-q", fixture.docs, clone)
	if _, err := os.Stat(filepath.Join(clone, ".agentwiki-local")); !os.IsNotExist(err) {
		t.Fatalf("docs-only clone contains local inputs: %v", err)
	}
	report = verifyEvidenceFixture(t, clone, 0)
	if !report.OK || report.LiveRequested || report.Repositories[0].Status != "live drift not checked" {
		t.Fatalf("docs-only evidence = %+v", report)
	}
	report = verifyEvidenceFixture(t, clone, 1, "--live")
	if report.Repositories[0].Status != "unverified" || report.Repositories[1].Status != "unverified" {
		t.Fatalf("documentation-only clone claimed to verify live evidence: %+v", report)
	}

	t.Run("dirty source", func(t *testing.T) {
		writeProjectFixture(t, fixture.worker, "main.go", "package main\n// changed\n")
		report := verifyEvidenceFixture(t, fixture.docs, 1, "--live")
		if report.Repositories[0].Status != "verified" || report.Repositories[1].Status != "unverified" || !strings.Contains(report.Issues[0].Message, "uncommitted") {
			t.Fatalf("dirty worker verification = %+v", report)
		}
	})
	t.Run("wrong repository and uncovered range", func(t *testing.T) {
		review := "# Invoices\n\n## Flow\n\n`worker:main.go:7-8`\n`missing:main.go:3-5`\n`missing:README`\n`api://main.go`\n`https://example.invalid/main.go`\n"
		writeProjectFixture(t, fixture.docs, "projects/invoices/review.md", review)
		report := verifyEvidenceFixture(t, fixture.docs, 1)
		if len(report.Issues) != 4 || report.Issues[0].Repository != "worker" || !strings.Contains(report.Issues[0].Section, "Flow") || report.Issues[1].Repository != "missing" || report.Issues[2].Repository != "missing" || report.Issues[3].Repository != "api" {
			t.Fatalf("citation diagnostics = %+v", report.Issues)
		}
	})
	t.Run("snapshot tampering", func(t *testing.T) {
		writeProjectFixture(t, fixture.docs, "projects/invoices/evidence.yaml", strings.Replace(data, "name: Accept", "name: Modified", 1))
		report := verifyEvidenceFixture(t, fixture.docs, 1)
		if len(report.Issues) != 1 || !strings.Contains(report.Issues[0].Message, "snapshot digest mismatch") {
			t.Fatalf("altered evidence = %+v", report)
		}
	})
}

func TestProjectEvidence_CollectionFailurePreservesDrafts(t *testing.T) {
	fixture := newEvidenceFixture(t)
	previous := strings.TrimSpace(runProjectFixture(t, fixture.docs, "collect", "invoices"))
	approved := readProjectFixture(t, fixture.docs, previous)
	manifest := readProjectFixture(t, fixture.docs, "projects/invoices/project.yaml")
	t.Run("duplicate ID", func(t *testing.T) {
		writeProjectFixture(t, fixture.docs, "projects/invoices/project.yaml", strings.Replace(manifest, "id: worker", "id: api", 1))
		failEvidenceFixture(t, fixture.docs, "duplicate repository ID")
		writeProjectFixture(t, fixture.docs, "projects/invoices/project.yaml", manifest)
	})
	t.Run("invalid endpoint", func(t *testing.T) {
		writeProjectFixture(t, fixture.docs, "projects/invoices/project.yaml", strings.Replace(manifest, "to: queue", "to: absent", 1))
		failEvidenceFixture(t, fixture.docs, "unknown endpoint")
		writeProjectFixture(t, fixture.docs, "projects/invoices/project.yaml", manifest)
	})
	t.Run("secret path", func(t *testing.T) {
		writeProjectFixture(t, fixture.docs, "projects/invoices/review.md", projectReview+"`api:.env:1`\n")
		failEvidenceFixture(t, fixture.docs, "restricted source path")
		writeProjectFixture(t, fixture.docs, "projects/invoices/review.md", projectReview)
	})
	t.Run("missing owner", func(t *testing.T) {
		writeProjectFixture(t, fixture.docs, "projects/invoices/review.md", projectReview+"`owner:Missing owner`\n")
		failEvidenceFixture(t, fixture.docs, "owner heading")
		writeProjectFixture(t, fixture.docs, "projects/invoices/review.md", projectReview)
	})
	t.Run("multiple owners", func(t *testing.T) {
		const path = "projects/invoices/context.md"
		original := readProjectFixture(t, fixture.docs, path)
		t.Cleanup(func() { writeProjectFixture(t, fixture.docs, path, original) })
		writeProjectFixture(t, fixture.docs, path, "## Deployment\n\nOwner: Release team\nOwner: Another team\n\nInvoices deploy weekly.\n")
		failEvidenceFixture(t, fixture.docs, "exactly one Owner: line")
	})
	t.Run("owner line cannot be the statement", func(t *testing.T) {
		const path = "projects/invoices/context.md"
		original := readProjectFixture(t, fixture.docs, path)
		t.Cleanup(func() { writeProjectFixture(t, fixture.docs, path, original) })
		writeProjectFixture(t, fixture.docs, path, "## Deployment\n\nOwner: Release team\n")
		failEvidenceFixture(t, fixture.docs, "separate statement")
	})
	t.Run("distinct source checkouts", func(t *testing.T) {
		const path = ".agentwiki-local/invoices/bindings.yaml"
		bindings := readProjectFixture(t, fixture.docs, path)
		writeProjectFixture(t, fixture.docs, path, strings.Replace(bindings, "../../../worker", "../../../api", 1))
		failEvidenceFixture(t, fixture.docs, "distinct checkout roots")
		writeProjectFixture(t, fixture.docs, path, bindings)
	})
	t.Run("persisted index hash failure", func(t *testing.T) {
		path := ".agentwiki/state.json"
		state := readProjectFixture(t, fixture.worker, path)
		writeProjectFixture(t, fixture.worker, path, `{"index_hash":"invalid"}`)
		failEvidenceFixture(t, fixture.docs, "persisted index hash mismatch")
		writeProjectFixture(t, fixture.worker, path, state)
	})
	t.Run("clean but stale source index", func(t *testing.T) {
		writeProjectFixture(t, fixture.worker, "main.go", "package main\n// new committed content\n")
		projectFixtureGit(t, fixture.worker, "add", "main.go")
		projectFixtureGit(t, fixture.worker, "commit", "-qm", "Advance worker")
		head := strings.TrimSpace(projectFixtureGit(t, fixture.worker, "rev-parse", "HEAD"))
		writeProjectFixture(t, fixture.docs, "projects/invoices/project.yaml", strings.Replace(manifest, fixture.workerHead, head, 1))
		failEvidenceFixture(t, fixture.docs, "source index is stale")
	})
	if got := readProjectFixture(t, fixture.docs, previous); got != approved {
		t.Fatal("previous evidence changed after failed collection")
	}
	drafts, err := os.ReadDir(filepath.Join(fixture.docs, ".agentwiki-local/invoices/drafts"))
	if err != nil || len(drafts) != 1 {
		t.Fatalf("failed collection left partial drafts: %v, %v", drafts, err)
	}
}

func TestProjectEvidence_RejectsRepeatedCitedScanFailure(t *testing.T) {
	fixture := newEvidenceFixture(t)
	const path = "projects/invoices/project.yaml"
	manifest := readProjectFixture(t, fixture.docs, path)
	source := readProjectFixture(t, fixture.worker, "main.go") + "\nfunc Broken( {\n"
	writeProjectFixture(t, fixture.worker, "main.go", source)
	projectFixtureGit(t, fixture.worker, "add", "main.go")
	projectFixtureGit(t, fixture.worker, "commit", "-qm", "Commit a parse error outside the cited range")
	head := strings.TrimSpace(projectFixtureGit(t, fixture.worker, "rev-parse", "HEAD"))
	writeProjectFixture(t, fixture.docs, path, strings.Replace(manifest, fixture.workerHead, head, 1))
	scanEvidenceSource(t, fixture.worker)
	failEvidenceFixture(t, fixture.docs, "source scan failed for cited file main.go during parse")
}

func TestProjectEvidence_RejectsRescannedBytesOutsidePinnedCommit(t *testing.T) {
	for _, mutate := range []struct {
		name   string
		change func(string) string
	}{
		{name: "assume unchanged edit", change: func(source string) string { return strings.Replace(source, "return 1", "return 2", 1) }},
		{name: "assume unchanged CRLF conversion", change: func(source string) string { return strings.ReplaceAll(source, "\n", "\r\n") }},
	} {
		t.Run(mutate.name, func(t *testing.T) {
			fixture := newEvidenceFixture(t)
			projectFixtureGit(t, fixture.worker, "update-index", "--assume-unchanged", "main.go")
			source := readProjectFixture(t, fixture.worker, "main.go")
			writeProjectFixture(t, fixture.worker, "main.go", mutate.change(source))
			if status := projectFixtureGit(t, fixture.worker, "status", "--porcelain"); status != "" {
				t.Fatalf("fixture must have misleading clean Git status: %q", status)
			}
			scanEvidenceSource(t, fixture.worker)
			failEvidenceFixture(t, fixture.docs, "indexed bytes for main.go differ from the pinned Git blob")
		})
	}
}

type evidenceFixture struct{ docs, api, worker, apiHead, workerHead string }

func newEvidenceFixture(t *testing.T) evidenceFixture {
	t.Helper()
	fixture := newCheckoutEvidenceFixture(t)
	scanEvidenceSource(t, fixture.api)
	scanEvidenceSource(t, fixture.worker)
	return fixture
}

func newCheckoutEvidenceFixture(t *testing.T) evidenceFixture {
	t.Helper()
	parent := t.TempDir()
	fixture := evidenceFixture{docs: filepath.Join(parent, "docs"), api: filepath.Join(parent, "api"), worker: filepath.Join(parent, "worker")}
	fixture.apiHead = writeEvidenceSource(t, fixture.api, "Accept")
	fixture.workerHead = writeEvidenceSource(t, fixture.worker, "Consume")
	if err := os.Mkdir(fixture.docs, 0o755); err != nil {
		t.Fatal(err)
	}
	initEvidenceGit(t, fixture.docs)
	runProjectFixture(t, fixture.docs, "init")
	runProjectFixture(t, fixture.docs, "add", "invoices")
	manifest := "version: 1\nproject: Invoices\nrepositories:\n  - id: api\n    revision_url: https://example.invalid/api/tree/" + fixture.apiHead + "\n    role: Accepts invoices\n" +
		"  - id: worker\n    revision_url: https://example.invalid/worker/tree/" + fixture.workerHead + "\n    role: Delivers invoices\n" +
		"resources:\n  - id: queue\n    label: Invoice queue\nconnections:\n  - from: api\n    to: queue\n    action: Publishes an invoice\n    evidence: [\"api:main.go:3-5\"]\n" +
		"evidence: [\"worker:main.go:3-5\", \"api:main.go:7-8\"]\n"
	writeProjectFixture(t, fixture.docs, "projects/invoices/project.yaml", manifest)
	writeProjectFixture(t, fixture.docs, "projects/invoices/review.md", projectReview)
	writeProjectFixture(t, fixture.docs, "projects/invoices/context.md", "# Maintainer context\n\n## Deployment\n\nOwner: Release team\n\nInvoices deploy weekly.\n")
	writeProjectFixture(t, fixture.docs, ".agentwiki-local/invoices/bindings.yaml", "repositories:\n  api: ../../../api\n  worker: ../../../worker\n")
	return fixture
}

func writeEvidenceSource(t *testing.T, dir, symbol string) string {
	t.Helper()
	writeProjectFixture(t, dir, "main.go", "package main\n\nfunc "+symbol+"() int {\n\treturn 1\n}\n\n// Unrelated source.\nvar unrelated = 1\n")
	writeProjectFixture(t, dir, ".gitignore", "/.agentwiki/\n")
	writeProjectFixture(t, dir, ".env", "SECRET_FIXTURE_VALUE=synthetic\n")
	initEvidenceGit(t, dir)
	projectFixtureGit(t, dir, "add", ".")
	projectFixtureGit(t, dir, "commit", "-qm", "Synthetic source")
	projectFixtureGit(t, dir, "remote", "add", "origin", "https://private.example.invalid/synthetic")
	return strings.TrimSpace(projectFixtureGit(t, dir, "rev-parse", "HEAD"))
}

func scanEvidenceSource(t *testing.T, dir string) {
	t.Helper()
	if _, err := scanner.Run(context.Background(), scanner.Options{Root: dir, Config: config.Default()}); err != nil {
		t.Fatal(err)
	}
}

func initEvidenceGit(t *testing.T, dir string) {
	t.Helper()
	projectFixtureGit(t, dir, "init", "-q")
	projectFixtureGit(t, dir, "config", "user.name", "Fixture")
	projectFixtureGit(t, dir, "config", "user.email", "fixture@example.invalid")
}

func verifyEvidenceFixture(t *testing.T, docs string, want int, flags ...string) project.VerificationReport {
	t.Helper()
	var stdout, stderr bytes.Buffer
	args := append([]string{"project", "verify", "--docs", docs, "--json"}, flags...)
	args = append(args, "invoices")
	if code := Run(context.Background(), args, &stdout, &stderr); code != want {
		t.Fatalf("verify code = %d, want %d: %s %s", code, want, stdout.String(), stderr.String())
	}
	var report project.VerificationReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	return report
}

func failEvidenceFixture(t *testing.T, docs, diagnostic string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"project", "collect", "--docs", docs, "invoices"}, &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), diagnostic) {
		t.Fatalf("collect code = %d: %q %q, want %q", code, stdout.String(), stderr.String(), diagnostic)
	}
}
