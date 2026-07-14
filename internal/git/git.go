package git

import (
	"bytes"
	"context"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	defaultWikiDir = ".agentwiki"
	legacyWikiDir  = ".personalwiki"
)

type Evidence struct {
	Head    string   `json:"head,omitempty"`
	Branch  string   `json:"branch,omitempty"`
	Remote  string   `json:"remote,omitempty"`
	Dirty   bool     `json:"dirty"`
	Changed []string `json:"changed,omitempty"`
}

func Collect(ctx context.Context, root, wikiDir string) (Evidence, error) {
	var evidence Evidence
	var firstErr error
	excludedDirs := excludedStateDirs(wikiDir)
	if head, err := runGit(ctx, root, "rev-parse", "HEAD"); err == nil {
		evidence.Head = strings.TrimSpace(head)
	} else {
		firstErr = err
	}
	if branch, err := runGit(ctx, root, "branch", "--show-current"); err == nil {
		evidence.Branch = strings.TrimSpace(branch)
	} else if firstErr == nil {
		firstErr = err
	}
	if remote, err := runGit(ctx, root, "remote", "get-url", "origin"); err == nil {
		evidence.Remote = strings.TrimSpace(remote)
	}
	if status, err := runGit(ctx, root, "status", "--porcelain"); err == nil {
		for line := range strings.SplitSeq(strings.TrimSpace(status), "\n") {
			if line == "" {
				continue
			}
			if len(line) <= 3 {
				continue
			}
			changed := filepath.ToSlash(strings.TrimSpace(line[3:]))
			if isExcludedChange(changed, excludedDirs) {
				continue
			}
			evidence.Dirty = true
			evidence.Changed = append(evidence.Changed, changed)
		}
		sort.Strings(evidence.Changed)
	} else if firstErr == nil {
		firstErr = err
	}
	return evidence, firstErr
}

// isExcludedChange reports whether a git status path should be dropped from
// git evidence: AgentWiki state roots (with or without a trailing slash, or
// anything beneath them) and anything under .git/.
func isExcludedChange(changed string, excludedDirs map[string]struct{}) bool {
	changed = strings.TrimSuffix(changed, "/")
	if strings.HasPrefix(changed, ".git/") {
		return true
	}
	for dir := range excludedDirs {
		if changed == dir || strings.HasPrefix(changed, dir+"/") {
			return true
		}
	}
	return false
}

func excludedStateDirs(wikiDir string) map[string]struct{} {
	dirs := map[string]struct{}{
		defaultWikiDir: {},
		legacyWikiDir:  {},
	}
	if cleaned := cleanRepoDir(wikiDir); cleaned != "" {
		dirs[cleaned] = struct{}{}
	}
	return dirs
}

func cleanRepoDir(dir string) string {
	dir = strings.TrimSpace(filepath.ToSlash(dir))
	if dir == "" {
		return ""
	}
	dir = strings.TrimSuffix(path.Clean(dir), "/")
	if dir == "." {
		return ""
	}
	return dir
}

func Ignored(ctx context.Context, root string, paths []string) (map[string]bool, error) {
	ignored := map[string]bool{}
	if len(paths) == 0 {
		return ignored, nil
	}
	cmd := exec.CommandContext(ctx, "git", "check-ignore", "--stdin")
	cmd.Dir = root
	cmd.Stdin = strings.NewReader(strings.Join(paths, "\n") + "\n")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
			return nil, err
		}
	}
	for line := range strings.SplitSeq(strings.TrimSpace(stdout.String()), "\n") {
		if line != "" {
			ignored[line] = true
		}
	}
	return ignored, nil
}

func runGit(ctx context.Context, root string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return stdout.String(), nil
}
