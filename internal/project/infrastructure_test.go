package project

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestInfrastructure_AbsentStagesQuestionsWithoutRendering(t *testing.T) {
	w := workspaceFixture(t)
	if err := w.Init(); err != nil {
		t.Fatal(err)
	}
	if err := w.Add("invoices"); err != nil {
		t.Fatal(err)
	}
	result, err := w.Infrastructure(context.Background(), "invoices", InfrastructureOptions{Renderer: filepath.Join(t.TempDir(), "must-not-run")})
	if err != nil || result.RenderError != nil || result.Unavailable == "" {
		t.Fatalf("missing attestation: %+v, %v", result, err)
	}
	review := readReviewFixture(t, w, result.Path)
	if !strings.Contains(review, "No reviewed infrastructure attestation") || !strings.Contains(review, "Open infrastructure questions") || strings.Contains(review, "```mermaid") {
		t.Fatalf("missing infrastructure is not explicit: %s", review)
	}
	assertNoInfrastructureAssets(t, w, result)
}

func TestInfrastructure_EnvironmentsEvidenceAndRoleScope(t *testing.T) {
	w := dataFlowFixture(t)
	application, err := w.DataFlow(context.Background(), "invoices", DataFlowOptions{})
	if err != nil {
		t.Fatal(err)
	}
	appReview := readReviewFixture(t, w, application.Path)
	appSource := siblingDraftFile(t, w, application.Path, "diagrams/data-flow.mmd")
	input := infrastructureFixture()
	writeInfraFixture(t, w, input, true, "# Restricted local review comment: k8s-api.example.internal\n")
	if err := w.root.WriteFile(".agentwiki-local/invoices/provider-export.yaml", []byte("INTERNAL_EXPORT=10.2.3.4"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := w.Infrastructure(context.Background(), "invoices", InfrastructureOptions{
		Draft: filepath.Base(filepath.Dir(application.Path)), Local: true, AsOf: infrastructureTestDate(),
	})
	if err != nil || result.Unavailable != "" || result.RenderError != nil {
		t.Fatalf("generate infrastructure: %+v, %v", result, err)
	}
	review := readReviewFixture(t, w, result.Path)
	source := siblingDraftFile(t, w, result.Path, "diagrams/infrastructure.mmd")
	if !strings.Contains(review, "```mermaid\n"+source+"```\n") || strings.Contains(source, "e1n1 -->|\"Runs on\"| e2n2") || strings.Count(source, " -->|") != 2 {
		t.Fatalf("diagram does not preserve environment scope: %s", source)
	}
	if !strings.Contains(review, "| ---------------------- | ---------------------- | ----------------- | --------------------------------------- |") {
		t.Fatal("infrastructure table did not reserve the Word attestation column width")
	}
	for _, literal := range []string{`subgraph e1["Production #91;production#93;"]`, `subgraph e2["Staging #91;staging#93;"]`, `e1n1 -->|"Runs on"| e1n2`, `e2n1 -->|"Runs on"| e2n2`} {
		if !strings.Contains(source, literal) {
			t.Errorf("Mermaid missing %q: %s", literal, source)
		}
	}
	for _, literal := range []string{"Platform team attests", "Production uses isolated compute", "Staging uses a test runtime", "`api:main.go:3-5`", "Does the retention policy differ?", "Reviewed 2026-12-01", "Review by 2026-12-31"} {
		if !strings.Contains(review, literal) {
			t.Errorf("review missing %q", literal)
		}
	}
	before := removeInfrastructureSection(t, appReview)
	if after := removeInfrastructureSection(t, review); before != after || appSource != siblingDraftFile(t, w, result.Path, "diagrams/data-flow.mmd") {
		t.Fatal("infrastructure update changed the application role")
	}
	if readReviewFixture(t, w, "projects/invoices/review.md") != humanReview {
		t.Fatal("infrastructure update wrote the approved review")
	}
	for _, file := range []string{reviewFile, infrastructureInput, evidenceFile, "diagrams/infrastructure.mmd"} {
		if value := siblingDraftFile(t, w, result.Path, file); strings.Contains(value, "k8s-api.example.internal") || strings.Contains(value, "INTERNAL_EXPORT") {
			t.Errorf("%s leaked restricted notes", file)
		}
	}
	canonical := siblingDraftFile(t, w, result.Path, infrastructureInput)
	annotated := "# Restricted draft note: operator@private.example\n" + canonical
	attestationPath := filepath.Join(filepath.Dir(result.Path), infrastructureInput)
	if err := w.root.WriteFile(attestationPath, []byte(annotated), 0o600); err != nil {
		t.Fatal(err)
	}
	appUpdate, err := w.DataFlow(context.Background(), "invoices", DataFlowOptions{Draft: filepath.Base(filepath.Dir(result.Path))})
	if err != nil {
		t.Fatal(err)
	}
	newReview := readReviewFixture(t, w, appUpdate.Path)
	start, end, err := managedOffsets(review, infrastructureSection)
	if err != nil || !strings.Contains(newReview, review[start:end]) || source != siblingDraftFile(t, w, appUpdate.Path, "diagrams/infrastructure.mmd") ||
		siblingDraftFile(t, w, appUpdate.Path, infrastructureInput) != canonical {
		t.Fatal("application update changed infrastructure-owned Markdown, source, or attestation")
	}
	proseUpdate, err := w.GenerateReview(context.Background(), "invoices", ReviewOptions{Draft: filepath.Base(filepath.Dir(result.Path))})
	if err != nil {
		t.Fatal(err)
	}
	if got := siblingDraftFile(t, w, proseUpdate.Path, infrastructureInput); got != canonical {
		t.Fatal("prose regeneration did not preserve canonical attestation bytes")
	}
	if got := readReviewFixture(t, w, attestationPath); got != annotated {
		t.Fatal("partial updates modified the previous draft")
	}
}

func TestInfrastructure_StaleInputOmitsTopology(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		edit         func(*infrastructureAttestation)
	}{
		{"review expired", "past its review-by date", func(input *infrastructureAttestation) { input.ReviewBy = "2026-12-02" }},
		{"revision changed", "does not match the project's reviewed revisions", func(input *infrastructureAttestation) { input.Revisions["api"] = strings.Repeat("e", 40) }},
		{"cited worker revision changed", "does not match the project's reviewed revisions", func(input *infrastructureAttestation) {
			input.Revisions["worker"] = strings.Repeat("e", 40)
			input.Environments[0].Associations[0].Evidence = []string{"worker:main.go:3-5"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := dataFlowFixture(t)
			input := infrastructureFixture()
			tc.edit(&input)
			writeInfraFixture(t, w, input, false, "")
			result, err := w.Infrastructure(context.Background(), "invoices", InfrastructureOptions{AsOf: infrastructureTestDate(), Renderer: filepath.Join(t.TempDir(), "must-not-run")})
			if err != nil || result.RenderError != nil || !strings.Contains(result.Unavailable, tc.reason) {
				t.Fatalf("stale attestation: %+v, %v", result, err)
			}
			if review := readReviewFixture(t, w, result.Path); !strings.Contains(review, tc.reason) || strings.Contains(review, "isolated compute") {
				t.Fatalf("stale topology exposed or status missing: %s", review)
			}
			assertNoInfrastructureAssets(t, w, result)
		})
	}
}

func TestInfrastructure_CarryForwardRevalidatesSelectedEvidence(t *testing.T) {
	const restrictedReference = "api:token=synthetic"
	for _, tc := range []struct {
		name, issue string
		edit        func(*infrastructureAttestation)
	}{
		{"matching citation", "", func(input *infrastructureAttestation) {
			input.Environments[0].Associations[0].Evidence = []string{"api:main.go:4"}
		}},
		{"unrecorded citation", "absent from the recorded evidence", func(input *infrastructureAttestation) {
			input.Environments[0].Associations[0].Evidence = []string{restrictedReference}
		}},
		{"wrong pinned revision", "does not match the selected snapshot revisions", func(input *infrastructureAttestation) {
			input.Revisions["api"] = strings.Repeat("e", 40)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := dataFlowFixture(t)
			input := infrastructureFixture()
			writeInfraFixture(t, w, input, false, "")
			initial, err := w.Infrastructure(context.Background(), "invoices", InfrastructureOptions{AsOf: infrastructureTestDate()})
			if err != nil || initial.Unavailable != "" {
				t.Fatalf("initial approved attestation: %+v, %v", initial, err)
			}
			baseReview := readReviewFixture(t, w, initial.Path)
			previousDraft := filepath.Base(filepath.Dir(initial.Path))
			tc.edit(&input)
			data, err := yaml.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(filepath.Dir(initial.Path), infrastructureInput)
			if err := w.root.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			for _, command := range []struct {
				name string
				run  func() (string, error)
			}{
				{"prose", func() (string, error) {
					result, err := w.GenerateReview(context.Background(), "invoices", ReviewOptions{Draft: previousDraft})
					return result.Path, err
				}},
				{"data flow", func() (string, error) {
					result, err := w.DataFlow(context.Background(), "invoices", DataFlowOptions{Draft: previousDraft})
					return result.Path, err
				}},
			} {
				t.Run(command.name, func(t *testing.T) {
					path, err := command.run()
					if tc.issue == "" {
						if err != nil || siblingDraftFile(t, w, path, infrastructureInput) != string(data) {
							t.Fatalf("matching attestation was not carried canonically: %v", err)
						}
						return
					}
					if path != "" || err == nil || !strings.Contains(err.Error(), tc.issue) || strings.Contains(err.Error(), restrictedReference) {
						t.Fatalf("invalid carry-forward resulted in path %q and error %v", path, err)
					}
					entries, err := fs.ReadDir(w.root.FS(), ".agentwiki-local/invoices/drafts")
					if err != nil || len(entries) != 1 || readReviewFixture(t, w, initial.Path) != baseReview {
						t.Fatalf("failed carry-forward touched drafts or the original review: %v", err)
					}
				})
			}
		})
	}
}

func TestInfrastructure_RejectsUnsafeOrUnrecordedInputs(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		edit         func(*infrastructureAttestation)
	}{
		{"private IP address", "safe owner and scope", func(input *infrastructureAttestation) { input.Scope = "Route to 10.9.8.7/24" }},
		{"assigned IPv6 address", "safe owner and scope", func(input *infrastructureAttestation) { input.Scope = "Route address=fd00::1" }},
		{"colon-delimited IPv6 address", "unsafe text", func(input *infrastructureAttestation) {
			input.Environments[0].Statements[0].Text = "Gateway:fd00::2"
		}},
		{"private hostname", "unsafe label", func(input *infrastructureAttestation) { input.Environments[0].Nodes[0].Label = "sql.private.example" }},
		{"private credential", "unsafe text", func(input *infrastructureAttestation) {
			input.Environments[0].Statements[0].Text = "token=private-data"
		}},
		{"private resource identifier", "unsafe label", func(input *infrastructureAttestation) { input.Environments[0].Nodes[0].Label = "vpc-1234567890abc" }},
		{"provider credential key", "unsafe text", func(input *infrastructureAttestation) {
			input.Environments[0].Statements[0].Text = "AWS_SECRET_ACCESS_KEY=synthetic"
		}},
		{"cross-environment endpoint", "same environment", func(input *infrastructureAttestation) { input.Environments[1].Nodes[1].ID = "staging-runtime" }},
		{"cross-environment attestation", "statement declared in the same environment", func(input *infrastructureAttestation) { input.Environments[1].Statements[0].ID = "staging-only" }},
		{"unrecorded source range", "infrastructure attestation cites evidence absent from the recorded evidence in the selected snapshot", func(input *infrastructureAttestation) {
			input.Environments[0].Associations[0].Evidence = []string{"api:main.go:5-6"}
		}},
		{"unpinned cited repository", "without an attested revision", func(input *infrastructureAttestation) {
			input.Environments[0].Associations[0].Evidence = []string{"worker:main.go:3-5"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := dataFlowFixture(t)
			input := infrastructureFixture()
			tc.edit(&input)
			writeInfraFixture(t, w, input, true, "")
			result, err := w.Infrastructure(context.Background(), "invoices", InfrastructureOptions{Local: true, AsOf: infrastructureTestDate()})
			if err == nil || !strings.Contains(err.Error(), tc.reason) || result.Path != "" {
				t.Fatalf("unsafe input = %+v, %v, wanted %q", result, err, tc.reason)
			}
			if _, err := w.root.Lstat(".agentwiki-local/invoices/drafts"); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("rejected input left a draft: %v", err)
			}
		})
	}
}

func TestInfrastructure_AllowsMatchingRevisionAndSafeOperationalText(t *testing.T) {
	w := dataFlowFixture(t)
	input := infrastructureFixture()
	input.Revisions["worker"] = strings.Repeat("b", 40)
	input.Environments[0].Associations[0].Evidence = []string{"worker:main.go:3-5", "attestation:runtime"}
	input.Environments[0].Statements[0].Text = "On 2026-12-15 the runtime-west alias was reviewed for normal invoice processing."
	writeInfraFixture(t, w, input, false, "")
	result, err := w.Infrastructure(context.Background(), "invoices", InfrastructureOptions{AsOf: infrastructureTestDate()})
	if err != nil || result.Unavailable != "" {
		t.Fatalf("matching revision and safe prose were rejected: %+v, %v", result, err)
	}
	if review := readReviewFixture(t, w, result.Path); !strings.Contains(review, "`worker:main.go:3-5`") || !strings.Contains(review, "the runtime-west alias was reviewed") {
		t.Fatalf("review missing approved citation or prose: %s", review)
	}
}

func TestInfrastructure_RejectsRawPrivateFieldsAndAnchors(t *testing.T) {
	if _, err := parseInfrastructure([]byte("version: 1\nraw_credentials: secret\n")); err == nil || !strings.Contains(err.Error(), "unsupported fields") {
		t.Fatalf("unknown fields accepted: %v", err)
	}
	if _, err := parseInfrastructure([]byte("version: 1\nowner: &private Platform\nscope: *private\n")); err == nil || !strings.Contains(err.Error(), "without anchors") {
		t.Fatalf("anchors and aliases accepted: %v", err)
	}
}

func TestInfrastructure_DoesNotCopyPrivateOwnerAttributionFromContext(t *testing.T) {
	w := dataFlowFixture(t)
	bundle, err := w.LoadEvidence("invoices", "")
	if err != nil {
		t.Fatal(err)
	}
	const privateOwner = "operator@network.private.example"
	bundle.Owners[0].Owner = privateOwner
	bundle.Snapshot.Owners[0].Hash, err = digest(bundle.Owners[0])
	if err != nil {
		t.Fatal(err)
	}
	bundle.Snapshot.Digest, err = snapshotHash(bundle.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := yaml.Marshal(bundle.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	ctxName := "projects/invoices/context.md"
	ctx := strings.Replace(readReviewFixture(t, w, ctxName), "Business owner", privateOwner, 1)
	if err := w.root.WriteFile(ctxName, []byte(ctx), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.root.WriteFile("projects/invoices/evidence.yaml", snapshot, 0o644); err != nil {
		t.Fatal(err)
	}
	input := infrastructureFixture()
	input.Environments[0].Associations[0].Evidence = []string{"owner:Business purpose"}
	writeInfraFixture(t, w, input, false, "")
	result, err := w.Infrastructure(context.Background(), "invoices", InfrastructureOptions{AsOf: infrastructureTestDate()})
	if err == nil || !strings.Contains(err.Error(), "restricted owner attribution") || strings.Contains(err.Error(), privateOwner) || result.Path != "" {
		t.Fatalf("private attribution was not withheld: %+v, %v", result, err)
	}
}

func TestInfrastructure_FakeRendererWritesWordChecksumPair(t *testing.T) {
	w := dataFlowFixture(t)
	writeInfraFixture(t, w, infrastructureFixture(), false, "")
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	result, err := w.Infrastructure(context.Background(), "invoices", InfrastructureOptions{AsOf: infrastructureTestDate(), Renderer: fakeDiagramRenderer(t, pngBytes.Bytes())})
	if err != nil || result.RenderError != nil {
		t.Fatalf("rendered infrastructure: %+v, %v", result, err)
	}
	var approval diagramApproval
	if err := json.Unmarshal([]byte(siblingDraftFile(t, w, result.Path, "diagrams/infrastructure.json")), &approval); err != nil {
		t.Fatal(err)
	}
	if approval.SourceSHA256 != digestText(siblingDraftFile(t, w, result.Path, "diagrams/infrastructure.mmd")) ||
		approval.ImageSHA256 != digestText(siblingDraftFile(t, w, result.Path, "diagrams/infrastructure.png")) || approval.Caption != "Reviewed infrastructure" {
		t.Fatalf("Word checksum record = %+v", approval)
	}
}

func infrastructureFixture() infrastructureAttestation {
	makeEnvironment := func(id, label, statement string) infrastructureEnvironment {
		return infrastructureEnvironment{ID: id, Label: label,
			Nodes:        []infrastructureNode{{ID: "app", Kind: "deployment", Label: "Invoice API"}, {ID: "runtime", Kind: "compute", Label: "Application runtime"}},
			Associations: []infrastructureAssociation{{From: "app", To: "runtime", Relation: "Runs on", Evidence: []string{"attestation:runtime", "api:main.go:3-5"}}},
			Statements:   []infrastructureStatement{{ID: "runtime", Text: statement}},
			Unknowns:     []string{"Does the retention policy differ?"},
		}
	}
	return infrastructureAttestation{
		Version: 1, Owner: "Platform team", Scope: "Invoice API operations", ReviewedOn: "2026-12-01", ReviewBy: "2026-12-31",
		Revisions: map[string]string{"api": strings.Repeat("a", 40)},
		Environments: []infrastructureEnvironment{
			makeEnvironment("staging", "Staging", "Staging uses a test runtime."),
			makeEnvironment("production", "Production", "Production uses isolated compute."),
		},
	}
}

func infrastructureTestDate() time.Time { return time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC) }

func writeInfraFixture(t *testing.T, w *Workspace, input infrastructureAttestation, local bool, suffix string) {
	t.Helper()
	data, err := yaml.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	dir := "projects/invoices"
	if local {
		dir = ".agentwiki-local/invoices"
	}
	if err := w.root.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := w.root.WriteFile(filepath.Join(dir, infrastructureInput), append(data, suffix...), 0o600); err != nil {
		t.Fatal(err)
	}
}

func removeInfrastructureSection(t *testing.T, review string) string {
	t.Helper()
	start, end, err := managedOffsets(review, infrastructureSection)
	if err != nil || start < 0 || end < start {
		t.Fatalf("invalid infrastructure section: %v", err)
	}
	return review[:start] + review[end:]
}

func assertNoInfrastructureAssets(t *testing.T, w *Workspace, result InfrastructureResult) {
	t.Helper()
	for _, name := range []string{infrastructureInput, infrastructureStem + ".mmd", infrastructureStem + ".png", infrastructureStem + ".json"} {
		if _, err := w.root.Lstat(filepath.Join(filepath.Dir(result.Path), name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("unavailable infrastructure staged %s: %v", name, err)
		}
	}
}
