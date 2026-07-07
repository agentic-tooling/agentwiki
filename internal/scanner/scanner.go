package scanner

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/agentic-tooling/personalwiki/internal/config"
	"github.com/agentic-tooling/personalwiki/internal/fswalk"
	gitevidence "github.com/agentic-tooling/personalwiki/internal/git"
	"github.com/agentic-tooling/personalwiki/internal/index"
	sourceindex "github.com/agentic-tooling/personalwiki/internal/treesitter"
)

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
	state, err := index.WriteSnapshot(baseDir, index.Snapshot{
		Repo:      index.RepoInfo{Root: "."},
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
