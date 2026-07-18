# AgentWiki Container Runtime

The AgentWiki container is a production-oriented CLI runtime for deterministic
wiki generation. It sets `ENTRYPOINT ["agentwiki"]`, uses `/workspace` as the
working directory, and runs as numeric non-root user `65532:65532` by default.

The image does not bundle or authenticate Claude, Codex, or OpenCode. Harness
backed generation requires a separately maintained derived image and an explicit
authentication strategy. Do not copy or mount personal agent credentials into
the base image.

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

- builder: `golang:1.25.12-bookworm`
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

The smoke script builds no image itself; pass the image you want to test:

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
  --build-arg VERSION=v0.0.1 \
  --build-arg REVISION="$(git rev-parse HEAD)" \
  --build-arg BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -t agentwiki:0.0.1 .
```

These values populate the AgentWiki build-info variables and matching OCI
labels:

- `org.opencontainers.image.version`
- `org.opencontainers.image.revision`
- `org.opencontainers.image.created`

The default local image uses `VERSION=dev`, so untagged local builds do not
masquerade as release `0.0.1` builds.

## Published Images

Release images are published to `ghcr.io/agentic-tooling/agentwiki` only with
immutable tags:

```sh
docker run --rm ghcr.io/agentic-tooling/agentwiki:v0.0.1 --version
docker run --rm ghcr.io/agentic-tooling/agentwiki:sha-<full-revision> --version
```

There is no `latest` tag and no branch, short-SHA, or `X.Y` alias. See
[Releases](releases.md) for publication policy, provenance, SBOM, and recovery
details.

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
