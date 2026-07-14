package harness

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestExecRunnerTimeoutReturnsContextErrorWithoutHanging guards finding #6: on
// timeout, Run must cancel the process (group) and return the context error
// promptly rather than blocking past the deadline on captured pipes.
func TestExecRunnerTimeoutReturnsContextErrorWithoutHanging(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("sleep not available")
	}
	start := time.Now()
	_, err := ExecRunner{}.Run(context.Background(), "", "sleep", []string{"30"}, nil, "", 200*time.Millisecond)
	if err == nil {
		t.Fatal("Run returned nil error, want context deadline exceeded")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Fatalf("Run took %v, want prompt cancellation without hanging", elapsed)
	}
}

func TestParseClaudeMarkdownResultEnvelope(t *testing.T) {
	markdown, model, err := ParseClaudeMarkdown("{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"```markdown\\n# Architecture\\n\\nSee `main.go:1-3`.\\n```\",\"model\":\"claude-sonnet\"}")
	if err != nil {
		t.Fatal(err)
	}
	if model != "claude-sonnet" {
		t.Fatalf("model = %q, want claude-sonnet", model)
	}
	if strings.HasPrefix(markdown, "```") {
		t.Fatalf("markdown = %q, want fence stripped", markdown)
	}
	if !strings.Contains(markdown, "# Architecture") || !strings.Contains(markdown, "`main.go:1-3`") {
		t.Fatalf("markdown = %q, want page content", markdown)
	}
}

func TestParseClaudeMarkdownContentEnvelope(t *testing.T) {
	markdown, _, err := ParseClaudeMarkdown("{\"type\":\"message\",\"content\":[{\"type\":\"text\",\"text\":\"# Architecture\\n\\nSee `main.go:1-3`.\"}]}")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(markdown, "# Architecture") {
		t.Fatalf("markdown = %q, want content text", markdown)
	}
}

func TestParseClaudeMarkdownErrorEnvelope(t *testing.T) {
	_, _, err := ParseClaudeMarkdown("{\"type\":\"result\",\"is_error\":true,\"result\":\"boom\"}")
	if err == nil {
		t.Fatal("ParseClaudeMarkdown accepted an is_error envelope, want error")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want it to surface the error result", err)
	}
}

func TestParseClaudeMarkdownEmptyAndBlank(t *testing.T) {
	if _, _, err := ParseClaudeMarkdown(""); err == nil {
		t.Fatal("ParseClaudeMarkdown accepted empty output, want error")
	}
	if _, _, err := ParseClaudeMarkdown("{\"type\":\"result\",\"result\":\"   \\n  \"}"); err == nil {
		t.Fatal("ParseClaudeMarkdown accepted blank markdown, want error")
	}
}

