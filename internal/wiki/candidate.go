package wiki

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/diagram"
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
	Discard    *ProseDiscard
}

type candidateOptions struct {
	Root               string
	BaseDir            string
	IndexDir           string
	WikiDir            string
	Config             config.Config
	Version            string
	Index              index.Loaded
	Selection          modules.Selection
	Diagrams           diagram.Set
	DiagramImages      map[string]string
	RenderOpts         render.PageOptions
	Pages              []string
	KnownPages         map[string]struct{}
	PreviousProse      map[string]*update.ModuleProse
	RelinkArchitecture *PageCandidate
	RegenerateProse    map[string]bool
	Harness            harness.Harness
	Model              string
	Timeout            time.Duration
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
	audit := &harnessAudit{}
	links, err := opts.Config.Links.Resolve()
	if err != nil {
		return nil, audit, err
	}
	if links.Style == config.LinkGitHub {
		if _, err := render.PageLinks("", opts.WikiDir, IndexPage, index.Head(opts.Index.Git), links); err != nil {
			return nil, audit, err
		}
	}
	if containsString(pages, ArchitecturePage) {
		if opts.RelinkArchitecture != nil {
			candidates = append(candidates, *opts.RelinkArchitecture)
		} else {
			candidate, pageAudit, err := buildArchitectureCandidate(ctx, opts)
			audit.merge(pageAudit)
			if err != nil {
				return nil, audit, err
			}
			candidates = append(candidates, candidate)
		}
		opts.RenderOpts.HasArchitecture = true
	}
	var modulePages []string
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
			modulePages = append(modulePages, page)
			continue
		case page == ArchitecturePage:
			continue
		default:
			err = fmt.Errorf("page %s has no registered generator", page)
		}
		if err != nil {
			return nil, audit, err
		}
		candidates = append(candidates, candidate)
	}
	moduleCandidates, err := buildModuleCandidates(ctx, opts, modulePages, audit)
	if err != nil {
		return nil, audit, err
	}
	candidates = append(candidates, moduleCandidates...)
	for i := range candidates {
		if err := applyPageLinks(&candidates[i], opts.WikiDir, index.Head(opts.Index.Git), links); err != nil {
			return nil, audit, err
		}
		if err := embedDiagram(&candidates[i], opts.Diagrams, opts.DiagramImages[candidates[i].Name]); err != nil {
			return nil, audit, err
		}
	}
	return candidates, audit, nil
}

func applyPageLinks(candidate *PageCandidate, wikiDir, currentHead string, links config.Links) error {
	dependency := &candidate.Dependency
	if links.Style == "" && dependency.Links.Style == "" {
		return nil
	}
	if dependency.SourceInputHash != "" {
		dependency.InputHash = dependency.SourceInputHash
		dependency.SourceInputHash = ""
	}
	restoredSource := dependency.SourceMarkdown != ""
	if restoredSource {
		candidate.Markdown = dependency.SourceMarkdown
		dependency.SourceMarkdown = ""
	}
	var pinnedHead string
	if links.Style == config.LinkGitHub {
		if dependency.SourceHead == "" {
			dependency.SourceHead = currentHead
		}
		pinnedHead = dependency.SourceHead
	}
	markdown := candidate.Markdown
	if links.Style != "" || !restoredSource {
		var err error
		markdown, err = render.PageLinks(markdown, wikiDir, candidate.Name, pinnedHead, links)
		if err != nil {
			return err
		}
	}
	if links.Style != "" {
		if candidate.Name == ArchitecturePage {
			dependency.SourceMarkdown = candidate.Markdown
		}
		sourceInputHash := dependency.InputHash
		inputHash, err := update.HashJSON(struct {
			Source string
			Links  config.Links
			Head   string
		}{Source: sourceInputHash, Links: links, Head: pinnedHead})
		if err != nil {
			return err
		}
		dependency.SourceInputHash = sourceInputHash
		dependency.InputHash = inputHash
	}
	dependency.Links = links
	dependency.OutputHash = update.HashBytes([]byte(markdown))
	candidate.Markdown = markdown
	return nil
}

func (audit *harnessAudit) merge(other *harnessAudit) {
	if other != nil {
		audit.attempts = append(audit.attempts, other.attempts...)
	}
}

