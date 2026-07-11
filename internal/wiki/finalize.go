package wiki

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/agentic-tooling/personalwiki/internal/update"
)

type fileSnapshot struct {
	path    string
	exists  bool
	content []byte
	mode    os.FileMode
}

func commitPagesAndDependencies(baseDir string, pages map[string]string, dependencies []update.PageDependency) (func() error, error) {
	state, err := update.PrepareMergedDependencies(baseDir, dependencies)
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(pages))
	for name := range pages {
		names = append(names, name)
	}
	sort.Strings(names)

	snapshots := make([]fileSnapshot, 0, len(names)+1)
	for _, name := range names {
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
	if err := update.WriteDependencies(baseDir, state); err != nil {
		return nil, rollbackAfter(err, rollback)
	}
	return rollback, nil
}

func snapshotFile(file string) (fileSnapshot, error) {
	info, err := os.Stat(file)
	if errors.Is(err, os.ErrNotExist) {
		return fileSnapshot{path: file}, nil
	}
	if err != nil {
		return fileSnapshot{}, err
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return fileSnapshot{}, err
	}
	return fileSnapshot{path: file, exists: true, content: content, mode: info.Mode().Perm()}, nil
}

func restoreSnapshots(snapshots []fileSnapshot) error {
	var restoreErr error
	for _, snapshot := range snapshots {
		if snapshot.exists {
			if err := os.MkdirAll(filepath.Dir(snapshot.path), 0o755); err != nil {
				restoreErr = errors.Join(restoreErr, err)
				continue
			}
			if err := os.WriteFile(snapshot.path, snapshot.content, snapshot.mode); err != nil {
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
