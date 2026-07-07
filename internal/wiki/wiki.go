package wiki

import (
	"context"
	"fmt"
	"os"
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
	if err := os.MkdirAll(wikiDir, 0o755); err != nil {
		return GenerateResult{}, err
	}
	for _, name := range names {
		path := filepath.Join(wikiDir, name)
		if err := os.WriteFile(path, []byte(pages[name]), 0o644); err != nil {
			return GenerateResult{}, fmt.Errorf("write %s: %w", name, err)
		}
	}
	return GenerateResult{Pages: names}, nil
}