func buildModuleCandidates(ctx context.Context, opts candidateOptions, pages []string, audit *harnessAudit) ([]PageCandidate, error) {
	type outcome struct {
		candidate PageCandidate
		audit     *harnessAudit
		err       error
	}
	concurrency := max(1, opts.Config.HarnessConcurrency)
	var candidates []PageCandidate
	for start := 0; start < len(pages); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		count := min(concurrency, len(pages)-start)
		results := make([]outcome, count)
		var workers sync.WaitGroup
		for offset, page := range pages[start : start+count] {
			workers.Go(func() {
				candidate, pageAudit, err := buildModuleCandidate(ctx, opts, page)
				results[offset] = outcome{candidate: candidate, audit: pageAudit, err: err}
			})
		}
		workers.Wait()
		var firstErr error
		for _, result := range results {
			audit.merge(result.audit)
			candidates = append(candidates, result.candidate)
			if firstErr == nil {
				firstErr = result.err
			}
		}
		if firstErr != nil {
			return nil, firstErr
		}
		start += count
	}
	return candidates, nil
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
	dependency, err := buildIndexDependency(opts.Index, ModuleOptions(opts.Config), markdown)
	if err != nil {
		return PageCandidate{}, err
	}
	diagrams := opts.Config.ResolvedDiagrams()
	dependency.DiagramOptions = &diagrams
	return PageCandidate{Name: IndexPage, Markdown: markdown, Dependency: dependency}, nil
}

func buildModuleCandidate(ctx context.Context, opts candidateOptions, page string) (PageCandidate, *harnessAudit, error) {
	slug := strings.TrimSuffix(strings.TrimPrefix(page, "modules/"), ".md")
	module, ok := opts.Selection.Lookup(slug)
	if !ok {
		return PageCandidate{}, nil, fmt.Errorf("module page %s no longer has a qualifying directory", page)
	}
	inputHash := update.ModuleProseInputHash(module)
	prose := opts.PreviousProse[page]
	if prose != nil && prose.InputHash != inputHash {
		prose = nil
	}
	var audit *harnessAudit
	var discard *ProseDiscard
	if opts.RegenerateProse[page] {
		if opts.Harness == nil {
			return PageCandidate{}, nil, fmt.Errorf("%s requires a configured harness for module prose", page)
		}
		var err error
		prose, audit, err = generateModuleProse(ctx, opts, module, inputHash)
		if err != nil {
			return PageCandidate{}, audit, err
		}
		if prose.Discarded != "" {
			discard = &ProseDiscard{Page: page, Reason: prose.Discarded}
		}
	}
	var overview string
	if prose != nil {
		overview = prose.Markdown
		if !opts.RegenerateProse[page] && overview != "" {
			if err := validateModuleFragment(overview, module, opts.Index, opts.KnownPages); err != nil {
				discard = &ProseDiscard{Page: page, Reason: err.Error()}
				overview = ""
				prose = nil
			}
		}
	}
	markdown := render.ModuleMarkdown(opts.Index, module, opts.Selection, opts.RenderOpts, overview)
	dependency, err := buildModuleDependency(opts.Index, module, opts.RenderOpts, markdown)
	if err != nil {
		return PageCandidate{}, audit, err
	}
	dependency.Prose = prose
	return PageCandidate{Name: page, Markdown: markdown, Dependency: dependency, Discard: discard}, audit, nil
}

func buildArchitectureCandidate(ctx context.Context, opts candidateOptions) (PageCandidate, *harnessAudit, error) {
	if opts.Harness == nil {
		return PageCandidate{}, nil, errors.New("architecture.md requires a configured claude, codex, or opencode harness")
	}
	request := harness.RunRequest{
		RepoRoot: opts.Root,
		WorkDir:  opts.BaseDir,
		IndexDir: opts.IndexDir,
		Page:     ArchitecturePage,
		Model:    opts.Model,
		Timeout:  harness.DefaultTimeout(opts.Timeout),
	}
	if opts.Config.ArchitectureStrategy == config.ArchitectureSectioned {
		return buildSectionedArchitecture(ctx, opts, request)
	}
	prompt := ArchitecturePrompt(opts.Index)
	request.Prompt = prompt
	result, audit, err := runValidatedHarness(ctx, opts.Harness, request, opts.Index, opts.KnownPages)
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
	for _, attempt := range audit.attempts {
		attemptErr := attempt.err
		if runErr != nil && attemptErr == nil {
			attemptErr = runErr
			if attempt.request.Section != "" {
				attemptErr = errors.New("generation failed after section validation")
			}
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
