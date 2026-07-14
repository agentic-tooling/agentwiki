# AgentWiki

A local-first Go CLI that builds a deterministic, inspectable index of a
repository (filesystem + git + tree-sitter), optionally generates an
evidence-backed Markdown wiki using a coding-agent CLI you already have installed
(Claude Code, Codex, OpenCode — no API key), and verifies that every claim in the
wiki still resolves to real source.

## Quickstart

From the root of a Git repository:

```sh
agentwiki init --harness opencode
agentwiki generate
agentwiki agents install --target codex
agentwiki verify --strict
```

`init` saves OpenCode as the generation harness. `generate` scans the repository
and writes the complete wiki. `agents install` adds repository instructions so
future Codex sessions use the wiki before broad source exploration. The harness
and instruction target can be different. `verify --strict` confirms that every
generated citation resolves against the index.

Harness runs can pin a model and timeout:

```
agentwiki init --harness codex --model gpt-5.6-terra --timeout 10m
agentwiki generate --model gpt-5.6-sol --timeout 2m30s
```

The `generate --model` value is one-run only; `update` uses the persisted model
from config. Harness timeouts are per invocation, so a validation repair gets
the same timeout as a second attempt.

`quickstart.md` and `source-map.md` are deterministic. `architecture.md` is the
only harness-generated page, so one harness invocation is normal; two audit
records can indicate an initial draft plus one verifier-guided repair.

Harness troubleshooting:

```
scripts/harness-troubleshoot.sh inspect --repo /path/to/repo
AGENTWIKI_BIN=./agentwiki scripts/harness-troubleshoot.sh live --harness codex --yes
```

Inspect mode summarizes existing `.agentwiki/runs` audit records, or legacy
`.personalwiki/runs` records when that is the only active state, without printing
prompts, raw stdout/stderr, or model Markdown. Live mode is explicitly opted in
with `--yes`, may consume provider usage, and runs a temporary end-to-end smoke
test for `claude`, `codex`, or `opencode`.

## Building

Requires Go and a C toolchain (the tree-sitter grammars are compiled C, so cgo
is used). Build with cgo enabled:

```
CGO_ENABLED=1 go build ./...
```

Cross-compilation therefore needs a matching cross C toolchain (e.g. a musl or
mingw-w64 cross-compiler) rather than a pure-Go `GOOS`/`GOARCH` switch.

## Documentation

See [Using AgentWiki](docs/usage.md) for installation, first-run workflows,
agent harnesses, surgical updates, citation verification, configuration, and
current limitations.

## Status

The core v0 workflow is implemented. Some reserved CLI flags and broader
language coverage remain follow-up work; see the usage guide for details.

## License

MIT
