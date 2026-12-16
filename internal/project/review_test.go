package project

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/harness"
	"gopkg.in/yaml.v3"
)

const humanReview = "# Invoices\r\n\r\nHuman wording stays here.\r\n\r\n<!-- agentwiki:review:start -->\r\n\r\nOld generated prose.\r\n\r\n<!-- agentwiki:review:end -->\r\n\r\n<!-- agentwiki:data-flow:start -->\r\n## Data flow diagram\r\n```mermaid\r\nflowchart LR\r\n  api --> queue\r\n```\r\n<!-- agentwiki:data-flow:end -->\r\n\r\n<!-- agentwiki:infrastructure:start -->\r\n## Infrastructure\r\nHuman infrastructure bytes.   \r\n<!-- agentwiki:infrastructure:end -->\r\n"

const modelReview = `{
  "purpose": [{"text":"The project processes invoices.","evidence":["owner:Business purpose"]}],
  "components": [{"text":"The API accepts invoices and the worker delivers them.","evidence":["api:main.go:3-5","worker:main.go:3-5"]}],
  "walkthrough": [{"text":"The API publishes the invoice to the queue.","evidence":["api:main.go:3-5"]},{"text":"The worker receives it from the queue.","evidence":["worker:main.go:3-5"]}],
  "data": [], "deployment": [], "questions": ["What is the retention policy?"]
}`

