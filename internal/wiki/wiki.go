package wiki

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
	"github.com/agentic-tooling/agentwiki/internal/render"
	"github.com/agentic-tooling/agentwiki/internal/update"
)

type GenerateOptions struct {
	Root   string
	Config config.Config
	DryRun bool
	// Version is the agentwiki version stamped into the index.md footer. Tests
	// pin it; an empty value resolves the build's own version.
	Version string
}

type GenerateResult struct {
	Pages []string
}

func GenerateNone(ctx context.Context, opts GenerateOptions) (GenerateResult, error) {
	if err := ctx.Err(); err != nil {
		return GenerateResult{}, err
	}
	baseDir := filepath.Join(opts.Root, filepath.FromSlash(opts.Config.WikiDir))
	idx, err := index.Load(baseDir)
	if err != nil {
		return GenerateResult{}, err
	}

	moduleOpts := ModuleOptions(opts.Config)
	selection := modules.Select(idx.Snapshot(), moduleOpts)
	renderOpts := pageOptions(opts.Config, opts.Version, architectureExists(baseDir))
	pages, dependencies, err := buildModulePages(idx, selection, moduleOpts, renderOpts)
	if err != nil {
		return GenerateResult{}, err
	}
	pages["quickstart.md"] = render.QuickstartMarkdown(idx, opts.Config.WikiDir)
	pages["source-map.md"] = render.SourceMapMarkdown(idx)

	names := make([]string, 0, len(pages))
	for name := range pages {
		names = append(names, name)
	}
	sort.Strings(names)
	if opts.DryRun {
		return GenerateResult{Pages: names}, nil
	}
	quickstart, err := buildPageDependency(idx, "quickstart.md", "deterministic", quickstartGenerator, "", "", "", pages["quickstart.md"], quickstartInputs, nil, true)
	if err != nil {
		return GenerateResult{}, err
	}
	sourceMap, err := buildPageDependency(idx, "source-map.md", "deterministic", sourceMapGenerator, "", "", "", pages["source-map.md"], sourceMapInputs, nil, true)
	if err != nil {
		return GenerateResult{}, err
	}
	present, err := loadWikiPages(filepath.Join(baseDir, "wiki"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return GenerateResult{}, err
	}
	previous, err := update.LoadDependencies(baseDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return GenerateResult{}, fmt.Errorf("load page dependencies: %w", err)
	}
	managed := managedModulePageHashes(previous)
	if errors.Is(err, os.ErrNotExist) {
		for _, dependency := range dependencies {
			if content, exists := present[dependency.Page]; exists && update.HashBytes(content) == dependency.OutputHash {
				managed[dependency.Page] = dependency.OutputHash
			}
		}
	}
	removals, err := modulePageRemovals(present, selection, managed)
	if err != nil {
		return GenerateResult{}, err
	}
	dependencies = append(dependencies, quickstart, sourceMap)
	if _, err := commitPagesAndDependencies(baseDir, pages, dependencies, removals); err != nil {
		return GenerateResult{}, err
	}
	return GenerateResult{Pages: names}, nil
}
