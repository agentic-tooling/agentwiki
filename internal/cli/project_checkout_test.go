package cli

import (
	"bytes"
	"context"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/project"
	"gopkg.in/yaml.v3"
)

func TestProjectCollectFromCheckouts_CentralWorkflowAndReadOnlySources(t *testing.T) {
	fixture := newCheckoutEvidenceFixture(t)
	writeProjectFixture(t, fixture.worker, ".agentwiki/config.yaml", "intentionally invalid source configuration\n")
	writeProjectFixture(t, fixture.worker, ".agentwiki/state.json", "an existing local index marker\n")
	mtime := time.Unix(1234567890, 0)
	if err := os.Chtimes(filepath.Join(fixture.api, "main.go"), mtime, mtime); err != nil {
		t.Fatal(err)
	}
	apiBefore, workerBefore := sourceFixtureBytes(t, fixture.api), sourceFixtureBytes(t, fixture.worker)
	failEvidenceFixture(t, fixture.docs, "load persisted index")

	// The source directories are siblings. Every production command runs from
	// the central documentation root and needs neither a source cwd nor a path flag.
	t.Chdir(fixture.docs)
	staged := runCentralFixture(t, "collect", "--from-checkouts", "invoices")
	data := readProjectFixture(t, fixture.docs, staged)
	var snapshot project.EvidenceSnapshot
	if err := yaml.Unmarshal([]byte(data), &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.CollectionMode != "from-checkouts" || len(snapshot.Repositories) != 2 || snapshot.Repositories[0].Files[0].Path != "main.go" ||
		snapshot.Repositories[1].Files[0].Path != "main.go" || snapshot.Repositories[0].Files[0].Hash == snapshot.Repositories[1].Files[0].Hash {
		t.Fatalf("checkout snapshot failed to distinguish sources: %+v", snapshot)
	}
	for _, exported := range []string{"name: Accept", "name: Consume", fixture.apiHead, fixture.workerHead} {
		if !strings.Contains(data, exported) {
			t.Errorf("snapshot lacks %q", exported)
		}
	}
	for _, excluded := range []string{fixture.api, fixture.worker, "SECRET_FIXTURE_VALUE", ".env", "private.example.invalid", "package main", "configuration", "signature"} {
		if strings.Contains(data, excluded) {
			t.Errorf("snapshot contains private or unselected data %q", excluded)
		}
	}
	second := runCentralFixture(t, "collect", "--from-checkouts", "projects/invoices/project.yaml")
	if second == staged || readProjectFixture(t, fixture.docs, second) != data {
		t.Fatal("in-memory snapshots are not deterministic")
	}
	draft := filepath.Base(filepath.Dir(staged))
	if result := runCentralFixture(t, "verify", "--draft", draft, "--live", "invoices"); !strings.Contains(result, "api: verified") || !strings.Contains(result, "worker: verified") {
		t.Fatalf("live verification did not reuse the recorded mode: %s", result)
	}

	runCentralFixture(t, "add", "statements")
	writeProjectFixture(t, fixture.docs, "projects/statements/project.yaml", "version: 1\nproject: Statements\nrepositories:\n  - id: api\n    revision_url: https://example.invalid/api/tree/"+fixture.apiHead+"\nevidence: [\"api:main.go:3-5\"]\n")
	writeProjectFixture(t, fixture.docs, ".agentwiki-local/statements/bindings.yaml", "repositories:\n  api: ../../../api\n")
	single := runCentralFixture(t, "collect", "--from-checkouts", "statements")
	if result := runCentralFixture(t, "verify", "--draft", filepath.Base(filepath.Dir(single)), "--live", "statements"); !strings.Contains(result, "api: verified") || strings.Contains(result, "worker") {
		t.Fatalf("single-repository project could not share the bound checkout: %s", result)
	}
	if !maps.Equal(apiBefore, sourceFixtureBytes(t, fixture.api)) || !maps.Equal(workerBefore, sourceFixtureBytes(t, fixture.worker)) {
		t.Fatal("collection or live verification changed source files or Git/AgentWiki state")
	}

	writeProjectFixture(t, fixture.docs, "projects/invoices/evidence.yaml", data)
	projectFixtureGit(t, fixture.docs, "add", ".")
	projectFixtureGit(t, fixture.docs, "commit", "-qm", "Approve synthetic project evidence")
	clone := filepath.Join(t.TempDir(), "docs-only")
	projectFixtureGit(t, fixture.docs, "clone", "-q", fixture.docs, clone)
	if report := verifyEvidenceFixture(t, clone, 0); !report.OK || report.LiveRequested {
		t.Fatalf("documentation-only verification failed: %+v", report)
	}
	if report := verifyEvidenceFixture(t, clone, 1, "--live"); report.OK || len(report.Repositories) != 2 || report.Repositories[0].Status != "unverified" || report.Repositories[1].Status != "unverified" {
		t.Fatalf("missing checkout bindings claimed verification: %+v", report)
	}
	outline := runProjectFixture(t, clone, "generate", "invoices")
	flow := runProjectFixture(t, clone, "data-flow", "--draft", filepath.Base(filepath.Dir(strings.TrimSpace(outline))), "invoices")
	combined := runProjectFixture(t, clone, "infrastructure", "--draft", filepath.Base(filepath.Dir(strings.TrimSpace(flow))), "invoices")
	combinedDir := filepath.Dir(strings.TrimSpace(combined))
	if got := readProjectFixture(t, clone, filepath.Join(combinedDir, "evidence.yaml")); got != data {
		t.Fatal("docs-only draft composition changed the checkout collection evidence")
	}
	if got := readProjectFixture(t, clone, filepath.Join(combinedDir, "review.md")); !strings.Contains(got, "```mermaid") || !strings.Contains(got, "Open infrastructure questions") {
		t.Fatal("docs-only draft composition lost the diagram or infrastructure status")
	}

	writeProjectFixture(t, fixture.worker, "main.go", "package main\n// local edit\n")
	drift := verifyEvidenceFixture(t, fixture.docs, 1, "--live")
	if drift.Repositories[0].Status != "verified" || drift.Repositories[1].Status != "unverified" || !strings.Contains(drift.Issues[0].Message, "uncommitted") {
		t.Fatalf("checkout verification missed live drift: %+v", drift)
	}
}

func TestProjectCollectFromCheckouts_RejectsUnsafeOrUnavailableSources(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		prepare    func(*testing.T, evidenceFixture)
	}{
		{"dirty checkout", "uncommitted or untracked", func(t *testing.T, f evidenceFixture) {
			writeProjectFixture(t, f.api, "main.go", "package main\n// dirty\n")
		}},
		{"wrong pinned revision", "expected pinned revision", func(t *testing.T, f evidenceFixture) {
			advanceCheckoutFixture(t, f.api, "// changed commit\n")
		}},
		{"assume unchanged edit", "differ from the pinned Git blob", func(t *testing.T, f evidenceFixture) {
			projectFixtureGit(t, f.api, "update-index", "--assume-unchanged", "main.go")
			source := readProjectFixture(t, f.api, "main.go")
			writeProjectFixture(t, f.api, "main.go", strings.Replace(source, "return 1", "return 2", 1))
		}},
		{"cited parser failure", "scan failed for cited file main.go during parse", func(t *testing.T, f evidenceFixture) {
			advanceCheckoutFixture(t, f.api, "\nfunc Broken( {\n")
			repinCheckoutFixture(t, f)
		}},
		{"secret-like citation", "restricted source path", func(t *testing.T, f evidenceFixture) {
			writeProjectFixture(t, f.docs, "projects/invoices/review.md", projectReview+"`api:.env:1`\n")
		}},
		{"symlinked source", "scan failed for cited file alias.go during walk", func(t *testing.T, f evidenceFixture) {
			outside := t.TempDir()
			writeProjectFixture(t, outside, "external.go", "package main\n")
			if err := os.Symlink(filepath.Join(outside, "external.go"), filepath.Join(f.api, "alias.go")); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			projectFixtureGit(t, f.api, "add", "alias.go")
			projectFixtureGit(t, f.api, "commit", "-qm", "Synthetic link")
			repinCheckoutFixture(t, f)
			writeProjectFixture(t, f.docs, "projects/invoices/review.md", projectReview+"`api:alias.go:1`\n")
		}},
		{"missing checkout", "bound checkout is unavailable", func(t *testing.T, f evidenceFixture) {
			writeProjectFixture(t, f.docs, ".agentwiki-local/invoices/bindings.yaml", "repositories:\n  api: ../../../absent-source\n  worker: ../../../worker\n")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newCheckoutEvidenceFixture(t)
			tc.prepare(t, fixture)
			var stdout, stderr bytes.Buffer
			args := []string{"project", "collect", "--docs", fixture.docs, "--from-checkouts", "invoices"}
			if code := Run(context.Background(), args, &stdout, &stderr); code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("collection exit %d, stdout %q, stderr %q, want %q", code, stdout.String(), stderr.String(), tc.want)
			}
			if strings.Contains(stderr.String(), filepath.Dir(fixture.api)) {
				t.Fatal("collection disclosed a checkout path in its diagnostic")
			}
			if _, err := os.Stat(filepath.Join(fixture.docs, ".agentwiki-local/invoices/drafts")); !os.IsNotExist(err) {
				t.Fatalf("failed collection staged a draft: %v", err)
			}
		})
	}
}

func advanceCheckoutFixture(t *testing.T, root, change string) {
	t.Helper()
	writeProjectFixture(t, root, "main.go", readProjectFixture(t, root, "main.go")+change)
	projectFixtureGit(t, root, "add", "main.go")
	projectFixtureGit(t, root, "commit", "-qm", "Synthetic source change")
}

func repinCheckoutFixture(t *testing.T, fixture evidenceFixture) {
	t.Helper()
	const manifest = "projects/invoices/project.yaml"
	head := strings.TrimSpace(projectFixtureGit(t, fixture.api, "rev-parse", "HEAD"))
	writeProjectFixture(t, fixture.docs, manifest, strings.Replace(readProjectFixture(t, fixture.docs, manifest), fixture.apiHead, head, 1))
}

func runCentralFixture(t *testing.T, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	command := append([]string{"project"}, args...)
	if code := Run(context.Background(), command, &stdout, &stderr); code != 0 {
		t.Fatalf("agentwiki %v exited %d: %s %s", command, code, stdout.String(), stderr.String())
	}
	return strings.TrimSpace(stdout.String())
}

func sourceFixtureBytes(t *testing.T, root string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	if err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(name)
		if err == nil {
			files[name] = string(data)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}
