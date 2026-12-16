package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const claudeCommand = "claude"

// claudeGenerateArgs is the argv for a generation run. The prompt is delivered
// via STDIN (not argv) to avoid the OS argv length cap, so it is absent here.
//
// Tool-restriction flags enforce the trust boundary (see Generate): the task is
// pure text generation from the prompt's index excerpt, so the agent must not
// touch the filesystem or run commands.
//   - `--tools ""` disables every built-in tool (Read/Write/Edit/Bash/Glob/Grep/
//     WebFetch/WebSearch/Task); the agent cannot read a repo secret or exec.
//   - `--strict-mcp-config` (with no `--mcp-config`) loads zero MCP servers, so
//     restriction does not depend on the caller's ambient MCP configuration.
//
// Verified live: with these flags `claude` cannot read a file placed in its cwd
// yet still returns valid page markdown.
func claudeGenerateArgs(model string) []string {
	args := []string{"-p", "--output-format", "json", "--tools", "", "--strict-mcp-config"}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

type Claude struct {
	Runner CommandRunner
}

func NewClaude() Claude {
	return Claude{Runner: ExecRunner{}}
}

func (Claude) Name() string {
	return "claude"
}

func (h Claude) Detect(ctx context.Context) (Info, error) {
	runner := h.runner()
	result, err := runner.Run(ctx, "", claudeCommand, []string{"--version"}, nil, "", defaultDetectTimeout)
	info := Info{
		Name:    h.Name(),
		Command: claudeCommand,
		Version: strings.TrimSpace(result.Stdout),
		Found:   err == nil && result.ExitCode == 0,
	}
	if !info.Found {
		if err == nil {
			err = fmt.Errorf("%s --version exited %d", claudeCommand, result.ExitCode)
		}
		return info, err
	}
	return info, nil
}

// Generate runs the installed `claude` CLI to produce one wiki page.
//
// Trust boundary: the CLI's output is treated as UNTRUSTED. The prompt is the
// only source of truth handed to the agent (an index excerpt with secret_like
// files already elided), it is delivered via STDIN, and the agent runs with all
// tools disabled (see claudeGenerateArgs) so it cannot read the filesystem, run
// commands, or reach the network. The returned markdown is validated against the
// index before it is ever written to the wiki (see wiki.validateHarnessMarkdown).
func (h Claude) Generate(ctx context.Context, req RunRequest) (RunResult, error) {
	runner := h.runner()
	args := claudeGenerateArgs(req.Model)
	workDir := req.WorkDir
	if workDir == "" {
		workDir = req.RepoRoot
	}
	// The prompt goes via STDIN, never argv, so it is not subject to the OS argv
	// length cap and is not recorded in the run's argv (it is saved to prompt.md).
	result, err := runner.Run(ctx, workDir, claudeCommand, args, nil, req.Prompt, req.Timeout)
	run := RunResult{
		Harness:  h.Name(),
		Page:     req.Page,
		ExitCode: result.ExitCode,
		Stdout:   result.Stdout,
		Stderr:   result.Stderr,
		Raw:      strings.TrimSpace(result.Stdout),
		Command:  claudeCommand,
		Args:     args,
	}
	if err != nil {
		return run, err
	}
	markdown, effectiveModel, err := ParseClaudeMarkdown(result.Stdout)
	if err != nil {
		return run, err
	}
	run.Markdown = markdown
	run.EffectiveModel = effectiveModel
	return run, nil
}

func (h Claude) runner() CommandRunner {
	if h.Runner != nil {
		return h.Runner
	}
	return ExecRunner{}
}

func ParseClaudeMarkdown(stdout string) (string, string, error) {
	raw := strings.TrimSpace(stdout)
	if raw == "" {
		return "", "", fmt.Errorf("empty Claude output: %w", ErrEmptyMarkdown)
	}
	var envelope claudeEnvelope
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		return "", "", fmt.Errorf("parse Claude JSON envelope: %w", err)
	}
	if envelope.IsError {
		if envelope.Result != "" {
			return "", "", fmt.Errorf("Claude returned error: %s", envelope.Result)
		}
		return "", "", errors.New("Claude returned error")
	}
	markdown := envelope.Markdown()
	if strings.TrimSpace(markdown) == "" {
		return "", "", fmt.Errorf("Claude JSON envelope did not contain markdown result: %w", ErrEmptyMarkdown)
	}
	return StripMarkdownFence(markdown), envelope.Model, nil
}

type claudeEnvelope struct {
	Type    string          `json:"type"`
	SubType string          `json:"subtype"`
	IsError bool            `json:"is_error"`
	Result  string          `json:"result"`
	Model   string          `json:"model"`
	Content []claudeContent `json:"content"`
	Message *claudeMessage  `json:"message"`
}

type claudeMessage struct {
	Content []claudeContent `json:"content"`
}

type claudeContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (e claudeEnvelope) Markdown() string {
	if e.Result != "" {
		return e.Result
	}
	if joined := joinContent(e.Content); joined != "" {
		return joined
	}
	if e.Message != nil {
		return joinContent(e.Message.Content)
	}
	return ""
}

func joinContent(content []claudeContent) string {
	var parts []string
	for _, item := range content {
		if item.Text != "" {
			parts = append(parts, item.Text)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func StripMarkdownFence(markdown string) string {
	trimmed := strings.TrimSpace(markdown)
	if !strings.HasPrefix(trimmed, "```") {
		return trimmed
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) < 2 || !strings.HasPrefix(strings.TrimSpace(lines[len(lines)-1]), "```") {
		return trimmed
	}
	body := strings.Join(lines[1:len(lines)-1], "\n")
	return strings.TrimSpace(body)
}

func DefaultTimeout(timeout time.Duration) time.Duration {
	if timeout > 0 {
		return timeout
	}
	return 5 * time.Minute
}
