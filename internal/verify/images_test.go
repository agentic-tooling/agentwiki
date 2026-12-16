package verify

import (
	"reflect"
	"testing"
)

func TestImageVerificationResolvesMarkdownAndHTMLWithinWiki(t *testing.T) {
	content := []byte(`![relative](../assets/graph%20one.svg)
![balanced](../assets/graph(two).svg)
![reference][ Sketch ]
![missing][bad]
![external](https://example.invalid/graph.svg)
![escape](../../outside.svg)
<img src="../../outside.svg">
<img alt="space" src="../assets/graph one.svg">
\![escaped](missing.svg)
~~~md
![literal](missing.svg)
~~~~
[sketch]: <../assets/graph one.svg>
[bad]: missing.svg
`)
	known := map[string]struct{}{
		"assets/graph one.svg":  {},
		"assets/graph(two).svg": {},
	}
	var report Report
	report.checkImages("modules/m.md", content, known)
	var kinds []string
	var lines []int
	for _, finding := range report.Errors {
		kinds = append(kinds, finding.Code)
		lines = append(lines, finding.Line)
	}
	wantKinds := []string{"image_missing", "image_outside_wiki", "image_outside_wiki", "image_outside_wiki"}
	if !reflect.DeepEqual(kinds, wantKinds) || !reflect.DeepEqual(lines, []int{4, 5, 6, 7}) {
		t.Fatalf("image findings = %+v", report.Errors)
	}
}

func TestImageVerificationRecognizesWhitespaceAndNestedLabels(t *testing.T) {
	content := []byte(`![logo]( missing.svg )
![a [nested [child]] label](missing-nested.svg)
<img
 src="missing.png">
`)
	var report Report
	report.checkImages("index.md", content, map[string]struct{}{})
	var files []string
	var lines []int
	for _, finding := range report.Errors {
		if finding.Code != "image_missing" {
			t.Fatalf("unexpected image finding: %+v", finding)
		}
		files = append(files, finding.File)
		lines = append(lines, finding.Line)
	}
	want := []string{"missing.svg", "missing-nested.svg", "missing.png"}
	if !reflect.DeepEqual(files, want) || !reflect.DeepEqual(lines, []int{1, 2, 3}) {
		t.Fatalf("image findings = %+v, want missing %v", report.Errors, want)
	}
}

func TestImageVerificationRecognizesMultilineMarkdownDestinations(t *testing.T) {
	content := []byte(`![logo](
  missing-inline.svg
)
![logo][badge]
[badge]:
  missing-reference.svg
![with a title](
  missing-titled.svg
  "Title"
)
`)
	var report Report
	report.checkImages("index.md", content, map[string]struct{}{})
	if len(report.Errors) != 3 || report.Errors[0].File != "missing-inline.svg" || report.Errors[0].Line != 1 ||
		report.Errors[1].File != "missing-reference.svg" || report.Errors[1].Line != 4 ||
		report.Errors[2].File != "missing-titled.svg" || report.Errors[2].Line != 7 {
		t.Fatalf("image findings = %+v, want the missing inline and reference destinations", report.Errors)
	}
}
