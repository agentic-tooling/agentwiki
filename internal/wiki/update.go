package wiki

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/harness"
	"github.com/agentic-tooling/agentwiki/internal/index"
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
	Now             func() time.Time
}

type UpdateResult struct {
	Command        string                 `json:"command"`
	AlreadyCurrent bool                   `json:"already_current"`
	EvaluatedPages []string               `json:"evaluated_pages"`
	ChangedPages   []string               `json:"changed_pages"`
	Verification   verify.Report          `json:"verification"`
	State          update.SuccessfulState `json:"state"`
}

func ApplyUpdate(ctx context.Context, opts UpdateOptions) (UpdateResult, error) {
	if opts.Plan.AlreadyCurrent || len(opts.Plan.Pages) == 0 {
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
	pages := make([]string, 0, len(opts.Plan.Pages))
	for _, pagePlan := range opts.Plan.Pages {
		pages = append(pages, pagePlan.Page)
	}
	candidates, audit, err := buildCandidates(ctx, candidateOptions{
		Root: opts.Root, BaseDir: baseDir, IndexDir: filepath.Join(baseDir, "index"), WikiDir: cfg.WikiDir, Index: proposed, Pages: pages, Harness: opts.Harness, Model: opts.Model, Timeout: opts.Timeout,
	})
	if err != nil {
		return UpdateResult{}, withAuditError(baseDir, audit, err)
	}

	virtualPages, err := loadWikiPages(filepath.Join(baseDir, "wiki"))
	if err != nil {
		return UpdateResult{}, withAuditError(baseDir, audit, err)
	}
	changedPages := make([]string, 0, len(candidates))
	dependencies := make([]update.PageDependency, 0, len(candidates))
	for _, candidate := range candidates {
		content := []byte(candidate.Markdown)
		if current, ok := virtualPages[candidate.Name]; !ok || string(current) != candidate.Markdown {
			changedPages = append(changedPages, candidate.Name)
		}
		virtualPages[candidate.Name] = content
		dependencies = append(dependencies, candidate.Dependency)
	}
	baseDependencies := update.DependencyState{SchemaVersion: update.SchemaVersion}
	if opts.DependencyValid {
		baseDependencies = opts.Dependencies
	}
	merged, err := update.MergeDependencyState(baseDependencies, dependencies)
	if err != nil {
		return UpdateResult{}, withAuditError(baseDir, audit, err)
	}
	report := verify.VerifyPages(path.Join(cfg.WikiDir, "wiki"), proposed, virtualPages)
	if len(report.Errors) > 0 {
		first := report.Errors[0]
		err := fmt.Errorf("strict verification failed with %d errors; %s:%d: %s", len(report.Errors), first.Page, first.Line, first.Message)
		return UpdateResult{}, withAuditError(baseDir, audit, err)
	}

	dependencyHash, err := update.DependencyHash(merged)
	if err != nil {
		return UpdateResult{}, withAuditError(baseDir, audit, err)
	}
	pageOutputs := make(map[string]string, len(merged.Pages))
	for _, dependency := range merged.Pages {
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
	}
	successful := update.SuccessfulState{
		SchemaVersion: update.SchemaVersion, SourceHead: sourceHead(proposed.Git), IndexHash: stageState.IndexHash,
		PageDependencyHash: dependencyHash, PageOutputs: pageOutputs, UpdatedAt: now.Format(time.RFC3339),
	}
	rollback, err := commitStagedUpdate(baseDir, stageDir, candidates, changedPages, merged)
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
	return UpdateResult{Command: "update", EvaluatedPages: pages, ChangedPages: changedPages, Verification: report, State: successful}, nil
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
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("wiki path %s is not a regular file", file)
		}
		rel, err := filepath.Rel(wikiDir, file)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		pages[filepath.ToSlash(rel)] = content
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
