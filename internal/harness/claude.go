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
	result, err := runner.Run(ctx, "", claudeCommand, []string{"--version"}, defaultDetectTimeout)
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

func (h Claude) Generate(ctx context.Context, req RunRequest) (RunResult, error) {
	runner := h.runner()
	args := []string{"-p", req.Prompt, "--output-format", "json"}
	workDir := req.WorkDir
	if workDir == "" {
		workDir = req.RepoRoot
	}
	result, err := runner.Run(ctx, workDir, claudeCommand, args, req.Timeout)
	run := RunResult{
		Harness:  h.Name(),
		Page:     req.Page,
		ExitCode: result.ExitCode,
		Stdout:   result.Stdout,
		Stderr:   result.Stderr,
		Raw:      strings.TrimSpace(result.Stdout),
		Command:  claudeCommand,
		Args:     []string{"-p", "<prompt>", "--output-format", "json"},
	}
	if err != nil {
		return run, err
	}
	markdown, err := ParseClaudeMarkdown(result.Stdout)
	if err != nil {
		return run, err
	}
	run.Markdown = markdown
	return run, nil
}

func (h Claude) runner() CommandRunner {
	if h.Runner != nil {
		return h.Runner
	}
	return ExecRunner{}
}

func ParseClaudeMarkdown(stdout string) (string, error) {
	raw := strings.TrimSpace(stdout)
	if raw == "" {
		return "", errors.New("empty Claude output")
	}
	var envelope claudeEnvelope
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		return "", fmt.Errorf("parse Claude JSON envelope: %w", err)
	}
	if envelope.IsError {
		if envelope.Result != "" {
			return "", fmt.Errorf("Claude returned error: %s", envelope.Result)
		}
		return "", errors.New("Claude returned error")
	}
	markdown := envelope.Markdown()
	if strings.TrimSpace(markdown) == "" {
		return "", errors.New("Claude JSON envelope did not contain markdown result")
	}
	return StripMarkdownFence(markdown), nil
}

type claudeEnvelope struct {
	Type    string          `json:"type"`
	SubType string          `json:"subtype"`
	IsError bool            `json:"is_error"`
	Result  string          `json:"result"`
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
