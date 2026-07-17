package devworkflow

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestJustfileDeclaresContributorRecipes(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "Justfile"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, recipe := range []string{"default:", "list:", "build:", "container-build image=", "container-smoke image=", "install:", "test:", "vet:", "fmt-check:", "run *args:", "check:"} {
		if !strings.Contains(text, recipe) {
			t.Fatalf("Justfile missing recipe %q:\n%s", recipe, text)
		}
	}
	for _, command := range []string{
		"CGO_ENABLED=1 go build -o dist/agentwiki ./cmd/agentwiki",
		"docker build -t \"$1\" .",
		"scripts/container-smoke.sh \"$1\"",
		"CGO_ENABLED=1 go install ./cmd/agentwiki",
		"CGO_ENABLED=1 go test -count=1 ./...",
		"go vet ./...",
		"gofmt -l ./cmd ./internal ./scripts",
		"CGO_ENABLED=1 go run -buildvcs=true ./cmd/agentwiki \"$@\"",
	} {
		if !strings.Contains(text, command) {
			t.Fatalf("Justfile missing command %q:\n%s", command, text)
		}
	}
	if strings.Contains(text, "{{args}}") {
		t.Fatalf("Justfile must forward run args through positional parameters, not template interpolation:\n%s", text)
	}
	if strings.Contains(text, "-ldflags") {
		t.Fatalf("Justfile should not inject release ldflags:\n%s", text)
	}

	ignore, err := os.ReadFile(filepath.Join("..", "..", ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ignore), "/dist/") {
		t.Fatalf("just build writes dist/agentwiki, but /dist/ is not ignored")
	}
}

func TestJustfileRunForwardsArgvSafelyWhenJustIsAvailable(t *testing.T) {
	if _, err := exec.LookPath("just"); err != nil {
		t.Skip("just is not installed")
	}

	tempDir := t.TempDir()
	argsPath := filepath.Join(tempDir, "args.txt")
	sentinel := filepath.Join(tempDir, "injection-ran")
	fakeGo := filepath.Join(tempDir, "go")
	if err := os.WriteFile(fakeGo, []byte(`#!/bin/sh
: > "$AGENTWIKI_FAKE_GO_ARGS"
for arg do
  printf '<%s>\n' "$arg" >> "$AGENTWIKI_FAKE_GO_ARGS"
done
exit 0
`), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("just", "run", "update", "two words", ";", "touch", sentinel)
	cmd.Dir = filepath.Join("..", "..")
	cmd.Env = append(os.Environ(),
		"PATH="+tempDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"AGENTWIKI_FAKE_GO_ARGS="+argsPath,
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("just run with fake go failed: %v\n%s", err, output)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatalf("shell metacharacter argument executed sentinel command; stat err=%v", err)
	}

	argsBytes, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	args := string(argsBytes)
	for _, want := range []string{
		"<run>",
		"<-buildvcs=true>",
		"<./cmd/agentwiki>",
		"<update>",
		"<two words>",
		"<;>",
		"<touch>",
		"<" + sentinel + ">",
	} {
		if !strings.Contains(args, want+"\n") {
			t.Fatalf("fake go args = %q, want forwarded arg %q", args, want)
		}
	}
	if strings.Contains(args, "<two>\n") || strings.Contains(args, "<words>\n") {
		t.Fatalf("space-containing argument was split:\n%s", args)
	}
}

func TestJustfileListWhenJustIsAvailable(t *testing.T) {
	if _, err := exec.LookPath("just"); err != nil {
		t.Skip("just is not installed")
	}
	cmd := exec.Command("just", "--list")
	cmd.Dir = filepath.Join("..", "..")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("just --list failed: %v\n%s", err, output)
	}
	for _, recipe := range []string{"build", "container-build", "container-smoke", "install", "test", "vet", "fmt-check", "run", "check"} {
		if !strings.Contains(string(output), recipe) {
			t.Fatalf("just --list output missing %q:\n%s", recipe, output)
		}
	}
}
