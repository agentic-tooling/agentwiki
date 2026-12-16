package markup

import (
	"regexp"
	"sort"
	"strings"
)

const imageDestination = `(?:<([^>\r\n]*)>|((?:\\.|[^()\s\\]|\((?:\\.|[^()\\\r\n])*\))+))`
const imageLinkSpace = `[ \t]*(?:\r?\n[ \t]*)?`
const imageTitle = `(?:[ \t]+|[ \t]*\r?\n[ \t]*)(?:"(?:\\.|[^"\\\r\n])*"|'(?:\\.|[^'\\\r\n])*'|\((?:\\.|[^()\\\r\n])*\))`

var (
	inlineImageTarget = regexp.MustCompile(`^\((?:` + imageLinkSpace + imageDestination + `(?:` + imageTitle + `)?)?` + imageLinkSpace + `\)`)
	imageDefinition   = regexp.MustCompile(`^ {0,3}\[((?:\\.|[^\]\\\r\n])*)\]:` + imageLinkSpace + imageDestination)
	htmlImage         = regexp.MustCompile(`(?i)<img\b[^>]*?\ssrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))[^>]*>`)
)

type Image struct {
	Start, End int
	Target     string
	Reference  string
	HasTarget  bool
}

// Images locates Markdown image syntax and HTML img tags.
func Images(content string) []Image {
	var images []Image
	for offset := 0; offset < len(content); {
		start := strings.Index(content[offset:], "![")
		if start < 0 {
			break
		}
		start += offset
		offset = start + 2
		if escapedMarkup(content, start) {
			continue
		}
		end := imageLabelEnd(content, start+1)
		if end < 0 {
			continue
		}
		image := Image{Start: start, End: end, Reference: content[start+2 : end-1]}
		if match := inlineImageTarget.FindStringSubmatch(content[end:]); match != nil {
			image.End += len(match[0])
			image.Target = imageTarget(match[1:])
			image.HasTarget = true
		} else if refEnd := imageLabelEnd(content, end); refEnd >= 0 {
			image.End = refEnd
			if label := content[end+1 : refEnd-1]; label != "" {
				image.Reference = label
			}
		}
		images = append(images, image)
		offset = image.End
	}
	for _, match := range htmlImage.FindAllStringSubmatchIndex(content, -1) {
		image := Image{Start: match[0], End: match[1], HasTarget: true}
		for i := 2; i < len(match); i += 2 {
			if match[i] >= 0 {
				image.Target = content[match[i]:match[i+1]]
				break
			}
		}
		images = append(images, image)
	}
	sort.SliceStable(images, func(i, j int) bool { return images[i].Start < images[j].Start })
	return images
}

func imageLabelEnd(content string, start int) int {
	if start >= len(content) || content[start] != '[' {
		return -1
	}
	depth := 1
	for i := start + 1; i < len(content); i++ {
		switch content[i] {
		case '\n', '\r':
			return -1
		case '\\':
			i++
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

func escapedMarkup(content string, start int) bool {
	offset := start
	for offset > 0 && content[offset-1] == '\\' {
		offset--
	}
	return (start-offset)%2 != 0
}

func ImageDefinitions(lines []string) map[string]string {
	definitions := make(map[string]string)
	for i, line := range lines {
		if i+1 < len(lines) {
			line += "\n" + lines[i+1]
		}
		if match := imageDefinition.FindStringSubmatch(line); match != nil {
			key := ImageReferenceLabel(match[1])
			if _, exists := definitions[key]; !exists {
				definitions[key] = imageTarget(match[2:])
			}
		}
	}
	return definitions
}

func imageTarget(matches []string) string {
	for _, match := range matches {
		if match != "" {
			return match
		}
	}
	return ""
}

func ImageReferenceLabel(label string) string {
	return strings.ToLower(strings.Join(strings.Fields(label), " "))
}

// WithoutImages removes images and links whose whole label was an image.
func WithoutImages(content string) string {
	var text strings.Builder
	offset := 0
	for _, image := range Images(content) {
		if image.Start < offset {
			continue
		}
		start, end := image.Start, image.End
		if start > offset && content[start-1] == '[' && end < len(content) && content[end] == ']' {
			switch {
			case strings.HasPrefix(content[end:], "]("):
				if link := linkEnd(content, end+2); link >= 0 {
					start, end = start-1, link
				}
			case strings.HasPrefix(content[end:], "]["):
				if link := imageLabelEnd(content, end+1); link >= 0 {
					start, end = start-1, link
				}
			}
		}
		text.WriteString(content[offset:start])
		offset = end
	}
	if offset == 0 {
		return strings.TrimSpace(content)
	}
	text.WriteString(content[offset:])
	return strings.Join(strings.Fields(text.String()), " ")
}
