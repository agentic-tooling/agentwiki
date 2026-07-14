# PersonalWiki

A local-first Go CLI that builds a deterministic, inspectable index of a
repository (filesystem + git + tree-sitter), optionally generates an
evidence-backed Markdown wiki using a coding-agent CLI you already have installed
(Claude Code, Codex, OpenCode — no API key), and verifies that every claim in the
wiki still resolves to real source.

## CLI (v0)

```
personalwiki init
personalwiki scan                      # deterministic index -> .personalwiki/index/*
personalwiki generate --harness none   # wiki from the index, no LLM
personalwiki generate --harness claude  # also: codex, opencode
personalwiki verify --strict           # every citation must resolve to real source
```

## Building

Requires Go and a C toolchain (the tree-sitter grammars are compiled C, so cgo
is used). Build with cgo enabled:

```
CGO_ENABLED=1 go build ./...
```

Cross-compilation therefore needs a matching cross C toolchain (e.g. a musl or
mingw-w64 cross-compiler) rather than a pure-Go `GOOS`/`GOARCH` switch.

## Documentation

See [Using PersonalWiki](docs/usage.md) for installation, first-run workflows,
agent harnesses, surgical updates, citation verification, configuration, and
current limitations.

## Status

The core v0 workflow is implemented. Some reserved CLI flags and broader
language coverage remain follow-up work; see the usage guide for details.

## License

MIT
