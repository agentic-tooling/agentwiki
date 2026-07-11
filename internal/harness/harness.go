package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const defaultDetectTimeout = 10 * time.Second

type Harness interface {
	Name() string
	Detect(ctx context.Context) (Info, error)
	Generate(ctx context.Context, req RunRequest) (RunResult, error)
}

type Info struct {
	Name    string `json:"name"`
	Command string `json:"command"`
	Version string `json:"version,omitempty"`
	Found   bool   `json:"found"`
}

type RunRequest struct {
	RepoRoot string
	WorkDir  string
	IndexDir string
	Page     string
	Prompt   string
	Timeout  time.Duration
}

type RunResult struct {
	Harness  string   `json:"harness"`
	Page     string   `json:"page"`
	Markdown string   `json:"markdown"`
	ExitCode int      `json:"exit_code"`
	Stdout   string   `json:"stdout"`
	Stderr   string   `json:"stderr"`
	Raw      string   `json:"raw"`
	Command  string   `json:"command,omitempty"`
	Args     []string `json:"args,omitempty"`
	Env      []string `json:"env,omitempty"`
}

type CommandResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

// CommandRunner runs an external command. env entries override the inherited
// environment. stdin, when non-empty, is fed to the process's standard input.
// Adapters that require a positional prompt must enforce an argv-size guard and
// mask the prompt in recorded args before calling the runner.
type CommandRunner interface {
	Run(ctx context.Context, dir, name string, args, env []string, stdin string, timeout time.Duration) (CommandResult, error)
}

// waitDelay bounds how long cmd.Wait blocks after the context is cancelled and
// the process group has been signalled, so a lingering grandchild holding the
// captured stdout/stderr pipe cannot keep Run blocked past the deadline.
const waitDelay = 10 * time.Second

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, dir, name string, args, env []string, stdin string, timeout time.Duration) (CommandResult, error) {
	if timeout <= 0 {
		timeout = defaultDetectTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, name, args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	// On cancel, kill the whole process group (Node's `claude` spawns children)
	// and cap the post-cancel wait so captured pipes cannot wedge Run.
	cmd.WaitDelay = waitDelay
	setProcessGroup(cmd)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	result := CommandResult{
		ExitCode: exitCode(err),
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
	}
	if runCtx.Err() != nil {
		return result, runCtx.Err()
	}
	return result, err
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

type RunRecord struct {
	Harness     string    `json:"harness"`
	Page        string    `json:"page"`
	IndexDir    string    `json:"index_dir"`
	Command     string    `json:"command,omitempty"`
	Args        []string  `json:"args,omitempty"`
	Env         []string  `json:"env,omitempty"`
	ExitCode    int       `json:"exit_code"`
	Stdout      string    `json:"stdout"`
	StdoutBytes int       `json:"stdout_bytes"`
	Stderr      string    `json:"stderr"`
	StderrBytes int       `json:"stderr_bytes"`
	Raw         string    `json:"raw"`
	RawBytes    int       `json:"raw_bytes"`
	Markdown    string    `json:"markdown"`
	Error       string    `json:"error,omitempty"`
	Started     time.Time `json:"started_at"`
}

func WriteRun(baseDir string, req RunRequest, result RunResult, runErr error, started time.Time) (string, error) {
	if started.IsZero() {
		started = time.Now().UTC()
	}
	runDir := filepath.Join(baseDir, "runs", runID(started, req.Page))
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(runDir, "prompt.md"), []byte(req.Prompt), 0o644); err != nil {
		return "", fmt.Errorf("write run prompt: %w", err)
	}
	record := RunRecord{
		Harness:     result.Harness,
		Page:        req.Page,
		IndexDir:    filepath.ToSlash(req.IndexDir),
		Command:     result.Command,
		Args:        result.Args,
		Env:         result.Env,
		ExitCode:    result.ExitCode,
		Stdout:      redacted(result.Stdout),
		StdoutBytes: len(result.Stdout),
		Stderr:      redacted(result.Stderr),
		StderrBytes: len(result.Stderr),
		Raw:         redacted(result.Raw),
		RawBytes:    len(result.Raw),
		Markdown:    result.Markdown,
		Started:     started.UTC(),
	}
	if runErr != nil {
		record.Error = runErr.Error()
		record.Markdown = redacted(result.Markdown)
	}
	content, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(runDir, "result.json"), append(content, '\n'), 0o644); err != nil {
		return "", fmt.Errorf("write run result: %w", err)
	}
	return runDir, nil
}

func runID(started time.Time, page string) string {
	safePage := strings.NewReplacer("/", "-", "\\", "-", ".", "-").Replace(page)
	safePage = strings.Trim(safePage, "-")
	if safePage == "" {
		safePage = "page"
	}
	return started.UTC().Format("20060102T150405.000000000Z") + "-" + safePage
}

func redacted(value string) string {
	if value == "" {
		return ""
	}
	return "[redacted: raw harness output is not persisted]"
}
