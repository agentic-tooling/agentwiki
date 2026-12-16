package wiki

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/index"
)

func TestArchitectureSectionEvidenceIsBoundedDeterministicAndPurposeSpecific(t *testing.T) {
	idx := index.Loaded{
		Files: []index.FileRecord{
			{Path: "z/main.go", Kind: index.FileKindSource, Lines: 40},
			{Path: "z/components.go", Kind: index.FileKindSource, Lines: 40},
			{Path: "z/routes.go", Kind: index.FileKindSource, Lines: 40},
			{Path: "z/compose.yaml", Kind: index.FileKindConfig, Lines: 40},
			{Path: "z/secret.env", Kind: index.FileKindSecretLike, Lines: 20},
			{Path: "z/unknown.go", Kind: index.FileKindSource},
		},
		Symbols: []index.SymbolRecord{{File: "z/components.go", Name: "Store", Kind: "type", StartLine: 5, EndLine: 10, Exported: true}},
		Routes:  []index.RouteRecord{{File: "z/routes.go", Path: "/ready", Method: "GET", Handler: "Ready", StartLine: 12}},
		Configs: []index.ConfigRecord{{Path: "z/compose.yaml", Kind: "compose"}},
		Imports: []index.ImportRecord{{File: "z/routes.go", Target: strings.Repeat("oversized import", architecturePromptBytes), Kind: "external"}},
	}
	for i := range 40 {
		idx.Files = append(idx.Files, index.FileRecord{Path: fmt.Sprintf("a/noise/%02d.go", i), Kind: index.FileKindSource, Lines: 4})
	}
	type fixture struct{ file, fact string }
	want := []fixture{
		{"z/main.go", "main entry points"},
		{"z/components.go", `type "Store" at lines 5-10`},
		{"z/routes.go", `Route GET "/ready" handled by "Ready" at line 12`},
		{"z/compose.yaml", `Configuration kind "compose"`},
	}
	for i, section := range architectureSections {
		t.Run(section.name, func(t *testing.T) {
			evidence := indexedArchitectureFiles(idx.Snapshot())
			first := section.prompt(evidence)
			slices.Reverse(evidence)
			second := section.prompt(evidence)
			if first.text != second.text || len(first.files) > architectureFileLimit || len(first.text) > architecturePromptBytes-architectureRepairSpace || !first.truncated {
				t.Fatalf("unexpected prompt size, ordering, or truncation: %d bytes, %d files, truncated=%t", len(first.text), len(first.files), first.truncated)
			}
			if _, found := first.files[want[i].file]; !found || !strings.Contains(first.text, want[i].fact) {
				t.Fatalf("missing selected evidence for %+v", want[i])
			}
			for _, omitted := range []string{"z/secret.env", "z/unknown.go", "oversized import"} {
				if strings.Contains(first.text, omitted) {
					t.Fatalf("prompt includes omitted evidence %q", omitted)
				}
			}
			if section.name != "Data Flow" && strings.Contains(first.text, "Route GET") {
				t.Fatal("route evidence leaked into another section")
			}
		})
	}
}

func TestArchitectureSectionRejectsCitationsOutsideItsEvidenceAndHeadings(t *testing.T) {
	idx := index.Loaded{Files: []index.FileRecord{
		{Path: "selected.go", Lines: 5}, {Path: "elsewhere.go", Lines: 3},
	}}
	prompt := architectureSections[0].prompt(indexedArchitectureFiles(index.Snapshot{Files: idx.Files[:1]}))
	for _, test := range []struct {
		body  string
		valid bool
	}{
		{"Selected evidence `selected.go:1-3`.", true},
		{architectureNoEvidence, true},
		{"Selected evidence `selected.go:1-3` plus omitted evidence `elsewhere.go:1-2`.", false},
		{"Selected evidence `selected.go:1-3` plus invalid evidence `../elsewhere.go:1-2`.", false},
		{"Outside bounds `selected.go:1-6`.", false},
		{"`selected.go` — `Main` func (`selected.go:1-3`)", false},
		{"## Duplicate\n\nSelected evidence `selected.go:1-3`.", false},
		{"- > ## Duplicate\n\nSelected evidence `selected.go:1-3`.", false},
		{"> - 1. > ### Duplicate\n\nSelected evidence `selected.go:1-3`.", false},
		{"Selected evidence `selected.go:1-3`.\n\n```", false},
		{"Omitted line evidence.", false},
	} {
		if err := validateArchitectureSection(test.body, prompt, nil); (err == nil) != test.valid {
			t.Errorf("validateArchitectureSection(%q)=%v, want valid=%t", test.body, err, test.valid)
		}
	}
}
