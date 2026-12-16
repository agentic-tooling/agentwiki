package project

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDataFlow_DeterministicDiagramAndEvidenceFallback(t *testing.T) {
	w := dataFlowFixture(t)
	first, err := w.DataFlow(context.Background(), "invoices", DataFlowOptions{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := w.DataFlow(context.Background(), "invoices", DataFlowOptions{})
	if err != nil {
		t.Fatal(err)
	}
	source := siblingDraftFile(t, w, first.Path, "diagrams/data-flow.mmd")
	if first.Path == second.Path || source != siblingDraftFile(t, w, second.Path, "diagrams/data-flow.mmd") || readReviewFixture(t, w, first.Path) != readReviewFixture(t, w, second.Path) {
		t.Fatal("distinct drafts must have identical Mermaid and review bytes")
	}
	for _, want := range []string{"flowchart LR", "subgraph b1", "n1 -->|", "| n3", "n3 -->|", "| n4", "#34;", "#124;", "#60;"} {
		if !strings.Contains(source, want) {
			t.Errorf("diagram does not contain %q: %s", want, source)
		}
	}
	if strings.Count(source, " -->|") != 2 || strings.Contains(source, `ghost["`) || strings.Contains(source, "<script>") {
		t.Fatalf("unexpected or injected Mermaid: %s", source)
	}
	review := readReviewFixture(t, w, first.Path)
	if !strings.Contains(review, "```mermaid\n"+source+"```\n") {
		t.Fatal("embedded Mermaid differs from its source")
	}
	if !strings.Contains(review, "| ------------- | ------------- | -------------- | --------------- | ---------------- | ----------------------------- |") {
		t.Fatal("data-flow table did not reserve the Word column widths")
	}
	for _, want := range []string{"| From | To | Transfer | Data categories | Trust boundaries | Evidence |", "invoice metadata \\| ID", "`api:main.go:3-5`", "`worker:main.go:3-5`", "`owner:Business purpose` (Business owner)", "Customer (actor)", "What is the retention period?", "Old generated prose.", "Human infrastructure bytes.   \r\n"} {
		if !strings.Contains(review, want) {
			t.Errorf("review does not contain %q: %s", want, review)
		}
	}
	draft := filepath.Base(filepath.Dir(first.Path))
	if report := w.Verify(context.Background(), "invoices", VerifyOptions{Draft: draft}); !report.OK {
		t.Fatalf("verify data-flow draft: %+v", report)
	}
	if readReviewFixture(t, w, "projects/invoices/review.md") != humanReview {
		t.Fatal("data-flow generation changed approved Markdown")
	}
}

func TestDataFlow_StableOrderAcrossManifestOrdering(t *testing.T) {
	w := dataFlowFixture(t)
	bundle, err := w.LoadEvidence("invoices", "")
	if err != nil {
		t.Fatal(err)
	}
	first, firstTable, err := dataFlowContent(bundle)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(bundle.Manifest.Repositories)
	slices.Reverse(bundle.Manifest.Resources)
	slices.Reverse(bundle.Manifest.TrustBoundaries)
	slices.Reverse(bundle.Manifest.Connections)
	second, secondTable, err := dataFlowContent(bundle)
	if err != nil || first != second || firstTable != secondTable {
		t.Fatalf("manifest order changed data-flow output: %v", err)
	}
}

func TestDataFlow_LiteralBackticksDoNotChangeCitations(t *testing.T) {
	w := dataFlowFixture(t, func(manifest *Manifest) {
		manifest.Repositories[0].Label = "API `api:example.go`"
		manifest.Connections[0].Action = "Publishes a single ` marker"
		manifest.Connections[0].DataCategories = []string{"Sample `owner:Unknown heading`"}
		manifest.TrustBoundaries[0].Label = "Boundary ` label"
		manifest.DataFlowUnknowns = []string{"Is `api:somewhere.go` relevant?"}
	})
	result, err := w.DataFlow(context.Background(), "invoices", DataFlowOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := readReviewFixture(t, w, result.Path)
	for _, want := range []string{"&#96;api:example.go&#96;", "a single &#96; marker", "&#96;owner:Unknown heading&#96;", "Boundary &#96; label", "&#96;api:somewhere.go&#96;", "`api:main.go:3-5`"} {
		if !strings.Contains(got, want) {
			t.Errorf("draft missing %q", want)
		}
	}
	report := w.Verify(context.Background(), "invoices", VerifyOptions{Draft: filepath.Base(filepath.Dir(result.Path))})
	if !report.OK || report.ValidCitations != 7 {
		t.Fatalf("literal label punctuation changed verification: %+v", report)
	}
}

func TestDataFlow_DuplicateDisplayLabelsUseDistinctIDs(t *testing.T) {
	w := dataFlowFixture(t, func(manifest *Manifest) {
		manifest.Repositories[0].Label = "API"
		manifest.Repositories[1].Label = "  API "
		manifest.Connections = append(manifest.Connections, Connection{
			From: "api", To: "worker", Action: "Publishes a reviewed status", Evidence: []string{"api:main.go:3-5"},
		})
	})
	result, err := w.DataFlow(context.Background(), "invoices", DataFlowOptions{})
	if err != nil {
		t.Fatal(err)
	}
	review := readReviewFixture(t, w, result.Path)
	if want := `| API (service) \[api\] | API (service) \[worker\] | Publishes a reviewed status |`; !strings.Contains(review, want) {
		t.Errorf("table does not distinguish the participants: %s", review)
	}
	source := siblingDraftFile(t, w, result.Path, "diagrams/data-flow.mmd")
	for _, want := range []string{`n1["API #40;service#41; #91;api#93;"]`, `n4["API #40;service#41; #91;worker#93;"]`} {
		if !strings.Contains(source, want) {
			t.Errorf("diagram missing %q: %s", want, source)
		}
	}
}

func TestDataFlow_MissingRendererDoesNotCarryStaleImage(t *testing.T) {
	w := dataFlowFixture(t)
	initial, err := w.DataFlow(context.Background(), "invoices", DataFlowOptions{})
	if err != nil {
		t.Fatal(err)
	}
	initialDir := filepath.Dir(initial.Path)
	for _, file := range []string{"data-flow.png", "data-flow.json", "infrastructure.mmd"} {
		if err := w.root.WriteFile(filepath.Join(initialDir, "diagrams", file), []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := w.DataFlow(context.Background(), "invoices", DataFlowOptions{Draft: filepath.Base(initialDir), Renderer: filepath.Join(t.TempDir(), "missing")})
	if err != nil || result.RenderError == nil || !strings.Contains(result.RenderError.Error(), "unavailable") || result.Path == initial.Path {
		t.Fatalf("renderer fallback = %+v, %v", result, err)
	}
	for _, extension := range []string{".png", ".json"} {
		name := filepath.Join(filepath.Dir(result.Path), "diagrams", "data-flow"+extension)
		if _, err := w.root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("new draft contains a stale asset %s: %v", name, err)
		}
	}
	if got := siblingDraftFile(t, w, result.Path, "diagrams/infrastructure.mmd"); got != "infrastructure.mmd" {
		t.Fatalf("infrastructure peer asset changed: %q", got)
	}
	if got := siblingDraftFile(t, w, initial.Path, "diagrams/data-flow.png"); got != "data-flow.png" {
		t.Fatalf("earlier draft changed: %q", got)
	}
	if review := readReviewFixture(t, w, result.Path); !strings.Contains(review, "| From | To |") || strings.Count(review, "<!-- agentwiki:data-flow:start -->") != 1 {
		t.Fatalf("fallback review unavailable: %s", review)
	}
}

func TestGenerateReview_CarriesSelectedDraftDiagramAssets(t *testing.T) {
	w := dataFlowFixture(t)
	initial, err := w.DataFlow(context.Background(), "invoices", DataFlowOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(initial.Path)
	for name, value := range map[string]string{"diagrams/infrastructure.mmd": "flowchart LR\n", "private.md": "Unreviewed local notes"} {
		if err := w.root.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	updated, err := w.GenerateReview(context.Background(), "invoices", ReviewOptions{Draft: filepath.Base(dir)})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"diagrams/data-flow.mmd", "diagrams/infrastructure.mmd"} {
		if before, after := siblingDraftFile(t, w, initial.Path, name), siblingDraftFile(t, w, updated.Path, name); before != after {
			t.Errorf("prose regeneration changed %s", name)
		}
	}
	if _, err := w.root.Lstat(filepath.Join(filepath.Dir(updated.Path), "private.md")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("prose regeneration copied disallowed draft content: %v", err)
	}
}

func TestDataFlow_RenderedAssetsMatchWordContract(t *testing.T) {
	w := dataFlowFixture(t)
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	options := DataFlowOptions{Renderer: fakeDiagramRenderer(t, pngBytes.Bytes())}
	result, err := w.DataFlow(context.Background(), "invoices", options)
	if err != nil || result.RenderError != nil {
		t.Fatalf("render diagram: %v, %v", err, result.RenderError)
	}
	source := siblingDraftFile(t, w, result.Path, "diagrams/data-flow.mmd")
	image := siblingDraftFile(t, w, result.Path, "diagrams/data-flow.png")
	var approval diagramApproval
	if err := json.Unmarshal([]byte(siblingDraftFile(t, w, result.Path, "diagrams/data-flow.json")), &approval); err != nil {
		t.Fatal(err)
	}
	if approval.SourceSHA256 != digestText(source) || approval.ImageSHA256 != digestText(image) || approval.Caption == "" {
		t.Fatalf("Word export approval = %+v", approval)
	}
	if _, err := png.Decode(strings.NewReader(image)); err != nil {
		t.Fatal(err)
	}
}

func TestDataFlow_InvalidPNGProvidesMermaidWithoutApproval(t *testing.T) {
	w := dataFlowFixture(t)
	result, err := w.DataFlow(context.Background(), "invoices", DataFlowOptions{Renderer: fakeDiagramRenderer(t, []byte("not a PNG"))})
	if err != nil || result.RenderError == nil || !strings.Contains(result.RenderError.Error(), "invalid or oversized PNG") {
		t.Fatalf("invalid render result = %+v, %v", result, err)
	}
	if source := siblingDraftFile(t, w, result.Path, "diagrams/data-flow.mmd"); !strings.Contains(source, "flowchart LR") {
		t.Fatal("invalid PNG prevented Mermaid staging")
	}
	for _, ext := range []string{".json", ".png"} {
		if _, err := w.root.Lstat(filepath.Join(filepath.Dir(result.Path), "diagrams/data-flow"+ext)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("invalid PNG was staged or approved: %v", err)
		}
	}
}

func fakeDiagramRenderer(t *testing.T, rendered []byte) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("optional renderer fixture uses a Unix shell script")
	}
	dir := t.TempDir()
	asset := filepath.Join(dir, "test.png")
	if err := os.WriteFile(asset, rendered, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTWIKI_TEST_RENDER_OUTPUT", asset)
	executable := filepath.Join(dir, "fake renderer; local fixture")
	const script = "#!/bin/sh\n[ \"$1\" = -i ] && [ \"$2\" = diagram.mmd ] && [ \"$3\" = -o ] && [ \"$4\" = diagram.png ] || exit 2\ncp \"$AGENTWIKI_TEST_RENDER_OUTPUT\" \"$4\"\n"
	if err := os.WriteFile(executable, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return executable
}

func TestMergeManagedSection_RejectsOverlap(t *testing.T) {
	review := "# Invoices\n\n<!-- agentwiki:data-flow:start -->\n<!-- agentwiki:infrastructure:start -->\nOwned by another team.\n<!-- agentwiki:infrastructure:end -->\n<!-- agentwiki:data-flow:end -->\n"
	if _, err := mergeManagedSection(review, dataFlowSection, "New diagram\n"); err == nil || !strings.Contains(err.Error(), "separately owned") {
		t.Fatalf("overlapping ownership check: %v", err)
	}
}

func dataFlowFixture(t *testing.T, edit ...func(*Manifest)) *Workspace {
	t.Helper()
	w := reviewFixture(t)
	bundle, err := w.LoadEvidence("invoices", "")
	if err != nil {
		t.Fatal(err)
	}
	manifest := bundle.Manifest
	manifest.Repositories[0].Label = `API "]["] --> ghost["<script> | %` + "\nService"
	manifest.Repositories[0].Boundary = "platform"
	manifest.Repositories[1].Boundary = "platform"
	manifest.Resources[0].Kind = "queue"
	manifest.Resources[0].Boundary = "platform"
	manifest.Resources = append(manifest.Resources, Resource{ID: "customer", Label: "Customer", Kind: "actor", Boundary: "external"})
	manifest.TrustBoundaries = []TrustBoundary{{ID: "platform", Label: "Platform | trusted"}, {ID: "external", Label: "External"}}
	manifest.Connections[0].DataCategories = []string{"invoice metadata | ID"}
	manifest.Connections[1].Evidence = append(manifest.Connections[1].Evidence, "owner:Business purpose")
	manifest.DataFlowUnknowns = []string{"What is the retention period?"}
	for _, apply := range edit {
		apply(&manifest)
	}
	bundle.Snapshot.ManifestHash, err = digest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	bundle.Snapshot.Digest, err = snapshotHash(bundle.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for file, value := range map[string]any{manifestFile: manifest, evidenceFile: bundle.Snapshot} {
		data, err := yaml.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.root.WriteFile(filepath.Join("projects/invoices", file), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func siblingDraftFile(t *testing.T, w *Workspace, review, path string) string {
	t.Helper()
	return readReviewFixture(t, w, filepath.Join(filepath.Dir(review), path))
}
