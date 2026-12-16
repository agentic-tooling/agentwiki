package project

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/config"
	gitevidence "github.com/agentic-tooling/agentwiki/internal/git"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/scanner"
	"github.com/agentic-tooling/agentwiki/internal/update"
)

type SourceOptions struct {
	LoadConfig    func(string) (config.Config, error)
	FromCheckouts bool
}

type sourceIndex struct {
	hash    string
	files   []index.FileRecord
	symbols []index.SymbolRecord
}

type sourceBinding struct {
	path string
	info fs.FileInfo
}

func (w *Workspace) bindings(id string, manifest Manifest) (map[string]string, error) {
	local, err := w.openLocal(id)
	if err != nil {
		return nil, err
	}
	type bindingsFile struct {
		Repositories map[string]string `yaml:"repositories"`
	}
	bindings, err := readYAML[bindingsFile](local, "bindings.yaml")
	if err := errors.Join(err, local.Close()); err != nil {
		return nil, err
	}
	known := make(map[string]bool)
	for _, repository := range manifest.Repositories {
		known[repository.ID] = true
	}
	for repositoryID, binding := range bindings.Repositories {
		if !known[repositoryID] {
			return nil, fmt.Errorf("bindings.yaml has an unknown repository ID %q", repositoryID)
		}
		if strings.TrimSpace(binding) == "" {
			return nil, fmt.Errorf("bindings.yaml: repository %s has an empty checkout path", repositoryID)
		}
		if !filepath.IsAbs(binding) {
			bindings.Repositories[repositoryID] = filepath.Join(w.path, localDir, id, binding)
		}
	}
	return bindings.Repositories, nil
}

func (w *Workspace) openLocal(id string) (*os.Root, error) {
	if _, err := projectPath(id); err != nil {
		return nil, err
	}
	if err := checkDirectory(w.root, localDir); err != nil {
		return nil, err
	}
	name := filepath.Join(localDir, id)
	if err := checkDirectory(w.root, name); err != nil {
		return nil, err
	}
	return w.root.OpenRoot(name)
}

func (w *Workspace) resolveSource(binding string, used []sourceBinding) (sourceBinding, error) {
	if binding == "" {
		return sourceBinding{}, errors.New("missing checkout binding")
	}
	checkout, err := canonicalDir(binding)
	if err != nil {
		return sourceBinding{}, errors.New("bound checkout is unavailable. Check the path in bindings.yaml")
	}
	docs, err := w.root.Stat(".")
	if err != nil {
		return sourceBinding{}, err
	}
	if os.SameFile(docs, checkout.info) || containsDir(w.path, checkout.path) || containsDir(checkout.path, w.path) {
		return sourceBinding{}, errors.New("documentation workspace and source checkout must be separate trees")
	}
	for _, previous := range used {
		if os.SameFile(previous.info, checkout.info) {
			return sourceBinding{}, errors.New("repository IDs must bind to distinct checkout roots")
		}
	}
	return checkout, nil
}

func canonicalDir(dir string) (sourceBinding, error) {
	name, err := filepath.Abs(dir)
	if err != nil {
		return sourceBinding{}, err
	}
	name, err = filepath.EvalSymlinks(name)
	if err != nil {
		return sourceBinding{}, err
	}
	info, err := os.Stat(name)
	if err != nil {
		return sourceBinding{}, err
	}
	if !info.IsDir() {
		return sourceBinding{}, errors.New("checkout path must be a directory")
	}
	return sourceBinding{path: name, info: info}, nil
}

