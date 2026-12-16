# AgentWiki Development

This document covers local contributor workflows. Normal Go commands remain
fully supported; the `Justfile` is a convenience layer over those commands.

## Requirements

- Go 1.27.5 or newer
- Git
- A C compiler and working CGO toolchain
- Optional: `just`

AgentWiki uses tree-sitter grammars compiled through CGO. Local builds, tests,
and installs should run with `CGO_ENABLED=1`.

## Build And Install

`go build` compiles a binary. `go install` compiles and installs it into
`GOBIN`, or `$GOPATH/bin` when `GOBIN` is unset.

Raw Go commands:

```sh
CGO_ENABLED=1 go build ./...
CGO_ENABLED=1 go build -o dist/agentwiki ./cmd/agentwiki
CGO_ENABLED=1 go install ./cmd/agentwiki
```

The first public release will be tag `v0.0.1`. Do not create that tag from a
normal development workflow. Release automation and recovery are covered in
[Releases](releases.md).

## Just Recipes

Run `just --list` to see the available recipes.

| Recipe | Command |
| --- | --- |
| `just` or `just list` | Show recipes. |
| `just build` | Build `dist/agentwiki`. |
| `just container-build` | Build the local `agentwiki:dev` container image. |
| `just container-smoke` | Smoke-test the local container image. |
| `just install` | Compile and install with `go install`. |
| `just test` | Run `CGO_ENABLED=1 go test -count=1 ./...`. |
| `just vet` | Run `go vet ./...`. |
| `just fmt-check` | Fail if `gofmt` would change files. |
| `just run --version` | Run the CLI through `go run -buildvcs=true`. |
| `just check` | Run format check, vet, uncached tests, and build. |

The recipes are transparent wrappers around direct Go commands. They do not set
release-only linker flags. Go caches, `GOBIN`, and normal toolchain environment
variables still behave as they do for raw Go commands.

The `run` recipe requests Go VCS build info so `just run --version` shows the
same local development metadata expected from installed source builds.

For container build/run details, non-root bind-mount guidance, and smoke-test
behavior, see [Container Runtime](container.md).

## Versioning

Git tags are the release source of truth. There is no committed `VERSION` file.
Release tags use `vX.Y.Z`; the first release is `v0.0.1`.

AgentWiki exposes both forms:

```sh
agentwiki --version
agentwiki version
```

The two commands are identical, write only to stdout, and work outside Git
repositories and before `agentwiki init`.

Version resolution follows this order:

1. Release linker override, when set to a non-`dev` value.
2. Go module build info `Main.Version`, for installs like
   `go install github.com/agentic-tooling/agentwiki/cmd/agentwiki@v0.0.1`.
3. VCS build info as `devel-<12-char revision>` plus `+dirty` when modified.
4. Fallback `dev`.

Tagged module installs keep the Go toolchain's recognizable tag form, such as
`v0.0.1`. Release builds that set `Version=v0.0.1` render as `0.0.1`, which is
the user-facing release version.

## Release Build Variables

The build-info package exposes linker variables:

- `github.com/agentic-tooling/agentwiki/internal/buildinfo.Version`
- `github.com/agentic-tooling/agentwiki/internal/buildinfo.Commit`
- `github.com/agentic-tooling/agentwiki/internal/buildinfo.BuildTime`

Example release-style build:

```sh
CGO_ENABLED=1 go build \
  -ldflags "-X github.com/agentic-tooling/agentwiki/internal/buildinfo.Version=v0.0.1" \
  -o dist/agentwiki ./cmd/agentwiki
```

Local contributor builds should not set these release linker flags. That keeps
local binaries from masquerading as release builds.

For native release artifacts, checksums, installer behavior, and publication
workflow details, see [Releases](releases.md).
