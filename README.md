# PersonalWiki

A single static Go binary that builds a deterministic, inspectable index of a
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

## Status

Pre-implementation.

## License

MIT
