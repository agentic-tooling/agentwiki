package project

import (
	"fmt"
	"strings"
)

const (
	catalogStart = "<!-- agentwiki:projects:start -->"
	catalogEnd   = "<!-- agentwiki:projects:end -->"
)

func initializeCatalog(data string) (string, error) {
	end, _, err := inspectCatalog(data, "")
	if err != nil || end >= 0 {
		return data, err
	}
	if data == "" {
		data = "# Project documentation\n"
	}
	return appendBlock(data, "## Projects\n\n"+catalogStart+"\n"+catalogEnd+"\n"), nil
}

func addToCatalog(data, id string) (string, error) {
	link := fmt.Sprintf("(projects/%s/%s)", id, reviewFile)
	end, listed, err := inspectCatalog(data, link)
	if err != nil {
		return "", err
	}
	if end < 0 {
		return "", fmt.Errorf("run agentwiki project init to set up the project catalog in %s", catalogFile)
	}
	if listed {
		return data, nil
	}
	entry := fmt.Sprintf("- [%s]%s%s", id, link, newline(data))
	return data[:end] + entry + data[end:], nil
}

func inspectCatalog(data, link string) (int, bool, error) {
	start, end := -1, -1
	offset := 0
	var fence string
	var listed bool
	for _, raw := range strings.SplitAfter(data, "\n") {
		lineOffset := offset
		offset += len(raw)
		line := strings.TrimRight(raw, "\r\n\t ")
		marker := fenceMarker(line)
		if fence != "" {
			if len(marker) >= len(fence) && marker[0] == fence[0] && strings.TrimSpace(line) == marker {
				fence = ""
			}
			continue
		}
		if marker != "" {
			fence = marker
			continue
		}
		switch line {
		case catalogStart:
			if start >= 0 {
				return -1, false, fmt.Errorf("%s contains duplicate project catalog start markers", catalogFile)
			}
			start = lineOffset
		case catalogEnd:
			if end >= 0 {
				return -1, false, fmt.Errorf("%s contains duplicate project catalog end markers", catalogFile)
			}
			end = lineOffset
		default:
			if link != "" && start >= 0 && end < 0 {
				label, bullet := strings.CutPrefix(line, "- [")
				label, destination := strings.CutSuffix(label, "]"+link)
				listed = listed || (bullet && destination && label != "")
			}
		}
	}
	if (start >= 0 || end >= 0) && (start < 0 || end < start) {
		return -1, false, fmt.Errorf("%s contains an incomplete project catalog", catalogFile)
	}
	return end, listed, nil
}

func fenceMarker(line string) string {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 || len(trimmed) < 3 {
		return ""
	}
	if trimmed[0] != '`' && trimmed[0] != '~' {
		return ""
	}
	rest := strings.TrimLeft(trimmed, trimmed[:1])
	length := len(trimmed) - len(rest)
	if length < 3 || (trimmed[0] == '`' && strings.Contains(rest, "`")) {
		return ""
	}
	return trimmed[:length]
}

func newline(data string) string {
	if strings.Contains(data, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

func appendBlock(data, block string) string {
	lineEnd := newline(data)
	if data != "" && !strings.HasSuffix(data, lineEnd) {
		data += lineEnd
	}
	if data != "" && !strings.HasSuffix(data, lineEnd+lineEnd) {
		data += lineEnd
	}
	return data + strings.ReplaceAll(block, "\n", lineEnd)
}
