package wiki

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/diagram"
	"github.com/agentic-tooling/agentwiki/internal/harness"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/modules"
	"github.com/agentic-tooling/agentwiki/internal/update"
	"github.com/agentic-tooling/agentwiki/internal/verify"
)

type UpdateOptions struct {
	Root            string
	Config          config.Config
	Current         index.Snapshot
	Plan            update.Plan
	Dependencies    update.DependencyState
	DependencyValid bool
	Harness         harness.Harness
	Model           string
	Timeout         time.Duration
	Render          RenderOptions
	Now             func() time.Time
	// Version pins the agentwiki version stamped into index.md; empty resolves
	// the build's own version.
	Version string
}

type UpdateResult struct {
	Command          string                 `json:"command"`
	AlreadyCurrent   bool                   `json:"already_current"`
	EvaluatedPages   []string               `json:"evaluated_pages"`
	ChangedPages     []string               `json:"changed_pages"`
	RemovedPages     []string               `json:"removed_pages,omitempty"`
	ChangedDiagrams  []string               `json:"changed_diagrams,omitempty"`
	RemovedDiagrams  []string               `json:"removed_diagrams,omitempty"`
	DiagramsRendered []string               `json:"diagrams_rendered,omitempty"`
	ProseDiscarded   []ProseDiscard         `json:"prose_discarded,omitempty"`
	Verification     verify.Report          `json:"verification"`
	State            update.SuccessfulState `json:"state"`
}

