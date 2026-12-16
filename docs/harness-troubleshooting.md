# Harness Troubleshooting

AgentWiki records harness invocations under the active state directory's
`runs/` directory. Use the troubleshooting script when an architecture page or
module overview fails, needs repair, or behaves differently from an interactive
CLI run. Individual `result.json` files flag truncated module prompts and
discarded overviews.

## Inspect Existing Runs

Inspect is read-only:

```sh
scripts/harness-troubleshoot.sh inspect --repo /path/to/repo
```

The command summarizes recorded harness runs for the active `.agentwiki/runs`
directory. It does not invoke a provider CLI, re-run generation, read raw model
Markdown, or print raw prompts, stdout, or stderr.

The output is redacted for sharing. It keeps the facts needed to diagnose a run:
harness name, prompt kind, requested model, requested timeout, adapter command
shape, exit status, elapsed time, validation result, and artifact paths.

## Live Smoke Test

Live mode creates a temporary repository, initializes AgentWiki, runs one
generation with the selected harness, inspects the resulting audit records, and
then removes the temporary repository:

```sh
AGENTWIKI_BIN=./dist/agentwiki \
  scripts/harness-troubleshoot.sh live --harness codex --yes
```

`--yes` is required because live mode can consume provider usage. The selected
CLI must already be installed and authenticated in the current environment.

Live mode reports whether `architecture.md` completed with one initial
invocation, required an initial plus repair invocation, or failed during init,
generation, or audit inspection. A generation timeout is treated as a process
failure and does not trigger repair.

Set `AGENTWIKI_BIN` when you want to test a specific binary. If it is unset, the
script uses `agentwiki` from `PATH`.

## Failure Interpretation

- Detection failures mean the selected CLI could not be found or could not pass
  its short availability check.
- Initial generation failures mean the first provider invocation failed or
  returned unusable Markdown.
- Repair failures mean the first draft was captured and validated, but the
  second provider invocation did not produce a valid repaired page.
- Strict verification failures mean generated citations did not resolve against
  the persisted index.

Inspect the redacted run summary first. Use raw run artifacts only when you are
working locally and understand that they may contain repository-sensitive
prompts, model output, or diagnostics.

## State Directories

Fresh projects use `.agentwiki`. Repositories created before the AgentWiki
rename can keep using `.personalwiki` as a legacy state directory. The inspect
command reads legacy `.personalwiki/runs` only when that is the sole active
state. If both `.agentwiki` and `.personalwiki` are active, inspect fails with
an ambiguity error instead of guessing.

Custom wiki locations configured through `.agentwiki/location` or the legacy
`.personalwiki/location` are resolved relative to the repository root. Escaping
locations and symlinked state paths are rejected for safety.
