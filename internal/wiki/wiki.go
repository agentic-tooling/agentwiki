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
	Render       RenderOptions
	// Snapshot is a freshly collected index to publish with wiki artifacts.
	Snapshot *index.Snapshot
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
	indexDir := baseDir
	var stageDir string
	if opts.Snapshot != nil {
		var err error
		stageDir, err = os.MkdirTemp(baseDir, ".generate-stage-*")
		if err != nil {
			return GenerateResult{}, err
		}
		defer func() { _ = os.RemoveAll(stageDir) }()
		if _, err := index.WriteSnapshot(stageDir, *opts.Snapshot, time.Now().UTC()); err != nil {
			return GenerateResult{}, fmt.Errorf("stage generated index: %w", err)
		}
		indexDir = stageDir
	}
	idx, err := index.Load(indexDir)
	if err != nil {
		return GenerateResult{}, err
	}
	moduleOpts := ModuleOptions(cfg)
	selection := modules.Select(idx.Snapshot(), moduleOpts)
	settings := cfg.ResolvedDiagrams()
	diagrams := diagram.Build(selection, idx.Imports, settings)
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
	imageNames := imageNamesForGeneration(diagrams, settings, nil, opts.PagesPattern, opts.Render)
	if len(pages) == 0 && len(diagramNames) == 0 && len(imageNames) == 0 {
		return GenerateResult{}, fmt.Errorf("no generated pages match %q", opts.PagesPattern)
	}
	sort.Strings(pages)
	result := GenerateResult{Pages: pages, DiagramsWritten: slices.Concat(diagramNames, imageNames), ProseDiscarded: []ProseDiscard{}, DiagramsRendered: []string{}}
	if opts.DryRun {
		return result, nil
	}

	wikiDir := filepath.Join(baseDir, "wiki")
	present, err := loadWikiPages(wikiDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return GenerateResult{}, err
	}
	// Preserve the initial deterministic wiki on a failed architecture run.
	if len(present) == 0 && selected != nil && opts.PagesPattern == "" &&
		cfg.ArchitectureStrategy != config.ArchitectureSectioned && (opts.Render.NoRender || !settings.RendersImages()) {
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
	recoverOwnership := errors.Is(err, os.ErrNotExist) && len(present) > 0
	previousIndex := idx
	if recoverOwnership && stageDir != "" {
		// Initialization creates the index directory. Only a persisted state
		// file indicates that there is previous index data to recover against.
		_, stateErr := os.Lstat(filepath.Join(baseDir, "state.json"))
		switch {
		case errors.Is(stateErr, os.ErrNotExist):
			recoverOwnership = false
		case stateErr != nil:
			return GenerateResult{}, fmt.Errorf("inspect previous index state: %w", stateErr)
		default:
			previousIndex, err = index.Load(baseDir)
			if err != nil {
				return GenerateResult{}, fmt.Errorf("load previous index for dependency recovery: %w", err)
			}
		}
	}
	if recoverOwnership {
		managed, err = recoverModulePageHashes(baseDir, previousIndex.State.IndexHash, present, cfg, renderOpts)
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
	managedDiagrams := managedDiagramHashes(baseDir, previousIndex, cfg, previous, present, recoverOwnership)
	var managedImages []string
	for name := range managedDiagrams {
		if diagram.IsImagePath(name) {
			managedImages = append(managedImages, name)
			continue
		}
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
	imageNames = imageNamesForGeneration(diagrams, settings, managedImages, opts.PagesPattern, opts.Render)
	images, err := prepareImages(opts.Root, baseDir, diagrams, settings, imageNames, previous, managedDiagrams, present, opts.Render)
	if err != nil {
		return GenerateResult{}, err
	}
	removals = append(removals, images.retired...)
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
		Diagrams:      diagrams,
		DiagramImages: images.embeds,
		Pages:         pages, KnownPages: candidatePageSet(present, pages, images.jobs), RegenerateProse: regenerate,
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
	imageCandidates, rendered, err := images.render(ctx, opts.Root, baseDir, idx, opts.Render, present)
	if err != nil {
		return GenerateResult{}, withAuditError(baseDir, audit, err)
	}
	result.DiagramsRendered = append(result.DiagramsRendered, rendered...)
	for _, candidate := range imageCandidates {
		documents[candidate.Name] = candidate.Markdown
		dependencies = append(dependencies, candidate.Dependency)
	}
	if _, err := verifyCandidateWiki(cfg, idx, selection, diagrams, present); err != nil {
		return GenerateResult{}, withAuditError(baseDir, audit, err)
	}
	if err := ctx.Err(); err != nil {
		return GenerateResult{}, withAuditError(baseDir, audit, err)
	}
	var rollback func() error
	if stageDir == "" {
		rollback, err = commitPagesAndDependencies(baseDir, documents, dependencies, removals)
	} else {
		merged, mergeErr := update.PrepareMergedDependencies(baseDir, dependencies)
		if mergeErr != nil {
			return GenerateResult{}, withAuditError(baseDir, audit, mergeErr)
		}
		var changed []string
		for name := range documents {
			changed = append(changed, name)
		}
		sort.Strings(changed)
		all := slices.Concat(candidates, staged.candidates, imageCandidates)
		rollback, err = commitStagedUpdate(baseDir, stageDir, all, changed, removals, update.RemovePages(merged, removals))
	}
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

func candidatePageSet(existing map[string][]byte, planned []string, imageJobs []imageJob) map[string]struct{} {
	known := make(map[string]struct{}, len(existing)+len(planned)+len(imageJobs))
	for page := range existing {
		known[page] = struct{}{}
	}
	for _, page := range planned {
		known[page] = struct{}{}
	}
	for _, job := range imageJobs {
		known[job.path] = struct{}{}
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
