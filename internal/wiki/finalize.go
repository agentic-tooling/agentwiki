package wiki

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/update"
)

var stagedIndexFiles = []string{
	"index/repo.json",
	"index/git.json",
	"index/languages.json",
	"index/files.jsonl",
	"index/symbols.jsonl",
	"index/imports.jsonl",
	"index/routes.jsonl",
	"index/configs.jsonl",
	"index/errors.jsonl",
	"state.json",
}

type fileSnapshot struct {
	path    string
	exists  bool
	content []byte
	mode    os.FileMode
	modTime time.Time
}

func commitPagesAndDependencies(baseDir string, pages map[string]string, dependencies []update.PageDependency, removals []string) (func() error, error) {
	state, err := update.PrepareMergedDependencies(baseDir, dependencies)
	if err != nil {
		return nil, err
	}
	state = update.RemovePages(state, removals)

	names := make([]string, 0, len(pages))
	for name := range pages {
		names = append(names, name)
	}
	sort.Strings(names)
	if err := checkDiagramPaths(baseDir, slices.Concat(names, removals)); err != nil {
		return nil, err
	}

	snapshots := make([]fileSnapshot, 0, len(names)+1)
	for _, name := range names {
		snapshot, err := snapshotFile(filepath.Join(baseDir, "wiki", filepath.FromSlash(name)))
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, snapshot)
	}
	for _, name := range removals {
		snapshot, err := snapshotFile(filepath.Join(baseDir, "wiki", filepath.FromSlash(name)))
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, snapshot)
	}
	dependencySnapshot, err := snapshotFile(filepath.Join(baseDir, update.DependenciesFileName))
	if err != nil {
		return nil, err
	}
	snapshots = append(snapshots, dependencySnapshot)

	rollback := func() error { return restoreSnapshots(snapshots) }
	for _, name := range names {
		if err := writeWikiPage(filepath.Join(baseDir, "wiki"), name, pages[name]); err != nil {
			return nil, rollbackAfter(err, rollback)
		}
	}
	if err := removeWikiPages(filepath.Join(baseDir, "wiki"), removals); err != nil {
		return nil, rollbackAfter(err, rollback)
	}
	if err := update.WriteDependencies(baseDir, state); err != nil {
		return nil, rollbackAfter(err, rollback)
	}
	return rollback, nil
}

func snapshotFile(file string) (fileSnapshot, error) {
	info, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return fileSnapshot{path: file}, nil
	}
	if err != nil {
		return fileSnapshot{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fileSnapshot{}, fmt.Errorf("snapshot %s: expected a real regular file", file)
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return fileSnapshot{}, err
	}
	return fileSnapshot{path: file, exists: true, content: content, mode: info.Mode().Perm(), modTime: info.ModTime()}, nil
}

func restoreSnapshots(snapshots []fileSnapshot) error {
	var restoreErr error
	for _, snapshot := range snapshots {
		if snapshot.exists {
			if err := os.MkdirAll(filepath.Dir(snapshot.path), 0o755); err != nil {
				restoreErr = errors.Join(restoreErr, err)
				continue
			}
			if err := writeFileAtomic(snapshot.path, snapshot.content, snapshot.mode); err != nil {
				restoreErr = errors.Join(restoreErr, err)
				continue
			}
			if err := os.Chtimes(snapshot.path, snapshot.modTime, snapshot.modTime); err != nil {
				restoreErr = errors.Join(restoreErr, err)
			}
			continue
		}
		if err := os.Remove(snapshot.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			restoreErr = errors.Join(restoreErr, err)
		}
	}
	return restoreErr
}

func rollbackAfter(cause error, rollback func() error) error {
	if err := rollback(); err != nil {
		return errors.Join(cause, fmt.Errorf("rollback generated pages and dependency state: %w", err))
	}
	return cause
}

func commitStagedUpdate(baseDir, stageDir string, candidates []PageCandidate, changedPages, removals []string, dependencies update.DependencyState) (func() error, error) {
	if err := checkDiagramPaths(baseDir, slices.Concat(changedPages, removals)); err != nil {
		return nil, err
	}
	stagedFiles := make(map[string][]byte, len(stagedIndexFiles))
	targets := make([]string, 0, len(stagedIndexFiles)+len(changedPages)+2)
	for _, name := range stagedIndexFiles {
		content, err := os.ReadFile(filepath.Join(stageDir, filepath.FromSlash(name)))
		if err != nil {
			return nil, err
		}
		stagedFiles[name] = content
		targets = append(targets, filepath.Join(baseDir, filepath.FromSlash(name)))
	}
	changed := make(map[string]struct{}, len(changedPages))
	for _, page := range changedPages {
		changed[page] = struct{}{}
		targets = append(targets, filepath.Join(baseDir, "wiki", filepath.FromSlash(page)))
	}
	for _, page := range removals {
		targets = append(targets, filepath.Join(baseDir, "wiki", filepath.FromSlash(page)))
	}
	targets = append(targets,
		filepath.Join(baseDir, update.DependenciesFileName),
		filepath.Join(baseDir, update.SuccessfulStateFile),
	)
	snapshots := make([]fileSnapshot, 0, len(targets))
	for _, target := range targets {
		snapshot, err := snapshotFile(target)
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, snapshot)
	}
	rollback := func() error { return restoreSnapshots(snapshots) }
	for _, name := range stagedIndexFiles {
		if err := writeFileAtomic(filepath.Join(baseDir, filepath.FromSlash(name)), stagedFiles[name], 0o644); err != nil {
			return nil, rollbackAfter(err, rollback)
		}
	}
	for _, candidate := range candidates {
		if _, ok := changed[candidate.Name]; !ok {
			continue
		}
		if err := writeWikiPage(filepath.Join(baseDir, "wiki"), candidate.Name, candidate.Markdown); err != nil {
			return nil, rollbackAfter(err, rollback)
		}
	}
	if err := removeWikiPages(filepath.Join(baseDir, "wiki"), removals); err != nil {
		return nil, rollbackAfter(err, rollback)
	}
	if err := update.WriteDependencies(baseDir, dependencies); err != nil {
		return nil, rollbackAfter(err, rollback)
	}
	return rollback, nil
}

// removeWikiPages deletes pages the current module selection no longer
// produces. Callers snapshot them first, so a later failure restores them.
func removeWikiPages(wikiDir string, pages []string) error {
	for _, page := range pages {
		file, err := safeWikiPath(wikiDir, page)
		if err != nil {
			return err
		}
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func writeFileAtomic(file string, content []byte, defaultMode os.FileMode) error {
	mode := defaultMode
	if info, err := os.Lstat(file); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("write %s: expected a real regular file", file)
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(file), ".agentwiki-update-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(mode); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(content); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempName, file)
}
