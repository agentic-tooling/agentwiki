package render

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/markup"
	"github.com/agentic-tooling/agentwiki/internal/verify"
)

var sourceRevision = regexp.MustCompile(`^[[:xdigit:]]{7,64}$`)

// PageLinks renders both citations and wiki navigation from their common
// Markdown representation. Applying it again changes existing wrappers in place.
func PageLinks(markdown, wikiDir, page, sourceHead string, links config.Links) (string, error) {
	if links.Style == config.LinkGitHub && !sourceRevision.MatchString(sourceHead) {
		return "", fmt.Errorf("%s: links.style github requires a recorded Git source head", page)
	}
	markdown = markup.UnwrapCitations(markdown)
	markdown, err := renderWikiLinks(markdown, page, links.Style == config.LinkObsidian)
	if err != nil || links.StyleOrDefault() == config.LinkNone {
		return markdown, err
	}
	citations := verify.ParseMarkdown(page, []byte(markdown))
	sort.SliceStable(citations, func(i, j int) bool { return citations[i].Span[0] < citations[j].Span[0] })
	var b strings.Builder
	last := 0
	for _, citation := range citations {
		start, end := citation.Span[0], citation.Span[1]
		if citation.StartLine <= 0 || start < last || start == end {
			continue
		}
		label := markdown[start:end]
		// A harness can provide a larger Markdown link containing a citation.
		// Avoid nesting a second link in that label.
		if start > 0 && markdown[start-1] == '[' && strings.HasPrefix(markdown[end:], "](") {
			continue
		}
		b.WriteString(markdown[last:start])
		switch links.Style {
		case config.LinkObsidian:
			b.WriteString(markup.Obsidian(markup.EscapePath(citation.File), label, markup.InTable(markdown, start)))
		case config.LinkRelative, config.LinkGitHub:
			target := links.RepoURL + "/blob/" + sourceHead + "/" + markup.EscapePath(citation.File)
			if links.Style == config.LinkRelative {
				target, err = relativeLink(path.Dir(path.Join(wikiDir, "wiki", page)), citation.File)
				if err != nil {
					return "", err
				}
			}
			fmt.Fprintf(&b, "[%s](%s#L%d", label, target, citation.StartLine)
			if citation.EndLine != citation.StartLine {
				fmt.Fprintf(&b, "-L%d", citation.EndLine)
			}
			b.WriteByte(')')
		}
		last = end
	}
	b.WriteString(markdown[last:])
	return b.String(), nil
}

func renderWikiLinks(markdown, page string, obsidian bool) (string, error) {
	var b strings.Builder
	last := 0
	for _, link := range markup.WikiLinks(page, markdown) {
		if link.Obsidian == obsidian || link.Start < last {
			continue
		}
		b.WriteString(markdown[last:link.Start])
		stem := strings.TrimSuffix(link.Target, path.Ext(link.Target))
		label := link.Label
		if obsidian {
			if label == path.Base(stem) {
				label = ""
			}
			b.WriteString(markup.Obsidian(linkAnchor(markup.EscapePath(stem), link.Anchor), label, markup.InTable(markdown, link.Start)))
		} else {
			target, err := relativeLink(path.Dir(page), link.Target)
			if err != nil {
				return "", err
			}
			if label == "" {
				label = path.Base(stem)
			}
			label = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`).Replace(label)
			fmt.Fprintf(&b, "[%s](%s)", label, linkAnchor(target, link.Anchor))
		}
		last = link.End
	}
	b.WriteString(markdown[last:])
	return b.String(), nil
}

func linkAnchor(target, anchor string) string {
	if anchor != "" {
		return target + "#" + anchor
	}
	return target
}

func relativeLink(from, to string) (string, error) {
	relative, err := filepath.Rel(filepath.FromSlash(from), filepath.FromSlash(to))
	if err != nil {
		return "", fmt.Errorf("relative wiki link from %s to %s: %w", from, to, err)
	}
	return markup.EscapePath(filepath.ToSlash(relative)), nil
}
