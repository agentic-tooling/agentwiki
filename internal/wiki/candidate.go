package wiki

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/harness"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
	"github.com/agentic-tooling/agentwiki/internal/render"
	"github.com/agentic-tooling/agentwiki/internal/update"
)

type PageCandidate struct {
	Name       string
	Markdown   string
	Dependency update.PageDependency
}

type candidateOptions struct {
	Root       string
	BaseDir    string
	IndexDir   string
	WikiDir    string
	Config     config.Config
	Version    string
	Index      index.Loaded
	Selection  modules.Selection
	RenderOpts render.PageOptions
	Pages      []string
	Harness    harness.Harness
	Model      string
	Timeout    time.Duration
}

type harnessAudit struct {
	attempts []harnessAttemptAudit
}

type harnessAttemptAudit struct {
	request harness.RunRequest
	result  harness.RunResult
	started time.Time
	err     error
}

func buildCandidates(ctx context.Context, opts candidateOptions) ([]PageCandidate, *harnessAudit, error) {
	pages := append([]string(nil), opts.Pages...)
	sort.Strings(pages)
	candidates := make([]PageCandidate, 0, len(pages))
	var audit *harnessAudit
	for _, page := range pages {
		if err := ctx.Err(); err != nil {
			return nil, audit, err
		}
		var candidate PageCandidate
		var err error
		switch {
		case page == "quickstart.md" || page == "source-map.md":
			candidate, err = buildDeterministicCandidate(opts.Index, opts.WikiDir, page)
		case page == IndexPage:
			candidate, err = buildIndexCandidate(opts)
		case isModulePage(page):
			candidate, err = buildModuleCandidate(opts, page)
		case page == ArchitecturePage:
			candidate, audit, err = buildArchitectureCandidate(ctx, opts)
		default:
			err = fmt.Errorf("page %s has no registered generator", page)
		}
		if err != nil {
			return nil, audit, err
		}
		candidates = append(candidates, candidate)
	}
	return candidates, audit, nil
}

func buildDeterministicCandidate(idx index.Loaded, wikiDir, page string) (PageCandidate, error) {
	var markdown, generator string
	var inputs []string
	switch page {
	case "quickstart.md":
		markdown = render.QuickstartMarkdown(idx, wikiDir)
		generator = quickstartGenerator
		inputs = quickstartInputs
	case "source-map.md":
		markdown = render.SourceMapMarkdown(idx)
		generator = sourceMapGenerator
		inputs = sourceMapInputs
	default:
		return PageCandidate{}, fmt.Errorf("page %s is not deterministic", page)
	}
	dependency, err := buildPageDependency(idx, page, "deterministic", generator, "", "", "", markdown, inputs, nil, true)
	if err != nil {
		return PageCandidate{}, err
	}
	return PageCandidate{Name: page, Markdown: markdown, Dependency: dependency}, nil
}

func buildIndexCandidate(opts candidateOptions) (PageCandidate, error) {
	markdown := render.IndexMarkdown(opts.Index, opts.Selection, opts.RenderOpts)
	dependency, err := buildPageDependency(opts.Index, IndexPage, update.KindIndex, indexGenerator, "", "", "", markdown, indexInputs, nil, true)
	if err != nil {
		return PageCandidate{}, err
	}
	return PageCandidate{Name: IndexPage, Markdown: markdown, Dependency: dependency}, nil
}

func buildModuleCandidate(opts candidateOptions, page string) (PageCandidate, error) {
	slug := strings.TrimSuffix(strings.TrimPrefix(page, "modules/"), ".md")
	module, ok := opts.Selection.Lookup(slug)
	if !ok {
		return PageCandidate{}, fmt.Errorf("module page %s no longer has a qualifying directory", page)
	}
	markdown := render.ModuleMarkdown(opts.Index, module, opts.Selection, opts.RenderOpts)
	dependency, err := buildModuleDependency(opts.Index, module, markdown)
	if err != nil {
		return PageCandidate{}, err
	}
	return PageCandidate{Name: page, Markdown: markdown, Dependency: dependency}, nil
}

func buildArchitectureCandidate(ctx context.Context, opts candidateOptions) (PageCandidate, *harnessAudit, error) {
	if opts.Harness == nil {
		return PageCandidate{}, nil, errors.New("architecture.md requires a configured claude, codex, or opencode harness")
	}
	prompt := ArchitecturePrompt(opts.Index)
	request := harness.RunRequest{
		RepoRoot: opts.Root,
		WorkDir:  opts.BaseDir,
		IndexDir: opts.IndexDir,
		Page:     ArchitecturePage,
		Prompt:   prompt,
		Model:    opts.Model,
		Timeout:  harness.DefaultTimeout(opts.Timeout),
	}
	result, audit, err := runValidatedHarness(ctx, opts.Harness, request, opts.Index)
	if err != nil {
		return PageCandidate{}, audit, err
	}
	dependency, err := buildPageDependency(opts.Index, ArchitecturePage, "harness", architectureGenerator, opts.Harness.Name(), opts.Model, result.EffectiveModel, result.Markdown, architectureInputs, prompt, false)
	if err != nil {
		return PageCandidate{}, audit, err
	}
	return PageCandidate{Name: ArchitecturePage, Markdown: result.Markdown, Dependency: dependency}, audit, nil
}

func writeHarnessAudit(baseDir string, audit *harnessAudit, runErr error) ([]string, error) {
	if audit == nil {
		return nil, nil
	}
	runDirs := make([]string, 0, len(audit.attempts))
	for i, attempt := range audit.attempts {
		attemptErr := attempt.err
		if runErr != nil && i == len(audit.attempts)-1 {
			attemptErr = runErr
		}
		runDir, err := harness.WriteRun(baseDir, attempt.request, attempt.result, attemptErr, attempt.started)
		if err != nil {
			for _, dir := range runDirs {
				_ = os.RemoveAll(dir)
			}
			return nil, err
		}
		runDirs = append(runDirs, runDir)
	}
	return runDirs, nil
}
