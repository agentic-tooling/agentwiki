package harness

import (
	"context"
	"fmt"
	"strings"
)

type stdoutAdapter struct {
	name      string
	command   string
	args      func(string) []string
	env       []string
	promptArg bool
	runner    CommandRunner
}

const MaxPromptArgBytes = 120 * 1024

func (h stdoutAdapter) detect(ctx context.Context) (Info, error) {
	result, err := h.commandRunner().Run(ctx, "", h.command, []string{"--version"}, nil, "", defaultDetectTimeout)
	info := Info{
		Name:    h.name,
		Command: h.command,
		Version: strings.TrimSpace(result.Stdout),
		Found:   err == nil && result.ExitCode == 0,
	}
	if !info.Found {
		if err == nil {
			err = fmt.Errorf("%s --version exited %d", h.command, result.ExitCode)
		}
		return info, err
	}
	return info, nil
}

func (h stdoutAdapter) generate(ctx context.Context, req RunRequest) (RunResult, error) {
	workDir := req.WorkDir
	if workDir == "" {
		workDir = req.RepoRoot
	}
	args := h.args(req.Model)
	recordedArgs := append([]string(nil), args...)
	auditEnv := auditableHarnessEnv(h.env)
	stdin := req.Prompt
	if h.promptArg {
		if len(req.Prompt) > MaxPromptArgBytes {
			return RunResult{
				Harness: h.name,
				Page:    req.Page,
				Command: h.command,
				Args:    append(recordedArgs, "<prompt>"),
				Env:     auditEnv,
			}, fmt.Errorf("%s prompt is %d bytes; maximum positional prompt is %d bytes", h.name, len(req.Prompt), MaxPromptArgBytes)
		}
		args = append(args, req.Prompt)
		recordedArgs = append(recordedArgs, "<prompt>")
		stdin = ""
	}
	result, err := h.commandRunner().Run(ctx, workDir, h.command, args, h.env, stdin, req.Timeout)
	run := RunResult{
		Harness:  h.name,
		Page:     req.Page,
		ExitCode: result.ExitCode,
		Stdout:   result.Stdout,
		Stderr:   result.Stderr,
		Raw:      strings.TrimSpace(result.Stdout),
		Command:  h.command,
		Args:     recordedArgs,
		Env:      auditEnv,
	}
	if err != nil {
		return run, err
	}
	markdown, err := ParseStdoutMarkdown(h.name, result.Stdout)
	if err != nil {
		return run, err
	}
	run.Markdown = markdown
	return run, nil
}

func auditableHarnessEnv(env []string) []string {
	var audit []string
	for _, entry := range env {
		if strings.HasPrefix(entry, "OPENCODE_CONFIG_CONTENT=") || entry == "OPENCODE_DISABLE_AUTOUPDATE=true" {
			audit = append(audit, entry)
		}
	}
	return audit
}

func (h stdoutAdapter) commandRunner() CommandRunner {
	if h.runner != nil {
		return h.runner
	}
	return ExecRunner{}
}

func ParseStdoutMarkdown(name, stdout string) (string, error) {
	markdown := StripMarkdownFence(stdout)
	if strings.TrimSpace(markdown) == "" {
		if name == "" {
			name = "harness"
		}
		return "", fmt.Errorf("%s returned empty output: %w", name, ErrEmptyMarkdown)
	}
	return markdown, nil
}
