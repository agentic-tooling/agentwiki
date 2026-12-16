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
| `projects/<id>/diagrams/` | Approved diagram sources and rendered assets |
| `.agentwiki-local/<id>/bindings.yaml` | Ignored mapping from source repository IDs to local checkouts |
| `.agentwiki-local/<id>/drafts/<run-id>/` | Ignored drafts and private run notes |

## Describe the source repositories

Edit each `project.yaml` to assign a stable ID to every relevant source
repository. Use approved links that identify a specific reviewed revision.
The same source repository can appear in more than one project.

```yaml
version: 1
project: Invoicing
repositories:
  - id: ledger
    revision_url: https://example.invalid/ledger/tree/REVIEWED_REVISION
    role: Records invoice totals
  - id: api
    revision_url: https://example.invalid/invoicing-api/tree/REVIEWED_REVISION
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
needing the `api` checkout. Keep source indexes and generated single-repository
wikis in the source checkouts' `.agentwiki` directories. `project show`
reads the selected approved review without consulting either project's bindings.

## Review and share changes

Write attributed operational facts under named headings in `context.md`.
In the review, refer to the relevant heading for a maintainer statement or
cite a source using its repository ID and path, such as `api:submit.go:18-26`.
If you include a portable evidence snapshot, keep it beside the review and
limit it to approved repository IDs, revisions, hashes, and citation locations.
Keep local paths, raw indexes, raw logs, and prompts in the ignored local area
or in the source checkouts.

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
