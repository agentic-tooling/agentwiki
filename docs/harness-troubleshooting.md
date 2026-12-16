# Harness Troubleshooting

AgentWiki records harness invocations under the active state directory's
`runs/` directory. Use the troubleshooting script when an architecture page or
module overview fails, needs repair, or behaves differently from an interactive
CLI run. The script is in the AgentWiki source checkout and uses Go to read the
audit records. See [Using AgentWiki](usage.md#generate-an-architecture-page) for
harness configuration.

## Inspect Existing Runs

Run this from the AgentWiki source checkout and pass the root of the repository
whose runs you want to inspect.

```sh
./scripts/harness-troubleshoot.sh inspect --repo /path/to/source-checkout
```

Inspect is read-only and runs offline. It summarizes the start time, harness,
page, purpose, attempt number, exit status, and validation result from each
`result.json`. For sectioned architecture, it also reports the section,
prompt bytes, and duration. It omits raw prompts, stdout, stderr, and model
Markdown. Review page and section names before sharing the summary.

## Live Smoke Test

Live mode creates a temporary fixture repository, runs generation and strict
verification with the selected harness, inspects its audit records, and removes
the fixture.

```sh
./scripts/harness-troubleshoot.sh live --harness codex --yes
```

`--yes` is required because live mode can consume provider usage. The selected
CLI must already be installed and authenticated in the current environment.

Live mode reports the number of architecture invocations on success, or names
the failed step and reports how many invocations were recorded. A generation
timeout is a process failure.

By default the script uses `agentwiki` from `PATH`. Set `AGENTWIKI_BIN` to test
a specific binary.

## Failure Interpretation

- Detection failures mean the selected CLI could not be found or could not pass
  its short availability check.
- A process failure or timeout can occur before Markdown validation. Check the
  process exit and the `validation` field in the summary.
- A failed validation can trigger one repair attempt. If the repair fails for
  a module overview, AgentWiki writes the deterministic placeholder and
  reports discarded prose. If a required architecture section fails,
  sectioned generation stops without publishing a new wiki.
- A strict verification failure can point to invalid citations, wiki links,
  or diagrams. Read the errors from `agentwiki verify --strict` for the paths.

Start with the redacted run summary. For more detail, inspect the raw artifacts
locally. Individual `result.json` files can record truncated module prompts
and discarded overviews. Keep raw artifacts out of shared reports because they
may contain repository-sensitive prompts, model output, or diagnostics.

## State Directories

Fresh projects use `.agentwiki`. Repositories created before the AgentWiki
rename can keep using `.personalwiki` as a legacy state directory. The inspect
command reads legacy `.personalwiki/runs` only when that is the sole active
state. If both `.agentwiki` and `.personalwiki` are active, inspect fails with
an ambiguity error instead of guessing.

Custom wiki locations configured through `.agentwiki/location` or the legacy
`.personalwiki/location` are resolved relative to the repository root. Escaping
locations and symlinked state paths are rejected for safety.
