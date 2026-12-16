package git

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

type isolatedEnvironmentKey struct{}

// WithIsolatedEnvironment makes Git commands use their explicit checkout and
// avoids worktree fsmonitor hooks for commands that inspect bound sources.
func WithIsolatedEnvironment(ctx context.Context) context.Context {
	return context.WithValue(ctx, isolatedEnvironmentKey{}, true)
}

// CheckoutState obtains the commit and cleanliness of the whole worktree.
func CheckoutState(ctx context.Context, root string) (head string, clean bool, err error) {
	head, err = runGit(ctx, root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", false, err
	}
	status, err := runGit(ctx, root, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	return strings.TrimSpace(head), status == "", err
}

// PinnedFileHash hashes the unfiltered bytes of a regular file in a commit tree.
// A missing blob in a partial checkout is reported without contacting a remote.
func PinnedFileHash(ctx context.Context, root, revision, name string) (string, error) {
	ctx = WithIsolatedEnvironment(ctx)
	entry, err := runGit(ctx, root, "ls-tree", "-z", "--full-tree", revision, "--", ":(literal)"+name)
	if err != nil {
		return "", err
	}
	metadata, file, ok := strings.Cut(entry, "\t")
	fields := strings.Fields(metadata)
	if !ok || file != name+"\x00" || len(fields) != 3 || fields[1] != "blob" || (fields[0] != "100644" && fields[0] != "100755") {
		return "", errors.New("pinned commit does not contain a regular file at this path")
	}
	hash := sha256.New()
	cmd := readCommand(ctx, root, "cat-file", "blob", fields[2])
	cmd.Stdout = hash
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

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
	cmd := readCommand(ctx, root, "check-ignore", "--stdin")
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
	cmd := readCommand(ctx, root, args...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return stdout.String(), nil
}

func readCommand(ctx context.Context, root string, args ...string) *exec.Cmd {
	flags := []string{"--no-optional-locks"}
	isolated, _ := ctx.Value(isolatedEnvironmentKey{}).(bool)
	if isolated {
		flags = append(flags, "--no-replace-objects", "-c", "core.fsmonitor=false")
	}
	cmd := exec.CommandContext(ctx, "git", append(flags, args...)...)
	cmd.Dir = root
	if isolated {
		cmd.Env = make([]string, 0)
		for _, variable := range os.Environ() {
			name, _, _ := strings.Cut(variable, "=")
			if !strings.HasPrefix(strings.ToUpper(name), "GIT_") {
				cmd.Env = append(cmd.Env, variable)
			}
		}
		cmd.Env = append(cmd.Env, "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=")
	}
	return cmd
}
