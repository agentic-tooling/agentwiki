package wiki

import (
	"context"
	"path/filepath"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/render"
	"github.com/agentic-tooling/agentwiki/internal/update"
)

type GenerateOptions struct {
	Root   string
	Config config.Config
	DryRun bool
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

	pages := map[string]string{
		"quickstart.md": render.QuickstartMarkdown(idx, opts.Config.WikiDir),
		"source-map.md": render.SourceMapMarkdown(idx),
	}
	names := []string{"quickstart.md", "source-map.md"}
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
	if _, err := commitPagesAndDependencies(baseDir, pages, []update.PageDependency{quickstart, sourceMap}); err != nil {
		return GenerateResult{}, err
	}
	return GenerateResult{Pages: names}, nil
}
