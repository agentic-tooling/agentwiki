package harness

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParseStdoutMarkdownCapturedOutputs(t *testing.T) {
	tests := []struct {
		name    string
		harness string
		stdout  string
		want    string
	}{
		{
			name:    "codex raw markdown",
			harness: "codex",
			stdout:  "# Architecture\n\nSee `main.go:1-3`.\n",
			want:    "# Architecture\n\nSee `main.go:1-3`.",
		},
		{
			name:    "opencode fenced markdown",
			harness: "opencode",
			stdout:  "```markdown\n# Architecture\n\nSee `main.go:1-3`.\n```\n",
			want:    "# Architecture\n\nSee `main.go:1-3`.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseStdoutMarkdown(tt.harness, tt.stdout)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("ParseStdoutMarkdown() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseStdoutMarkdownRejectsEmptyOutput(t *testing.T) {
	_, err := ParseStdoutMarkdown("codex", " \n")
	if err == nil || !strings.Contains(err.Error(), "codex returned empty output") {
		t.Fatalf("err = %v, want named empty-output error", err)
	}
}

func TestCodexDetectAndGenerate(t *testing.T) {
	generateCall := "codex " + strings.Join(codexGenerateArgs(""), " ")
	runner := fakeRunner{results: map[string]CommandResult{
		"codex --version": {ExitCode: 0, Stdout: "codex-cli 1.2.3\n"},
		generateCall:      {ExitCode: 0, Stdout: "# Architecture\n\nSee `main.go:1-3`.\n"},
	}}
	h := Codex{Runner: &runner}

	_ = assertStdoutHarness(t, h, &runner, "codex-cli 1.2.3", false)
	joined := strings.Join(runner.args[1], " ")
	for _, required := range []string{"exec", "--sandbox read-only", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--disable shell_tool", "--color never", "-"} {
		if !strings.Contains(joined, required) {
			t.Fatalf("codex args = %q, missing %q", joined, required)
		}
	}
}

func TestOpenCodeDetectAndGenerate(t *testing.T) {
	const prompt = "index-grounded prompt"
	generateCall := "opencode " + strings.Join(append(openCodeGenerateArgs(""), prompt), " ")
	runner := fakeRunner{results: map[string]CommandResult{
		"opencode --version": {ExitCode: 0, Stdout: "1.0.42\n"},
		generateCall:         {ExitCode: 0, Stdout: "```md\n# Architecture\n\nSee `main.go:1-3`.\n```\n"},
	}}
	h := OpenCode{Runner: &runner}

	result := assertStdoutHarness(t, h, &runner, "1.0.42", true)
	if got := strings.Join(runner.args[1], " "); got != "run --pure "+prompt {
		t.Fatalf("opencode args = %q, want positional prompt", got)
	}
	env := strings.Join(runner.envs[1], "\n")
	if !strings.Contains(env, `"permission":"deny"`) || !strings.Contains(env, "OPENCODE_DISABLE_AUTOUPDATE=true") {
		t.Fatalf("opencode env = %q, want denied tools and disabled auto-update", env)
	}
	if recorded := strings.Join(result.Env, "\n"); recorded != env {
		t.Fatalf("recorded OpenCode env does not match hardening env")
	}
}

func TestOpenCodeRejectsPromptAboveArgLimit(t *testing.T) {
	runner := fakeRunner{}
	result, err := (OpenCode{Runner: &runner}).Generate(context.Background(), RunRequest{
		Prompt:  strings.Repeat("x", MaxPromptArgBytes+1),
		Timeout: time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "maximum positional prompt") {
		t.Fatalf("err = %v, want positional prompt limit error", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("calls = %v, want oversized prompt rejected before exec", runner.calls)
	}
	if got := result.Args[len(result.Args)-1]; got != "<prompt>" {
		t.Fatalf("recorded args = %q, want masked prompt", result.Args)
	}
}

func TestStdoutAdaptersPreserveCommandFailure(t *testing.T) {
	call := "codex " + strings.Join(codexGenerateArgs(""), " ")
	runner := fakeRunner{
		results: map[string]CommandResult{call: {ExitCode: 7, Stderr: "provider failed"}},
		errs:    map[string]error{call: errors.New("exit status 7")},
	}
	h := Codex{Runner: &runner}
	result, err := h.Generate(context.Background(), RunRequest{Prompt: "prompt", Timeout: time.Second})
	if err == nil {
		t.Fatal("Generate() error = nil, want command failure")
	}
	if result.ExitCode != 7 || result.Stderr != "provider failed" {
		t.Fatalf("result = %#v, want captured failure details", result)
	}
}

func TestStdoutAdaptersPassModelAsSeparateArg(t *testing.T) {
	tests := []struct {
		name       string
		harness    Harness
		runner     *fakeRunner
		command    string
		wantSuffix []string
	}{
		{
			name:       "codex",
			command:    "codex",
			wantSuffix: []string{"-m", "gpt custom", "-"},
		},
		{
			name:       "opencode",
			command:    "opencode",
			wantSuffix: []string{"--model", "provider/model custom", "prompt"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := fakeRunner{}
			var h Harness
			var call string
			model := "gpt custom"
			if tt.name == "codex" {
				h = Codex{Runner: &runner}
				call = "codex " + strings.Join(codexGenerateArgs(model), " ")
			} else {
				model = "provider/model custom"
				h = OpenCode{Runner: &runner}
				call = "opencode " + strings.Join(append(openCodeGenerateArgs(model), "prompt"), " ")
			}
			runner.results = map[string]CommandResult{call: {ExitCode: 0, Stdout: "# Architecture\n\nSee `main.go:1-3`.\n"}}
			_, err := h.Generate(context.Background(), RunRequest{
				RepoRoot: t.TempDir(),
				Page:     "architecture.md",
				Prompt:   "prompt",
				Model:    model,
				Timeout:  4 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			args := runner.args[0]
			suffix := args[len(args)-len(tt.wantSuffix):]
			for i := range suffix {
				if suffix[i] != tt.wantSuffix[i] {
					t.Fatalf("args = %#v, want suffix %#v", args, tt.wantSuffix)
				}
			}
			if runner.timeouts[0] != 4*time.Second {
				t.Fatalf("timeout = %v, want 4s", runner.timeouts[0])
			}
		})
	}
}

func assertStdoutHarness(t *testing.T, h Harness, runner *fakeRunner, wantVersion string, promptInArgs bool) RunResult {
	t.Helper()
	info, err := h.Detect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !info.Found || info.Version != wantVersion {
		t.Fatalf("info = %#v, want found version %q", info, wantVersion)
	}

	const prompt = "index-grounded prompt"
	result, err := h.Generate(context.Background(), RunRequest{
		RepoRoot: t.TempDir(),
		Page:     "architecture.md",
		Prompt:   prompt,
		Timeout:  time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(result.Markdown, "# Architecture") {
		t.Fatalf("markdown = %q, want architecture page", result.Markdown)
	}
	if promptInArgs {
		if runner.stdins[1] != "" || runner.args[1][len(runner.args[1])-1] != prompt {
			t.Fatalf("args = %q stdin = %q, want positional prompt", runner.args[1], runner.stdins[1])
		}
		if result.Args[len(result.Args)-1] != "<prompt>" {
			t.Fatalf("recorded args = %q, want masked prompt", result.Args)
		}
	} else {
		if runner.stdins[1] != prompt {
			t.Fatalf("stdin = %q, want prompt", runner.stdins[1])
		}
		for _, arg := range runner.args[1] {
			if strings.Contains(arg, prompt) {
				t.Fatalf("generation args %q contain prompt", runner.args[1])
			}
		}
	}
	return result
}
