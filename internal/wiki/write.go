package wiki

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/diagram"
)

func writeWikiPage(wikiDir, name, content string) error {
	path, err := safeWikiPath(wikiDir, name)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

func safeWikiPath(wikiDir, name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("empty wiki page name")
	}
	if filepath.IsAbs(name) {
		return "", fmt.Errorf("wiki page %q must be relative", name)
	}
	clean := filepath.Clean(filepath.FromSlash(name))
	if clean == "." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || clean == ".." {
		return "", fmt.Errorf("wiki page %q escapes wiki directory", name)
	}
	if strings.ToLower(filepath.Ext(clean)) != ".md" && !diagram.IsArtifactPath(filepath.ToSlash(clean)) {
		return "", fmt.Errorf("wiki artifact %q must be a Markdown page or generated diagram path", name)
	}
	return filepath.Join(wikiDir, clean), nil
}
