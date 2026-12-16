package project

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const infrastructureInput = "infrastructure.yaml"
const infrastructureDateFormat = "2006-01-02"

type infrastructureAttestation struct {
	Version      int                         `yaml:"version"`
	Owner        string                      `yaml:"owner"`
	ReviewedOn   string                      `yaml:"reviewed_on"`
	ReviewBy     string                      `yaml:"review_by"`
	Scope        string                      `yaml:"scope"`
	Revisions    map[string]string           `yaml:"revisions"`
	Environments []infrastructureEnvironment `yaml:"environments"`
}

type infrastructureEnvironment struct {
	ID           string                      `yaml:"id"`
	Label        string                      `yaml:"label"`
	Nodes        []infrastructureNode        `yaml:"nodes"`
	Associations []infrastructureAssociation `yaml:"associations"`
	Statements   []infrastructureStatement   `yaml:"statements,omitempty"`
	Unknowns     []string                    `yaml:"unknowns,omitempty"`
}

type infrastructureNode struct {
	ID    string `yaml:"id"`
	Kind  string `yaml:"kind"`
	Label string `yaml:"label"`
}

type infrastructureAssociation struct {
	From     string   `yaml:"from"`
	To       string   `yaml:"to"`
	Relation string   `yaml:"relation"`
	Evidence []string `yaml:"evidence"`
}

type infrastructureStatement struct {
	ID   string `yaml:"id"`
	Text string `yaml:"text"`
}

var restrictedInfrastructureText = regexp.MustCompile(`(?i)\barn:|\b(?:akia|asia)[0-9a-z]{16}\b|\b[0-9]{12}\b|\b[a-z0-9_-]+(?:\.[a-z0-9_-]+)+\b|\b[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\b|\b(?:vpc|subnet|sg|eni|i|vol|rtb)-[0-9a-f]{8,}\b`)
var credentialAssignment = regexp.MustCompile(`(?i)(?:^|[^a-z0-9_-])[a-z0-9_-]*(?:password|passphrase|token|secret|credential|api[_ -]?key|access[_ -]?key|private[_ -]?key)[a-z0-9_-]*["']?\s*[:=]`)

func readInfrastructure(root *os.Root) (*infrastructureAttestation, error) {
	data, exists, err := readDiagramBytes(root, infrastructureInput, 128<<10)
	if err != nil || !exists {
		return nil, err
	}
	return parseInfrastructure(data)
}

func parseInfrastructure(data []byte) (*infrastructureAttestation, error) {
	var tree yaml.Node
	if err := yaml.Unmarshal(data, &tree); err != nil || containsYAMLAlias(&tree) {
		return nil, errors.New("infrastructure.yaml requires an allowlisted YAML document without anchors or aliases")
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var value infrastructureAttestation
	if err := decoder.Decode(&value); err != nil || !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return nil, errors.New("infrastructure.yaml includes unsupported fields or values")
	}
	return &value, nil
}

func containsYAMLAlias(node *yaml.Node) bool {
	if node.Kind == yaml.AliasNode || node.Anchor != "" {
		return true
	}
	for _, child := range node.Content {
		if containsYAMLAlias(child) {
			return true
		}
	}
	return false
}

func validateInfrastructure(input infrastructureAttestation) error {
	if input.Version != 1 || len(input.Environments) == 0 || len(input.Revisions) == 0 || !infrastructureText(input.Owner) || !infrastructureText(input.Scope) {
		return errors.New("infrastructure.yaml requires version 1, a safe owner and scope, revisions, and at least one environment")
	}
	reviewed, reviewErr := time.Parse(infrastructureDateFormat, input.ReviewedOn)
	by, byErr := time.Parse(infrastructureDateFormat, input.ReviewBy)
	if reviewErr != nil || byErr != nil || reviewed.Format(infrastructureDateFormat) != input.ReviewedOn || by.Format(infrastructureDateFormat) != input.ReviewBy || by.Before(reviewed) {
		return errors.New("infrastructure.yaml requires valid reviewed_on and review_by dates in chronological order")
	}
	for _, repo := range sortedMapKeys(input.Revisions) {
		if !infrastructureID(repo) || !gitRevision.MatchString(input.Revisions[repo]) {
			return errors.New("infrastructure.yaml revisions require repository IDs and full commit hashes")
		}
	}
	environments := make(map[string]bool)
	for i, env := range input.Environments {
		if !infrastructureID(env.ID) || environments[env.ID] || !infrastructureText(env.Label) {
			return fmt.Errorf("infrastructure.yaml environment %d has an invalid ID, duplicate ID, or unsafe label", i+1)
		}
		environments[env.ID] = true
		if err := validateInfrastructureEnvironment(env, input.Revisions); err != nil {
			return fmt.Errorf("infrastructure.yaml environment %s: %w", env.ID, err)
		}
	}
	return nil
}

