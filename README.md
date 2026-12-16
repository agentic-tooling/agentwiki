# AgentWiki

AgentWiki is a local-first Go CLI that builds a deterministic, inspectable
repository index, generates an evidence-backed Markdown wiki with an installed
coding-agent CLI, and verifies generated citations against real source.

The useful path is short:

```sh
agentwiki init --harness opencode
agentwiki generate
agentwiki agents install --target codex
agentwiki verify --strict
```

`generate` scans automatically, writes deterministic `index.md`,
`quickstart.md`, `source-map.md`, and a `modules/<slug>.md` page per qualifying
directory. The wiki embeds Mermaid diagrams derived from indexed imports. A
configured harness writes `architecture.md` and an overview for each module.
`agents install` adds repository instructions so future agent sessions start
from the wiki and index before broad source exploration.

## Docs

- [Using AgentWiki](docs/usage.md) - installation, first-run workflows,
  harnesses, updates, verification, and configuration.
- [Shared Project Documentation](docs/project-documentation.md) - catalog
  and review projects that span one or more source repositories.
- [Word Export](docs/docx-export.md) - export approved project reviews from a
  documentation-only checkout.
- [Releases](docs/releases.md) - verified downloads, release automation,
  recovery, and exact container tags.
- [Development](docs/development.md) - local builds, Just recipes, versioning,
  and release build notes.
- [Container Runtime](docs/container.md) - local Docker builds, bind mounts,
  non-root execution, and smoke testing.
- [Harness Troubleshooting](docs/harness-troubleshooting.md) - safe audit
  inspection and live harness smoke tests.

## Status

The core v0 workflow is implemented. Some reserved CLI flags and broader
language coverage remain follow-up work; see the usage guide for details.

## License

MIT
