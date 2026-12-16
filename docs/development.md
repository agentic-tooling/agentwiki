# AgentWiki Development

Use this guide to change AgentWiki itself. To run the CLI without a build
toolchain, [install a verified release](releases.md#install-verified-downloads).

## Requirements

- Go 1.27.5 or newer
- Git
- A C compiler and working CGO toolchain
- Optional [Just](https://just.systems/) command runner for the recipes below

AgentWiki uses tree-sitter grammars compiled through CGO. Local builds, tests,
and installs should run with `CGO_ENABLED=1`.

## Build And Install

`go build` compiles a binary. `go install` compiles and installs it into
`GOBIN`, or `$GOPATH/bin` when `GOBIN` is unset.

Run these commands from the repository root.

```sh
CGO_ENABLED=1 go build ./...
CGO_ENABLED=1 go build -o dist/agentwiki ./cmd/agentwiki
CGO_ENABLED=1 go install ./cmd/agentwiki
```

For a local smoke test, run `./dist/agentwiki --version`. Release automation
and recovery are covered in [Releases](releases.md).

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

Git tags in the form `vX.Y.Z` identify releases. There is no committed
`VERSION` file. Automation can increment the minor or patch version within
v0. A major release requires the project owner's decision and a
[release policy change](releases.md#manual-tags-and-backfill).

Both version commands work outside a repository and before initialization.

```sh
agentwiki --version
agentwiki version
```

AgentWiki checks the following sources in order.

1. Release linker override, when set to a non-`dev` value.
2. A non-development Go module version, such as the tag from
   `go install github.com/agentic-tooling/agentwiki/cmd/agentwiki@v0.10.0`.
3. VCS build info as `devel-<12-char revision>` plus `+dirty` when modified.
4. Remaining Go module build information, including a pseudo-version when
   available, then `dev`.

Tagged module installs keep the Go toolchain's recognizable tag form, such as
`v0.10.0`. Release builds that set `Version=v0.10.0` render as `0.10.0`, which is
the user-facing release version.

## Release Build Variables

The release workflow sets three linker variables.

- `github.com/agentic-tooling/agentwiki/internal/buildinfo.Version`
- `github.com/agentic-tooling/agentwiki/internal/buildinfo.Commit`
- `github.com/agentic-tooling/agentwiki/internal/buildinfo.BuildTime`

Leave these flags unset for local work so the version identifies your checkout.

For native release artifacts, checksums, installer behavior, and publication
workflow details, see [Releases](releases.md).