func ApplyUpdate(ctx context.Context, opts UpdateOptions) (UpdateResult, error) {
	if opts.Plan.AlreadyCurrent || (len(opts.Plan.Pages) == 0 && len(opts.Plan.Diagrams) == 0) {
		return UpdateResult{}, nil
	}
	if err := ctx.Err(); err != nil {
		return UpdateResult{}, err
	}
	cfg := opts.Config
	if cfg.WikiDir == "" {
		cfg = config.Default()
	}
	baseDir := filepath.Join(opts.Root, filepath.FromSlash(cfg.WikiDir))
	now := time.Now().UTC()
	if opts.Now != nil {
		now = opts.Now().UTC()
	}
	stageDir, err := os.MkdirTemp(baseDir, ".update-stage-*")
	if err != nil {
		return UpdateResult{}, err
	}
	defer os.RemoveAll(stageDir)

	stageState, err := index.WriteSnapshot(stageDir, opts.Current, now)
	if err != nil {
		return UpdateResult{}, fmt.Errorf("stage proposed index: %w", err)
	}
	if stageState.IndexHash != opts.Plan.IndexHashAfter {
		return UpdateResult{}, fmt.Errorf("proposed index changed after planning: %s != %s", stageState.IndexHash, opts.Plan.IndexHashAfter)
	}
	proposed, err := index.Load(stageDir)
	if err != nil {
		return UpdateResult{}, fmt.Errorf("load staged index: %w", err)
	}
	moduleOpts := ModuleOptions(cfg)
	selection := modules.Select(proposed.Snapshot(), moduleOpts)
	settings := cfg.ResolvedDiagrams()
	diagrams := diagram.Build(selection, proposed.Imports, settings)
	renderOpts := pageOptions(cfg, opts.Version, architectureExists(baseDir))
	virtualPages, err := loadWikiPages(filepath.Join(baseDir, "wiki"))
	if err != nil {
		return UpdateResult{}, err
	}
	baseDependencies := update.DependencyState{SchemaVersion: update.SchemaVersion}
	var managed map[string]string
	recoveryIndex := proposed
	if opts.DependencyValid {
		baseDependencies = opts.Dependencies
		managed = managedModulePageHashes(baseDependencies)
	} else {
		recoveryIndex, err = index.Load(baseDir)
		if err != nil {
			return UpdateResult{}, fmt.Errorf("load previous diagram index: %w", err)
		}
		managed, err = recoverModulePageHashes(baseDir, opts.Plan.IndexHashBefore, virtualPages, cfg, renderOpts)
		if err != nil {
			return UpdateResult{}, err
		}
	}
	removedPages, err := modulePageRemovals(virtualPages, selection, managed)
	if err != nil {
		return UpdateResult{}, err
	}
	// A planned module page whose directory stopped qualifying is deleted below
	// rather than regenerated, so it is not a generation candidate.
	selectedPages := selection.Pages()
	pages := make([]string, 0, len(opts.Plan.Pages))
	regenerate := make(map[string]bool, len(opts.Plan.Pages))
	previousProse := make(map[string]*update.ModuleProse, len(baseDependencies.Pages))
	var previousArchitecture update.PageDependency
	for _, dependency := range baseDependencies.Pages {
		previousProse[dependency.Page] = dependency.Prose
		if dependency.Page == ArchitecturePage {
			previousArchitecture = dependency
		}
	}
	var retired []string
	var relinkArchitecture *PageCandidate
	for _, pagePlan := range opts.Plan.Pages {
		if isModulePage(pagePlan.Page) && !slices.Contains(selectedPages, pagePlan.Page) {
			retired = append(retired, pagePlan.Page)
			continue
		}
		pages = append(pages, pagePlan.Page)
		regenerate[pagePlan.Page] = pagePlan.RegenerateProse
		if pagePlan.Page == ArchitecturePage && pagePlan.RelinkOnly {
			content, exists := virtualPages[ArchitecturePage]
			if !exists || update.HashBytes(content) != previousArchitecture.OutputHash {
				return UpdateResult{}, errors.New("architecture.md changed after planning its link update")
			}
			relinkArchitecture = &PageCandidate{Name: ArchitecturePage, Markdown: string(content), Dependency: previousArchitecture}
		}
	}
	for _, page := range removedPages {
		if !slices.Contains(retired, page) {
			return UpdateResult{}, fmt.Errorf("retired module page %s is missing from the update plan", page)
		}
		delete(virtualPages, page)
	}
	diagramNames := make([]string, 0, len(opts.Plan.Diagrams))
	var imageNames []string
	for _, item := range opts.Plan.Diagrams {
		if diagram.IsImagePath(item.Page) {
			imageNames = append(imageNames, item.Page)
		} else {
			diagramNames = append(diagramNames, item.Page)
		}
	}
	managedDiagrams := managedDiagramHashes(baseDir, recoveryIndex, cfg, baseDependencies, virtualPages, !opts.DependencyValid)
	staged, err := stageDiagrams(baseDir, proposed, diagrams, diagramNames, managedDiagrams, virtualPages)
	if err != nil {
		return UpdateResult{}, err
	}
	images, err := prepareImages(opts.Root, baseDir, diagrams, settings, imageNames, baseDependencies, managedDiagrams, virtualPages, opts.Render)
	if err != nil {
		return UpdateResult{}, err
	}
	candidates, audit, err := buildCandidates(ctx, candidateOptions{
		Root: opts.Root, BaseDir: baseDir, IndexDir: filepath.Join(baseDir, "index"), WikiDir: cfg.WikiDir,
		Config: cfg, Index: proposed, Selection: selection,
		Diagrams: diagrams, DiagramImages: images.embeds,
		RenderOpts: renderOpts,
		Pages:      pages, KnownPages: candidatePageSet(virtualPages, pages, images.jobs), PreviousProse: previousProse, RegenerateProse: regenerate,
		RelinkArchitecture: relinkArchitecture,
		Harness:            opts.Harness, Model: opts.Model, Timeout: opts.Timeout,
	})
	if err != nil {
		return UpdateResult{}, withAuditError(baseDir, audit, err)
	}

	changedPages := make([]string, 0, len(candidates))
	dependencies := make([]update.PageDependency, 0, len(candidates))
	var discarded []ProseDiscard
	for _, candidate := range candidates {
		content := []byte(candidate.Markdown)
		if current, ok := virtualPages[candidate.Name]; !ok || string(current) != candidate.Markdown {
			changedPages = append(changedPages, candidate.Name)
		}
		virtualPages[candidate.Name] = content
		dependencies = append(dependencies, candidate.Dependency)
		if candidate.Discard != nil {
			discarded = append(discarded, *candidate.Discard)
		}
	}
	for _, candidate := range staged.candidates {
		dependencies = append(dependencies, candidate.Dependency)
	}
	imageCandidates, rendered, err := images.render(ctx, opts.Root, baseDir, proposed, opts.Render, virtualPages)
	if err != nil {
		return UpdateResult{}, withAuditError(baseDir, audit, err)
	}
	for _, candidate := range imageCandidates {
		dependencies = append(dependencies, candidate.Dependency)
	}
	merged, err := update.MergeDependencyState(baseDependencies, dependencies)
	if err != nil {
		return UpdateResult{}, withAuditError(baseDir, audit, err)
	}
	merged = update.RemovePages(merged, slices.Concat(retired, staged.retired, images.retired))
	report, err := verifyCandidateWiki(cfg, proposed, selection, diagrams, virtualPages)
	if err != nil {
		return UpdateResult{}, withAuditError(baseDir, audit, err)
	}

	pageOutputs := make(map[string]string, len(merged.Pages))
	sourceHead := index.Head(proposed.Git)
	for i := range merged.Pages {
		dependency := &merged.Pages[i]
		content, ok := virtualPages[dependency.Page]
		if !ok {
			err := fmt.Errorf("managed page %s is missing from staged wiki", dependency.Page)
			return UpdateResult{}, withAuditError(baseDir, audit, err)
		}
		outputHash := update.HashBytes(content)
		if outputHash != dependency.OutputHash {
			err := fmt.Errorf("managed page %s output hash does not match dependency state", dependency.Page)
			return UpdateResult{}, withAuditError(baseDir, audit, err)
		}
		pageOutputs[dependency.Page] = outputHash
		// The plan proved retained pages were unaffected. Advance their
		// dependency baseline alongside regenerated pages.
		dependency.IndexHash = stageState.IndexHash
		if dependency.Links.Style != config.LinkGitHub {
			dependency.SourceHead = sourceHead
		}
	}
	dependencyHash, err := update.DependencyHash(merged)
	if err != nil {
		return UpdateResult{}, withAuditError(baseDir, audit, err)
	}
	successful := update.SuccessfulState{
		SchemaVersion: update.SchemaVersion, SourceHead: sourceHead, IndexHash: stageState.IndexHash,
		PageDependencyHash: dependencyHash, PageOutputs: pageOutputs, UpdatedAt: now.Format(time.RFC3339),
	}
	if err := ctx.Err(); err != nil {
		return UpdateResult{}, withAuditError(baseDir, audit, err)
	}
	changedFiles := slices.Concat(changedPages, staged.changed, rendered)
	removedFiles := slices.Concat(removedPages, staged.removed, images.removed)
	rollback, err := commitStagedUpdate(baseDir, stageDir, slices.Concat(candidates, staged.candidates, imageCandidates), changedFiles, removedFiles, merged)
	if err != nil {
		return UpdateResult{}, withAuditError(baseDir, audit, err)
	}
	runDirs, err := writeHarnessAudit(baseDir, audit, nil)
	if err != nil {
		return UpdateResult{}, rollbackAfter(err, rollback)
	}
	// The successful baseline is the transaction commit marker. Harness audit
	// data is durable before this write, so a committed baseline never points to
	// a missing successful run.
	if err := update.WriteSuccessfulState(baseDir, successful); err != nil {
		cause := err
		for _, runDir := range runDirs {
			if removeErr := os.RemoveAll(runDir); removeErr != nil {
				cause = errors.Join(cause, fmt.Errorf("remove uncommitted harness audit %s: %w", runDir, removeErr))
			}
		}
		return UpdateResult{}, rollbackAfter(cause, rollback)
	}
	sort.Strings(changedPages)
	sort.Strings(pages)
	sort.Strings(removedPages)
	return UpdateResult{Command: "update", EvaluatedPages: pages, ChangedPages: changedPages, RemovedPages: removedPages, ChangedDiagrams: staged.changed, RemovedDiagrams: slices.Concat(staged.removed, images.removed), DiagramsRendered: rendered, ProseDiscarded: discarded, Verification: report, State: successful}, nil
}

func loadWikiPages(wikiDir string) (map[string][]byte, error) {
	pages := map[string][]byte{}
	rootInfo, err := os.Lstat(wikiDir)
	if err != nil {
		return nil, err
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return nil, fmt.Errorf("wiki path %s is not a real directory", wikiDir)
	}
	err = filepath.WalkDir(wikiDir, func(file string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("wiki path %s is a symlink", file)
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(wikiDir, file)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			if strings.EqualFold(filepath.Ext(name), ".md") || diagram.IsArtifactPath(name) {
				return fmt.Errorf("wiki path %s is not a regular file", file)
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(name), ".md") && !diagram.IsArtifactPath(name) {
			pages[name] = nil // Only presence is needed for other image references.
			return nil
		}
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		pages[name] = content
		return nil
	})
	return pages, err
}

func withAuditError(baseDir string, audit *harnessAudit, cause error) error {
	if _, err := writeHarnessAudit(baseDir, audit, cause); err != nil {
		return errors.Join(cause, fmt.Errorf("write harness audit: %w", err))
	}
	return cause
}
