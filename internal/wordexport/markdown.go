package wordexport

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"
)

type node = map[string]any

type pandocDocument struct {
	Version []int  `json:"pandoc-api-version"`
	Meta    node   `json:"meta"`
	Blocks  []node `json:"blocks"`
}

func prepareReview(source []byte, diagrams []*diagram) ([]byte, error) {
	var document pandocDocument
	if err := json.Unmarshal(source, &document); err != nil {
		return nil, fmt.Errorf("read Pandoc document: %w", err)
	}
	if len(document.Blocks) == 0 || document.Blocks[0]["t"] != "Header" {
		return nil, errors.New("review.md must begin with a level-one project title")
	}
	title, _ := document.Blocks[0]["c"].([]any)
	if len(title) != 3 || title[0] != float64(1) {
		return nil, errors.New("review.md must begin with a level-one project title")
	}
	titleContent, err := rewriteNodes(title[2], nil)
	if err != nil {
		return nil, fmt.Errorf("review.md project title: %w", err)
	}
	document.Meta = node{"title": node{"t": "MetaInlines", "c": titleContent}}
	document.Blocks = slices.DeleteFunc(document.Blocks[1:], isSectionMarker)
	for i, block := range document.Blocks {
		rewritten, err := rewriteNode(block, diagrams)
		if err != nil {
			return nil, fmt.Errorf("review.md: %w", err)
		}
		document.Blocks[i] = rewritten
	}
	for _, asset := range diagrams {
		if !asset.used {
			return nil, fmt.Errorf("review.md does not reference the approved %s diagram", asset.id)
		}
	}
	return json.Marshal(document)
}

// Omit AgentWiki's top-level ownership boundaries from the Word document.
// Match the complete block so any additional raw markup still fails validation.
func isSectionMarker(block node) bool {
	fields, _ := block["c"].([]any)
	if block["t"] != "RawBlock" || len(fields) != 2 || fields[0] != "html" {
		return false
	}
	switch fields[1] {
	case "<!-- agentwiki:review:start -->", "<!-- agentwiki:review:end -->",
		"<!-- agentwiki:data-flow:start -->", "<!-- agentwiki:data-flow:end -->",
		"<!-- agentwiki:infrastructure:start -->", "<!-- agentwiki:infrastructure:end -->":
		return true
	}
	return false
}

func rewriteNodes(content any, diagrams []*diagram) (any, error) {
	switch value := content.(type) {
	case []any:
		for i, child := range value {
			rewritten, err := rewriteNodes(child, diagrams)
			if err != nil {
				return nil, err
			}
			value[i] = rewritten
		}
	case node:
		return rewriteNode(value, diagrams)
	}
	return content, nil
}

func rewriteNode(current node, diagrams []*diagram) (node, error) {
	switch current["t"] {
	case "RawBlock", "RawInline":
		return nil, errors.New("raw markup is unsupported in Word export")
	case "Image":
		return nil, errors.New("images must be standalone references to an approved diagram PNG")
	case "Figure":
		if target, ok := figureTarget(current); ok {
			asset, err := referencedDiagram(diagrams, func(asset *diagram) bool {
				return target == "diagrams/"+asset.id+".png"
			})
			if err != nil {
				return nil, fmt.Errorf("image must reference an approved project diagram PNG: %w", err)
			}
			return asset.figure(), nil
		}
	case "CodeBlock":
		fields, _ := current["c"].([]any)
		if len(fields) != 2 {
			return nil, errors.New("unexpected Pandoc code block")
		}
		attributes, _ := fields[0].([]any)
		if len(attributes) != 3 {
			return nil, errors.New("unexpected Pandoc code block attributes")
		}
		classes, _ := attributes[1].([]any)
		if slices.Contains(classes, any("mermaid")) {
			body, _ := fields[1].(string)
			asset, err := referencedDiagram(diagrams, func(asset *diagram) bool {
				return normalizeMermaid(body) == asset.source
			})
			if err != nil {
				return nil, fmt.Errorf("reviewed Mermaid block must match the approved data-flow or infrastructure source: %w", err)
			}
			return asset.figure(), nil
		}
	case "Header":
		fields, _ := current["c"].([]any)
		if len(fields) != 3 {
			return nil, errors.New("unexpected Pandoc heading")
		}
		level, _ := fields[0].(float64)
		if level < 2 || level > 6 {
			return nil, errors.New("only the project title can use a level-one heading")
		}
		fields[0] = level - 1
	case "Link":
		if err := rewriteLink(current); err != nil {
			return nil, err
		}
	}
	content, err := rewriteNodes(current["c"], diagrams)
	if err != nil {
		return nil, err
	}
	if content != nil {
		current["c"] = content
	}
	return current, nil
}

