package scanner

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/fswalk"
	gitevidence "github.com/agentic-tooling/agentwiki/internal/git"
	"github.com/agentic-tooling/agentwiki/internal/index"
	sourceindex "github.com/agentic-tooling/agentwiki/internal/treesitter"
)

// readmeSummaryCap bounds the "what is this repo" blurb captured from the root
// README so a long opening paragraph cannot bloat repo.json.
const readmeSummaryCap = 500

// readmeReadCap bounds how many bytes of a README we read while extracting the
// first paragraph; the opening paragraph always lives well within this.
const readmeReadCap = 64 * 1024

// goModReadCap bounds how many bytes of go.mod we read looking for its module
// line, which is conventionally first.
const goModReadCap = 64 * 1024

type Options struct {
	Root     string
	Config   config.Config
	OpenFile func(string) (*os.File, error)
}

type Result struct {
	State      index.State
	FileCount  int
	ErrorCount int
}

func Run(ctx context.Context, opts Options) (Result, error) {
	snapshot, err := Collect(ctx, opts)
	if err != nil {
		return Result{}, err
	}
	baseDir := filepath.Join(opts.Root, filepath.FromSlash(effectiveConfig(opts.Config).WikiDir))
	state, err := index.WriteSnapshot(baseDir, snapshot, time.Now().UTC())
	if err != nil {
		return Result{}, fmt.Errorf("write index: %w", err)
	}
	return Result{State: state, FileCount: len(snapshot.Files), ErrorCount: len(snapshot.Errors)}, nil
}

// Collect builds the current index snapshot without writing repository state.
func Collect(ctx context.Context, opts Options) (index.Snapshot, error) {
	cfg := effectiveConfig(opts.Config)
	paths, err := candidatePaths(opts.Root, cfg.WikiDir)
	if err != nil {
		return index.Snapshot{}, err
	}
	var ignoreErr index.IndexError
	ignored, err := gitevidence.Ignored(ctx, opts.Root, paths)
	if err != nil {
		ignored = map[string]bool{}
		ignoreErr = index.IndexError{Stage: "git", Detail: err.Error()}
	}
	walk, err := fswalk.Walk(fswalk.Options{
		Root:     opts.Root,
		Config:   cfg,
		Ignored:  ignored,
		OpenFile: opts.OpenFile,
	})
	if err != nil {
		return index.Snapshot{}, err
	}
	if ignoreErr.Stage != "" {
		walk.Errors = append(walk.Errors, ignoreErr)
	}
	gitInfo, gitErr := gitevidence.Collect(ctx, opts.Root, cfg.WikiDir)
	if gitErr != nil {
		walk.Errors = append(walk.Errors, index.IndexError{Stage: "git", Detail: gitErr.Error()})
	}
	source := sourceindex.ParseFiles(ctx, sourceindex.Options{Root: opts.Root}, walk.Files)
	walk.Errors = append(walk.Errors, source.Errors...)
	repo := index.RepoInfo{Root: "."}
	repo.ReadmeSummary = readmeSummary(opts.Root, walk.Files, opts.OpenFile)
	repo.GoModule = goModulePath(opts.Root, walk.Files, opts.OpenFile)
	return index.CanonicalSnapshot(index.Snapshot{
		Repo:      repo,
		Git:       gitInfo,
		Languages: walk.Languages,
		Files:     walk.Files,
		Symbols:   source.Symbols,
		Imports:   source.Imports,
		Routes:    source.Routes,
		Configs:   walk.Configs,
		Errors:    walk.Errors,
	}), nil
}

func effectiveConfig(cfg config.Config) config.Config {
	if cfg.WikiDir == "" {
		cfg = config.Default()
	}
	cfg.Exclude = append([]string(nil), cfg.Exclude...)
	wikiDir := strings.TrimSuffix(filepath.ToSlash(filepath.Clean(cfg.WikiDir)), "/")
	if wikiDir != "" && wikiDir != "." {
		cfg.Exclude = append(cfg.Exclude, wikiDir+"/**")
	}
	return cfg
}

