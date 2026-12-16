package wordexport

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const fixture = "../../examples/review-docx/projects/invoice"

func TestExport_DocsOnlyClone_ProducesWordReview(t *testing.T) {
	requirePandoc(t)
	project := copyFixture(t)
	before := readTestFile(t, filepath.Join(project, "review.md"))
	pkg := exportFixture(t, project, "")
	if !bytes.Equal(before, readTestFile(t, filepath.Join(project, "review.md"))) {
		t.Fatal("export modified approved Markdown")
	}

	document := string(pkg[documentPart])
	fragments := []string{
		`w:val="Title"`, "Invoice processing", "Table of Contents", "TOC ",
		`w:val="Heading1"`, `w:val="Heading2"`, "<w:tbl>", "<w:tblHeader",
		`w:val="ImageCaption"`,
		"Invoice IDs travel from the API through the queue to the worker.",
		"The staging services use a managed queue and archive storage.",
		"Retention", "Revision appendix",
	}
	position := 0
	for _, fragment := range fragments[:4] {
		index := strings.Index(document[position:], fragment)
		if index < 0 {
			t.Fatalf("expected ordered Word document fragment %q", fragment)
		}
		position += index + len(fragment)
	}
	for _, fragment := range fragments[4:] {
		if !strings.Contains(document, fragment) {
			t.Errorf("Word document is missing %q", fragment)
		}
	}
	for _, raw := range []string{"flowchart LR", "data:image", "context.md"} {
		if strings.Contains(document, raw) {
			t.Errorf("Word document retained export-only source %q", raw)
		}
	}
	if !strings.Contains(string(pkg[stylesPart]), `w:fill="E5F0F5"`) {
		t.Error("default evidence table is missing its header treatment")
	}
	relations := string(pkg[documentRels])
	if !strings.Contains(relations, "https://example.invalid/invoice-api/tree/1111111111111111111111111111111111111111") ||
		strings.Contains(relations, "context.md") {
		t.Error("Word should preserve revision hyperlinks and omit detached context links")
	}
	if !strings.Contains(document, "headerReference") || !strings.Contains(document, "footerReference") {
		t.Fatal("Word section is missing page furniture relationships")
	}
	header := string(pkg["word/agentwiki-header.xml"])
	footer := string(pkg["word/agentwiki-footer.xml"])
	if !strings.Contains(header, "Project review") || !strings.Contains(footer, `w:instr=" PAGE "`) {
		t.Error("Word is missing the running header or page field")
	}

	var embedded [][]byte
	for name, part := range pkg {
		if strings.HasPrefix(name, "word/media/") {
			embedded = append(embedded, part)
		}
	}
	if len(embedded) != 2 || strings.Count(document, "r:embed=") != 2 {
		t.Fatalf("expected two attached, referenced images, got %d package images", len(embedded))
	}
	for _, name := range []string{"data-flow.png", "infrastructure.png"} {
		approved := readTestFile(t, filepath.Join(project, "diagrams", name))
		if !slices.ContainsFunc(embedded, func(actual []byte) bool { return bytes.Equal(actual, approved) }) {
			t.Errorf("did not embed the exact approved bytes of %s", name)
		}
	}
}

