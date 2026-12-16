# AgentWiki

AgentWiki turns a Git repository into a Markdown wiki for you and your coding
agents. Find the handler behind a route, see which modules depend on each
other, and follow citations back to the source.

[Install AgentWiki](docs/releases.md#install-verified-downloads), then try it
inside a Git repository. This first run works offline.

```sh
agentwiki init --harness none
agentwiki generate
agentwiki verify --strict
```

Open `.agentwiki/wiki/index.md` to explore the codebase. You can also
[give your coding agent the same starting point](docs/usage.md#install-agent-instructions).

**Working across repositories?** Keep one shared project wiki in Git.
Document how data moves between components, add infrastructure diagrams,
and export a Word review from the same Markdown.
[See an example](examples/review-docx/projects/invoice/review.md).

## Docs

- [Using AgentWiki](docs/usage.md) — generate, update, and verify a wiki.
- [Shared project documentation](docs/project-documentation.md) — build one review from existing checkouts.
- [Word export](docs/docx-export.md) — turn a reviewed project into a standalone document.
- [Releases](docs/releases.md) — download and verify a native binary.
- [Development](docs/development.md) — build and test locally.
- [Container runtime](docs/container.md) — run AgentWiki with Docker.
- [Harness troubleshooting](docs/harness-troubleshooting.md) — diagnose coding agent runs.

## Status

AgentWiki is in active development. Symbol extraction currently focuses on
Go, TypeScript, and JavaScript. See [current limitations](docs/usage.md#current-limitations).

## License

[MIT](LICENSE)
