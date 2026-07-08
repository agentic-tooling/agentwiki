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

	"github.com/agentic-tooling/personalwiki/internal/config"
	"github.com/agentic-tooling/personalwiki/internal/fswalk"
	gitevidence "github.com/agentic-tooling/personalwiki/internal/git"
	"github.com/agentic-tooling/personalwiki/internal/index"
	sourceindex "github.com/agentic-tooling/personalwiki/internal/treesitter"
)

// readmeSummaryCap bounds the "what is this repo" blurb captured from the root
// README so a long opening paragraph cannot bloat repo.json.
const readmeSummaryCap = 500

// readmeReadCap bounds how many bytes of a README we read while extracting the
// first paragraph; the opening paragraph always lives well within this.
const readmeReadCap = 64 * 1024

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
	cfg := opts.Config
	if cfg.WikiDir == "" {
		cfg = config.Default()
	}
	paths, err := candidatePaths(opts.Root)
	if err != nil {
		return Result{}, err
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
		return Result{}, err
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
	baseDir := filepath.Join(opts.Root, filepath.FromSlash(cfg.WikiDir))
	repo := index.RepoInfo{Root: "."}
	repo.ReadmeSummary = readmeSummary(opts.Root, walk.Files, opts.OpenFile)
	state, err := index.WriteSnapshot(baseDir, index.Snapshot{
		Repo:      repo,
		Git:       gitInfo,
		Languages: walk.Languages,
		Files:     walk.Files,
		Symbols:   source.Symbols,
		Imports:   source.Imports,
		Routes:    source.Routes,
		Configs:   walk.Configs,
		Errors:    walk.Errors,
	}, time.Now().UTC())
	if err != nil {
		return Result{}, fmt.Errorf("write index: %w", err)
	}
	return Result{State: state, FileCount: len(walk.Files), ErrorCount: len(walk.Errors)}, nil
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

func candidatePaths(root string) ([]string, error) {
	var paths []string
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
			if repoPath == ".git" || repoPath == ".personalwiki" {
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