func TestPrepareReview_OnlyIgnoresExactManagedSections(t *testing.T) {
	for _, tc := range []struct {
		markup string
		accept bool
	}{
		{"<!-- agentwiki:review:start -->", true},
		{"<!-- agentwiki:review:end -->", true},
		{"<!-- agentwiki:data-flow:start -->", true},
		{"<!-- agentwiki:data-flow:end -->", true},
		{"<!-- agentwiki:infrastructure:start -->", true},
		{"<!-- agentwiki:infrastructure:end -->", true},
		{"<!-- agentwiki:other:start -->", false},
		{"<!-- agentwiki:review:start --><div>extra</div>", false},
	} {
		source, err := json.Marshal(pandocDocument{Blocks: []node{
			{"t": "Header", "c": []any{1, []any{}, []node{{"t": "Str", "c": "Test"}}}},
			{"t": "RawBlock", "c": []string{"html", tc.markup}},
			{"t": "Para", "c": []node{{"t": "Str", "c": "Retained"}}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		out, err := prepareReview(source, nil)
		if tc.accept {
			if err != nil || bytes.Contains(out, []byte("RawBlock")) || !bytes.Contains(out, []byte("Retained")) {
				t.Errorf("expected only the marker %q to be removed, got %s, %v", tc.markup, out, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "raw markup") {
			t.Errorf("expected %q to be rejected as raw markup, got %v", tc.markup, err)
		}
	}
}

func TestExport_ManagedReview_KeepsContentWithoutSectionMarkers(t *testing.T) {
	requirePandoc(t)
	project := copyFixture(t)
	editReview(t, project, func(review string) string {
		return strings.NewReplacer(
			"## Purpose and scope", "<!-- agentwiki:review:start -->\n\n## Purpose and scope",
			"### Data flow", "<!-- agentwiki:review:end -->\n\n<!-- agentwiki:data-flow:start -->\n\n### Data flow",
			"## Infrastructure", "<!-- agentwiki:data-flow:end -->\n\n<!-- agentwiki:infrastructure:start -->\n\n## Infrastructure",
			"## Open questions", "<!-- agentwiki:infrastructure:end -->\n\n## Open questions",
		).Replace(review)
	})
	before := readTestFile(t, filepath.Join(project, "review.md"))
	document := string(exportFixture(t, project, "")[documentPart])
	if strings.Contains(document, "agentwiki:") || strings.Count(document, "r:embed=") != 2 {
		t.Fatal("expected both diagrams without section markers")
	}
	for _, want := range []string{"Purpose and scope", "Data flow", "Infrastructure", "Open questions", "Revision appendix"} {
		if !strings.Contains(document, want) {
			t.Errorf("managed review lost %q", want)
		}
	}
	if !bytes.Equal(before, readTestFile(t, filepath.Join(project, "review.md"))) {
		t.Fatal("export changed the Markdown or its section markers")
	}
}

func TestExport_OptionalInfrastructureAbsent_OmitsSectionAndImage(t *testing.T) {
	requirePandoc(t)
	project := copyFixture(t)
	for _, ext := range []string{".json", ".mmd", ".png"} {
		if err := os.Remove(filepath.Join(project, "diagrams", "infrastructure"+ext)); err != nil {
			t.Fatal(err)
		}
	}
	editReview(t, project, func(review string) string {
		start := strings.Index(review, "## Infrastructure")
		end := strings.Index(review, "## Open questions")
		return review[:start] + review[end:]
	})
	pkg := exportFixture(t, project, "")
	document := string(pkg[documentPart])
	if strings.Contains(document, "staging") || strings.Contains(document, "Infrastructure") ||
		!strings.Contains(document, "Open questions") || strings.Count(document, "r:embed=") != 1 {
		t.Fatal("export should retain the open question and include only the approved data-flow diagram")
	}
}

func TestExport_WordTOC_CachesLinkedHeadingsWithoutPageNumbers(t *testing.T) {
	requirePandoc(t)
	project := copyFixture(t)
	editReview(t, project, func(review string) string {
		return strings.Replace(review, "### Data flow", "### **Data** flow & boundaries", 1)
	})
	pkg := exportFixture(t, project, "")
	document := string(pkg[documentPart])
	_, after, found := strings.Cut(document, "<w:sdtContent>")
	contents, body, closed := strings.Cut(after, "</w:sdtContent>")
	if !found || !closed {
		t.Fatal("native table of contents content control is missing")
	}
	links := regexp.MustCompile(`<w:hyperlink w:anchor="([^"]+)"><w:r>.*?<w:t[^>]*>([^<]+)</w:t>`).FindAllStringSubmatch(contents, -1)
	var titles []string
	for _, link := range links {
		titles = append(titles, link[2])
		if !strings.Contains(body, `w:name="`+link[1]+`"`) {
			t.Errorf("table of contents anchor %q does not point to a heading bookmark", link[1])
		}
	}
	wantTitles := []string{"Purpose and scope", "Components", "Request walkthrough", "Data flow &amp; boundaries",
		"Infrastructure", "Open questions", "Revision appendix"}
	if !slices.Equal(titles, wantTitles) {
		t.Fatalf("cached heading links = %v, want %v", titles, wantTitles)
	}
	if strings.Count(contents, `w:val="TOC1"`) != 6 || strings.Count(contents, `w:val="TOC2"`) != 1 ||
		!bytes.Contains(pkg[stylesPart], []byte(`w:styleId="TOC2"`)) {
		t.Error("cached TOC lost the heading hierarchy")
	}
	for _, field := range []string{`w:fldCharType="begin"`, "TOC ", `w:fldCharType="separate"`, `w:fldCharType="end"`} {
		if !strings.Contains(contents, field) {
			t.Errorf("cached TOC lost the native field markup %q", field)
		}
	}
	if strings.Contains(contents, "PAGEREF") || strings.Contains(contents, "w:tab") || strings.Contains(contents, "w:dirty") {
		t.Error("cached TOC should contain headings without precomputed pages or automatic refresh flags")
	}
	if err := pkg.checkResources(); err != nil {
		t.Fatalf("cached field should be valid within the Word package: %v", err)
	}
}

func TestMakeFieldsManual_DisablesAutomaticUpdatesAndRetainsFields(t *testing.T) {
	source := `<w:settings xmlns:w="` + wordNS + `"><w:updateFields w:val="true"/><w:test>preserve</w:test></w:settings>`
	settings, err := makeFieldsManual([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(settings), "updateFields") || !strings.Contains(string(settings), "<w:test>preserve</w:test>") {
		t.Fatalf("automatic settings update should be removed, got %s", settings)
	}
	source = `<main:ftr xmlns:main="` + wordNS + `"><main:fldSimple main:dirty='true' main:instr=" PAGE " /></main:ftr>`
	footer, err := makeFieldsManual([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	page, err := wordFields(footer)
	if err != nil || !page || strings.Contains(string(footer), "dirty") {
		t.Fatalf("PAGE field must be retained without dirty flag: %s, %v", footer, err)
	}
}

func TestExport_UnapprovedAsset_LeavesPreviousOutput(t *testing.T) {
	tests := []struct {
		name  string
		file  string
		write string
		want  string
	}{
		{"missing required PNG", "data-flow.png", "", "data-flow.png"},
		{"missing optional PNG when infrastructure is referenced", "infrastructure.png", "", "infrastructure.png"},
		{"changed source", "data-flow.mmd", "flowchart TD\n", "source SHA-256 mismatch"},
		{"changed image", "data-flow.png", "other PNG", "image SHA-256 mismatch"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			project := copyFixture(t)
			asset := filepath.Join(project, "diagrams", test.file)
			switch test.write {
			case "":
				if err := os.Remove(asset); err != nil {
					t.Fatal(err)
				}
			case "other PNG":
				writeTestFile(t, asset, readTestFile(t, filepath.Join(project, "diagrams", "infrastructure.png")))
			default:
				writeTestFile(t, asset, []byte(test.write))
			}
			output := filepath.Join(t.TempDir(), "review.docx")
			writeTestFile(t, output, []byte("prior review"))
			err := exportProject(t, project, Options{OutputPath: output})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected %q, got %v", test.want, err)
			}
			if string(readTestFile(t, output)) != "prior review" {
				t.Fatal("failed export overwrote the prior output")
			}
		})
	}
}

func TestExport_UnsafeOrStaleMarkdown_RejectsBeforePublishing(t *testing.T) {
	requirePandoc(t)
	tests := []struct {
		name    string
		old     string
		replace string
		want    string
	}{
		{"remote image", "diagrams/infrastructure.png", "https://example.invalid/picture.png", "approved project diagram PNG"},
		{"parent image", "diagrams/infrastructure.png", "../outside.png", "approved project diagram PNG"},
		{"escaping link", "context.md#retention", "file:///tmp/private.md", "HTTP(S) URL"},
		{"raw image", "![Invoice staging infrastructure](diagrams/infrastructure.png)", `<img src="https://example.invalid/picture.png">`, "raw markup"},
		{"modified Mermaid", "Invoice queue]", "Wrong destination]", "Mermaid block must match"},
		{"duplicate diagram", "## Open questions", "![Duplicate](diagrams/infrastructure.png)\n\n## Open questions", "duplicate infrastructure diagram"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			project := copyFixture(t)
			editReview(t, project, func(review string) string {
				return strings.Replace(review, test.old, test.replace, 1)
			})
			output := filepath.Join(t.TempDir(), "review.docx")
			err := exportProject(t, project, Options{OutputPath: output})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected %q, got %v", test.want, err)
			}
			if _, err := os.Stat(output); !os.IsNotExist(err) {
				t.Fatalf("export published an output after failure: %v", err)
			}
		})
	}
}

func TestExport_ReferenceDOCX_PreservesHeaderAndAddsPageField(t *testing.T) {
	requirePandoc(t)
	project := copyFixture(t)
	template := exportFixture(t, project, "")
	template["word/agentwiki-header.xml"] = bytes.Replace(template["word/agentwiki-header.xml"],
		[]byte("Project review"), []byte("Custom project header"), 1)
	template["word/agentwiki-footer.xml"] = bytes.Replace(template["word/agentwiki-footer.xml"],
		[]byte(pageField), []byte(`<w:r><w:t>Custom project footer</w:t></w:r>`), 1)
	referencePath := writeReference(t, template)
	pkg := exportFixture(t, project, referencePath)
	if !pkgContains(pkg, "Custom project header") || !pkgContains(pkg, "Custom project footer") {
		t.Fatal("custom reference header or footer did not survive conversion")
	}
	for name, content := range pkg {
		if strings.HasPrefix(name, "word/") && bytes.Contains(content, []byte("Custom project footer")) {
			if !bytes.Contains(content, []byte(pageField)) {
				t.Error("reference footer should receive a PAGE field")
			}
		}
	}
}

func TestExport_ReferenceDOCXRejectsExternalResources(t *testing.T) {
	requirePandoc(t)
	project := copyFixture(t)
	template := exportFixture(t, project, "")
	relation := `<Relationship Type="` + officeRels + `image" Id="testResource" Target="https://example.invalid/image.png" TargetMode="External"/>`
	template[documentRels] = bytes.Replace(template[documentRels], []byte("</Relationships>"), []byte(relation+"</Relationships>"), 1)
	err := exportProject(t, project, Options{
		OutputPath:    filepath.Join(t.TempDir(), "review.docx"),
		ReferenceDOCX: writeReference(t, template),
	})
	if err == nil || !strings.Contains(err.Error(), "validate reference DOCX") ||
		!strings.Contains(err.Error(), "external resource") {
		t.Fatalf("expected external resource rejection, got %v", err)
	}
}

func TestExport_PandocUnavailable_ReportsOptionalDependency(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	err := exportProject(t, fixture, Options{OutputPath: filepath.Join(t.TempDir(), "review.docx")})
	if err == nil || !strings.Contains(err.Error(), "install Pandoc locally") {
		t.Fatalf("expected missing converter message, got %v", err)
	}
}

func requirePandoc(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("pandoc"); err != nil {
		t.Skip("local Pandoc unavailable")
	}
}

func copyFixture(t *testing.T) string {
	t.Helper()
	project := t.TempDir()
	if err := os.CopyFS(project, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	return project
}

func editReview(t *testing.T, project string, edit func(string) string) {
	t.Helper()
	path := filepath.Join(project, "review.md")
	text := string(readTestFile(t, path))
	modified := edit(text)
	if modified == text {
		t.Fatal("fixture amendment did not apply")
	}
	writeTestFile(t, path, []byte(modified))
}

func exportFixture(t *testing.T, project, reference string) wordPackage {
	t.Helper()
	output := filepath.Join(t.TempDir(), "review.docx")
	if err := exportProject(t, project, Options{OutputPath: output, ReferenceDOCX: reference}); err != nil {
		t.Fatal(err)
	}
	pkg, err := openPackage(readTestFile(t, output))
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func exportProject(t *testing.T, project string, options Options) error {
	t.Helper()
	root, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	return Export(context.Background(), root, options)
}

func writeReference(t *testing.T, template wordPackage) string {
	t.Helper()
	content, err := template.archive()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "reference.docx")
	writeTestFile(t, file, content)
	return file
}

func readTestFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func pkgContains(pkg wordPackage, search string) bool {
	for _, part := range pkg {
		if bytes.Contains(part, []byte(search)) {
			return true
		}
	}
	return false
}
