package project

import (
	"errors"
	"fmt"
	"strings"
)

// mergeManagedSection updates one diagram's region without touching bytes
// owned by people or other generators.
func mergeManagedSection(review, name, body string) (string, error) {
	if _, err := inspectReviewLayout(review); err != nil {
		return "", err
	}
	start, end, err := managedOffsets(review, name)
	if err != nil {
		return "", err
	}
	block := "<!-- agentwiki:" + name + ":start -->\n\n" + body + "\n<!-- agentwiki:" + name + ":end -->\n"
	// Keep generated Mermaid bytes identical to the separate .mmd file, even
	// when surrounding handwritten Markdown uses CRLF.
	merged := appendBlock(review, "") + block
	if start >= 0 {
		merged = review[:start] + block + review[end:]
	}
	if _, err := inspectReviewLayout(merged); err != nil {
		return "", err
	}
	start, _, err = managedOffsets(merged, name)
	if err != nil {
		return "", err
	}
	if start < 0 {
		return "", fmt.Errorf("%s section markers must be outside fenced Markdown", name)
	}
	return merged, nil
}

func managedOffsets(review, name string) (int, int, error) {
	starts := []int{0}
	for i := range len(review) {
		if review[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	starts = append(starts, len(review))
	start, end, other := -1, -1, 0
	var issue error
	eachMarkdownLine(review, func(line string, number int) {
		marker, found := strings.CutPrefix(strings.TrimSpace(line), "<!-- agentwiki:")
		if !found {
			return
		}
		switch {
		case marker == name+":start -->":
			if start >= 0 || end >= 0 || other > 0 {
				issue = errors.New("duplicate, out-of-order, or nested managed section")
			}
			start = starts[number-1]
		case marker == name+":end -->":
			if start < 0 || end >= 0 || other > 0 {
				issue = errors.New("duplicate, out-of-order, or nested managed section")
			}
			end = starts[number]
		case strings.HasSuffix(marker, ":start -->"):
			if start >= 0 && end < 0 {
				issue = errors.New("managed section contains a separately owned section")
			}
			other++
		case strings.HasSuffix(marker, ":end -->"):
			if start >= 0 && end < 0 {
				issue = errors.New("managed section contains a separately owned section")
			}
			other = max(0, other-1)
		}
	})
	if issue != nil {
		return -1, -1, fmt.Errorf("%s: %w", name, issue)
	}
	if start >= 0 && end < 0 {
		return -1, -1, fmt.Errorf("%s: missing end marker", name)
	}
	return start, end, nil
}
