// Package project manages the portable documentation workspace shared by projects.
package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	catalogFile = "README.md"
	projectsDir = "projects"
	localDir    = ".agentwiki-local"
	lockDir     = localDir + "/catalog.lock"
	reviewFile  = "review.md"
	ignoreRules = "/.agentwiki-local/\n.agentwiki/\n.personalwiki/\n"
)

var projectID = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var reservedID = regexp.MustCompile(`^(aux|con|nul|prn|com[0-9]|lpt[0-9])$`)

// Workspace confines catalog operations to a documentation Git worktree root.
type Workspace struct {
	root *os.Root
	path string // Canonical absolute path used for checkout bindings outside root.
}

// Open opens a documentation worktree root without searching parent directories.
func Open(dir string) (*Workspace, error) {
	if dir == "" {
		return nil, errors.New("documentation workspace path is required")
	}
	// Resolve symlinks before Abs can collapse a link followed by "..".
	path, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(path) {
		path, err = absoluteWorkspacePath(path)
		if err != nil {
			return nil, err
		}
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	info, err := root.Lstat(".git")
	if err == nil && (info.IsDir() || info.Mode().IsRegular()) {
		return &Workspace{root: root, path: path}, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, errors.Join(err, root.Close())
	}
	return nil, errors.Join(fmt.Errorf("%q must be the root of a Git worktree", dir), root.Close())
}

func absoluteWorkspacePath(path string) (string, error) {
	// Windows volume-relative and drive-rooted paths use the OS's drive rules.
	if filepath.VolumeName(path) != "" || strings.HasPrefix(path, string(filepath.Separator)) {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		return filepath.EvalSymlinks(absolute)
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	// Getwd can return PWD. Resolve that path before joining any remaining "..".
	wd, err = filepath.EvalSymlinks(wd)
	if err != nil {
		return "", err
	}
	return filepath.Join(wd, path), nil
}

func (w *Workspace) Close() error {
	return w.root.Close()
}

// Init establishes the catalog and ignore rules, preserving existing text.
func (w *Workspace) Init() (err error) {
	if err := w.lock(); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, w.root.Remove(lockDir)) }()
	if err := checkDirectory(w.root, projectsDir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	readme, err := readText(w.root, catalogFile)
	if err != nil {
		return err
	}
	catalog, err := initializeCatalog(readme.data)
	if err != nil {
		return err
	}
	ignore, err := readText(w.root, ".gitignore")
	if err != nil {
		return err
	}
	ignoreLF := strings.ReplaceAll(ignore.data, "\r\n", "\n")
	if !strings.HasSuffix("\n"+ignoreLF, "\n"+ignoreRules) {
		data := appendBlock(ignore.data, "# AgentWiki local project files\n"+ignoreRules)
		if err := replaceText(w.root, ".gitignore", ignore, data); err != nil {
			return err
		}
	}
	return replaceText(w.root, catalogFile, readme, catalog)
}

// Add scaffolds a new project and links to its review in the catalog.
func (w *Workspace) Add(id string) (err error) {
	path, err := projectPath(id)
	if err != nil {
		return err
	}
	if err := w.lock(); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, w.root.Remove(lockDir)) }()
	readme, err := readText(w.root, catalogFile)
	if err != nil {
		return err
	}
	catalog, err := addToCatalog(readme.data, id)
	if err != nil {
		return err
	}
	if err := ensureDirectory(w.root, projectsDir, 0o755); err != nil {
		return err
	}
	projectEntries, err := fs.ReadDir(w.root.FS(), projectsDir)
	if err != nil {
		return err
	}
	for _, entry := range projectEntries {
		if strings.EqualFold(entry.Name(), id) {
			return fmt.Errorf("project %q conflicts with existing %s/%s", id, projectsDir, entry.Name())
		}
	}
	if err := w.root.Mkdir(path, 0o755); err != nil {
		return err
	}
	created := []string{path}
	defer func() {
		if err != nil {
			for i := len(created) - 1; i >= 0; i-- {
				err = errors.Join(err, w.root.Remove(created[i]))
			}
		}
	}()
	diagrams := filepath.Join(path, "diagrams")
	if err := w.root.Mkdir(diagrams, 0o755); err != nil {
		return err
	}
	created = append(created, diagrams)
	for _, file := range scaffold(id) {
		name := filepath.Join(path, file.name)
		if err := createText(w.root, name, file.data, 0o644); err != nil {
			return err
		}
		created = append(created, name)
	}
	return replaceText(w.root, catalogFile, readme, catalog)
}

// ReadReview reads the selected project's approved Markdown without loading source bindings.
func (w *Workspace) ReadReview(id string) (_ string, err error) {
	root, err := w.openProject(id)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	review, err := readText(root, reviewFile)
	if err == nil && !review.exists {
		err = fmt.Errorf("%s: %w", reviewFile, fs.ErrNotExist)
	}
	return review.data, err
}

func (w *Workspace) openProject(id string) (*os.Root, error) {
	path, err := projectPath(id)
	if err != nil {
		return nil, err
	}
	if err := checkDirectory(w.root, projectsDir); err != nil {
		return nil, err
	}
	if err := checkDirectory(w.root, path); err != nil {
		return nil, err
	}
	return w.root.OpenRoot(path)
}

func projectPath(id string) (string, error) {
	if len(id) > 64 || !projectID.MatchString(id) || reservedID.MatchString(id) {
		return "", fmt.Errorf("invalid project ID %q: use up to 64 lowercase ASCII letters or digits, with single hyphens between groups, and avoid reserved filenames", id)
	}
	return filepath.Join(projectsDir, id), nil
}

func (w *Workspace) lock() error {
	if err := ensureDirectory(w.root, localDir, 0o700); err != nil {
		return err
	}
	if err := w.root.Mkdir(lockDir, 0o700); errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("documentation catalog is locked at %s", lockDir)
	} else {
		return err
	}
}

func ensureDirectory(root *os.Root, path string, mode fs.FileMode) error {
	err := root.Mkdir(path, mode)
	if errors.Is(err, fs.ErrExist) {
		return checkDirectory(root, path)
	}
	return err
}

func checkDirectory(root *os.Root, path string) error {
	info, err := root.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s must be a directory, without symlinks", path)
	}
	return nil
}
