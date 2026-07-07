# Repository Guidance

## Project

PersonalWiki is a single static Go binary. It builds deterministic,
inspectable repository indexes first, then optionally drives installed coding
agent CLIs to generate wiki pages, and finally verifies generated citations.

## Build Priorities

- Keep `cmd/personalwiki/main.go` as wiring only.
- Put implementation in `internal/*` packages matching the implementation spec.
- Preserve determinism: stable ordering, no map iteration leakage, no wall-clock
  data in asserted-stable records, and repo-root-relative forward-slash paths.
- Never read secret-like files. Enforce this in code, not only prompts.
- The Go binary owns writes. Harnesses return content; they do not write files.

## Workflow

- Track work in GitHub issues before code changes.
- Work each issue on its own feature branch.
- Prefer focused tests for each phase before broad refactors.
- Use `go test ./...` for bootstrap verification.

