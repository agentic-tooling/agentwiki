package verify

import (
	"bytes"
	"sort"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/diagram"
)

// CheckDiagrams compares managed Mermaid sidecars and page embeds against the
// import graph. A scoped wiki may omit both an owner page and its sidecar.
func (report *Report) CheckDiagrams(expected diagram.Set, contents map[string][]byte) {
	for _, name := range expected.Paths() {
		artifact := expected[name]
		actual, exists := contents[name]
		_, ownerExists := contents[artifact.OwnerPage]
		if !exists && !ownerExists {
			continue
		}
		if !exists {
			report.Errors = append(report.Errors, Finding{Page: name, Line: 1, Severity: "error", Code: "diagram_missing", Message: "generated Mermaid sidecar is missing"})
		} else if !bytes.Equal(actual, []byte(artifact.Text)) {
			report.Errors = append(report.Errors, Finding{Page: name, Line: 1, Severity: "error", Code: "diagram_mismatch", Message: "Mermaid sidecar does not match the indexed import graph"})
		}
	}
	pages := make([]string, 0, len(contents))
	for page := range contents {
		if page == diagram.IndexPage || strings.HasPrefix(page, "modules/") {
			pages = append(pages, page)
		}
	}
	sort.Strings(pages)
	for _, page := range pages {
		content := contents[page]
		found := bytes.Count(content, []byte(diagram.Section))
		wanted := expected.EmbedFor(page)
		matches := bytes.Contains(content, []byte(wanted))
		if wanted != "" && !matches {
			name := diagram.ImportsPath
			if page != diagram.IndexPage {
				name = diagram.ModulePath(strings.TrimSuffix(strings.TrimPrefix(page, "modules/"), ".md"))
			}
			for _, format := range []string{"svg", "png"} {
				embed := expected.RenderedEmbedFor(page, diagram.ImagePath(name, format))
				matches = matches || bytes.Contains(content, []byte(embed))
			}
		}
		if (wanted == "" && found != 0) || (wanted != "" && (found != 1 || !matches)) {
			report.Errors = append(report.Errors, Finding{Page: page, Line: 1, Severity: "error", Code: "diagram_embed_mismatch", Message: "embedded Mermaid does not match the indexed import graph"})
		}
	}
	report.OK = len(report.Errors) == 0
}
