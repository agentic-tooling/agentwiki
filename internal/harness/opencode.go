package harness

import "context"

const openCodeCommand = "opencode"

var openCodeGenerateEnv = []string{
	`OPENCODE_CONFIG_CONTENT={"permission":"deny","share":"disabled"}`,
	"OPENCODE_DISABLE_AUTOUPDATE=true",
}

func openCodeGenerateArgs(model string) []string {
	args := []string{"run", "--pure"}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

type OpenCode struct {
	Runner CommandRunner
}

func NewOpenCode() OpenCode {
	return OpenCode{Runner: ExecRunner{}}
}

func (OpenCode) Name() string {
	return "opencode"
}

func (h OpenCode) Detect(ctx context.Context) (Info, error) {
	return h.adapter().detect(ctx)
}

func (h OpenCode) Generate(ctx context.Context, req RunRequest) (RunResult, error) {
	return h.adapter().generate(ctx, req)
}

func (h OpenCode) adapter() stdoutAdapter {
	return stdoutAdapter{
		name:      h.Name(),
		command:   openCodeCommand,
		args:      openCodeGenerateArgs,
		env:       append([]string(nil), openCodeGenerateEnv...),
		promptArg: true,
		runner:    h.Runner,
	}
}
