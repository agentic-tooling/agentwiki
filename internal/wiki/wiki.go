package wiki

import (
	"context"
	"path/filepath"

	"github.com/agentic-tooling/personalwiki/internal/config"
	"github.com/agentic-tooling/personalwiki/internal/index"
	"github.com/agentic-tooling/personalwiki/internal/render"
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
		"quickstart.md": render.QuickstartMarkdown(idx),
		"source-map.md": render.SourceMapMarkdown(idx),
	}
	names := []string{"quickstart.md", "source-map.md"}
	if opts.DryRun {
		return GenerateResult{Pages: names}, nil
	}
	wikiDir := filepath.Join(baseDir, "wiki")
	for _, name := range names {
		if err := writeWikiPage(wikiDir, name, pages[name]); err != nil {
			return GenerateResult{}, err
		}
	}
	return GenerateResult{Pages: names}, nil
}
