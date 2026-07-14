# Using AgentWiki

AgentWiki builds a local, inspectable repository index and an evidence-backed
Markdown wiki. It can generate the basic wiki deterministically or ask an
already-installed coding-agent CLI to generate an architecture page. It does not
use a direct model API key.

## Requirements

- Go 1.25 or newer
- Git
- A C compiler and working CGO toolchain for the tree-sitter grammars
- Optionally, an installed and authenticated `claude`, `codex`, or `opencode`
  CLI

AgentWiki must be run from inside a Git repository.

## Install from source

Clone this repository, then install the command into your Go binary directory:

```sh
CGO_ENABLED=1 go install ./cmd/agentwiki
```

Make sure that directory is on `PATH`. The default location is usually
`$HOME/go/bin`:

```sh
export PATH="$HOME/go/bin:$PATH"
agentwiki --help
```

Cross-compilation requires a matching cross C toolchain. A pure `GOOS`/`GOARCH`
build is not sufficient because the parser dependencies use CGO.

## Generate a wiki for future agent sessions

Start with a clean repository or a disposable branch so that the generated
artifacts are easy to inspect and remove:

```sh
cd /path/to/project
agentwiki init --harness opencode
agentwiki generate
agentwiki agents install --target codex
agentwiki verify --strict
```

This is the shortest complete workflow:

- `init --harness opencode` saves OpenCode as the default generator.
- `generate` scans the repository and writes `quickstart.md`, `source-map.md`,
  and the harness-generated `architecture.md`.
- `agents install --target codex` adds repository instructions that direct
  future Codex sessions to the wiki and index before broad source exploration.
- `verify --strict` confirms that every generated citation resolves against the
  persisted index.

The harness and instruction target have different jobs and do not need to
match. The harness generates `architecture.md`; the target selects which future
agent sessions receive repository guidance. Codex and OpenCode both use
`AGENTS.md`, while Claude uses `CLAUDE.md`.

`generate` runs a fresh scan by default. You do not need to run `scan` first.
The separate command is useful when you only want to inspect or refresh the
machine-readable index:

```sh
agentwiki scan
agentwiki scan --json
```

### Generate without an agent CLI

Use the deterministic workflow when you do not want AgentWiki to invoke an
agent CLI:

```sh
cd /path/to/project
agentwiki init --harness none
agentwiki generate
agentwiki agents install --target codex
agentwiki verify --strict
```

The deterministic generator writes:

- `.agentwiki/wiki/quickstart.md`
- `.agentwiki/wiki/source-map.md`

These pages are derived only from the persisted index. No agent CLI or network
access is required.

## Generate an architecture page

Set the default harness during initialization when you want an agent-generated
architecture page:

```sh
agentwiki init --harness codex
agentwiki generate
```

`init --harness codex` persists `codex` as the default in
`.agentwiki/config.yaml`. Later `generate` and `update` commands read that
configuration, so you do not need to repeat `--harness codex` on each run.

The supported harness names are `claude`, `codex`, and `opencode`:

```sh
agentwiki generate --harness claude
agentwiki generate --harness codex
agentwiki generate --harness opencode
```

The selected CLI must already be installed and authenticated. AgentWiki
passes it a constrained prompt built from the index, validates the returned
Markdown against that index, and writes the page itself. A successful harness
run adds `.agentwiki/wiki/architecture.md` and records audit information
under `.agentwiki/runs/`.

The command-line `generate --harness NAME` flag overrides the configured harness
for that generation only; it does not change `.agentwiki/config.yaml`.
`agentwiki update` always uses the persisted `harness` value when an affected
`architecture.md` must be regenerated. Change that configuration value when you
want future generations and updates to use a different default. An update that
affects `architecture.md` fails closed when the configured harness is `none` or
unavailable.

## Control the harness model

AgentWiki currently selects the harness but does not have its own `--model`
flag or model field. It cannot grant access to a model that the selected CLI,
account, workspace, or provider does not already expose.

Model control therefore differs by harness today.

### Claude

The Claude adapter inherits the process environment and does not pass a model
override. Select Sonnet or Opus for one generation with Claude Code's
`ANTHROPIC_MODEL` environment variable:

```sh
ANTHROPIC_MODEL=sonnet agentwiki generate --harness claude
ANTHROPIC_MODEL=opus agentwiki generate --harness claude
```

