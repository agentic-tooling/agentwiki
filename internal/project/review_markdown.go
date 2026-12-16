package project

import (
	"errors"
	"fmt"
	"strings"
)

const (
	reviewStart = "<!-- agentwiki:review:start -->"
	reviewEnd   = "<!-- agentwiki:review:end -->"
)

type reviewClaim struct {
	Text     string   `json:"text"`
	Evidence []string `json:"evidence"`
}

type reviewContent struct {
	Purpose     []reviewClaim `json:"purpose"`
	Components  []reviewClaim `json:"components"`
	Walkthrough []reviewClaim `json:"walkthrough"`
	Data        []reviewClaim `json:"data"`
	Deployment  []reviewClaim `json:"deployment"`
	Questions   []string      `json:"questions"`
}

type reviewSection struct {
	heading string
	claims  []reviewClaim
	gap     string
}

func (c reviewContent) sections() []reviewSection {
	return []reviewSection{
		{"Purpose and scope", c.Purpose, "What business purpose and boundaries have the project owners confirmed?"},
		{"Components", c.Components, "Which components participate and what is each responsible for?"},
		{"Request walkthrough", c.Walkthrough, "What is the order of the steps in a representative request?"},
		{"Data and storage", c.Data, "What data is stored and where does it flow?"},
		{"Deployment and releases", c.Deployment, "How does the project deploy and release each component?"},
	}
}

func offlineReview(bundle EvidenceBundle) reviewContent {
	var content reviewContent
	for _, owner := range bundle.Owners {
		if strings.ContainsRune(owner.Heading, '`') || !packetText(owner.Statement) || !packetText(owner.Owner) {
			continue
		}
		claim := reviewClaim{Text: owner.Owner + " reports: " + owner.Statement, Evidence: []string{"owner:" + owner.Heading}}
		heading := strings.ToLower(owner.Heading)
		switch {
		case deploymentHeading(heading):
			content.Deployment = append(content.Deployment, claim)
		case strings.Contains(heading, "storage") || strings.Contains(heading, "data"):
			content.Data = append(content.Data, claim)
		case strings.Contains(heading, "purpose") || strings.Contains(heading, "scope"):
			content.Purpose = append(content.Purpose, claim)
		}
	}
	for _, repo := range bundle.Manifest.Repositories {
		if strings.TrimSpace(repo.Role) == "" || !packetText(repo.Role) {
			continue
		}
		claim := reviewClaim{Text: fmt.Sprintf("The project manifest assigns %s this role: %s", repo.ID, repo.Role)}
		for _, recorded := range bundle.Snapshot.Repositories {
			if recorded.ID == repo.ID && len(recorded.Files) != 0 {
				file := recorded.Files[0]
				claim.Evidence = []string{fileReference(repo.ID, file.Path, file.Ranges[0])}
				break
			}
		}
		content.Components = append(content.Components, claim)
	}
	for _, connection := range bundle.Manifest.Connections {
		if !packetText(connection.Action) {
			continue
		}
		ok := true
		for _, citation := range connection.Evidence {
			ok = ok && !strings.ContainsRune(citation, '`')
		}
		if ok {
			text := fmt.Sprintf("%s → %s. %s", connection.From, connection.To, connection.Action)
			content.Walkthrough = append(content.Walkthrough, reviewClaim{Text: text, Evidence: connection.Evidence})
		}
	}
	return content
}

func deploymentHeading(heading string) bool {
	heading = strings.ToLower(heading)
	for _, word := range []string{"deploy", "release", "infrastructure", "environment"} {
		if strings.Contains(heading, word) {
			return true
		}
	}
	return false
}