func TestClaudeGenerateUsesRunnerAndParsesEnvelope(t *testing.T) {
	generateCall := "claude " + strings.Join(claudeGenerateArgs(""), " ")
	runner := fakeRunner{
		results: map[string]CommandResult{
			"claude --version": {
				ExitCode: 0,
				Stdout:   "claude 1.0\n",
			},
			generateCall: {
				ExitCode: 0,
				Stdout:   "{\"type\":\"result\",\"result\":\"# Architecture\\n\\nSee `main.go:1-3`.\"}",
			},
		},
	}
	claude := Claude{Runner: &runner}

	info, err := claude.Detect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !info.Found || info.Version != "claude 1.0" {
		t.Fatalf("info = %#v, want found version", info)
	}

	const promptBody = "prompt body with contract"
	result, err := claude.Generate(context.Background(), RunRequest{
		RepoRoot: t.TempDir(),
		Page:     "architecture.md",
		Prompt:   promptBody,
		Timeout:  time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Command != "claude" || !strings.Contains(result.Markdown, "# Architecture") {
		t.Fatalf("result = %#v, want parsed claude markdown", result)
	}
	if len(runner.calls) != 2 {
		t.Fatalf("calls = %v, want detect and generate", runner.calls)
	}

	// The prompt is delivered via STDIN and must NOT appear in argv (avoids the
	// OS argv length cap and keeps the run's recorded argv prompt-free).
	generateArgs := runner.args[1]
	if runner.stdins[1] != promptBody {
		t.Fatalf("generate stdin = %q, want the prompt body", runner.stdins[1])
	}
	for _, arg := range generateArgs {
		if strings.Contains(arg, promptBody) {
			t.Fatalf("generate argv %v contains the prompt; want prompt via stdin only", generateArgs)
		}
	}
	// Tool-restriction flags enforce the trust boundary.
	joined := strings.Join(generateArgs, " ")
	if !strings.Contains(joined, "--tools") || !strings.Contains(joined, "--strict-mcp-config") {
		t.Fatalf("generate argv %v missing tool-restriction flags", generateArgs)
	}
	// The recorded run argv must match what was executed and omit the prompt.
	if strings.Join(result.Args, " ") != strings.Join(generateArgs, " ") {
		t.Fatalf("recorded args %v != executed args %v", result.Args, generateArgs)
	}
}

// TestClaudeGenerateDeliversLargePromptViaStdin guards finding #2: a prompt far
// larger than the Linux single-argv cap (MAX_ARG_STRLEN = 128 KB) must be
// delivered via STDIN, never argv, so exec cannot fail with E2BIG.
func TestClaudeGenerateDeliversLargePromptViaStdin(t *testing.T) {
	generateCall := "claude " + strings.Join(claudeGenerateArgs(""), " ")
	runner := fakeRunner{
		results: map[string]CommandResult{
			generateCall: {
				ExitCode: 0,
				Stdout:   "{\"type\":\"result\",\"result\":\"# Architecture\\n\\nSee `main.go:1-3`.\"}",
			},
		},
	}
	claude := Claude{Runner: &runner}

	largePrompt := strings.Repeat("index-excerpt-row\n", 20000) // ~360 KB, > 128 KB
	if len(largePrompt) <= 128*1024 {
		t.Fatalf("test prompt is %d bytes, want > 128 KB", len(largePrompt))
	}
	if _, err := claude.Generate(context.Background(), RunRequest{
		RepoRoot: t.TempDir(),
		Page:     "architecture.md",
		Prompt:   largePrompt,
		Timeout:  time.Second,
	}); err != nil {
		t.Fatal(err)
	}
	if runner.stdins[0] != largePrompt {
		t.Fatalf("large prompt not delivered via stdin (stdin len = %d)", len(runner.stdins[0]))
	}
	for _, arg := range runner.args[0] {
		if len(arg) > 4096 {
			t.Fatalf("argv element of %d bytes would risk E2BIG; prompt must go via stdin", len(arg))
		}
	}
}

func TestClaudeGeneratePassesModelAsSeparateArg(t *testing.T) {
	generateCall := "claude " + strings.Join(claudeGenerateArgs("sonnet latest"), " ")
	runner := fakeRunner{
		results: map[string]CommandResult{
			generateCall: {
				ExitCode: 0,
				Stdout:   "{\"type\":\"result\",\"model\":\"claude-sonnet-4\",\"result\":\"# Architecture\\n\\nSee `main.go:1-3`.\"}",
			},
		},
	}
	claude := Claude{Runner: &runner}
	result, err := claude.Generate(context.Background(), RunRequest{
		RepoRoot: t.TempDir(),
		Page:     "architecture.md",
		Prompt:   "prompt",
		Model:    "sonnet latest",
		Timeout:  3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	args := runner.args[0]
	if got := args[len(args)-2:]; got[0] != "--model" || got[1] != "sonnet latest" {
		t.Fatalf("args = %#v, want model as separate argv element", args)
	}
	if result.EffectiveModel != "claude-sonnet-4" {
		t.Fatalf("EffectiveModel = %q, want machine-reported model", result.EffectiveModel)
	}
	if runner.timeouts[0] != 3*time.Second {
		t.Fatalf("timeout = %v, want 3s", runner.timeouts[0])
	}
}

func TestWriteRunRedactsRawOutputAndAvoidsSameSecondCollision(t *testing.T) {
	base := t.TempDir()
	req := RunRequest{IndexDir: filepath.Join(base, "index"), Page: "architecture.md", Prompt: "prompt"}
	req.Model = "requested-model"
	req.Timeout = 12 * time.Second
	result := RunResult{
		Harness:        "claude",
		Page:           "architecture.md",
		Markdown:       "# Architecture\n\nSee `main.go:1-3`.",
		Stdout:         "raw stdout",
		Stderr:         "raw stderr",
		Raw:            "raw json",
		EffectiveModel: "machine-reported-model",
	}
	started := time.Date(2026, 7, 10, 12, 0, 0, 1, time.UTC)
	first, err := WriteRun(base, req, result, nil, started)
	if err != nil {
		t.Fatal(err)
	}
	second, err := WriteRun(base, req, result, nil, started.Add(time.Nanosecond))
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatalf("run dirs collided: %s", first)
	}
	record, err := os.ReadFile(filepath.Join(first, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(record), "raw stdout") || strings.Contains(string(record), "raw stderr") || strings.Contains(string(record), "raw json") {
		t.Fatalf("result record = %q, want raw output redacted", record)
	}
	if !strings.Contains(string(record), `"stdout_bytes": 10`) || !strings.Contains(string(record), "# Architecture") {
		t.Fatalf("result record = %q, want byte counts and success markdown", record)
	}
	for _, want := range []string{`"requested_model": "requested-model"`, `"effective_model": "machine-reported-model"`, `"timeout": "12s"`} {
		if !strings.Contains(string(record), want) {
			t.Fatalf("result record = %q, want %s", record, want)
		}
	}
}

type fakeRunner struct {
	results  map[string]CommandResult
	calls    []string
	stdins   []string
	args     [][]string
	envs     [][]string
	errs     map[string]error
	timeouts []time.Duration
}

func (r *fakeRunner) Run(_ context.Context, _ string, name string, args, env []string, stdin string, timeout time.Duration) (CommandResult, error) {
	call := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, call)
	r.stdins = append(r.stdins, stdin)
	r.args = append(r.args, append([]string(nil), args...))
	r.envs = append(r.envs, append([]string(nil), env...))
	r.timeouts = append(r.timeouts, timeout)
	result, ok := r.results[call]
	if !ok {
		return CommandResult{ExitCode: 127}, errors.New("unexpected command: " + call)
	}
	return result, r.errs[call]
}
