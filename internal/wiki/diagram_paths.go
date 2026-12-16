package wiki

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/diagram"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
	"github.com/agentic-tooling/agentwiki/internal/update"
)

// PreflightDiagramPaths checks the planned diagram names before generate
// persists its newly collected index.
func PreflightDiagramPaths(opts GenerateOptions, snapshot index.Snapshot) error {
	baseDir := filepath.Join(opts.Root, filepath.FromSlash(opts.Config.WikiDir))
	names := make(map[string]bool)
	if opts.Config.ResolvedDiagrams().Enabled {
		names[diagram.ImportsPath] = true
		for _, module := range modules.Select(snapshot, ModuleOptions(opts.Config)).Modules {
			names[diagram.ModulePath(module.Slug)] = true
		}
	}
	if settings := opts.Config.ResolvedDiagrams(); settings.RendersImages() && !opts.Render.NoRender {
		for name := range names {
			if diagram.IsPath(name) {
				names[diagram.ImagePath(name, settings.Format)] = true
			}
		}
	}
	if state, err := update.LoadDependencies(baseDir); err == nil {
		for _, dependency := range state.Pages {
			if dependency.Kind == update.KindDiagram {
				names[dependency.Page] = true
			}
		}
	}
	var selected []string
	for name := range names {
		matched, err := matchesDiagram(opts.PagesPattern, name)
		if err != nil {
			return err
		}
		if matched {
			selected = append(selected, name)
		}
	}
	sort.Strings(selected)
	return checkDiagramPaths(baseDir, selected)
}

func matchesDiagram(pattern, name string) (bool, error) {
	if matched, err := matchesPage(pattern, name); matched || err != nil {
		return matched, err
	}
	if diagram.IsImagePath(name) {
		return matchesDiagram(pattern, diagram.TextPath(name))
	}
	return matchesPage(pattern, diagram.OwnerPage(name))
}

// An existing lookup without an exact directory entry means the filesystem
// resolved an alias. A canonical path on a case-sensitive filesystem can still
// coexist with a separately named entry.
func checkDiagramPaths(baseDir string, names []string) error {
	entries := make(map[string]map[string]bool)
	for _, name := range names {
		if !diagram.IsArtifactPath(name) {
			continue
		}
		parent := baseDir
		parts := strings.Split("wiki/"+name, "/")
		for i, part := range parts {
			current := filepath.Join(parent, part)
			info, err := os.Lstat(current)
			if os.IsNotExist(err) {
				break
			}
			if err != nil {
				return fmt.Errorf("inspect diagram %s: %w", name, err)
			}
			namesInParent, ok := entries[parent]
			if !ok {
				children, err := os.ReadDir(parent)
				if err != nil {
					return fmt.Errorf("inspect diagram %s: %w", name, err)
				}
				namesInParent = make(map[string]bool, len(children))
				for _, child := range children {
					namesInParent[child.Name()] = true
				}
				entries[parent] = namesInParent
			}
			if !namesInParent[part] {
				return fmt.Errorf("diagram %s conflicts with an existing filesystem alias for %s", name, strings.Join(parts[:i+1], "/"))
			}
			if i == len(parts)-1 {
				if !info.Mode().IsRegular() {
					return fmt.Errorf("diagram %s is not a real regular file", name)
				}
			} else if !info.IsDir() {
				return fmt.Errorf("diagram %s requires a real directory at %s", name, strings.Join(parts[:i+1], "/"))
			}
			parent = current
		}
	}
	return nil
}