func validateInfrastructureEnvironment(env infrastructureEnvironment, revisions map[string]string) error {
	nodes := make(map[string]bool)
	for i, node := range env.Nodes {
		if !infrastructureID(node.ID) || nodes[node.ID] || !infrastructureText(node.Label) {
			return fmt.Errorf("node %d has an invalid ID, duplicate ID, or unsafe label", i+1)
		}
		switch node.Kind {
		case "deployment", "compute", "network", "storage", "managed-service":
		default:
			return fmt.Errorf("node %d has an unsupported kind", i+1)
		}
		nodes[node.ID] = true
	}
	statements := make(map[string]bool)
	for i, statement := range env.Statements {
		if !infrastructureID(statement.ID) || statements[statement.ID] || !infrastructureText(statement.Text) {
			return fmt.Errorf("statement %d has an invalid ID, duplicate ID, or unsafe text", i+1)
		}
		statements[statement.ID] = true
	}
	for i, association := range env.Associations {
		if !nodes[association.From] || !nodes[association.To] {
			return fmt.Errorf("association %d must use endpoints declared in the same environment", i+1)
		}
		if !infrastructureText(association.Relation) || len(association.Evidence) == 0 {
			return fmt.Errorf("association %d requires a safe relationship label and evidence", i+1)
		}
		for _, evidence := range association.Evidence {
			if statement, ok := strings.CutPrefix(evidence, "attestation:"); ok {
				if !statements[statement] {
					return fmt.Errorf("association %d must cite a statement declared in the same environment", i+1)
				}
				continue
			}
			ref, err := ParseReference(evidence)
			if err != nil || strings.ContainsRune(evidence, '`') || (ref.Owner != "" && !infrastructureText(ref.Owner)) {
				return fmt.Errorf("association %d has a malformed or restricted citation", i+1)
			}
			if ref.Repository != "" && revisions[ref.Repository] == "" {
				return fmt.Errorf("association %d cites a repository without an attested revision", i+1)
			}
		}
	}
	for i, question := range env.Unknowns {
		if !infrastructureText(question) {
			return fmt.Errorf("unknown %d contains unsafe or empty text", i+1)
		}
	}
	return nil
}

func infrastructureID(id string) bool {
	return infrastructureText(id) && len(id) <= 64 && projectID.MatchString(id) && !reservedID.MatchString(id)
}

func infrastructureText(value string) bool {
	if strings.TrimSpace(value) == "" || len(value) > 512 || !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) ||
		sensitiveReviewText.MatchString(value) || restrictedInfrastructureText.MatchString(value) || credentialAssignment.MatchString(value) {
		return false
	}
	for _, token := range strings.FieldsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("()[]{}<>'\"`,;=", r) }) {
		if infrastructureAddress(token) {
			return false
		}
		// Colon-delimited assignments can carry an unbracketed IPv6 address.
		if _, assigned, ok := strings.Cut(token, ":"); ok && infrastructureAddress(assigned) {
			return false
		}
	}
	return true
}

func infrastructureAddress(token string) bool {
	token = strings.Trim(token, ".!?")
	token, _, _ = strings.Cut(token, "%")
	if net.ParseIP(token) != nil {
		return true
	}
	_, _, err := net.ParseCIDR(token)
	return err == nil
}

func infrastructureFreshness(input infrastructureAttestation, snapshot EvidenceSnapshot, now time.Time) string {
	day := now.UTC().Format(infrastructureDateFormat)
	if day < input.ReviewedOn {
		return "The infrastructure attestation is dated after today."
	}
	if day > input.ReviewBy {
		return "The infrastructure attestation is past its review-by date."
	}
	if !infrastructureRevisionsMatch(input, snapshot) {
		return "The infrastructure attestation does not match the project's reviewed revisions."
	}
	return ""
}

func infrastructureRevisionsMatch(input infrastructureAttestation, snapshot EvidenceSnapshot) bool {
	revisions := make(map[string]string)
	for _, repo := range snapshot.Repositories {
		revisions[repo.ID] = repo.Revision
	}
	for _, id := range sortedMapKeys(input.Revisions) {
		if revisions[id] != input.Revisions[id] {
			return false
		}
	}
	return true
}

func validateInfrastructureCitations(input infrastructureAttestation, bundle EvidenceBundle) error {
	var references []referenceUse
	for _, env := range input.Environments {
		for _, association := range env.Associations {
			for _, evidence := range association.Evidence {
				if !strings.HasPrefix(evidence, "attestation:") {
					references = append(references, referenceUse{raw: evidence})
				}
			}
		}
	}
	if _, issues := verifyReferenceUses(bundle, references); len(issues) != 0 {
		return errors.New("infrastructure attestation cites evidence absent from the recorded evidence in the selected snapshot")
	}
	return nil
}