func figureTarget(figure node) (string, bool) {
	fields, _ := figure["c"].([]any)
	if len(fields) != 3 {
		return "", false
	}
	blocks, _ := fields[2].([]any)
	if len(blocks) != 1 {
		return "", false
	}
	block, _ := blocks[0].(node)
	if block["t"] != "Plain" {
		return "", false
	}
	inlines, _ := block["c"].([]any)
	if len(inlines) != 1 {
		return "", false
	}
	image, _ := inlines[0].(node)
	if image["t"] != "Image" {
		return "", false
	}
	fields, _ = image["c"].([]any)
	if len(fields) != 3 {
		return "", false
	}
	target, _ := fields[2].([]any)
	if len(target) != 2 {
		return "", false
	}
	destination, ok := target[0].(string)
	return destination, ok
}

func referencedDiagram(diagrams []*diagram, matches func(*diagram) bool) (*diagram, error) {
	var selected *diagram
	for _, asset := range diagrams {
		if matches(asset) {
			if selected != nil {
				return nil, errors.New("diagram source matches multiple approved assets")
			}
			selected = asset
		}
	}
	if selected == nil {
		return nil, errors.New("no matching approved asset")
	}
	if selected.used {
		return nil, fmt.Errorf("duplicate %s diagram", selected.id)
	}
	selected.used = true
	return selected, nil
}

func (d *diagram) figure() node {
	attributes := []any{"", []any{}, []any{}}
	caption := []node{{"t": "Str", "c": d.caption}}
	image := node{"t": "Image", "c": []any{
		[]any{"", []any{}, [][]string{{"width", "100%"}}},
		caption, []string{d.imageURI(), ""},
	}}
	return node{"t": "Figure", "c": []any{
		attributes,
		[]any{nil, []node{{"t": "Plain", "c": caption}}},
		[]node{{"t": "Plain", "c": []node{image}}},
	}}
}

func rewriteLink(link node) error {
	fields, _ := link["c"].([]any)
	if len(fields) != 3 {
		return errors.New("unexpected Pandoc link")
	}
	target, _ := fields[2].([]any)
	if len(target) != 2 {
		return errors.New("unexpected Pandoc link destination")
	}
	destination, _ := target[0].(string)
	parsed, err := url.Parse(destination)
	if err != nil {
		return errors.New("invalid link destination")
	}
	if webLink(parsed) {
		return nil
	}
	if parsed.Scheme != "" || parsed.Host != "" || strings.HasPrefix(destination, "//") ||
		strings.ContainsAny(parsed.Path, "\\:") || strings.HasPrefix(parsed.Path, "/") ||
		path.Clean(parsed.Path) == ".." || strings.HasPrefix(path.Clean(parsed.Path), "../") ||
		strings.ContainsFunc(parsed.Path, unicode.IsControl) {
		return errors.New("links must use an HTTP(S) URL, document anchor, or project-relative path")
	}
	if strings.HasPrefix(destination, "#") {
		return nil
	}
	// Project-relative links retain their citation labels when Word is shared on its own.
	link["t"] = "Span"
	link["c"] = []any{[]any{"", []any{}, []any{}}, fields[1]}
	return nil
}

func webLink(parsed *url.URL) bool {
	return (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Hostname() != "" && parsed.User == nil
}
