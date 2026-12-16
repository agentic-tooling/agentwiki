package project

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const manifestFile = "project.yaml"

type Manifest struct {
	Version      int          `yaml:"version"`
	Project      string       `yaml:"project"`
	Repositories []Repository `yaml:"repositories"`
	Resources    []Resource   `yaml:"resources,omitempty"`
	Connections  []Connection `yaml:"connections,omitempty"`
	Workflow     string       `yaml:"workflow,omitempty"`
	Evidence     []string     `yaml:"evidence,omitempty"`
}

type Repository struct {
	ID          string `yaml:"id"`
	RevisionURL string `yaml:"revision_url"`
	Role        string `yaml:"role,omitempty"`
}

type Resource struct {
	ID    string `yaml:"id"`
	Label string `yaml:"label"`
}

type Connection struct {
	From     string   `yaml:"from"`
	To       string   `yaml:"to"`
	Action   string   `yaml:"action"`
	Evidence []string `yaml:"evidence"`
}

var gitRevision = regexp.MustCompile(`^(?:[a-f0-9]{40}|[a-f0-9]{64})$`)
var sha256Digest = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (r Repository) Revision() string {
	parsed, err := url.Parse(r.RevisionURL)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ""
	}
	revision := path.Base(parsed.Path)
	if !gitRevision.MatchString(revision) {
		return ""
	}
	return revision
}

func loadManifest(root *os.Root) (Manifest, error) {
	manifest, err := readYAML[Manifest](root, manifestFile)
	if err != nil {
		return Manifest{}, err
	}
	if manifest.Version != 1 || strings.TrimSpace(manifest.Project) == "" || len(manifest.Repositories) == 0 {
		return Manifest{}, errors.New("project.yaml requires version 1, a project title, and at least one repository")
	}
	ids := make(map[string]bool)
	for _, repository := range manifest.Repositories {
		if _, err := projectPath(repository.ID); err != nil || repository.ID == "owner" || ids[repository.ID] {
			return Manifest{}, fmt.Errorf("project.yaml: invalid or duplicate repository ID %q", repository.ID)
		}
		if repository.Revision() == "" {
			return Manifest{}, fmt.Errorf("project.yaml: repository %s needs an HTTPS revision_url ending in a full commit SHA", repository.ID)
		}
		ids[repository.ID] = true
	}
	for _, resource := range manifest.Resources {
		if _, err := projectPath(resource.ID); err != nil || resource.ID == "owner" || ids[resource.ID] {
			return Manifest{}, fmt.Errorf("project.yaml: invalid or duplicate resource ID %q", resource.ID)
		}
		if strings.TrimSpace(resource.Label) == "" {
			return Manifest{}, fmt.Errorf("project.yaml: resource %s needs a label", resource.ID)
		}
		ids[resource.ID] = true
	}
	for _, connection := range manifest.Connections {
		if !ids[connection.From] || !ids[connection.To] {
			return Manifest{}, fmt.Errorf("project.yaml: connection %s → %s has an unknown endpoint", connection.From, connection.To)
		}
		if strings.TrimSpace(connection.Action) == "" || len(connection.Evidence) == 0 {
			return Manifest{}, fmt.Errorf("project.yaml: connection %s → %s requires an action and evidence", connection.From, connection.To)
		}
	}
	return manifest, nil
}

func readYAML[T any](root *os.Root, name string) (T, error) {
	var value T
	file, err := readText(root, name)
	if err != nil {
		return value, err
	}
	if !file.exists {
		return value, fmt.Errorf("%s: %w", name, fs.ErrNotExist)
	}
	decoder := yaml.NewDecoder(strings.NewReader(file.data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&value); err != nil {
		return value, fmt.Errorf("read %s: %w", name, err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return value, fmt.Errorf("read %s: expected one YAML document", name)
	}
	return value, nil
}

func digest(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return digestText(string(data)), nil
}

func digestText(data string) string {
	hash := sha256.Sum256([]byte(data))
	return hex.EncodeToString(hash[:])
}
