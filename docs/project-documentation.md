# Shared Project Documentation

Keep reviewed project documentation in a dedicated Git repository. Reviewers can
open the catalog in GitHub or clone it and read the Markdown with any editor.
Maintainers who want to set up the catalog or scaffold a project need Git and
an AgentWiki build that lists `project` in its help. See the installation guide
for build instructions. [Install AgentWiki](usage.md#install-from-source)

## Set up the documentation repository

Run these commands in a dedicated directory alongside your source checkouts.

```sh
mkdir project-docs
cd project-docs
git init
agentwiki project init
agentwiki project add invoicing
agentwiki project add statements
agentwiki project show invoicing
```

From another directory, pass `--docs /path/to/project-docs` after `init`, `add`,
or `show`. `--docs` must point to the Git worktree root. Use lowercase letters,
digits, and single hyphens between groups for project IDs, such as `billing-api`.

`init` sets up the root `README.md` catalog and ignore rules. `add` creates a
new project and inserts a link into the catalog's marked section. Run `add`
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

Edit each `project.yaml` to assign a stable ID to every relevant source
repository. Use approved HTTPS links ending in the full Git commit SHA.
The same source repository can appear in more than one project.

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

Maintainers can keep their checkout mappings in the ignored, per-project
bindings file. Resolve relative paths from the directory containing
`bindings.yaml`. For example, `.agentwiki-local/invoicing/bindings.yaml` can
point to a `ledger` checkout beside `project-docs`.

```yaml
repositories:
  ledger: ../../../ledger
  api: ../../../invoicing-api
```

The `statements` project can also bind `ledger` to `../../../ledger` without
needing the `api` checkout. `project show` reads the selected approved review
without consulting either project's bindings.

## Collect and verify evidence

Bind each repository ID in the selected project to a distinct existing worktree.
Each worktree must be clean and already at the pinned commit from `project.yaml`.
The same worktree can serve multiple projects.

Use inline code spans in `review.md` for repository-qualified citations, such
as `api:submit.go:18-26` or `ledger:README.md`. A single line can use
`api:submit.go:18`. Add other approved citations for future drafts to the
`evidence` list in `project.yaml`. Each `connections` entry must name known
repository or resource endpoints and cite the evidence for that transfer.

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
  - "owner:Deployment"
```

For an owner citation, add a unique heading in `context.md`, exactly one
`Owner:` line identifying the maintainer or team, and a separate approved
statement. Cite the heading as inline code, for example `owner:Deployment`.

```markdown
## Deployment

Owner: Release team

The invoicing service follows the team's weekly release schedule.
```

From the central documentation root, collect into a fresh ignored draft. To use
existing checkouts without initializing, configuring, or scanning them separately,
pass `--from-checkouts`. The in-memory scan uses AgentWiki defaults and reads the
bound worktrees without writing AgentWiki state or refreshing their Git indexes.
No new clones are needed. Use the printed run ID for draft verification.

```sh
agentwiki project collect --from-checkouts invoicing
agentwiki project verify --draft RUN_ID --live invoicing
```

The snapshot records this mode so live verification repeats the in-memory scan.
An existing `.agentwiki` setup in a source checkout can still be used for its
single-repository workflow. Keep its local files ignored in Git.

Bind only trusted repositories. Git status can run configured clean filters,
and index flags such as `assume-unchanged` and `skip-worktree` can hide edits to
uncited files. Collection disables optional locks and fsmonitor. It relies on
your trust in the checkout's Git configuration and checks cited files separately
against their pinned Git blobs.

To use source-side indexes with their existing configurations, run
`agentwiki scan` in each source checkout first and collect with the default mode.

```sh
agentwiki project collect projects/invoicing/project.yaml
agentwiki project verify --draft RUN_ID --live invoicing
```

The default mode runs the source freshness checks used by `update --plan`.
In both modes, cited files must match the raw bytes in their pinned Git blobs.
If a Git filter or line-ending conversion changes those bytes, use a worktree
that preserves the pinned bytes. Refresh any persisted index after changing
the worktree. Collection leaves
source files, source indexes, and approved project files untouched. The snapshot
records repository IDs, commits, index hashes, selected file hashes and line
ranges, eligible symbol names, and hashes of cited owner statements. It omits
checkout locations, private remotes, raw indexes, raw source, and raw logs.

After reviewing the draft and the cited claims, copy its `evidence.yaml` to
`projects/invoicing/evidence.yaml` alongside the approved review. A docs-only
clone can then run the first command below. Maintainers can run the second
command to check live drift. Add `--json` for structured diagnostics.

```sh
agentwiki project verify invoicing
agentwiki project verify --live invoicing
```

Without `--live`, the command checks the snapshot's integrity and its citations
against the recorded evidence. It leaves live source drift unchecked. A live
check reports inaccessible, dirty, or stale checkouts as unverified and returns
a nonzero exit code. The snapshot checksum detects changes to the recorded
data. The documentation repository's usual Git review establishes which
snapshot is approved. A valid citation establishes a location and its recorded
revision. Have a maintainer review whether that evidence supports the claim.

## Draft a review

Generate an offline outline from the approved evidence snapshot, or pass the
run ID printed by `collect` to work from a staged snapshot. Generation needs
only the documentation workspace and works without source checkouts.

```sh
agentwiki project generate invoicing
agentwiki project generate --draft COLLECTION_RUN invoicing
```

The outline uses attributed owner statements, declared component roles, and
approved connections. It includes a numbered walkthrough, a revision appendix,
and open questions for missing purpose, data, or deployment details.
Each component role links to its definition in `project.yaml`. The walkthrough
uses the source ranges or owner statements selected for each connection.

To draft prose with an installed harness, preview the exact prompt first. The
preview makes no harness request. Select `claude`, `codex`, or `opencode`
explicitly and use the same budget and input run for generation. Run a harness
only in an environment approved for these inputs.

```sh
agentwiki project generate --draft COLLECTION_RUN --harness codex --preview invoicing
agentwiki project generate --draft COLLECTION_RUN --harness codex invoicing
```

The prompt contains approved owner statements, project relationships, and
selected index locations and symbol names. It excludes checkout bindings,
private revision URLs, source files, and raw indexes. It is limited to 24 KiB
by default. Use `--max-prompt-bytes` to lower the budget and check the omission
count in the preview. Use `--model` and `--timeout` for the selected harness.
Generation rejects uncited paragraphs and out-of-packet citations. Deployment
claims require a cited owner statement about deployment, releases, or infrastructure.

Generation prints the path of a fresh ignored `review.md` draft with its matching
`evidence.yaml`. The private `generation.json` records the generator, model
when available, and input hashes. The draft reuses the project title and
replaces only the content between `<!-- agentwiki:review:start -->` and
`<!-- agentwiki:review:end -->`. Keep human-authored text and diagram sections
outside those markers. The first run appends the proposed prose to an existing
unmarked review and preserves the original wording.

```sh
agentwiki project verify --draft REVIEW_RUN invoicing
git diff --no-index projects/invoicing/review.md .agentwiki-local/invoicing/drafts/REVIEW_RUN/review.md
```

## Draft a data-flow diagram

Use the selected project's approved connections to stage a data-flow diagram
and an accessible evidence table. Use `--draft` to continue from a collection
or review run. Each arrow comes from a connection with recorded evidence.
The table names the participants, transfer, data categories, trust boundaries,
and evidence, including attribution for owner statements.

Add optional `label` and `boundary` fields to a repository entry. A resource
can specify `kind` (`actor`, `service`, `store`, or `queue`) and `boundary`.
Boundary IDs refer to entries under `trust_boundaries`. Use `data_categories`
on a connection to describe what moves and `data_flow_unknowns` for gaps to
review. An unspecified boundary or data category stays unspecified. Collect
fresh evidence after editing the project manifest.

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
    action: Publishes an invoice ID
    data_categories: [Invoice identifier]
    evidence: ["api:submit.go:18-26"]
data_flow_unknowns:
  - Which retention policy applies to queued invoices?
```

```sh
agentwiki project data-flow invoicing
agentwiki project data-flow --draft REVIEW_RUN invoicing
```

Both commands create a new ignored draft. The review contains a GitHub Mermaid
block matching `diagrams/data-flow.mmd` and a readable Markdown table. Keep
handwritten review and infrastructure sections outside the data-flow markers
so regenerating the diagram preserves them.

For Word export, review the diagram with a locally rendered PNG and its checksum
record. Install Mermaid CLI separately, for example with
`pnpm add --global @mermaid-js/mermaid-cli`. AgentWiki uses an installed
renderer only when you pass `--renderer` and never installs one. Use
`--puppeteer-config FILE` to select an existing local Chromium configuration.

```sh
agentwiki project data-flow --draft REVIEW_RUN --renderer mmdc invoicing
```

A successful render stages `diagrams/data-flow.png` and `diagrams/data-flow.json`
alongside the Mermaid source. The JSON records hashes of both files and the
Word caption. Review and promote the three files together with the new review
section and its matching evidence snapshot. A requested renderer failure
returns a nonzero exit status and prints the Mermaid and table draft path.
The new draft contains no data-flow PNG or checksum record in that case.

## Add reviewed infrastructure

An infrastructure owner can contribute a diagram from a documentation-only
clone. Choose aliases and relationships approved for the intended audience.
Keep cloud inventory, provider identifiers, hostnames, network addresses, and
credentials outside the shareable input. AgentWiki accepts the documented YAML
fields below. Keep any raw notes in separate files that the command does not
read. The input needs no cloud credentials or live production connection.

Keep the reviewed input at `projects/<id>/infrastructure.yaml`. To prepare a
proposed update before publishing it, use the same schema in the ignored
`.agentwiki-local/<id>/infrastructure.yaml` and pass `--local`.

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
When you pass `--draft`, the previous draft's approved application diagram
files travel with the review. The `review_by` date uses UTC. Missing, expired,
future-dated, or revision-stale input produces an explicit open question and
omits the optional diagram. When promoting such a draft, retire any existing
infrastructure source, image, and checksum record in the same documentation PR
so Word export can omit the diagram.

For fresh reviewed input, the draft contains the shareable `infrastructure.yaml`
and `diagrams/infrastructure.mmd`, which matches the Mermaid block in the
review. Add `--renderer mmdc` to use an installed local renderer. Its PNG and
`diagrams/infrastructure.json` use the same checksum contract as the data-flow
diagram. A requested renderer failure returns nonzero and leaves the Mermaid
draft available. Review and promote the attestation, review section, and the
diagram assets together through the documentation repository's usual review.

## Review and share changes

Save each draft in a fresh directory under `.agentwiki-local/<id>/drafts/`.
After reviewing a draft, copy approved changes into `review.md` and the
corresponding assets into `diagrams/`, preserving maintainer edits. Inspect the
documentation diff, commit the approved files on a branch, and submit a normal
pull request. AgentWiki's project commands perform local file operations. Your
team handles commits, pushes, and review through its usual Git workflow.

On another machine, clone the documentation repository and follow the links
in its `README.md`. The review, context, and diagram assets travel with the
clone. Source checkouts and AgentWiki are optional for reading or proposing a
documentation-only correction.