Claude Code also supports full model IDs. Its aliases resolve to the latest
model available through the configured Claude provider. See the official
[Claude Code model configuration](https://code.claude.com/docs/en/model-config)
for current aliases, model IDs, and account restrictions.

### OpenCode

OpenCode reads model selection from its merged configuration. First list the
models actually available through configured providers:

```sh
opencode models --refresh
```

Then set the exact `provider/model` value in the target repository's
`opencode.json`:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "model": "provider/model-id"
}
```

AgentWiki's runtime OpenCode configuration enforces denied permissions and
disabled sharing but does not override the configured model. See OpenCode's
[model selection documentation](https://opencode.ai/docs/models/) for provider
IDs, model IDs, and variants.

### Codex

Codex supports model selection directly, including:

```sh
codex exec -m gpt-5.6-terra "Summarize this repository"
```

However, AgentWiki's current Codex adapter uses `--ignore-user-config` to
keep generation isolated and does not pass `--model`. As a result, changing
`~/.codex/config.toml` does not select the model for an AgentWiki generation,
and there is currently no supported AgentWiki command that guarantees
`gpt-5.6-terra` or another Codex model.

According to OpenAI's current model guidance, `gpt-5.6-sol` is the flagship
quality model, `gpt-5.6-terra` is the balanced everyday model, and
`gpt-5.6-luna` is intended for efficient high-volume work. Terra is a reasonable
evaluation default for wiki generation once AgentWiki has explicit model
selection. Model availability still depends on the Codex account and workspace.
See the official [Codex model documentation](https://learn.chatgpt.com/docs/models)
for current availability and selection behavior.

First-class AgentWiki model selection remains follow-up work. It should pass
an explicit model to every harness and record that model in page dependency and
run metadata so model changes produce explainable update plans.

Preview generation without writing wiki pages:

```sh
agentwiki generate --harness codex --dry-run
```

Unless `--no-scan` is also supplied, `generate --dry-run` still refreshes the
persisted index. Use `--no-scan` only when a current index already exists.

## Install agent instructions

AgentWiki can add a marked, managed section to repository-level assistant
instructions:

```sh
agentwiki agents install --target codex
agentwiki agents install --target claude
agentwiki agents install --target opencode
agentwiki agents install --target all
```

The `codex` and `opencode` targets manage `AGENTS.md`; the `claude` target
manages `CLAUDE.md`; `all` manages both files. Existing content outside the
AgentWiki markers is preserved, and rerunning the command is normally a
no-op.

Only project scope is currently supported. If the repository was initialized
with `--no-agent-files`, the installer remains disabled until
`no_agent_files` is changed in `.agentwiki/config.yaml`.

## Maintain the wiki after source changes

Use the update planner before changing generated artifacts:

```sh
agentwiki update --plan
```

This command collects the current repository state in memory and compares it
with the persisted index and per-page dependencies. It does not write files. It
reports the changed inputs, affected pages, and a reason for each page impact.

Apply the plan with:

```sh
agentwiki update
```

The updater stages the proposed index and page replacements, regenerates only
affected pages, verifies the complete staged wiki, and then atomically writes
the new artifacts to the configured wiki directory. It does not create a Git
commit. It preserves byte-identical pages and writes nothing when the wiki is
already current.

Use JSON output in scripts:

```sh
agentwiki update --plan --json
agentwiki update --json
```

For the normal maintenance loop, prefer `update --plan` followed by `update`
instead of running `scan` first. A manual scan advances the persisted index;
the updater can recover from that state, but it may need broader regeneration
because page dependencies still describe the previous index.

## Verify citations

Run strict verification whenever wiki content may have changed:

```sh
agentwiki verify --strict
```

For machine-readable output:

```sh
agentwiki verify --strict --json
```

Verification checks generated Markdown citations against the persisted index.
Recognized citations include ranged references such as
`` `internal/cli/cli.go:25-31` `` and the symbol-citation form emitted by the
renderer. It verifies indexed files, line ranges, symbols, and secret-file
restrictions without opening live source files.

This distinction matters:

- `agentwiki verify --strict` answers: "Does this wiki resolve against the
  persisted index?"
- `agentwiki update --plan` answers: "Has live source drifted from the index,
  and which pages are affected?"

Strict mode exits nonzero when errors are present. Warnings are reported but do
not make strict verification fail.

## Configuration

Initialization creates `.agentwiki/config.yaml`:

```yaml
wiki_dir: ".agentwiki"
harness: "none"
no_agent_files: false
max_file_bytes: 500000
include:
  - "**/*"
exclude:
  - ".git/**"
  - ".agentwiki/**"
  - ".personalwiki/**"
```

Use `--wiki-dir` during initialization to select another project-relative
artifact directory:

```sh
agentwiki init --wiki-dir .project-wiki --harness none
```

AgentWiki records the custom location so later commands can find it.

Repositories created before the AgentWiki rename can keep using an existing
`.personalwiki` directory, including a `.personalwiki/location` pointer to a
custom wiki directory. Commands use the existing `.personalwiki` state when it is
the only active state and do not silently relocate it to `.agentwiki`. If both
`.agentwiki` and `.personalwiki` are present, commands fail with an ambiguity
error so you can choose which state to keep.

The scanner respects configured include/exclude patterns and Git ignore rules.
Files classified as secret-like are represented without reading or hashing
their contents, and generated pages are not allowed to cite them.

## Version-control choices

The index and wiki can remain local or be shared with the repository:

- For local-only use, ignore the entire configured wiki directory.
- For a shared wiki, commit the configuration, index, wiki, and dependency
  metadata, but ignore the `runs/` subdirectory containing harness audit data.

Review changes to `AGENTS.md` and `CLAUDE.md` separately. Those files may
already be part of the repository's committed assistant instructions.

## Current limitations

- `scan --changed-only` is reserved but not implemented.
- `scan --language` is reserved but not implemented.
- `agents install --scope user` is not implemented; use project scope.
- AgentWiki does not yet expose a harness-model flag; see the model-control
  section for the current per-harness behavior.
- Symbol extraction is currently focused on Go, TypeScript, and JavaScript.
- There is no hosted service, web interface, daemon, vector database, direct
  model API integration, or automatic pull-request workflow.

Run `agentwiki --help` to see the command surface supported by the installed
binary.
