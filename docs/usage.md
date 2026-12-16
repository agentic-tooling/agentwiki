# Using AgentWiki

AgentWiki builds a local, inspectable repository index and an evidence-backed
Markdown wiki. It can generate the basic wiki deterministically or ask an
already-installed coding-agent CLI to generate an architecture page. It does not
use a direct model API key.

## Requirements

- Go 1.27.5 or newer for building from source
- Git
- A C compiler and working CGO toolchain for the tree-sitter grammars
- Optionally, an installed and authenticated `claude`, `codex`, or `opencode`
  CLI

AgentWiki must be run from inside a Git repository.

## Install from source

For published releases, use the verified Linux/macOS installer or manual
Windows archive flow described in [Releases](releases.md).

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

For local build, install, Just, and versioning details, see
[Development](development.md).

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
- `generate` scans the repository and writes the wiki index, quickstart, source
  map, module pages, and harness-generated architecture and module overviews.
- `agents install --target codex` adds repository instructions that direct
  future Codex sessions to the wiki and index before broad source exploration.
- `verify --strict` confirms that every generated citation resolves against the
  persisted index.

The harness and instruction target have different jobs and do not need to
match. The harness generates prose for the wiki. The target selects which future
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

- `.agentwiki/wiki/index.md`
- `.agentwiki/wiki/quickstart.md`
- `.agentwiki/wiki/source-map.md`
- `.agentwiki/wiki/modules/<slug>.md`, one per qualifying directory

These pages are derived only from the persisted index. No agent CLI or network
access is required.

## Index and module pages

`index.md` is the wiki table of contents: the repo summary, links to the other
pages, a table of modules, a routes table when routes were indexed, an "Other
Source" list, and a generation footer carrying the index hash, source head, and
agentwiki version.

A module is a directory holding at least `modules.min_symbols` indexed symbols,
counted for that directory alone, at most `modules.max_depth` below the repo
root. Its page slug is the directory path lowercased with every character
outside `[a-z0-9-]` replaced by `-` and runs collapsed, so `internal/cli`
becomes `modules/internal-cli.md`. Files that sit at the repo root form the
module `root`. When more than `modules.max_pages` directories qualify, the top
directories by symbol count keep their pages, the rest fold into their nearest
qualifying ancestor, and anything with no qualifying ancestor is listed under
"Other Source" in `index.md`.

Each module page carries a harness-generated overview or a fixed placeholder,
a files table, an exported symbols table, "Depends On" and "Depended
On By" lists, and the routes defined in that module. Unexported symbols appear
only inside a collapsed block, and only when `modules.include_unexported` is
true. The index derives "exported" from Go-style capitalization, so a module
where nothing is marked exported (a TypeScript package, for example) lists all
of its symbols in the main table.

The tables and links are deterministic. `update --plan` reports module file,
membership, import, rendering, and prose changes separately. `verify --strict`
checks that citations stay within their module, every wiki-internal Markdown
link resolves, and `index.md` and `modules/` list the same pages.

## Generate module overviews

Each module overview uses a separate harness request with the repository
summary and that module's own files, symbols, imports, and routes. The response
must use module-local citations and stay below heading level 2. AgentWiki
retries invalid Markdown once. If the repair also fails validation, AgentWiki
writes the deterministic page with its overview placeholder.

```sh
agentwiki generate --pages 'modules/*.md' --json
agentwiki generate --pages 'modules/internal-cli.md' --no-prose
```

Quote the `--pages` glob so your shell leaves it for AgentWiki. Patterns match
project wiki paths, and `*` matches within a path segment. Generate the full
wiki first so scoped generation can preserve and verify its existing links.
`--no-prose` uses deterministic generation on the selected pages and leaves any
existing `architecture.md` in place.

`generate` exits 0 when all selected pages verify, 2 when at least one module
overview was discarded, and 1 when generation or verification fails. JSON
output reports `pages_written`, `prose_discarded`, and `diagrams_rendered`.
A JSON dry run reports `pages_planned`.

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

For safe inspection of harness audit records and live smoke tests, see
[Harness Troubleshooting](harness-troubleshooting.md).

The command-line `generate --harness NAME` flag overrides the configured harness
for that generation only; it does not change `.agentwiki/config.yaml`.
`agentwiki update` always uses the persisted `harness` value when an affected
`architecture.md` must be regenerated. Change that configuration value when you
want future generations and updates to use a different default. An update that
affects `architecture.md` fails closed when the configured harness is `none` or
unavailable.

### Generate architecture by section

The default `architecture_strategy: single` sends one prompt for the entire
page. To opt into smaller prompts, set `architecture_strategy: sectioned` in
`.agentwiki/config.yaml`. Changing the strategy schedules an existing
architecture page for regeneration on the next update.
In sectioned mode, updates also regenerate architecture when the selected
prompt evidence changes, including evidence that earlier drafts did not cite.

AgentWiki requests Summary, Key Components, Data Flow, and Gaps in order.
Each prompt selects up to 24 indexed files and gives preference to entry
points and manifests, symbol-bearing files, routes and imports, or configs
and tests, respectively. Citations must refer to a file and line range shown
in that section's prompt. AgentWiki assembles the Markdown and builds the
Evidence section from the accepted citations.