func TestGenerateReview_OfflinePreservesHumanAndDiagramRegions(t *testing.T) {
	w := reviewFixture(t)
	first, err := w.GenerateReview(context.Background(), "invoices", ReviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := w.GenerateReview(context.Background(), "invoices", ReviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := readReviewFixture(t, w, first.Path)
	if first.Path == second.Path || got != readReviewFixture(t, w, second.Path) {
		t.Fatal("offline drafts must have distinct run IDs and identical Markdown")
	}
	prefix, _, _ := strings.Cut(humanReview, reviewStart)
	_, suffix, _ := strings.Cut(humanReview, reviewEnd+"\r\n")
	if !strings.HasPrefix(got, prefix) || !strings.HasSuffix(got, suffix) || strings.Contains(got, "Old generated prose") || strings.Count(got, "# Invoices") != 1 {
		t.Fatalf("human or diagram regions changed: %q", got)
	}
	for _, want := range []string{"## Purpose and scope", "## Components", "## Request walkthrough", "1. api → queue.", "2. queue → worker.", "## Data and storage", "How does the project deploy", "## Reviewed revisions", "`owner:Business purpose`"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected offline review to contain %q", want)
		}
	}
	if readReviewFixture(t, w, "projects/invoices/review.md") != humanReview {
		t.Fatal("offline generation modified the approved review")
	}
	draft := filepath.Base(filepath.Dir(first.Path))
	if report := w.Verify(context.Background(), "invoices", VerifyOptions{Draft: draft}); !report.OK {
		t.Fatalf("generated draft failed verification: %+v", report)
	}
}

func TestOfflineReview_AttributesRolesToManifest(t *testing.T) {
	w := reviewFixture(t)
	bundle, err := w.LoadEvidence("invoices", "")
	if err != nil {
		t.Fatal(err)
	}
	// A recorded file can support a different claim, such as a transfer.
	// Its position in the snapshot says nothing about a component's role.
	body := renderReviewBody(bundle, offlineReview(bundle))
	_, after, ok := strings.Cut(body, "## Components\n")
	roles, walkthrough, end := strings.Cut(after, "## Request walkthrough\n")
	if !ok || !end || strings.Count(roles, "[project manifest](project.yaml)") != 2 ||
		!strings.Contains(roles, "Accepts invoices") || !strings.Contains(roles, "Delivers invoices") ||
		strings.Contains(roles, "main.go:3-5") {
		t.Fatalf("expected both declared roles to cite their manifest: %s", roles)
	}
	if !strings.Contains(walkthrough, "`api:main.go:3-5`") || !strings.Contains(walkthrough, "`worker:main.go:3-5`") {
		t.Fatal("the walkthrough must retain explicitly selected source citations")
	}
}

func TestGenerateReview_PreviewMatchesIsolatedHarnessInput(t *testing.T) {
	w := reviewFixture(t)
	var prompt, tempDir string
	model := fakeReviewHarness{run: func(_ context.Context, request harness.RunRequest) (harness.RunResult, error) {
		prompt, tempDir = request.Prompt, request.WorkDir
		entries, err := os.ReadDir(tempDir)
		if err != nil || len(entries) != 0 || request.RepoRoot != "" || request.IndexDir != "" || request.Model != "requested" || request.Purpose != harness.ProjectReviewPurpose {
			t.Fatalf("unexpected harness request or nonempty working directory: %+v, %v", request, err)
		}
		return harness.RunResult{Markdown: modelReview, Raw: "RAW_HARNESS_LOG", EffectiveModel: "effective"}, nil
	}}
	preview, err := w.GenerateReview(context.Background(), "invoices", ReviewOptions{Harness: model, Preview: true})
	if err != nil || prompt != "" || preview.Path != "" {
		t.Fatalf("preview executed or failed: %+v, %v", preview, err)
	}
	if _, err := w.root.Lstat(".agentwiki-local/invoices/drafts"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("preview created a draft: %v", err)
	}
	for _, unsafe := range []string{"private.example.invalid", "UNSELECTED_OWNER_DETAIL", "Human wording stays here", "Old generated prose"} {
		if strings.Contains(preview.Prompt, unsafe) {
			t.Errorf("prompt included %q", unsafe)
		}
	}
	result, err := w.GenerateReview(context.Background(), "invoices", ReviewOptions{Harness: model, Model: "requested"})
	if err != nil || prompt != preview.Prompt || len(prompt) > DefaultReviewPromptBytes {
		t.Fatalf("harness received a different or oversized prompt: %v", err)
	}
	if _, err := os.Stat(tempDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("temporary harness directory remained: %v", err)
	}
	got := readReviewFixture(t, w, result.Path)
	if !strings.Contains(got, "2. The worker receives it from the queue.") || !strings.Contains(got, "How does the project deploy") || !strings.Contains(got, "Human wording stays here.") {
		t.Fatalf("unexpected drafted review: %s", got)
	}
	audit := readReviewFixture(t, w, filepath.Join(filepath.Dir(result.Path), "generation.json"))
	if !strings.Contains(audit, digestText(prompt)) || !strings.Contains(audit, `"model": "effective"`) || strings.Contains(audit, "RAW_HARNESS_LOG") || strings.Contains(audit, "BEGIN APPROVED EVIDENCE") {
		t.Fatalf("unexpected generation record: %q", audit)
	}
}

func TestGenerateReview_RejectedHarnessOutputLeavesPreviousDraft(t *testing.T) {
	w := reviewFixture(t)
	previous, err := w.GenerateReview(context.Background(), "invoices", ReviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	approved := readReviewFixture(t, w, previous.Path)
	for _, tc := range []struct {
		name, response, diagnostic string
	}{
		{"wrong citation", strings.Replace(modelReview, "worker:main.go:3-5", "worker:main.go:300-305", 1), "outside the approved prompt"},
		{"uncited paragraph", `{"purpose":[{"text":"Fabricated claim.","evidence":[]}]}`, "invalid or uncited paragraph"},
		{"deployment without owner", `{"deployment":[{"text":"Live in production.","evidence":["api:main.go:3-5"]}]}`, "require an attributed deployment owner"},
		{"oversized response", strings.Repeat("a", maxReviewResponseBytes+1), "exceeds the size limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := fakeReviewHarness{run: func(context.Context, harness.RunRequest) (harness.RunResult, error) {
				return harness.RunResult{Markdown: tc.response}, nil
			}}
			if _, err := w.GenerateReview(context.Background(), "invoices", ReviewOptions{Harness: model}); err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("generation error = %v, want %q", err, tc.diagnostic)
			}
		})
	}
	t.Run("timeout", func(t *testing.T) {
		model := fakeReviewHarness{run: func(ctx context.Context, _ harness.RunRequest) (harness.RunResult, error) {
			<-ctx.Done()
			return harness.RunResult{}, ctx.Err()
		}}
		if _, err := w.GenerateReview(context.Background(), "invoices", ReviewOptions{Harness: model, Timeout: time.Millisecond}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("generation error = %v, want timeout", err)
		}
	})
	entries, err := fs.ReadDir(w.root.FS(), ".agentwiki-local/invoices/drafts")
	if err != nil || len(entries) != 1 || readReviewFixture(t, w, previous.Path) != approved || readReviewFixture(t, w, "projects/invoices/review.md") != humanReview {
		t.Fatal("failed generation left a partial draft or changed previous files")
	}
}

