package harness

import "context"

const codexCommand = "codex"

func codexGenerateArgs(model string) []string {
	args := []string{
		"exec",
		"--sandbox", "read-only",
		"--ephemeral",
		"--ignore-user-config",
		"--ignore-rules",
		"--disable", "shell_tool",
		"--color", "never",
	}
	if model != "" {
		args = append(args, "-m", model)
	}
	return append(args,
		"-",
	)
}

type Codex struct {
	Runner CommandRunner
}

func NewCodex() Codex {
	return Codex{Runner: ExecRunner{}}
}

func (Codex) Name() string {
	return "codex"
}

func (h Codex) Detect(ctx context.Context) (Info, error) {
	return h.adapter().detect(ctx)
}

func (h Codex) Generate(ctx context.Context, req RunRequest) (RunResult, error) {
	adapter := h.adapter()
	if req.Purpose == ProjectReviewPurpose && req.RepoRoot == "" && req.IndexDir == "" && req.WorkDir != "" {
		adapter.args = func(model string) []string {
			args := codexGenerateArgs(model)
			return append(args[:len(args)-1], "--skip-git-repo-check", "-")
		}
	}
	return adapter.generate(ctx, req)
}

func (h Codex) adapter() stdoutAdapter {
	return stdoutAdapter{
		name:    h.Name(),
		command: codexCommand,
		args:    codexGenerateArgs,
		runner:  h.Runner,
	}
}
