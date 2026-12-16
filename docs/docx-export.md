# Word export for project reviews

The Word exporter takes approved project Markdown and diagram assets from a
documentation-only checkout. Pandoc is optional and needed only for Word
export. The exporter has been tested with Pandoc 3.14. A local Pandoc
installation is sufficient. The workflow uses no source checkouts, renderer,
model, credentials, or upload.

## Prepare the reviewed files

Start `review.md` with a single level-one project title. Use level-two headings
for major sections and add a revision appendix with links to the reviewed
revisions. Use ordinary Markdown tables, lists, and citations. Word retains
HTTP and HTTPS revision links and document anchors. Project-relative citation
links retain their displayed text so they can be read from the standalone
Word document.

Under the project directory, include these files.

| Diagram | Source | Rendered image | Approval |
| --- | --- | --- | --- |
| Data flow | `diagrams/data-flow.mmd` | `diagrams/data-flow.png` | `diagrams/data-flow.json` |
| Infrastructure, when reviewed | `diagrams/infrastructure.mmd` | `diagrams/infrastructure.png` | `diagrams/infrastructure.json` |

Each approval records the lowercase SHA-256 of the exact reviewed Mermaid
source and PNG bytes and the caption to print in Word. Use
`shasum -a 256 ./diagrams/data-flow.mmd ./diagrams/data-flow.png` to calculate
the values after reviewing the pair. The synthetic
[data-flow approval](../examples/review-docx/projects/invoice/diagrams/data-flow.json)
shows the JSON fields.

Reference each diagram once in `review.md`, as a standalone Markdown PNG
reference or a fenced `mermaid` block matching the approved source. Omit the
infrastructure files and their reference when infrastructure information is
absent. Keep any open questions in the review. A missing file, changed hash,
unmatched diagram, or unapproved image stops the export before replacing the
output. Keep AgentWiki's generated section markers in the Markdown. Word
export omits the standalone start and end comments for `review`, `data-flow`,
and `infrastructure` while retaining their contents. Other raw HTML and
absolute or escaping local file links are unsupported.

## Export a project review

Pass the documentation worktree root, an output file, and one project ID.
The output path is relative to your current directory.

```sh
agentwiki project export --docs ./project-docs --output ./invoice.docx invoice
```

Use `--reference ./reference.docx` for a local Word reference document.
The reference supplies fonts, styles, margins, and existing headers and
footers. The exporter supplies missing running headers and page numbers.
Templates must be self-contained, including any branding images.

## Export and inspect the example

The [Invoice processing review](../examples/review-docx/projects/invoice/review.md)
includes two synthetic diagrams, a component table, citations, and a revision
appendix. From a fresh AgentWiki clone with Go, Git, and Pandoc on `PATH`, copy
the example into a temporary documentation worktree and export the review.

```sh
review_docs=$(mktemp -d)
cp -R ./examples/review-docx/. "$review_docs/"
git -C "$review_docs" init -q
go run ./cmd/agentwiki project export --docs "$review_docs" \
  --output "$review_docs/invoice.docx" invoice
```

Polydoc Core also uses an installed Pandoc and a Word reference document for
forward conversion. AgentWiki invokes Pandoc directly, which keeps this
workflow within the Go CLI and its optional converter.
[Polydoc Core’s Pandoc contract](https://github.com/agentic-tooling/polydoc-core#pandoc-contract)

The Word file opens with a clickable table of contents. To add page numbers,
choose **References → Update Table → Update entire table** after opening the
file. If Word prompts to refresh fields on open, choose **No** to keep the
cached table and update it manually when needed.

Use the Navigation pane to check the heading hierarchy. Check table wrapping,
readable diagrams and captions, revision links, page numbers, and the revision
appendix before sharing.
