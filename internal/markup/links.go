// Package markup recognizes the Markdown and Obsidian links AgentWiki emits.
package markup

import (
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
)

var (
	markdownLabel = regexp.MustCompile("\\[((?:\\\\.|`[^`\\r\\n]*`|[^\\]\\\\`\\r\\n])*)\\]\\(")
	markdownLink  = regexp.MustCompile(`\[((?:\\.|[^\]\\\r\n])*)\]\(([^()\s]+)\)`)
	obsidianLink  = regexp.MustCompile(`\[\[([^\]\\|\r\n]+)(?:\\?\|((?:\\.|[^\]\\\r\n])*))?\]\]`)
	citationSpan  = regexp.MustCompile("`[^`\\r\\n]+:\\d+-\\d+`")
)

// UnwrapCitations keeps the citation text and drops its link wrapper so that
// verification and re-rendering use the same underlying evidence grammar.
func UnwrapCitations(markdown string) string {
	var b strings.Builder
	last := 0
	for _, match := range markdownLabel.FindAllStringSubmatchIndex(markdown, -1) {
		label := markdown[match[2]:match[3]]
		if match[0] < last || !citationSpan.MatchString(label) {
			continue
		}
		if match[0] > 0 && markdown[match[0]-1] == '!' {
			continue
		}
		end := linkEnd(markdown, match[1])
		if end < 0 {
			continue
		}
		b.WriteString(markdown[last:match[0]])
		b.WriteString(label)
		last = end
	}
	if last > 0 {
		b.WriteString(markdown[last:])
		markdown = b.String()
	}
	return obsidianLink.ReplaceAllStringFunc(markdown, func(raw string) string {
		parts := obsidianLink.FindStringSubmatch(raw)
		if label := unescapeAlias(parts[2]); citationSpan.MatchString(label) {
			return label
		}
		return raw
	})
}

func linkEnd(markdown string, start int) int {
	depth := 1
	for i := start; i < len(markdown); i++ {
		switch markdown[i] {
		case '\n', '\r':
			return -1
		case '\\':
			i++
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

type WikiLink struct {
	Start, End int
	Target     string // Wiki-root-relative path, with a .md extension.
	Anchor     string
	Label      string
	Obsidian   bool
}

// WikiLinks recognizes generated wiki destinations in either syntax.
func WikiLinks(page, markdown string) []WikiLink {
	var links []WikiLink
	for _, match := range markdownLink.FindAllStringSubmatchIndex(markdown, -1) {
		target, anchor, _ := strings.Cut(markdown[match[4]:match[5]], "#")
		if target == "" || strings.HasPrefix(target, "/") || strings.Contains(target, ":") {
			continue
		}
		decoded, err := url.PathUnescape(target)
		if err != nil {
			continue
		}
		resolved := path.Join(path.Dir(page), decoded)
		if isWikiPage(resolved) {
			links = append(links, WikiLink{Start: match[0], End: match[1], Target: resolved, Anchor: anchor, Label: unescapeAlias(markdown[match[2]:match[3]])})
		}
	}
	for _, match := range obsidianLink.FindAllStringSubmatchIndex(markdown, -1) {
		label := ""
		if match[4] >= 0 {
			label = unescapeAlias(markdown[match[4]:match[5]])
			if label != "" && citationSpan.FindString(label) == label {
				continue
			}
		}
		target, anchor, _ := strings.Cut(markdown[match[2]:match[3]], "#")
		decoded, err := url.PathUnescape(target)
		if err != nil || decoded == "" || strings.HasPrefix(decoded, "/") || strings.Contains(decoded, ":") {
			continue
		}
		resolved := path.Clean(decoded)
		if !strings.EqualFold(path.Ext(resolved), ".md") {
			resolved += ".md"
		}
		if isWikiPage(resolved) {
			links = append(links, WikiLink{Start: match[0], End: match[1], Target: resolved, Anchor: anchor, Label: label, Obsidian: true})
		}
	}
	sort.Slice(links, func(i, j int) bool { return links[i].Start < links[j].Start })
	return links
}

func isWikiPage(target string) bool {
	switch target {
	case "index.md", "quickstart.md", "source-map.md", "architecture.md":
		return true
	default:
		return strings.HasPrefix(target, "modules/") && strings.EqualFold(path.Ext(target), ".md")
	}
}

func escapeAlias(label string) string {
	return strings.NewReplacer(`\`, `\\`, `|`, `\|`, `[`, `\[`, `]`, `\]`).Replace(label)
}

func unescapeAlias(label string) string {
	return strings.NewReplacer(`\\`, `\`, `\|`, `|`, `\[`, `[`, `\]`, `]`).Replace(label)
}

// EscapePath escapes a slash-separated link destination while keeping slashes
// and parent traversals used by generated relative links.
func EscapePath(target string) string {
	segments := strings.Split(target, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/")
}

func Obsidian(target, label string, table bool) string {
	if label == "" {
		return "[[" + target + "]]"
	}
	separator := "|"
	if table {
		separator = `\|`
	}
	return "[[" + target + separator + escapeAlias(label) + "]]"
}

func InTable(markdown string, offset int) bool {
	lineStart := strings.LastIndexByte(markdown[:offset], '\n') + 1
	return strings.HasPrefix(strings.TrimSpace(markdown[lineStart:offset]), "|")
}