func TestReviewPacket_ReportsOmissionsAndStaysWithinBudget(t *testing.T) {
	w := reviewFixture(t)
	bundle, err := w.LoadEvidence("invoices", "")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		bundle.Manifest.Resources = append(bundle.Manifest.Resources, Resource{ID: "resource", Label: strings.Repeat("safe text ", 30+i)})
	}
	packet, err := makeReviewPacket(bundle, MinReviewPromptBytes)
	if err != nil || len(packet.prompt) > MinReviewPromptBytes || packet.omitted == 0 || strings.Contains(packet.prompt, "private.example.invalid") || !strings.Contains(packet.prompt, "Omitted entries: ") {
		t.Fatalf("bounded prompt bytes = %d, omissions = %d, error = %v", len(packet.prompt), packet.omitted, err)
	}
	if _, err := makeReviewPacket(bundle, DefaultReviewPromptBytes+1); err == nil {
		t.Fatal("accepted an unsafe prompt byte budget")
	}
}

func TestReviewPacket_OmitsPrivateTextFromApprovedMetadata(t *testing.T) {
	w := reviewFixture(t)
	bundle, err := w.LoadEvidence("invoices", "")
	if err != nil {
		t.Fatal(err)
	}
	bundle.Manifest.Repositories[0].Role = "Internal service at https://private.example.invalid"
	bundle.Owners[0].Statement = "Local operations guide at /Users/synthetic/work/operations.txt"
	packet, err := makeReviewPacket(bundle, DefaultReviewPromptBytes)
	if err != nil || packet.omitted != 2 || strings.Contains(packet.prompt, "private.example.invalid") || strings.Contains(packet.prompt, "/Users/synthetic/") || packet.allowed["owner:Business purpose"] {
		t.Fatalf("unexpected redaction or evidence: omissions %d, error %v\n%s", packet.omitted, err, packet.prompt)
	}
}

