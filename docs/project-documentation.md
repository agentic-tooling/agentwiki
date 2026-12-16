# Shared Project Documentation

Keep a team's project reviews in a dedicated Git repository. Each project
can span several source repositories. Reviewers can browse the catalog on
GitHub or GitLab, or clone just the documentation and read it in any editor.

To maintain the catalog, [install AgentWiki](releases.md#install-verified-downloads)
and Git. The examples below use AgentWiki 0.10.0. Only evidence collection
and live verification need the source checkouts. The default outline and
Mermaid diagrams run locally. You can add a coding agent for prose, a
renderer for images, and Pandoc for Word export.

## Set up the documentation repository

For an existing catalog, clone it and work from the clone's root. Keep the
documentation checkout separate from the sources. Neither the documentation
tree nor a source tree can contain the other. For a new catalog, start in a
parent directory outside the source repositories.

```sh
mkdir project-docs
cd project-docs
git init
agentwiki project init
agentwiki project add invoicing
agentwiki project add statements
```

The remaining commands assume you are at the documentation repository root.
To run a project command from elsewhere, put `--docs /path/to/project-docs`
before the project ID. `--docs` points to the Git worktree root. Use lowercase
letters, digits, and single hyphens between groups for project IDs, such as
`billing-api`.

`init` sets up the root `README.md` catalog and ignore rules. Keep your own
ignore patterns above the AgentWiki block so running `init` again leaves
that block in place. `add` creates a new project and inserts a link into the
catalog's marked section. Run `add`
only for a new ID. Edit an existing project's files directly. You can edit
catalog prose and link labels. Keep the two catalog markers and ensure that
each link resolves to the corresponding project review.

| Path | Contents |
| --- | --- |
| `README.md` | Catalog linking to each project review |
| `projects/<id>/project.yaml` | Project name, source repository IDs, roles, and reviewed revision links |
| `projects/<id>/review.md` | Approved project narrative and evidence references |
| `projects/<id>/context.md` | Maintainer-owned facts about business purpose, deployment, and data storage |
| `projects/<id>/evidence.yaml` | Approved snapshot of the selected citation evidence |
| `projects/<id>/diagrams/` | Approved diagram sources and rendered assets |
| `.agentwiki-local/<id>/bindings.yaml` | Ignored mapping from source repository IDs to local checkouts |
| `.agentwiki-local/<id>/drafts/<run-id>/` | Ignored drafts and private run notes |

## Describe the source repositories

Edit `projects/invoicing/project.yaml` to assign a stable ID to each source
repository. Choose the commit you want to document and use an approved HTTPS
revision link ending in that full commit SHA. Replace the fictional URLs and
SHAs below with your own approved links. The same repository can appear in more
than one project.

```yaml
version: 1
project: Invoicing
repositories:
  - id: ledger
    revision_url: https://example.invalid/ledger/tree/0123456789abcdef0123456789abcdef01234567
    role: Records invoice totals
  - id: api
    revision_url: https://example.invalid/invoicing-api/tree/89abcdef0123456789abcdef0123456789abcdef
    role: Accepts invoice submissions
```

Create the per-project bindings directory from the documentation root.

```sh
mkdir -p .agentwiki-local/invoicing
```

Save the mapping as `.agentwiki-local/invoicing/bindings.yaml`. Collection uses
this explicit mapping to locate each source checkout. Use paths relative to
`bindings.yaml` or absolute paths. Here `ledger` is a sibling of `project-docs`
and `api` is elsewhere. Substitute your actual checkout paths locally.

```yaml
repositories:
  ledger: ../../../ledger
  api: /path/to/services/invoicing-api
```

Keep bindings local. Each maintainer can point the same repository IDs at
their own checkouts. The `statements` project can bind `ledger` again in
`.agentwiki-local/statements/bindings.yaml` and list only `ledger` in its
manifest.

## Collect and verify evidence

Bind each repository ID in the selected project to a distinct existing worktree.
Each worktree must be clean and already at the pinned commit from `project.yaml`.
The same worktree can serve multiple projects.

Choose the claims and source locations you want the review to cover. Use
inline code spans in `review.md` for repository-qualified citations, such as
`api:submit.go:18-26` or `ledger:README.md`. A single line can use
`api:submit.go:18`. List citations for future drafts in `project.yaml` under
`evidence`. To generate a data-flow diagram, declare the transfers under
`connections`. Each transfer needs known repository or resource endpoints and
a supporting citation. Add the following top-level fields to the manifest and
substitute paths and ranges that exist at your pinned revisions.

```yaml
resources:
  - id: queue
    label: Invoice queue
connections:
  - from: api
    to: queue
    action: Publishes the approved invoice ID
    evidence: ["api:submit.go:18-26"]
evidence:
  - "ledger:README.md"
```

For facts supplied by a maintainer, add a unique heading in `context.md`,
exactly one `Owner:` line identifying the maintainer or team, and a separate
approved statement. Reference the heading in the manifest's `evidence` list
or as an inline code citation in `review.md`, for example `owner:Deployment`.
Keep uncertain details as open questions for the relevant owner.

```markdown
## Deployment

Owner: Release team

The invoicing service follows the team's weekly release schedule.
```

From the documentation root, collect evidence from the existing checkouts
with `--from-checkouts`. The in-memory scan uses AgentWiki defaults and reads
the bound worktrees without writing source-side `.agentwiki` state or refreshing
their Git indexes. The command prints a path like
`.agentwiki-local/invoicing/drafts/run-abc123/evidence.yaml`. Use the directory
name beginning with `run-` as the run ID. Replace `COLLECTION_RUN` below with
that name.

```sh
agentwiki project collect --from-checkouts invoicing
agentwiki project verify --draft COLLECTION_RUN --live invoicing
```

The snapshot records the collection mode so live verification repeats the
in-memory scan automatically. Bind only trusted checkouts. Git status can run
configured clean filters. Index flags such as `assume-unchanged` and
`skip-worktree` can hide edits to uncited files. AgentWiki checks cited files
separately against the pinned Git blobs.

If your source checkouts already have AgentWiki initialized and you want to use
their existing index configurations, run `agentwiki scan` in each source
checkout. Then return to the documentation root and collect without
`--from-checkouts`.

```sh
agentwiki project collect invoicing
agentwiki project verify --draft COLLECTION_RUN --live invoicing
```

The default mode runs the source freshness checks used by `update --plan`.
In both modes, cited files must match the raw bytes in their pinned Git blobs.
If a Git filter or line-ending conversion changes those bytes, use a worktree
that preserves the pinned bytes. Refresh any persisted index after changing
the worktree. A live check returns a nonzero exit status for inaccessible,
dirty, or stale checkouts. Add `--json` for structured diagnostics.

The portable snapshot records repository IDs, commits, index hashes, selected
source paths, file hashes and line ranges, eligible symbol names, and hashes
of cited owner statements. Checkout locations, Git remotes, raw indexes,
source contents, and logs stay out of it. Review the snapshot and the human
inputs for what can be shared with the catalog's audience.

## Draft a review

Generate an offline outline from the staged snapshot. Use the collection run
ID from the preceding step. After publication, you can omit `--draft` to draft
from the approved snapshot. Generation needs only the documentation workspace.

```sh
agentwiki project generate --draft COLLECTION_RUN invoicing
```

The outline uses attributed owner statements, declared component roles, and
approved connections. It includes a numbered walkthrough, a revision appendix,
and open questions for missing purpose, data, or deployment details.
Each component role links to its definition in `project.yaml`. The walkthrough
uses the source ranges or owner statements selected for each connection.

For AI-drafted prose, install and authenticate a supported harness separately.
Choose `claude`, `codex`, or `opencode` explicitly. Preview the exact prompt
locally before invoking the harness. Use the same draft and prompt budget for
generation and check that your harness and provider are approved for the inputs.

```sh
agentwiki project generate --draft COLLECTION_RUN --harness codex --preview invoicing
agentwiki project generate --draft COLLECTION_RUN --harness codex invoicing
```

The prompt can include selected owner statements, project relationships,
repository-relative source locations, and symbol names. Checkout bindings,
revision URLs, source contents, and raw indexes stay out of it. The default
prompt limit is 24 KiB. Use `--max-prompt-bytes` to set a budget from 2,048 to
24,576 bytes and check the omission count in the preview. `--model` and
`--timeout` are optional. The harness must cite each factual paragraph using
references in the prompt. Its deployment and release section requires relevant
owner citations. Confirm that the cited evidence supports each claim during
review.

Generation prints a new `review.md` path alongside the matching
`evidence.yaml`. Take its parent directory's name as `REVIEW_RUN`. Keep
human-authored text and diagram sections outside AgentWiki's review section
markers to preserve those edits on regeneration. For an existing review with
no markers, the proposed prose is appended to the existing text. The draft's
private `generation.json` records the generator, model when available, and
input hashes.

```sh
agentwiki project verify --draft REVIEW_RUN invoicing
git diff --no-index projects/invoicing/review.md \
  .agentwiki-local/invoicing/drafts/REVIEW_RUN/review.md
```

## Draft a data-flow diagram

Use the selected project's declared connections to draft a data-flow diagram
and a Markdown evidence table. Each arrow comes from a connection with
recorded evidence. The table names the participants, transfer, data categories,
trust boundaries, and evidence, including attribution for owner statements.

Add optional `label` and `boundary` fields to a repository entry. A resource
can specify `kind` (`actor`, `service`, `store`, or `queue`) and `boundary`.
Boundary IDs refer to entries under `trust_boundaries`. Use `data_categories`
on a connection to describe what moves and `data_flow_unknowns` for gaps to
review. An unspecified boundary or data category stays unspecified.

In the invoicing example, replace the existing `resources` and `connections`
lists with the expanded versions below. Add `trust_boundaries` and
`data_flow_unknowns` at the top level. Keep the repositories and evidence.

```yaml
trust_boundaries:
  - id: platform
    label: Application platform
resources:
  - id: queue
    label: Invoice queue
    kind: queue
    boundary: platform
connections:
  - from: api
    to: queue
    action: Publishes the approved invoice ID
    data_categories: [Invoice identifier]
    evidence: ["api:submit.go:18-26"]
data_flow_unknowns:
  - Which retention policy applies to queued invoices?
```

If you edited the manifest, collect evidence and generate a new review
before running this command. Use the new review run ID.

```sh
agentwiki project data-flow --draft REVIEW_RUN invoicing
```

The generated review contains a GitHub Mermaid block matching
`diagrams/data-flow.mmd` and a Markdown table. Use the new run ID as
`DATA_FLOW_RUN` for the infrastructure step or for promotion. You can pass an
earlier collection run to diagram a hand-written review or omit `--draft` to
use the approved review and snapshot. Keep handwritten text outside the
data-flow section markers.

If you intend to export to Word, stage a PNG and its checksum record with the
Mermaid source. Install Mermaid CLI separately, then use `--renderer` to select
the local executable. Use `--puppeteer-config FILE` if the renderer needs a
local Chromium configuration.

```sh
agentwiki project data-flow --draft REVIEW_RUN --renderer mmdc invoicing
```

A successful render stages `diagrams/data-flow.png` and `diagrams/data-flow.json`
alongside the Mermaid source. The JSON records hashes of the source and PNG and
the Word caption. Use the rendered draft's new run ID for subsequent steps. A
renderer failure returns a nonzero exit status and prints the path of the
Mermaid and table draft. Resolve the render error before promoting Word assets.

## Add reviewed infrastructure

An infrastructure owner can contribute a diagram from a documentation-only
clone. Choose aliases and relationships approved for the intended audience.
Keep cloud inventory, provider identifiers, hostnames, network addresses, and
credentials outside the shareable input. AgentWiki accepts the documented YAML
fields below. Keep any raw notes in separate files that the command does not
read. The input needs no cloud credentials or live production connection.

Keep the reviewed input at `projects/<id>/infrastructure.yaml`. To stage a
proposal before publishing it, use the same schema in the ignored
`.agentwiki-local/<id>/infrastructure.yaml` and pass `--local`. Use the dates the
owner reviewed the information and agreed to review it again in your own input.

```yaml
version: 1
owner: Platform operations
reviewed_on: "2026-12-01"
review_by: "2026-12-31"
scope: Invoice service environments
revisions:
  api: "89abcdef0123456789abcdef0123456789abcdef"
environments:
  - id: staging
    label: Staging
    nodes:
      - {id: api, kind: deployment, label: Invoice API}
      - {id: runtime, kind: compute, label: Application runtime}
    associations:
      - from: api
        to: runtime
        relation: Runs on
        evidence: ["attestation:runtime"]
    statements:
      - id: runtime
        text: Staging runs the API on dedicated test compute.
    unknowns:
      - Does staging use the same retention policy as production?
```

Include a revision for every repository cited by an association. Use the
same full commit hashes recorded in the project's evidence snapshot.
Supported node kinds are `deployment`, `compute`, `network`, `storage`, and
`managed-service`. Declare nodes and statements separately for each
environment. An association can cite an `attestation:<id>` from its own
environment or a repository-qualified source citation already in the project
snapshot. The evidence table attributes owner statements and keeps source
citations attached to each association.

```sh
agentwiki project infrastructure --draft DATA_FLOW_RUN invoicing
agentwiki project infrastructure --draft DATA_FLOW_RUN --local invoicing
```

Each run stages a new review and replaces only its infrastructure section.
When you pass `--draft`, the selected draft's data-flow diagram files travel
with the review. Use the new run ID for promotion. The date checks use UTC.
Missing, expired, future-dated, or revision-stale input produces an open
question and omits the optional diagram. When promoting that review, retire any
existing infrastructure source, image, and checksum record together so Word
export can omit the diagram.

For fresh reviewed input, the draft contains the shareable `infrastructure.yaml`
and `diagrams/infrastructure.mmd`, which matches the Mermaid block in the
review. Add `--renderer mmdc` to use an installed local renderer. Its PNG and
`diagrams/infrastructure.json` use the same checksum contract as the data-flow
diagram. A requested renderer failure returns nonzero and leaves the Mermaid
draft available. Review and promote the attestation, review section, and the
diagram assets together through the documentation repository's usual review.

## Review and share changes

Take `FINAL_RUN` from the last draft you intend to publish. Check the citations
and review diff. A valid citation identifies a recorded source location or
owner statement. Have a maintainer check that it supports the claim and review
the meaning and direction of each diagram arrow. Resolve discrepancies or
record open questions before publishing.

```sh
agentwiki project verify --draft FINAL_RUN --live invoicing
git diff --no-index projects/invoicing/review.md \
  .agentwiki-local/invoicing/drafts/FINAL_RUN/review.md
```

To promote the draft, merge the approved prose into
`projects/invoicing/review.md` or copy the reviewed draft there if it can
replace the entire file. Copy `evidence.yaml` from the same run. If the run
includes diagrams, copy the approved files into `projects/invoicing/diagrams/`
and retire outdated assets. Also copy `infrastructure.yaml` if you approved a
new owner attestation. Keep the Markdown diagram, its source, and any reviewed
PNG and checksum record in sync.

```sh
agentwiki project verify invoicing
agentwiki project show invoicing
```

`verify` checks snapshot integrity, consistency with the manifest and cited
owner statements, and whether citations are covered by recorded evidence.
Add `--live` to check for drift against the bound checkouts. Inspect the diff
and submit the approved artifacts, manifest and context edits through your
usual Git review. Keep `.agentwiki-local/`, including bindings, drafts, and
generation notes, out of the commit.

## Refresh a review

To document new revisions, check out the commits you want to review, update
the pinned URLs in `project.yaml`, and revisit citations and owner statements.
Update approved line references in `review.md` and the manifest if files or
ranges moved. Collect a fresh snapshot after changing the manifest or cited
owner statements. Repeat the draft, diagram, and approval steps using the new
run IDs. Ask the infrastructure owner to review the attestation again if its
pinned revisions or review dates are stale.

## Read or export from a documentation-only clone

Clone the documentation repository and follow its `README.md` catalog links to
read the Markdown. A reader with AgentWiki can also use `project show` or run
`project verify` against the committed evidence without source checkouts. For
a standalone document with embedded diagrams and a table of contents, follow
the [Word export guide](docx-export.md).
