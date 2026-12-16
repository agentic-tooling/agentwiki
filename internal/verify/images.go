package verify

import (
	"html"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/markup"
)

var (
	markdownEscape  = regexp.MustCompile(`\\([[:punct:]])`)
	imageCodeFence  = regexp.MustCompile("^[ ]{0,3}(`{3,}|~{3,})(.*)$")
	imageInlineCode = regexp.MustCompile("`[^`\r\n]*`")
)

func (report *Report) checkImages(page string, content []byte, known map[string]struct{}) {
	lines := imageProseLines(string(content))
	definitions := markup.ImageDefinitions(lines)
	prose := imageInlineCode.ReplaceAllString(strings.Join(lines, "\n"), " ")
	line, offset := 1, 0
	for _, image := range markup.Images(prose) {
		line += strings.Count(prose[offset:image.Start], "\n")
		offset = image.Start
		if image.HasTarget {
			report.checkImage(page, line, image.Target, known)
		} else if target, exists := definitions[markup.ImageReferenceLabel(image.Reference)]; exists {
			report.checkImage(page, line, target, known)
		}
	}
}

func imageProseLines(content string) []string {
	lines := strings.Split(content, "\n")
	var fence string
	for i, line := range lines {
		match := imageCodeFence.FindStringSubmatch(line)
		if fence == "" && match != nil {
			fence = match[1]
			lines[i] = ""
		} else if fence != "" {
			lines[i] = ""
			if match != nil && strings.HasPrefix(match[1], fence) && strings.TrimSpace(match[2]) == "" {
				fence = ""
			}
		}
	}
	return lines
}

func (report *Report) checkImage(page string, line int, target string, known map[string]struct{}) {
	target = html.UnescapeString(markdownEscape.ReplaceAllString(target, "$1"))
	finding := Finding{Page: page, Line: line, File: target, Severity: "error"}
	resolved, local := wikiImagePath(page, target)
	if !local {
		finding.Code, finding.Message = "image_outside_wiki", "image must resolve inside the wiki directory"
	} else if _, exists := known[resolved]; !exists {
		finding.Code, finding.Message = "image_missing", "image file is missing from the wiki directory"
	} else {
		return
	}
	report.Errors = append(report.Errors, finding)
}

func wikiImagePath(page, target string) (string, bool) {
	parsed, err := url.Parse(target)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.Path == "" || path.IsAbs(parsed.Path) || strings.ContainsAny(parsed.Path, "\\\x00") {
		return "", false
	}
	resolved := path.Join(path.Dir(page), parsed.Path)
	if resolved == "." || resolved == ".." || strings.HasPrefix(resolved, "../") {
		return "", false
	}
	return resolved, true
}