// readmeSummary extracts the first Markdown paragraph of the repo's root README
// so generate can render a "what is this repo" blurb from the index alone. It
// prefers README.md and never reads a file flagged secret_like. It returns an
// empty string when no eligible README is present or cannot be read; the result
// is a pure function of the file bytes, keeping scans deterministic.
func readmeSummary(root string, files []index.FileRecord, openFile func(string) (*os.File, error)) string {
	rel := pickReadme(files)
	if rel == "" {
		return ""
	}
	if openFile == nil {
		openFile = os.Open
	}
	file, err := openFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, readmeReadCap))
	if err != nil {
		return ""
	}
	return firstParagraph(string(content))
}

// goModulePath reads the module path from a root go.mod so import resolution
// can require local Go imports to carry it. It returns an empty string when the
// file is absent, unreadable, or has no module line.
func goModulePath(root string, files []index.FileRecord, openFile func(string) (*os.File, error)) string {
	found := false
	for _, file := range files {
		if file.Path == "go.mod" && !file.SecretLike {
			found = true
			break
		}
	}
	if !found {
		return ""
	}
	if openFile == nil {
		openFile = os.Open
	}
	file, err := openFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, goModReadCap))
	if err != nil {
		return ""
	}
	for _, raw := range strings.Split(string(content), "\n") {
		line := strings.TrimSpace(raw)
		if modulePath, ok := strings.CutPrefix(line, "module "); ok {
			return strings.Trim(strings.TrimSpace(modulePath), `"`)
		}
	}
	return ""
}

// pickReadme returns the repo-relative path of the root-level README to
// summarize. It prefers an exact "README.md" and otherwise falls back to the
// alphabetically-first root "README*" file (files arrive sorted by path).
// Secret-like files are always skipped.
func pickReadme(files []index.FileRecord) string {
	fallback := ""
	for _, file := range files {
		if file.SecretLike || strings.Contains(file.Path, "/") {
			continue
		}
		if strings.EqualFold(file.Path, "README.md") {
			return file.Path
		}
		if fallback == "" && strings.HasPrefix(strings.ToLower(file.Path), "readme") {
			fallback = file.Path
		}
	}
	return fallback
}

// firstParagraph returns the first non-empty Markdown paragraph of content: it
// skips leading heading ("#") and blank lines, then collects lines until the
// next blank line, collapses whitespace, and bounds the result to
// readmeSummaryCap bytes on a word boundary.
func firstParagraph(content string) string {
	var lines []string
	started := false
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if !started {
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			started = true
		} else if line == "" {
			break
		}
		lines = append(lines, line)
	}
	summary := strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
	if len(summary) <= readmeSummaryCap {
		return summary
	}
	truncated := summary[:readmeSummaryCap]
	if idx := strings.LastIndexByte(truncated, ' '); idx > 0 {
		truncated = truncated[:idx]
	} else {
		truncated = strings.ToValidUTF8(truncated, "")
	}
	return strings.TrimSpace(truncated)
}

func candidatePaths(root, wikiDir string) ([]string, error) {
	var paths []string
	wikiDir = strings.TrimSuffix(filepath.ToSlash(filepath.Clean(wikiDir)), "/")
	err := filepath.WalkDir(root, func(absPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, absPath)
		if err != nil {
			return err
		}
		repoPath := filepath.ToSlash(rel)
		if repoPath == "." {
			return nil
		}
		if entry.IsDir() {
			if repoPath == ".git" || repoPath == config.DefaultWikiDir || repoPath == config.LegacyWikiDir || repoPath == wikiDir {
				return filepath.SkipDir
			}
			paths = append(paths, repoPath+"/")
			return nil
		}
		paths = append(paths, repoPath)
		return nil
	})
	return paths, err
}