func TestReviewPacket_OmitsDelimitedLocalPathsAndSCPRemotes(t *testing.T) {
	w := reviewFixture(t)
	bundle, err := w.LoadEvidence("invoices", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{
		"See `/Users/synthetic/work/runbook`",
		"checkout=/Users/synthetic/work",
		"Directory is [example](/private/synthetic/repo)",
		"Emphasized **/Users/synthetic/work**",
		`checkout="C:\Users\synthetic\work"`,
		`Use \\vault\shares\runbook`,
		"origin=git@git-internal:team/repo",
		"Origin `git.corp.invalid:team/repo`",
		"Origin 'vcs:team/repo'",
		"Bucket s3://synthetic-team/repo",
	} {
		t.Run(private, func(t *testing.T) {
			bundle.Manifest.Repositories[0].Role = private
			packet, err := makeReviewPacket(bundle, DefaultReviewPromptBytes)
			if err != nil || packet.omitted != 1 || strings.Contains(packet.prompt, private) || strings.Contains(packet.prompt, `"kind":"repository","id":"api"`) {
				t.Fatalf("private metadata was not omitted: count %d, error %v", packet.omitted, err)
			}
		})
	}
}

func TestGenerateReview_ModelFenceRemainsLiteral(t *testing.T) {
	w := reviewFixture(t)
	model := fakeReviewHarness{run: func(_ context.Context, _ harness.RunRequest) (harness.RunResult, error) {
		return harness.RunResult{Markdown: strings.Replace(modelReview, "The project processes invoices.", "~~~ hidden fence", 1)}, nil
	}}
	result, err := w.GenerateReview(context.Background(), "invoices", ReviewOptions{Harness: model})
	if err != nil {
		t.Fatal(err)
	}
	got := readReviewFixture(t, w, result.Path)
	if !strings.Contains(got, `\~\~\~ hidden fence`) || strings.Contains(got, "\n~~~ hidden fence") {
		t.Fatalf("draft contains an unescaped fence opener")
	}
	if err := validateProposedReview(got); err != nil {
		t.Fatal(err)
	}
	report := w.Verify(context.Background(), "invoices", VerifyOptions{Draft: filepath.Base(filepath.Dir(result.Path))})
	if !report.OK || report.ValidCitations != 8 {
		t.Fatalf("generated citations did not stay visible: %+v", report)
	}
}

func TestMergeReview_RejectsProposedRegionHiddenByFence(t *testing.T) {
	if _, err := mergeReview("invoices", "Invoices", humanReview, "~~~\nThis should hide the marker.\n"); err == nil || !strings.Contains(err.Error(), "proposed review has invalid structure") {
		t.Fatalf("mergeReview() = %v, want invalid proposed layout", err)
	}
}

type fakeReviewHarness struct {
	run func(context.Context, harness.RunRequest) (harness.RunResult, error)
}

func (fakeReviewHarness) Name() string { return "fake" }

func (fakeReviewHarness) Detect(context.Context) (harness.Info, error) {
	return harness.Info{}, errors.New("fake detection should not be called")
}

func (h fakeReviewHarness) Generate(ctx context.Context, req harness.RunRequest) (harness.RunResult, error) {
	return h.run(ctx, req)
}

func reviewFixture(t *testing.T) *Workspace {
	t.Helper()
	w := workspaceFixture(t)
	if err := w.Init(); err != nil {
		t.Fatal(err)
	}
	if err := w.Add("invoices"); err != nil {
		t.Fatal(err)
	}
	const statement = "The project accepts invoices from customers."
	manifest := Manifest{Version: 1, Project: "Invoices", Workflow: "Customer submits invoice",
		Repositories: []Repository{
			{ID: "api", RevisionURL: "https://private.example.invalid/api/" + strings.Repeat("a", 40), Role: "Accepts invoices"},
			{ID: "worker", RevisionURL: "https://private.example.invalid/worker/" + strings.Repeat("b", 40), Role: "Delivers invoices"},
		},
		Resources: []Resource{{ID: "queue", Label: "Invoice queue"}},
		Connections: []Connection{
			{From: "api", To: "queue", Action: "Publishes invoice", Evidence: []string{"api:main.go:3-5"}},
			{From: "queue", To: "worker", Action: "Delivers invoice", Evidence: []string{"worker:main.go:3-5"}},
		},
		Evidence: []string{"owner:Business purpose"},
	}
	manifestHash, err := digest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	ownerHash, err := digest(OwnerStatement{Heading: "Business purpose", Owner: "Business owner", Statement: statement})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := EvidenceSnapshot{Version: 1, ProjectID: "invoices", ManifestHash: manifestHash,
		Owners: []OwnerEvidence{{Heading: "Business purpose", Hash: ownerHash}},
	}
	for _, repo := range manifest.Repositories {
		snapshot.Repositories = append(snapshot.Repositories, RepositoryEvidence{ID: repo.ID, Revision: repo.Revision(), IndexHash: strings.Repeat("c", 64),
			Files: []FileEvidence{{Path: "main.go", Hash: strings.Repeat("d", 64), Lines: 6, Ranges: []LineRange{{Start: 3, End: 5}}}},
		})
	}
	snapshot.Digest, err = snapshotHash(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]any{manifestFile: manifest, evidenceFile: snapshot} {
		data, err := yaml.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.root.WriteFile(filepath.Join("projects/invoices", name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{reviewFile: humanReview, contextFile: "## Business purpose\n\nOwner: Business owner\n\n" + statement + "\n\n## Unselected\nOwner: Other\nUNSELECTED_OWNER_DETAIL\n"} {
		if err := w.root.WriteFile(filepath.Join("projects/invoices", name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func readReviewFixture(t *testing.T, w *Workspace, path string) string {
	t.Helper()
	value, err := w.root.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(value)
}