func containsDir(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func readSource(ctx context.Context, checkout sourceBinding, spec Repository, files map[string][]LineRange, options SourceOptions) (_ sourceIndex, err error) {
	source, err := Open(checkout.path)
	if err != nil {
		return sourceIndex{}, errors.New("binding must point to the root of a readable Git worktree")
	}
	defer func() { err = errors.Join(err, source.Close()) }()
	ctx = gitevidence.WithIsolatedEnvironment(ctx)
	if err := checkCheckout(ctx, checkout.path, spec.Revision()); err != nil {
		return sourceIndex{}, err
	}
	cfg := config.Default()
	var previous index.Loaded
	if !options.FromCheckouts {
		cfg, previous, err = loadPersistedSource(source, checkout.path, options)
		if err != nil {
			return sourceIndex{}, err
		}
	}
	current, err := scanner.Collect(ctx, scanner.Options{
		Root: checkout.path, Config: cfg,
		OpenFile: func(name string) (*os.File, error) {
			return openSourceFile(source.root, checkout.path, name)
		},
	})
	if err != nil {
		if ctx.Err() != nil {
			return sourceIndex{}, ctx.Err()
		}
		return sourceIndex{}, errors.New("could not read the source checkout during the scan")
	}
	if err := ctx.Err(); err != nil {
		return sourceIndex{}, err
	}
	if err := checkScanErrors(current.Errors, files); err != nil {
		return sourceIndex{}, err
	}
	var scanned sourceIndex
	if options.FromCheckouts {
		git, ok := current.Git.(gitevidence.Evidence)
		if !ok || git.Head != spec.Revision() || git.Dirty {
			return sourceIndex{}, errors.New("checkout changed during the source scan")
		}
		hash, err := index.SnapshotHash(current)
		if err != nil {
			return sourceIndex{}, fmt.Errorf("hash source index: %w", err)
		}
		scanned = sourceIndex{hash: hash, files: current.Files, symbols: current.Symbols}
	} else {
		plan, err := update.BuildPlan(update.PlanOptions{Previous: previous, Current: current})
		if err != nil {
			return sourceIndex{}, fmt.Errorf("validate persisted index: %w. Run agentwiki scan in this checkout", err)
		}
		if plan.BaseHead != spec.Revision() || plan.CurrentHead != spec.Revision() || len(plan.Changes) != 0 {
			return sourceIndex{}, errors.New("source index is stale or unsafe to read. Run agentwiki scan in this checkout and check its exclusions")
		}
		scanned = sourceIndex{hash: previous.State.IndexHash, files: previous.Files, symbols: previous.Symbols}
	}
	if err := checkPinnedFiles(ctx, checkout.path, spec.Revision(), scanned.files, files); err != nil {
		return sourceIndex{}, err
	}
	if err := checkCheckout(ctx, checkout.path, spec.Revision()); err != nil {
		return sourceIndex{}, err
	}
	return scanned, nil
}

func loadPersistedSource(source *Workspace, path string, options SourceOptions) (config.Config, index.Loaded, error) {
	if err := checkSourceConfigPaths(source.root); err != nil {
		return config.Config{}, index.Loaded{}, err
	}
	if options.LoadConfig == nil {
		return config.Config{}, index.Loaded{}, errors.New("source configuration loader is required")
	}
	cfg, err := options.LoadConfig(path)
	if err != nil {
		return config.Config{}, index.Loaded{}, err
	}
	previous, err := index.Load(filepath.Join(path, filepath.FromSlash(cfg.WikiDir)))
	if err != nil {
		return config.Config{}, index.Loaded{}, fmt.Errorf("load persisted index: %w. Run agentwiki scan in this checkout", err)
	}
	return cfg, previous, nil
}

func openSourceFile(root *os.Root, checkout, name string) (*os.File, error) {
	rel, err := filepath.Rel(checkout, name)
	if err != nil {
		return nil, err
	}
	if err := sourcePath(filepath.ToSlash(rel)); err != nil {
		return nil, err
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrPermission
	}
	file, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	if !os.SameFile(info, opened) {
		return nil, errors.Join(fs.ErrPermission, file.Close())
	}
	return file, nil
}

func checkScanErrors(scanErrors []index.IndexError, selected map[string][]LineRange) error {
	names := sortedMapKeys(selected)
	for _, failure := range scanErrors {
		if failure.Stage == "git" {
			return errors.New("Git discovery failed during the source scan")
		}
		for _, name := range names {
			if failure.File == "" || failure.File == name || strings.HasPrefix(name, failure.File+"/") {
				return fmt.Errorf("source scan failed for cited file %s during %s", name, failure.Stage)
			}
		}
	}
	return nil
}

func checkPinnedFiles(ctx context.Context, checkout, revision string, indexed []index.FileRecord, selected map[string][]LineRange) error {
	records := make(map[string]index.FileRecord, len(indexed))
	for _, file := range indexed {
		records[file.Path] = file
	}
	for _, name := range sortedMapKeys(selected) {
		file := records[name]
		if err := sourcePath(name); err != nil || file.SecretLike || file.Kind == index.FileKindSecretLike || !sha256Digest.MatchString(file.Hash) {
			return fmt.Errorf("file %s has no permitted indexed evidence", name)
		}
		hash, err := gitevidence.PinnedFileHash(ctx, checkout, revision, name)
		if err != nil {
			return fmt.Errorf("read pinned file %s: %w", name, err)
		}
		if hash != file.Hash {
			return fmt.Errorf("indexed bytes for %s differ from the pinned Git blob. Restore the pinned bytes in a checkout without file transformations, then run agentwiki scan", name)
		}
	}
	return nil
}

func checkCheckout(ctx context.Context, root, revision string) error {
	head, clean, err := gitevidence.CheckoutState(ctx, root)
	if err != nil {
		return fmt.Errorf("inspect Git checkout: %w", err)
	}
	if !clean {
		return errors.New("checkout has uncommitted or untracked changes")
	}
	if head != revision {
		return fmt.Errorf("checkout is at %s, expected pinned revision %s", head, revision)
	}
	return nil
}

func checkSourceConfigPaths(root *os.Root) error {
	for _, dir := range []string{config.DefaultWikiDir, config.LegacyWikiDir} {
		if err := checkDirectory(root, dir); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		location, err := readText(root, filepath.Join(dir, "location"))
		if err != nil {
			return err
		}
		if location.exists {
			dir = strings.TrimSpace(location.data)
			if dir == "." || !fs.ValidPath(dir) || strings.ContainsAny(dir, "\\:") {
				return errors.New("unsafe wiki directory in AgentWiki location file")
			}
			current := ""
			for _, part := range strings.Split(dir, "/") {
				current = filepath.Join(current, part)
				if err := checkDirectory(root, current); err != nil {
					return err
				}
			}
		}
		if _, err := readText(root, filepath.Join(dir, "config.yaml")); err != nil {
			return err
		}
	}
	return nil
}
