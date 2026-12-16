package devworkflow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const goToolchainVersion = "1.27.5"

func TestGoToolchainContract(t *testing.T) {
	module, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !linePresent(string(module), "go "+goToolchainVersion) {
		t.Fatalf("go.mod must require Go %s", goToolchainVersion)
	}
}

func TestGoWorkflowsUseModuleVersion(t *testing.T) {
	for _, name := range []string{"native-artifacts.yml", "pr-title.yml", "quality.yml", "release.yml"} {
		t.Run(name, func(t *testing.T) {
			content, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", name))
			if err != nil {
				t.Fatal(err)
			}
			var workflow struct {
				Jobs map[string]struct {
					Steps []struct {
						Uses string
						With map[string]any
					}
				}
			}
			if err := yaml.Unmarshal(content, &workflow); err != nil {
				t.Fatal(err)
			}
			found := false
			for job, definition := range workflow.Jobs {
				for _, step := range definition.Steps {
					if !strings.HasPrefix(step.Uses, "actions/setup-go@") {
						continue
					}
					found = true
					if _, overridden := step.With["go-version"]; overridden || step.With["go-version-file"] != "go.mod" {
						t.Errorf("job %s must select the Go toolchain from go.mod", job)
					}
				}
			}
			if !found {
				t.Fatal("workflow is missing actions/setup-go")
			}
		})
	}
}

func TestDockerfileContract(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, want := range []string{
		"FROM golang:" + goToolchainVersion + "-bookworm AS builder",
		"FROM debian:12.14-slim AS runtime",
		"WORKDIR /src",
		"COPY go.mod go.sum ./",
		"RUN go mod download",
		"COPY cmd ./cmd",
		"COPY internal ./internal",
		"CGO_ENABLED=1 go build -trimpath",
		"./cmd/agentwiki",
		"ARG VERSION=dev",
		"ARG REVISION=",
		"ARG BUILD_DATE=",
		"internal/buildinfo.Version=${VERSION}",
		"internal/buildinfo.Commit=${REVISION}",
		"internal/buildinfo.BuildTime=${BUILD_DATE}",
		"org.opencontainers.image.version=\"${VERSION}\"",
		"org.opencontainers.image.revision=\"${REVISION}\"",
		"org.opencontainers.image.created=\"${BUILD_DATE}\"",
		"org.opencontainers.image.source=\"https://github.com/agentic-tooling/agentwiki\"",
		"org.opencontainers.image.licenses=\"MIT\"",
		"apt-get install -y --no-install-recommends ca-certificates git",
		"rm -rf /var/lib/apt/lists/*",
		"WORKDIR /workspace",
		"ENV HOME=/home/agentwiki",
		"USER 65532:65532",
		"ENTRYPOINT [\"agentwiki\"]",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("Dockerfile missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, ":latest") || strings.Contains(text, "golang:1.27-bookworm") || strings.Contains(text, "debian:12-slim") {
		t.Fatalf("Dockerfile must use exact patch-level tags:\n%s", text)
	}
	if strings.Contains(text, "claude") || strings.Contains(text, "codex ") || strings.Contains(text, "opencode") {
		t.Fatalf("Dockerfile must not install harness CLIs:\n%s", text)
	}
}

func TestDockerIgnoreContract(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", ".dockerignore"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, want := range []string{
		".git",
		".github",
		".agentwiki",
		".personalwiki",
		"_",
		"reviews",
		"dist",
		"build",
		".cache",
		"docs",
		"scripts",
		"README.md",
		"LICENSE",
		".codex",
		".claude",
		".opencode",
		"AGENTS.md",
		"CLAUDE.md",
	} {
		if !linePresent(text, want) {
			t.Fatalf(".dockerignore missing line %q:\n%s", want, text)
		}
	}
	for _, forbidden := range []string{"cmd", "internal", "go.mod", "go.sum"} {
		if linePresent(text, forbidden) {
			t.Fatalf(".dockerignore excludes required build input %q:\n%s", forbidden, text)
		}
	}
}

func TestContainerSmokeScriptContract(t *testing.T) {
	path := filepath.Join("..", "..", "scripts", "container-smoke.sh")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("%s must be executable", path)
	}
	text := string(content)
	for _, want := range []string{
		"#!/bin/sh",
		"set -eu",
		"go " + goToolchainVersion,
		"mktemp -d",
		"trap 'rm -rf \"$tmp\"'",
		"docker image inspect -f '{{.Config.User}}'",
		"runtime_uid=$(docker run --rm --entrypoint sh \"$image\" -c 'id -u')",
		"--user \"$uid:$gid\"",
		"-v \"$repo:/workspace\"",
		"init --harness none",
		"generate >/dev/null",
		"update --plan >/dev/null",
		"verify --strict >/dev/null",
		"stat -c '%u:%g'",
		"generate --harness codex",
		"codex not available",
		"[ ! -e \"$neg_repo/.agentwiki/wiki/architecture.md\" ]",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("container-smoke.sh missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "rm -rf /") {
		t.Fatalf("container-smoke.sh contains unsafe cleanup:\n%s", text)
	}
}

func TestContainerWorkflowContract(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "container.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, want := range []string{
		"name: Container",
		"pull_request:",
		"push:",
		"permissions:\n  contents: read",
		"runs-on: ubuntu-latest",
		"uses: actions/checkout@34e114876b0b11c390a56381ad16ebd13914f8d5 # v4.3.1",
		"persist-credentials: false",
		"docker build",
		"--build-arg VERSION=dev",
		"--build-arg REVISION=\"$GITHUB_SHA\"",
		"--build-arg BUILD_DATE=\"$(date -u +%Y-%m-%dT%H:%M:%SZ)\"",
		"-t agentwiki:ci .",
		"scripts/container-smoke.sh agentwiki:ci",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("container workflow missing %q:\n%s", want, text)
		}
	}
	for _, forbidden := range []string{
		"actions/checkout@v4",
		"actions/checkout@v4.3.1",
		"actions/checkout@34e114876b0b11c390a56381ad16ebd13914f8d5\n",
		"persist-credentials: true",
		"permissions: write-all",
		"permissions: read-all",
		"contents: write",
		": write",
		"docker push",
		"ghcr.io",
		"docker/login-action",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("container workflow contains forbidden content %q:\n%s", forbidden, text)
		}
	}
}

func linePresent(text, want string) bool {
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}
