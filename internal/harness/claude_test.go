package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseClaudeMarkdownResultEnvelope(t *testing.T) {
	markdown, err := ParseClaudeMarkdown("{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"```markdown\\n# Architecture\\n\\nSee `main.go:1-3`.\\n```\"}")
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(markdown, "```") {
		t.Fatalf("markdown = %q, want fence stripped", markdown)
	}
	if !strings.Contains(markdown, "# Architecture") || !strings.Contains(markdown, "`main.go:1-3`") {
		t.Fatalf("markdown = %q, want page content", markdown)
	}
}

func TestParseClaudeMarkdownContentEnvelope(t *testing.T) {
	markdown, err := ParseClaudeMarkdown("{\"type\":\"message\",\"content\":[{\"type\":\"text\",\"text\":\"# Architecture\\n\\nSee `main.go:1-3`.\"}]}")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(markdown, "# Architecture") {
		t.Fatalf("markdown = %q, want content text", markdown)
	}
}

func TestClaudeGenerateUsesRunnerAndParsesEnvelope(t *testing.T) {
	runner := fakeRunner{
		results: map[string]CommandResult{
			"claude --version": {
				ExitCode: 0,
				Stdout:   "claude 1.0\n",
			},
			"claude -p <prompt> --output-format json": {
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

	result, err := claude.Generate(context.Background(), RunRequest{
		RepoRoot: t.TempDir(),
		Page:     "architecture.md",
		Prompt:   "prompt body",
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
}

func TestWriteRunRedactsRawOutputAndAvoidsSameSecondCollision(t *testing.T) {
	base := t.TempDir()
	req := RunRequest{IndexDir: filepath.Join(base, "index"), Page: "architecture.md", Prompt: "prompt"}
	result := RunResult{
		Harness:  "claude",
		Page:     "architecture.md",
		Markdown: "# Architecture\n\nSee `main.go:1-3`.",
		Stdout:   "raw stdout",
		Stderr:   "raw stderr",
		Raw:      "raw json",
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
}

type fakeRunner struct {
	results map[string]CommandResult
	calls   []string
}

func (r *fakeRunner) Run(_ context.Context, _ string, name string, args []string, _ time.Duration) (CommandResult, error) {
	call := name + " " + strings.Join(maskPrompt(args), " ")
	r.calls = append(r.calls, call)
	result, ok := r.results[call]
	if !ok {
		return CommandResult{ExitCode: 127}, errors.New("unexpected command: " + call)
	}
	return result, nil
}

func maskPrompt(args []string) []string {
	out := append([]string(nil), args...)
	for i := 0; i < len(out)-1; i++ {
		if out[i] == "-p" {
			out[i+1] = "<prompt>"
		}
	}
	return out
}
