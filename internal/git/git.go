package git

import (
	"bytes"
	"context"
	"os/exec"
	"sort"
	"strings"
)

type Evidence struct {
	Head    string   `json:"head,omitempty"`
	Branch  string   `json:"branch,omitempty"`
	Remote  string   `json:"remote,omitempty"`
	Dirty   bool     `json:"dirty"`
	Changed []string `json:"changed,omitempty"`
}

func Collect(ctx context.Context, root string) (Evidence, error) {
	var evidence Evidence
	var firstErr error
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
		for _, line := range strings.Split(strings.TrimSpace(status), "\n") {
			if line == "" {
				continue
			}
			evidence.Dirty = true
			if len(line) > 3 {
				evidence.Changed = append(evidence.Changed, strings.TrimSpace(line[3:]))
			}
		}
		sort.Strings(evidence.Changed)
	} else if firstErr == nil {
		firstErr = err
	}
	return evidence, firstErr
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
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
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