var proseEscaper = strings.NewReplacer(`\`, `\\`, "`", "\\`", "~", "\\~", "[", "\\[", "]", "\\]", "*", "\\*", "_", "\\_", "<", "&lt;", ">", "&gt;", "#", "\\#", "|", "\\|")

func reviewText(value string) string {
	return proseEscaper.Replace(strings.Join(strings.Fields(value), " "))
}

func renderReviewBody(bundle EvidenceBundle, content reviewContent) string {
	var b strings.Builder
	questions := append([]string(nil), content.Questions...)
	for i, section := range content.sections() {
		fmt.Fprintf(&b, "## %s\n\n", section.heading)
		if len(section.claims) == 0 {
			b.WriteString("See Open questions for details still to be confirmed.\n\n")
			questions = append(questions, section.gap)
			continue
		}
		for j, claim := range section.claims {
			if i == 2 {
				fmt.Fprintf(&b, "%d. ", j+1)
			}
			b.WriteString(reviewText(claim.Text))
			if len(claim.Evidence) != 0 {
				b.WriteString(" (")
				for k, citation := range claim.Evidence {
					if k != 0 {
						b.WriteString(", ")
					}
					fmt.Fprintf(&b, "`%s`", citation)
				}
				b.WriteByte(')')
			}
			b.WriteString("\n\n")
		}
	}
	b.WriteString("## Open questions\n\n")
	if len(questions) == 0 {
		b.WriteString("No additional questions recorded in this draft.\n")
	}
	seen := make(map[string]bool)
	for _, question := range questions {
		if !seen[question] {
			fmt.Fprintf(&b, "- %s\n", reviewText(question))
			seen[question] = true
		}
	}
	b.WriteString("\n## Reviewed revisions\n\n")
	for _, repository := range bundle.Manifest.Repositories {
		fmt.Fprintf(&b, "- `%s` at `%s`\n", repository.ID, repository.Revision())
	}
	return b.String()
}

// mergeReview preserves the exact bytes of every human or independently
// managed region. Existing unmarked reviews gain a new proposed prose block.
func mergeReview(id, project, review, body string) (string, error) {
	lineEnd := newline(review)
	block := reviewStart + "\n\n" + body + "\n" + reviewEnd + "\n"
	style := strings.ReplaceAll(block, "\n", lineEnd)
	layout, err := inspectReviewLayout(review)
	if err != nil {
		return "", err
	}
	var merged string
	if layout.start >= 0 {
		merged = review[:layout.start] + style + review[layout.end:]
	} else {
		for _, file := range scaffold(id) {
			if file.name == reviewFile && review == file.data {
				review = "# " + reviewText(project) + lineEnd
				break
			}
		}
		merged = appendBlock(review, block)
	}
	if err := validateProposedReview(merged); err != nil {
		return "", err
	}
	return merged, nil
}

func validateProposedReview(review string) error {
	layout, err := inspectReviewLayout(review)
	if err != nil {
		return fmt.Errorf("proposed review has invalid structure: %w", err)
	}
	if layout.start < 0 {
		return errors.New("proposed review prose markers must be visible outside fenced blocks")
	}
	return nil
}

type reviewLayout struct{ start, end int }

func inspectReviewLayout(review string) (reviewLayout, error) {
	starts := []int{0}
	for i := range len(review) {
		if review[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	starts = append(starts, len(review))
	start, end, title, headings := -1, -1, -1, 0
	var structureErr error
	eachMarkdownLine(review, func(line string, number int) {
		trimmed := strings.TrimSpace(line)
		if trimmed == reviewStart {
			if start >= 0 || end >= 0 {
				structureErr = errors.New("review has duplicate or out-of-order prose markers")
			}
			start = starts[number-1]
		} else if trimmed == reviewEnd {
			if start < 0 || end >= 0 {
				structureErr = errors.New("review has duplicate or out-of-order prose markers")
			}
			end = starts[number]
		} else if start >= 0 && end < 0 && strings.HasPrefix(trimmed, "<!-- agentwiki:") {
			structureErr = errors.New("move independently managed blocks outside the review prose markers")
		}
		if strings.HasPrefix(trimmed, "# ") || strings.HasPrefix(trimmed, "#\t") {
			headings++
			title = starts[number]
		}
	})
	if structureErr != nil {
		return reviewLayout{}, structureErr
	}
	if headings != 1 {
		return reviewLayout{}, errors.New("review.md must contain one level-one project title")
	}
	if start >= 0 && (end < 0 || start < title) {
		return reviewLayout{}, errors.New("review prose markers must be paired below the project title")
	}
	return reviewLayout{start: start, end: end}, nil
}
