# AgentWiki Container Runtime

The AgentWiki container is a production-oriented CLI runtime for deterministic
wiki generation. It sets `ENTRYPOINT ["agentwiki"]`, uses `/workspace` as the
working directory, and runs as numeric non-root user `65532:65532` by default.

The base image includes Git. Use the [native CLI](releases.md#install-verified-downloads)
when you need a locally installed coding agent, a Mermaid renderer, or Pandoc
for Word export. The image ships without those tools. Keep personal agent
credentials out of the image and its mounts.

## Build Locally

Build the development image:

```sh
docker build -t agentwiki:dev .
```

Or use Just:

```sh
just container-build
```

The Dockerfile uses exact patch-level base tags:

- builder: `golang:1.27.5-bookworm`
- runtime: `debian:12.14-slim`

If Docker cannot pull one of those tags, treat it as an availability problem and
do not silently switch to a floating tag.

## Run Against The Current Repository

Mount the repository at `/workspace`. For normal host bind mounts, run the
container with your host UID and GID so generated files remain editable:

```sh
docker run --rm \
  --user "$(id -u):$(id -g)" \
  -e HOME=/tmp \
  -e GIT_CONFIG_COUNT=1 \
  -e GIT_CONFIG_KEY_0=safe.directory \
  -e GIT_CONFIG_VALUE_0=/workspace \
  -v "$PWD:/workspace" \
  agentwiki:dev init --harness none

docker run --rm \
  --user "$(id -u):$(id -g)" \
  -e HOME=/tmp \
  -e GIT_CONFIG_COUNT=1 \
  -e GIT_CONFIG_KEY_0=safe.directory \
  -e GIT_CONFIG_VALUE_0=/workspace \
  -v "$PWD:/workspace" \
  agentwiki:dev generate
```

Generated `.agentwiki` artifacts persist on the host because they are written
inside the bind-mounted repository.

On SELinux hosts, the bind mount may need an SELinux label option such as `:Z`
or `:z`, depending on whether the repository is shared with other containers.

## Smoke Test

Build the image first, then pass its tag to the smoke script.

```sh
scripts/container-smoke.sh agentwiki:dev
```

Or use Just:

```sh
just container-smoke
```

The smoke creates temporary Git fixtures, runs `init --harness none`,
`generate`, `update --plan`, and `verify --strict`, checks host persistence,
confirms the image default user is non-root, and verifies `generate --harness
codex` fails clearly instead of falling back to deterministic generation.

## Build Metadata

The image accepts OCI/build-info args:

```sh
docker build \
  --build-arg VERSION=dev \
  --build-arg REVISION="$(git rev-parse HEAD)" \
  --build-arg BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -t agentwiki:dev .
```

These values populate the AgentWiki build-info variables and matching OCI
labels:

- `org.opencontainers.image.version`
- `org.opencontainers.image.revision`
- `org.opencontainers.image.created`

Keep the default `VERSION=dev` for local builds.

## Published Images

The GitHub Container Registry package has its own access settings. If an
anonymous pull is denied, sign in to `ghcr.io` with an account that has read
access to the package, or [build the image locally](#build-locally).

Pull a published version by release tag or by the full commit SHA. Both
commands below select the same release.

```sh
docker run --rm ghcr.io/agentic-tooling/agentwiki:v0.10.0 --version
docker run --rm ghcr.io/agentic-tooling/agentwiki:sha-25b7f4324c824c38368a443fce5104579ba7bc3d --version
```

There is no `latest` tag and no branch, short-SHA, or `X.Y` alias. See
[Releases](releases.md) for publication policy, provenance, SBOM, and recovery
details. [Retention](releases.md#container-retention) limits how long older
container images remain available. Native downloads stay on the release page.

## Troubleshooting

- `codex not available` during container generation is expected unless you are
  using a derived image that intentionally includes Codex.
- Git may report unsafe repository ownership when the container UID differs
  from the host repository owner. Prefer `--user "$(id -u):$(id -g)"` for bind
  mounts and pass the `GIT_CONFIG_* safe.directory` environment shown above.
- Permission errors under `.agentwiki` usually mean prior artifacts were created
  by another UID. Fix host ownership before rerunning the container.
- The base runtime installs only Git, CA certificates, and runtime libraries
  needed by the compiled binary. It does not include build tools or harness
  CLIs.

For release image publishing and exact tag policy, see [Releases](releases.md).