The four requests run sequentially, with at most one repair per section.
Each attempt uses the configured `harness_timeout` or `--timeout` and a
24,000-byte prompt cap, including repair feedback. A section with no eligible
indexed evidence costs no request. A failed section stops generation before
the wiki, index, or dependency state is written. The audit records section,
attempt, prompt bytes, duration, and validation status for each request.

#### Offline comparison

On AgentWiki v0.4.0 (`61c1868`, 130 indexed files), the same AgentWiki build ran
each strategy five times with `generate --pages architecture.md --no-scan`.
The Codex harness used a local stub that returned the same four grounded
statements and source ranges, split into separate responses in sectioned mode.

| Strategy | Calls | Prompt bytes per call | Total prompt bytes | Median local wall time |
| --- | ---: | --- | ---: | ---: |
| Single | 1 | 123,257 | 123,257 | 113.15 ms |
| Sectioned | 4 | 3,309 / 8,438 / 7,197 / 2,595 | 21,539 | 201.32 ms |

Both strategies produced the same Markdown apart from a trailing newline and
verified the same four distinct ranges with zero errors or warnings. Neither
needed a repair or discarded prose. The run measured evidence selection and
local process overhead. Live model quality, provider cost, and provider latency
were outside the measurement.

## Control the harness model

AgentWiki can pass an explicit model string to `claude`, `codex`, or
`opencode`. Model identifiers are harness-specific opaque strings; AgentWiki
does not maintain a provider allowlist and cannot grant access to a model that
the selected CLI, account, workspace, or provider does not already expose.

Persist a default model during initialization:

```sh
agentwiki init --harness codex --model gpt-5.6-terra
agentwiki generate
```

Override the model for one generation without changing config:

```sh
agentwiki generate --harness codex --model gpt-5.6-sol
```

Generation precedence is:

1. `agentwiki generate --model MODEL`
2. `model` in `.agentwiki/config.yaml`
3. the selected harness CLI's own default

`agentwiki update` deliberately has no `--model` flag. It uses only the
persisted `model` value so repeated surgical updates stay reproducible. If
`architecture.md` was generated with a one-run `generate --model` override and
no persistent model exists, update fails closed and asks you to add that model
to config instead of silently switching back to the harness default.

Changing the configured model affects only harness-generated pages such as
`architecture.md`; deterministic pages such as `quickstart.md` and
`source-map.md` do not drift because of model changes. Model aliases may resolve
to different concrete models over time inside the harness provider. AgentWiki
records the requested model in dependency and audit metadata, and records an
effective model only when a harness exposes that value in machine-readable
output.

The adapter flags are passed as separate argv elements:

- Claude: `--model MODEL`
- Codex: `-m MODEL`
- OpenCode: `--model MODEL`

Do not set a model when the resolved harness is `none`; deterministic generation
does not use one.

### Harness Notes

Claude Code supports aliases and full model IDs; see the official
[Claude Code model configuration](https://code.claude.com/docs/en/model-config)
for current names and account restrictions.

OpenCode reads model selection from its merged configuration. First list the
models actually available through configured providers:

```sh
opencode models --refresh
```

You can still set the exact `provider/model` value in `opencode.json`, but an
AgentWiki `--model` or configured `model` takes precedence for the generation
process it launches:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "model": "provider/model-id"
}
```

AgentWiki's runtime OpenCode configuration enforces denied permissions and
disabled sharing. See OpenCode's
[model selection documentation](https://opencode.ai/docs/models/) for provider
IDs, model IDs, and variants.

Codex supports model selection directly, including:

```sh
codex exec -m gpt-5.6-terra "Summarize this repository"
```

AgentWiki passes Codex models with `-m`. Changing `~/.codex/config.toml` is not
required for AgentWiki generations because the adapter runs Codex with
`--ignore-user-config`. Model availability still depends on the Codex account
and workspace. See the official
[Codex model documentation](https://learn.chatgpt.com/docs/models) for current
availability and selection behavior.

## Control Harness Timeouts

AgentWiki applies a per-invocation harness timeout. The default is `5m`, and the
maximum accepted value is `1h`:

```sh
agentwiki init --harness codex --timeout 10m
agentwiki generate --timeout 2m30s
agentwiki update --timeout 10m
```

Timeout precedence is:

1. command flag, for `generate` or `update`
2. `harness_timeout` in `.agentwiki/config.yaml`
3. the built-in default, `5m`

The timeout uses Go duration syntax such as `30s`, `2m30s`, or `10m`. Empty,
malformed, zero, negative, and greater-than-`1h` values are rejected before
harness detection or invocation.

The timeout applies to each harness invocation only. If the first architecture
or module draft fails strict validation, repair is a second invocation
with the same timeout, so a two-attempt generation can spend up to roughly twice
the configured timeout in harness execution. Timeout failures are treated as
process failures and do not trigger repair. Harness detection remains separate
and keeps its existing short detection timeout.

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

If a module's file paths and hashes stay the same, update reuses its overview
while refreshing affected tables and import lists. If an overview links to a
retired module page, update regenerates the overview with the configured harness
or writes the placeholder when the harness is disabled. A new file in one
module requires one module request. Architecture can require a separate request if
its cited source changes, a linked module page is removed, its harness or
model changes, or its output or dependency metadata needs recovery.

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

## Choose citation links

Set `links.style` in the wiki configuration to match where you read the pages.

| Style | Destination |
| --- | --- |
| `none` | Backtick citations as plain code, the default for existing configs. |
| `relative` | Source files relative to each wiki page, with line anchors. |
| `github` | A repository `blob` URL pinned to the source head recorded for that page. |
| `obsidian` | Source wikilinks for a vault rooted at the repository. Citation labels carry the line range. |

For GitHub links, set `links.repo_url` to the repository's HTTP(S) web URL and
generate from a checkout with a recorded Git commit.

```yaml
links:
  style: github
  repo_url: https://github.com/owner/repo
