package render

import (
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/verify"
)

func TestPageLinksRoundTripEscapesLiteralCitationPaths(t *testing.T) {
	const source = "src/[id]/page name.tsx"
	const citation = "`" + source + ":3-4`"
	const markdown = "| File |\n| --- |\n| " + citation + " |\n\n[Wiki index](../index.md)\n"
	const head = "0123456789012345678901234567890123456789"
	const repoURL = "https://github.example/owner/repo"
	for _, test := range []struct {
		name string
		page string
		want string
	}{
		{config.LinkRelative, "modules/a.md", "[" + citation + "](../../../../../src/%5Bid%5D/page%20name.tsx#L3-L4)"},
		{config.LinkGitHub, "modules/a.md", "[" + citation + "](" + repoURL + "/blob/" + head + "/src/%5Bid%5D/page%20name.tsx#L3-L4)"},
		{config.LinkObsidian, "modules/a.md", "[[src/%5Bid%5D/page%20name.tsx\\|`src/\\[id\\]/page name.tsx:3-4`]]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			links := config.Links{Style: test.name, RepoURL: repoURL}
			styled, err := PageLinks(markdown, "docs/team/wiki-state", test.page, head, links)
			if err != nil || !strings.Contains(styled, test.want) {
				t.Fatalf("rendered = %q, err = %v, want %q", styled, err, test.want)
			}
			citations := verify.ParseMarkdown(test.page, []byte(styled))
			if len(citations) != 1 || citations[0].File != source || citations[0].StartLine != 3 || citations[0].EndLine != 4 {
				t.Fatalf("citations = %+v", citations)
			}
			if again, err := PageLinks(styled, "docs/team/wiki-state", test.page, head, links); err != nil || again != styled {
				t.Fatalf("repeat rendered = %q, err = %v", again, err)
			}
			if raw, err := PageLinks(styled, "docs/team/wiki-state", test.page, head, config.Links{}); err != nil || raw != markdown {
				t.Fatalf("unstyled = %q, err = %v, want original", raw, err)
			}
		})
	}
	rootPage := "`src/[id]/page name.tsx:3-4`"
	if styled, err := PageLinks(rootPage, "docs/team/wiki-state", "index.md", head, config.Links{Style: config.LinkRelative}); err != nil ||
		!strings.Contains(styled, "(../../../../src/%5Bid%5D/page%20name.tsx#L3-L4)") {
		t.Fatalf("index citation = %q, err = %v", styled, err)
	}
}

func TestPageLinksPreservesSymbolCitationChecks(t *testing.T) {
	const doc = "`src/[id]/page.tsx` — `Page` func (`src/[id]/page.tsx:2-3`)"
	styled, err := PageLinks(doc, ".agentwiki", "quickstart.md", "", config.Links{Style: config.LinkRelative})
	if err != nil {
		t.Fatal(err)
	}
	citations := verify.ParseMarkdown("quickstart.md", []byte(styled))
	if len(citations) != 1 || citations[0].Symbol != "Page" || citations[0].File != "src/[id]/page.tsx" || citations[0].StartLine != 2 || citations[0].EndLine != 3 {
		t.Fatalf("citations = %+v for %q", citations, styled)
	}
}

func TestPageLinksReplacesAnExistingCitationDestination(t *testing.T) {
	markdown := "See [`app.go:2-3`](https://old.example/app(1).go#L2-L3)."
	styled, err := PageLinks(markdown, ".agentwiki", "index.md", "", config.Links{Style: config.LinkRelative})
	if err != nil || styled != "See [`app.go:2-3`](../../app.go#L2-L3)." {
		t.Fatalf("restyled link = %q, err = %v", styled, err)
	}
}

func TestPageLinksRewritesCitationsWithinAnEnclosingLabel(t *testing.T) {
	for _, original := range []string{
		"[See `main.go:1-3` and `lib.go:5-6`](https://example.org)",
		"[[example|See `main.go:1-3` and `lib.go:5-6`]]",
	} {
		styled, err := PageLinks(original, ".agentwiki", "index.md", "", config.Links{Style: config.LinkRelative})
		if err != nil || styled != "See [`main.go:1-3`](../../main.go#L1-L3) and [`lib.go:5-6`](../../lib.go#L5-L6)" {
			t.Errorf("restyled %q as %q, err = %v", original, styled, err)
		}
	}
}
