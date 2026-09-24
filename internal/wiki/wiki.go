package wiki

import (
	"context"
	"path/filepath"
	"sort"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
	"github.com/agentic-tooling/agentwiki/internal/render"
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

	selection := modules.Select(idx.Snapshot(), ModuleOptions(opts.Config))
	renderOpts := pageOptions(opts.Config, opts.Version, architectureExists(baseDir))
	pages, dependencies, err := buildModulePages(idx, selection, renderOpts)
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
	present, err := existingWikiPages(filepath.Join(baseDir, "wiki"))
	if err != nil {
		return GenerateResult{}, err
	}
	dependencies = append(dependencies, quickstart, sourceMap)
	if _, err := commitPagesAndDependencies(baseDir, pages, dependencies, orphanModulePages(present, selection)); err != nil {
		return GenerateResult{}, err
	}
	return GenerateResult{Pages: names}, nil
}
