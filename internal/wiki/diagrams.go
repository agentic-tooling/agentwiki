package wiki

import (
	"fmt"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/diagram"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
	"github.com/agentic-tooling/agentwiki/internal/update"
)

const (
	diagramGenerator = "mermaid-imports/v1"
	imageGenerator   = "mermaid-image/v1"
)

func embedDiagram(candidate *PageCandidate, diagrams diagram.Set, image string) error {
	embed := diagrams.RenderedEmbedFor(candidate.Name, image)
	if embed == "" {
		return nil
	}
	candidate.Markdown = insertDiagram(candidate.Name, candidate.Markdown, embed)
	inputHash, err := update.HashJSON([]string{candidate.Dependency.InputHash, update.HashBytes([]byte(embed))})
	if err != nil {
		return err
	}
	candidate.Dependency.InputHash = inputHash
	candidate.Dependency.OutputHash = update.HashBytes([]byte(candidate.Markdown))
	candidate.Dependency.DiagramImage = image
	return nil
}

func insertDiagram(page, markdown, embed string) string {
	if embed == "" {
		return markdown
	}
	if page == IndexPage {
		if footer := strings.LastIndex(markdown, "## Generation\n"); footer >= 0 {
			return markdown[:footer] + embed + "\n" + markdown[footer:]
		}
	}
	return strings.TrimRight(markdown, "\n") + "\n\n" + embed
}

func managedDiagramHashes(baseDir string, idx index.Loaded, cfg config.Config, dependencies update.DependencyState, present map[string][]byte, recover bool) map[string]string {
	hashes := make(map[string]string)
	for _, dependency := range dependencies.Pages {
		if dependency.Kind == update.KindDiagram {
			hashes[dependency.Page] = dependency.OutputHash
		}
	}
	if !recover {
		return hashes
	}
	match := func(name, hash string) {
		if content, ok := present[name]; ok && update.HashBytes(content) == hash {
			hashes[name] = hash
		}
	}
	if successful, err := update.LoadSuccessfulState(baseDir); err == nil {
		for name, hash := range successful.PageOutputs {
			if diagram.IsArtifactPath(name) {
				match(name, hash)
			}
		}
	}
	settings := cfg.ResolvedDiagrams()
	settings.Enabled = true
	selection := modules.Select(idx.Snapshot(), ModuleOptions(cfg))
	for name, artifact := range diagram.Build(selection, idx.Imports, settings) {
		match(name, update.HashBytes([]byte(artifact.Text)))
	}
	return hashes
}

type stagedDiagrams struct {
	candidates []PageCandidate
	changed    []string
	removed    []string
	retired    []string
}

// stageDiagrams applies only planned paths to the virtual wiki. Ownership
// comes from dependency metadata or matching previous deterministic bytes.
func stageDiagrams(baseDir string, idx index.Loaded, expected diagram.Set, names []string, managed map[string]string, contents map[string][]byte) (stagedDiagrams, error) {
	var guarded []string
	for _, name := range names {
		_, wanted := expected[name]
		_, owned := managed[name]
		if wanted || owned {
			guarded = append(guarded, name)
		}
	}
	if err := checkDiagramPaths(baseDir, guarded); err != nil {
		return stagedDiagrams{}, err
	}
	var result stagedDiagrams
	for _, name := range names {
		if !diagram.IsPath(name) {
			return stagedDiagrams{}, fmt.Errorf("invalid diagram path %s", name)
		}
		content, exists := contents[name]
		previousHash, owned := managed[name]
		artifact, wanted := expected[name]
		if !wanted {
			if !owned {
				continue
			}
			result.retired = append(result.retired, name)
			if exists {
				if update.HashBytes(content) != previousHash {
					return stagedDiagrams{}, fmt.Errorf("retired diagram %s has local edits; move it before retrying", name)
				}
				delete(contents, name)
				result.removed = append(result.removed, name)
			}
			continue
		}
		if exists && !owned {
			return stagedDiagrams{}, fmt.Errorf("unmanaged diagram %s conflicts with a generated path; move it before retrying", name)
		}
		hash := update.HashBytes([]byte(artifact.Text))
		result.candidates = append(result.candidates, PageCandidate{Name: name, Markdown: artifact.Text, Dependency: update.PageDependency{
			Page: name, Kind: update.KindDiagram, Generator: diagramGenerator, IndexHash: idx.State.IndexHash, SourceHead: index.Head(idx.Git),
			IndexInputs: []string{"files", "imports", "repo", "symbols"}, InputHash: hash, OutputHash: hash,
		}})
		if !exists || string(content) != artifact.Text {
			contents[name] = []byte(artifact.Text)
			result.changed = append(result.changed, name)
		}
	}
	return result, nil
}