```

All styles preserve the citation text checked by `verify --strict`. The
Obsidian style also uses wikilinks between generated pages. After changing
`links.style` or the active GitHub repository URL, `update --plan` reports
`links_style_changed`. A link-only update reuses existing harness prose, and
pages outside an update keep their existing GitHub pins.

## Dependency diagrams

AgentWiki writes a repository import graph to `wiki/diagrams/imports.mmd` and
one Mermaid neighborhood to `wiki/diagrams/modules/<slug>.mmd` per module.
The index embeds the repository graph. Modules with an internal import edge
embed their own one-hop graph. External imports appear in the Markdown tables.

The default limit is 30 nodes per diagram. A large repository graph groups
modules by top-level directory, then keeps the most connected directories and
groups the rest under `other` if needed. A large module neighborhood keeps its
dependencies before its dependents and groups omitted neighbors. The Mermaid
text records each reduction.

```yaml
diagrams:
  enabled: false
  max_nodes: 30
```

Run `agentwiki update` after changing these settings. Disabling diagrams
removes the generated embeds and their previously managed text files. A
handwritten file at a generated path is reported as a conflict and preserved.
`update --plan --json` lists affected `.mmd` paths under `diagrams`. Strict
verification checks each sidecar and embed against the persisted import graph.
Updating Mermaid source uses the index only.

To embed images, install a Mermaid renderer separately and configure its
command template. The executable must resolve outside the checkout.

```yaml
diagrams:
  renderer: "mmdc -i {input} -o {output} -b transparent"
  format: svg
```

Set the exact template in your own environment to authorize it for both
`generate` and `update`. For a single run, pass that same quoted template
with `--allow-renderer`. AgentWiki requires approval before running a
renderer because a checkout can supply its own configuration.

```sh
export AGENTWIKI_ALLOWED_RENDERER='mmdc -i {input} -o {output} -b transparent'
```

AgentWiki passes arguments directly to the renderer and substitutes temporary
paths for `{input}` and `{output}`. Choose `svg` (the default) or `png`.
Pages display the image above a collapsed Mermaid block. An image is reused
when the Mermaid source, template, output format, and cached bytes still match.
Strict verification checks that local image references resolve within the wiki.

Use `generate --no-render` to write fenced Mermaid for one run and retain
current cached images for later use. A renderer failure leaves the previous
wiki and index in place.

## Configuration

Initialization creates `.agentwiki/config.yaml`:

```yaml
wiki_dir: ".agentwiki"
harness: "none"
harness_timeout: "5m0s"
harness_concurrency: 1
architecture_strategy: "single"
no_agent_files: false
max_file_bytes: 500000
include:
  - "**/*"
exclude:
  - ".git/**"
  - ".agentwiki/**"
  - ".personalwiki/**"
modules:
  min_symbols: 5
  max_depth: 3
  max_pages: 40
  include_unexported: false
  max_prompt_bytes: 60000
links:
  style: "none"
  repo_url: ""
diagrams:
  enabled: true
  max_nodes: 30
  renderer: ""
  format: "svg"
```

The `modules` block controls which directories get their own page:
`min_symbols` is the per-directory symbol floor, `max_depth` the directory
depth ceiling below the repo root, `max_pages` the cap on generated module
pages, and `include_unexported` whether unexported symbols appear in a
collapsed block. A config file written before these keys existed keeps working
and uses the defaults above. Numeric keys must be greater than zero when
present. `max_prompt_bytes` limits each module request in bytes. Over-budget
prompts prefer exported symbols and trim evidence in a stable order. Run audits
record prompt truncation and discarded module prose. `harness_concurrency`
controls how many module requests can overlap after the architecture request.

Use `--wiki-dir` during initialization to select another project-relative
artifact directory:

```sh
agentwiki init --wiki-dir .project-wiki --harness none
```

AgentWiki records the custom location so later commands can find it.

When a model is configured, AgentWiki adds a `model` field:

```yaml
model: "gpt-5.6-terra"
```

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
- Symbol extraction is currently focused on Go, TypeScript, and JavaScript.
- There is no hosted service, web interface, daemon, vector database, direct
  model API integration, or automatic pull-request workflow.

Run `agentwiki --help` to see the command surface supported by the installed
binary.
