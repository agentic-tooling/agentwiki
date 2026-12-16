package wiki

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/diagram"
	"github.com/agentic-tooling/agentwiki/internal/harness"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
	"github.com/agentic-tooling/agentwiki/internal/update"
	"github.com/agentic-tooling/agentwiki/internal/verify"
)

type GenerateOptions struct {
	Root         string
	Config       config.Config
	DryRun       bool
	PagesPattern string
	// Version is the agentwiki version stamped into the index.md footer.
	Version string
}

type GenerateResult struct {
	Pages            []string       `json:"pages_written"`
	DiagramsWritten  []string       `json:"diagrams_written"`
	ProseDiscarded   []ProseDiscard `json:"prose_discarded"`
	DiagramsRendered []string       `json:"diagrams_rendered"`
}

func GenerateNone(ctx context.Context, opts GenerateOptions) (GenerateResult, error) {
	return generateWiki(ctx, opts, nil, "", 0)
}

// HasProsePages reports whether a dry-run selection needs a harness.
func HasProsePages(pages []string) bool {
	for _, page := range pages {
		if isModulePage(page) || page == ArchitecturePage {
			return true
		}
	}
	return false
}

func generateWiki(ctx context.Context, opts GenerateOptions, selected harness.Harness, model string, timeout time.Duration) (GenerateResult, error) {
	if err := ctx.Err(); err != nil {
		return GenerateResult{}, err
	}
	cfg := opts.Config
	if cfg.WikiDir == "" {
		cfg = config.Default()
	}
	baseDir := filepath.Join(opts.Root, filepath.FromSlash(cfg.WikiDir))
	idx, err := index.Load(baseDir)
	if err != nil {
		return GenerateResult{}, err
	}
	moduleOpts := ModuleOptions(cfg)
	selection := modules.Select(idx.Snapshot(), moduleOpts)
	diagrams := diagram.Build(selection, idx.Imports, cfg.ResolvedDiagrams())
	names := append([]string{IndexPage, "quickstart.md", "source-map.md"}, selection.Pages()...)
	if selected != nil {
		names = append(names, ArchitecturePage)
	}
	pages := []string{}
	for _, name := range names {
		matches, err := matchesPage(opts.PagesPattern, name)
		if err != nil {
			return GenerateResult{}, err
		}
		if matches {
			pages = append(pages, name)
		}
	}
	diagramSelected := func(name string) bool {
		matches, _ := matchesDiagram(opts.PagesPattern, name)
		return matches
	}
	diagramNames := []string{}
	for _, name := range diagrams.Paths() {
		if diagramSelected(name) {
			diagramNames = append(diagramNames, name)
		}
	}
	if len(pages) == 0 && len(diagramNames) == 0 {
		return GenerateResult{}, fmt.Errorf("no generated pages match %q", opts.PagesPattern)
	}
	sort.Strings(pages)
	result := GenerateResult{Pages: pages, DiagramsWritten: diagramNames, ProseDiscarded: []ProseDiscard{}, DiagramsRendered: []string{}}
	if opts.DryRun {
		return result, nil
	}

	wikiDir := filepath.Join(baseDir, "wiki")
	present, err := loadWikiPages(wikiDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return GenerateResult{}, err
	}
	// Preserve the initial deterministic wiki on a failed architecture run.
	if len(present) == 0 && selected != nil && opts.PagesPattern == "" {
		if _, err := GenerateNone(ctx, opts); err != nil {
			return GenerateResult{}, err
		}
		present, err = loadWikiPages(wikiDir)
		if err != nil {
			return GenerateResult{}, err
		}
	}
	if present == nil {
		present = make(map[string][]byte)
	}
	renderOpts := pageOptions(cfg, opts.Version, architectureExists(baseDir))
	previous, err := update.LoadDependencies(baseDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return GenerateResult{}, fmt.Errorf("load page dependencies: %w", err)
	}
	managed := managedModulePageHashes(previous)
	dependencyMissing := errors.Is(err, os.ErrNotExist)
	if dependencyMissing {
		managed, err = recoverModulePageHashes(baseDir, idx.State.IndexHash, present, cfg, renderOpts)
		if err != nil {
			return GenerateResult{}, err
		}
	}
	retired, err := modulePageRemovals(present, selection, managed)
	if err != nil {
		return GenerateResult{}, err
	}
	var removals []string
	for _, page := range retired {
		if matches, _ := matchesPage(opts.PagesPattern, page); matches {
			removals = append(removals, page)
			delete(present, page)
		}
	}
	managedDiagrams := managedDiagramHashes(baseDir, idx, cfg, previous, present, dependencyMissing)
	for name := range managedDiagrams {
		if _, expected := diagrams[name]; !expected && diagramSelected(name) {
			diagramNames = append(diagramNames, name)
		}
	}
	sort.Strings(diagramNames)
	staged, err := stageDiagrams(baseDir, idx, diagrams, diagramNames, managedDiagrams, present)
	if err != nil {
		return GenerateResult{}, err
	}
	removals = append(removals, staged.retired...)
	result.DiagramsWritten = append([]string{}, staged.changed...)
	regenerate := make(map[string]bool)
	if selected != nil {
		for _, page := range pages {
			regenerate[page] = isModulePage(page)
		}
	}
	candidates, audit, err := buildCandidates(ctx, candidateOptions{
		Root: opts.Root, BaseDir: baseDir, IndexDir: filepath.Join(baseDir, "index"), WikiDir: cfg.WikiDir,
		Config: cfg, Index: idx, Selection: selection, RenderOpts: renderOpts,
		Diagrams: diagrams,
		Pages:    pages, KnownPages: candidatePageSet(present, pages), RegenerateProse: regenerate,
		Harness: selected, Model: model, Timeout: timeout,
	})
	if err != nil {
		return GenerateResult{}, withAuditError(baseDir, audit, err)
	}
	documents := make(map[string]string, len(candidates))
	dependencies := make([]update.PageDependency, 0, len(candidates))
	for _, candidate := range staged.candidates {
		if slices.Contains(staged.changed, candidate.Name) {
			documents[candidate.Name] = candidate.Markdown
		}
		dependencies = append(dependencies, candidate.Dependency)
	}
	for _, candidate := range candidates {
		present[candidate.Name] = []byte(candidate.Markdown)
		documents[candidate.Name] = candidate.Markdown
		dependencies = append(dependencies, candidate.Dependency)
		if candidate.Discard != nil {
			result.ProseDiscarded = append(result.ProseDiscarded, *candidate.Discard)
		}
	}
	if _, err := verifyCandidateWiki(cfg, idx, selection, diagrams, present); err != nil {
		return GenerateResult{}, withAuditError(baseDir, audit, err)
	}
	if err := ctx.Err(); err != nil {
		return GenerateResult{}, withAuditError(baseDir, audit, err)
	}
	rollback, err := commitPagesAndDependencies(baseDir, documents, dependencies, removals)
	if err != nil {
		return GenerateResult{}, withAuditError(baseDir, audit, err)
	}
	if _, err := writeHarnessAudit(baseDir, audit, nil); err != nil {
		return GenerateResult{}, rollbackAfter(err, rollback)
	}
	return result, nil
}

func matchesPage(pattern, page string) (bool, error) {
	if pattern == "" {
		return true, nil
	}
	matches, err := path.Match(pattern, page)
	if err != nil {
		return false, fmt.Errorf("invalid --pages glob %q: %w", pattern, err)
	}
	return matches, nil
}

func candidatePageSet(existing map[string][]byte, planned []string) map[string]struct{} {
	known := make(map[string]struct{}, len(existing)+len(planned))
	for page := range existing {
		known[page] = struct{}{}
	}
	for _, page := range planned {
		known[page] = struct{}{}
	}
	return known
}

func verifyCandidateWiki(cfg config.Config, idx index.Loaded, selection modules.Selection, diagrams diagram.Set, pages map[string][]byte) (verify.Report, error) {
	report := verify.VerifyPages(path.Join(cfg.WikiDir, "wiki"), idx, pages)
	report.CheckModuleCitations(selection)
	report.CheckDiagrams(diagrams, pages)
	if len(report.Errors) > 0 {
		first := report.Errors[0]
		return report, fmt.Errorf("strict verification failed with %d errors; %s:%d: %s", len(report.Errors), first.Page, first.Line, first.Message)
	}
	return report, nil
}
