package config

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
)

const (
	LinkNone     = "none"
	LinkRelative = "relative"
	LinkGitHub   = "github"
	LinkObsidian = "obsidian"
)

type Links struct {
	Style   string `json:"style,omitempty"`
	RepoURL string `json:"repo_url,omitempty"`
}

func (links Links) StyleOrDefault() string {
	if links.Style == "" {
		return LinkNone
	}
	return links.Style
}

// Resolve returns the settings that affect rendered pages. The zero value
// preserves the original representation used by existing dependencies.
func (links Links) Resolve() (Links, error) {
	switch links.StyleOrDefault() {
	case LinkNone:
		return Links{}, nil
	case LinkRelative, LinkObsidian:
		return Links{Style: links.Style}, nil
	case LinkGitHub:
		repository, err := repoLinkURL(links.RepoURL)
		if err != nil {
			return Links{}, err
		}
		return Links{Style: LinkGitHub, RepoURL: repository}, nil
	default:
		return Links{}, fmt.Errorf("links.style: unknown style %q", links.Style)
	}
}

func repoLinkURL(value string) (string, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") ||
		parsed.User != nil || strings.ContainsAny(value, "?#\\ \t\r\n") {
		return "", errors.New("links.repo_url: github style requires an absolute HTTP(S) repository URL without credentials, query, or fragment")
	}
	root := strings.TrimSuffix(parsed.Path, "/")
	if root != path.Clean(root) || strings.Count(root, "/") < 2 || strings.ContainsAny(root, "?#\\ \t\r\n") ||
		strings.Contains(strings.ToLower(parsed.EscapedPath()), "%2f") {
		return "", errors.New("links.repo_url: expected a repository path such as /owner/repo")
	}
	parsed.Path = root
	parsed.RawPath = ""
	return parsed.String(), nil
}

func parseLinkKey(links *Links, line string) error {
	key, value, ok := strings.Cut(line, ":")
	if !ok {
		return fmt.Errorf("invalid links config line: %q", line)
	}
	value, err := parseYAMLString(strings.TrimSpace(value))
	if err != nil {
		return fmt.Errorf("links.%s: %w", key, err)
	}
	switch key {
	case "style":
		links.Style = value
	case "repo_url":
		links.RepoURL = value
	default:
		return fmt.Errorf("unknown links config key %q", key)
	}
	return nil
}
