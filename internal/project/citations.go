package project

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/agentic-tooling/agentwiki/internal/secrets"
)

type Reference struct {
	Repository string
	Path       string
	Start      int
	End        int
	Owner      string
}

type referenceUse struct {
	raw, section string
}

type OwnerStatement struct {
	Heading   string
	Owner     string
	Statement string
}

type ownerSection struct {
	OwnerStatement
	attributions int
}

var markdownHeading = regexp.MustCompile(`^ {0,3}#{1,6}[\t ]+(.+?)(?:[\t ]+#+)?[\t ]*$`)
var inlineCode = regexp.MustCompile("`([^`]+)`")
var lineRange = regexp.MustCompile(`^([0-9]+)(?:-([0-9]+))?$`)

// ParseReference parses a repository-qualified file or range, or an owner heading.
func ParseReference(raw string) (Reference, error) {
	id, target, ok := strings.Cut(raw, ":")
	if !ok || target == "" {
		return Reference{}, fmt.Errorf("expected REPOSITORY:PATH[:LINE[-LINE]] or owner:HEADING")
	}
	if id == "owner" {
		if strings.TrimSpace(target) != target || strings.ContainsAny(target, "\r\n") {
			return Reference{}, fmt.Errorf("invalid owner heading")
		}
		return Reference{Owner: target}, nil
	}
	if _, err := projectPath(id); err != nil {
		return Reference{}, fmt.Errorf("invalid repository qualifier")
	}
	file, span, ranged := strings.Cut(target, ":")
	ref := Reference{Repository: id, Path: file}
	if err := sourcePath(file); err != nil {
		return ref, err
	}
	if ranged {
		match := lineRange.FindStringSubmatch(span)
		if match == nil {
			return ref, fmt.Errorf("invalid line range")
		}
		start, err := strconv.Atoi(match[1])
		if err != nil || start < 1 {
			return ref, fmt.Errorf("invalid line range")
		}
		end := start
		if match[2] != "" {
			end, err = strconv.Atoi(match[2])
			if err != nil || end < start {
				return ref, fmt.Errorf("invalid line range")
			}
		}
		ref.Start, ref.End = start, end
	}
	return ref, nil
}

func sourcePath(file string) error {
	if file == "." || !fs.ValidPath(file) || strings.ContainsAny(file, "\\:`") || strings.IndexFunc(file, unicode.IsControl) >= 0 {
		return fmt.Errorf("expected a repository-relative file path")
	}
	for _, segment := range strings.Split(strings.ToLower(file), "/") {
		if secrets.IsSecretLike(segment) || segment == ".git" || segment == ".agentwiki" || segment == ".personalwiki" || path.Ext(segment) == ".log" {
			return fmt.Errorf("restricted source path")
		}
	}
	return nil
}

func useReferences(manifest Manifest, review, document string) []referenceUse {
	var uses []referenceUse
	for _, raw := range manifest.Evidence {
		uses = append(uses, referenceUse{raw: raw, section: manifestFile + " evidence"})
	}
	for _, connection := range manifest.Connections {
		for _, raw := range connection.Evidence {
			uses = append(uses, referenceUse{raw: raw, section: fmt.Sprintf("%s connection %s → %s", manifestFile, connection.From, connection.To)})
		}
	}
	section := "introduction"
	eachMarkdownLine(review, func(line string, number int) {
		if heading := markdownHeading.FindStringSubmatch(line); heading != nil {
			section = heading[1]
		}
		for _, span := range inlineCode.FindAllStringSubmatch(line, -1) {
			code := span[1]
			if strings.HasPrefix(strings.TrimSpace(line), "|") {
				code = strings.ReplaceAll(code, `\|`, "|")
			}
			if candidateReference(code, manifest) {
				uses = append(uses, referenceUse{raw: code, section: fmt.Sprintf("%s:%d (%s)", document, number, section)})
			}
		}
	})
	return uses
}

func candidateReference(raw string, manifest Manifest) bool {
	id, target, ok := strings.Cut(raw, ":")
	if !ok {
		return false
	}
	if id == "owner" || lineRange.MatchString(target) {
		return true
	}
	for _, repository := range manifest.Repositories {
		if repository.ID == id {
			return true
		}
	}
	return projectID.MatchString(id) && !strings.HasPrefix(target, "//") && target != ""
}

func ownerStatements(context string) map[string][]ownerSection {
	result := make(map[string][]ownerSection)
	var current ownerSection
	var statement strings.Builder
	flush := func() {
		if current.Heading != "" {
			current.Statement = strings.TrimSpace(statement.String())
			result[current.Heading] = append(result[current.Heading], current)
		}
		statement.Reset()
	}
	eachMarkdownLine(context, func(line string, _ int) {
		if match := markdownHeading.FindStringSubmatch(line); match != nil {
			flush()
			current = ownerSection{OwnerStatement: OwnerStatement{Heading: match[1]}}
		} else if owner, ok := strings.CutPrefix(strings.TrimSpace(line), "Owner:"); ok {
			current.attributions++
			current.Owner = strings.TrimSpace(owner)
		} else {
			statement.WriteByte('\n')
			statement.WriteString(line)
		}
	})
	flush()
	return result
}

func selectOwner(statements map[string][]ownerSection, heading string) (OwnerStatement, error) {
	sections := statements[heading]
	if len(sections) != 1 || sections[0].attributions != 1 || sections[0].Owner == "" || sections[0].Statement == "" {
		return OwnerStatement{}, fmt.Errorf("owner heading %q needs a unique context.md section with exactly one Owner: line and a separate statement", heading)
	}
	return sections[0].OwnerStatement, nil
}

func eachMarkdownLine(data string, visit func(string, int)) {
	var fence string
	for i, line := range strings.Split(data, "\n") {
		line = strings.TrimSuffix(line, "\r")
		marker := fenceMarker(line)
		if fence != "" {
			if len(marker) >= len(fence) && marker[0] == fence[0] && strings.TrimSpace(line) == marker {
				fence = ""
			}
		} else if marker != "" {
			fence = marker
		} else if !strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "\t") {
			visit(line, i+1)
		}
	}
}
