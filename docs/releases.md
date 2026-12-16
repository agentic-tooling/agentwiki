# AgentWiki Releases

AgentWiki releases are built from strict Git tags named `vX.Y.Z`. There is no
committed `VERSION` file. The first release is `v0.0.1`.

## Install Verified Downloads

Linux and macOS releases include `install.sh`. The installer detects the host
OS and architecture, downloads the matching archive and `SHA256SUMS`, verifies
the archive before extraction, checks that the archive contains only
`agentwiki`, `LICENSE`, and `INSTALL.md`, and installs without `sudo` by
default.

Verify the installer before executing it:

```sh
version=v0.0.1
base_url="https://github.com/agentic-tooling/agentwiki/releases/download/$version"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

curl -fsSL "$base_url/install.sh" -o "$tmp/install.sh"
curl -fsSL "$base_url/SHA256SUMS" -o "$tmp/SHA256SUMS"

count=$(awk '$2 == "install.sh" { count++ } END { print count + 0 }' "$tmp/SHA256SUMS")
expected=$(awk '$2 == "install.sh" { print $1 }' "$tmp/SHA256SUMS")
[ "$count" -eq 1 ]
case "$expected" in
  ""|*[!0123456789abcdef]*) exit 1 ;;
esac
[ "${#expected}" -eq 64 ]

if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum "$tmp/install.sh" | awk '{ print $1 }')
else
  actual=$(shasum -a 256 "$tmp/install.sh" | awk '{ print $1 }')
fi
[ "$expected" = "$actual" ]

sh "$tmp/install.sh" --version "$version"
```

Choose a user-local install directory explicitly:

```sh
sh "$tmp/install.sh" --version "$version" --install-dir "$HOME/.local/bin"
```

The installer independently downloads `SHA256SUMS` again and verifies the
selected native archive before extraction. A shorter `curl ... | sh` style
command is convenient, but it executes the installer before verifying the
installer asset itself.

Windows releases are archive-only. Download
`agentwiki-v0.0.1-windows-amd64.zip`, verify it against `SHA256SUMS`, extract
`agentwiki.exe`, and put it on `PATH`.

Source installs remain supported:

```sh
go install github.com/agentic-tooling/agentwiki/cmd/agentwiki@v0.0.1
```

## Release Assets

Every release has exactly these assets:

- `agentwiki-vX.Y.Z-linux-amd64.tar.gz`
- `agentwiki-vX.Y.Z-linux-arm64.tar.gz`
- `agentwiki-vX.Y.Z-darwin-amd64.tar.gz`
- `agentwiki-vX.Y.Z-darwin-arm64.tar.gz`
- `agentwiki-vX.Y.Z-windows-amd64.zip`
- `install.sh`
- `SHA256SUMS`

The native archives contain exactly the binary, `LICENSE`, and `INSTALL.md`.
The checksum manifest covers all archives plus `install.sh`, with sorted plain
filenames and lowercase SHA-256 hex.

Actions keeps temporary archives and checksums for two days on pull requests
and seven days on release and manual runs. These retention periods apply to
new workflow uploads only. Published GitHub Release assets stay available
after the temporary copies expire.

## Native Build Matrix

AgentWiki uses tree-sitter grammars through CGO, so release binaries are built
on native runners instead of cross-compiled:

| Target | Runner |
| --- | --- |
| linux/amd64 | `ubuntu-24.04` |
| linux/arm64 | `ubuntu-24.04-arm` |
| darwin/amd64 | `macos-15-intel` |
| darwin/arm64 | `macos-15` |
| windows/amd64 | `windows-2025` |

Release binaries are built with `-trimpath` and linker-provided build info:
version, full 40-character revision, and deterministic commit timestamp. The
binary reports those values through `agentwiki version`.

## Automatic Releases

Pushes to `main` run the release workflow. Before any tag or publication is
created, the workflow runs formatting, vet, uncached tests, and build gates.

If no strict release tag exists, the first automatic release bootstraps exactly
`v0.0.1`. This intentionally ignores legacy pre-tag history, which includes old
non-Conventional subjects.

After a release tag exists, the workflow finds the latest strict `vX.Y.Z` tag
and feeds the IDs and subjects of non-merge commits after that tag into the
repository release policy:

- `feat` or any breaking marker: minor
- `fix`, `perf`, `refactor`, `revert`: patch
- `docs`, `test`, `ci`, `build`, `style`, `chore`: no release by themselves

Malformed post-tag Conventional Commit subjects fail closed. If the policy
returns `no release`, the workflow exits successfully without creating a tag,
release, or image.

The automated resolver skips the `.gitignore` change from PR #62 only when both
its full commit ID `2033b274424148d474f4c422e271f57ec189cdc2` and subject
`fixing ignore` match. This recovery leaves the existing history and tags intact
and contributes no release bump. [Issue #63](https://github.com/agentic-tooling/agentwiki/issues/63)

Automatic tags are annotated and pushed only after the workflow rechecks that
the remote tag does not already exist. It never force-pushes.

## Pull Request Checks

The `PR Title` workflow validates both the title and each non-merge commit
subject introduced by the PR. It checks the commits reachable from the PR head
that are absent from the PR base, including for branches from forks. This check
runs before a merge method is chosen so that merge commits and rebases preserve
valid subjects. For a squash merge, use the validated PR title as the final
commit subject.

## Manual Tags And Backfill

Maintainers may create a manual annotated tag, including a manual major release
tag such as `v1.0.0`. Lightweight tags are rejected.

A strict tag push validates the tag, resolves its target commit, uses that
commit timestamp as the build date, and publishes from the exact tag target.

For recovery, run the `Release` workflow manually with an existing strict
annotated tag. Two safe boolean switches independently control missing outputs:

- `publish_github_release`: create the GitHub Release when it does not already
  exist.
- `publish_container`: publish GHCR image tags when they do not already exist.

Both switches default to `false` for manual dispatch. If an enabled output
already exists, the workflow fails clearly and does not overwrite it.

## GitHub Release Publication

The workflow downloads native artifacts, verifies `SHA256SUMS`, asserts the
exact seven-asset set, and creates the GitHub Release in one operation. Existing
releases are never overwritten.

Release titles are `AgentWiki vX.Y.Z`. Release notes are generated by GitHub
for the exact tag.

## Container Images

Release containers are published to:

```text
ghcr.io/agentic-tooling/agentwiki
```

Only immutable tags are published:

- `vX.Y.Z`
- `sha-<full 40-character revision>`

There is no `latest`, branch, `X.Y`, or short-SHA alias. The workflow refuses
to build or push if either immutable tag already exists.

The container build uses the exact resolved source revision and passes the same
`VERSION`, `REVISION`, and `BUILD_DATE` used for native CLI artifacts. OCI
labels include version, revision, created timestamp, source URL, and license.
Provenance and SBOM generation are enabled in the pinned Docker build action.

## Container retention

The GHCR Cleanup workflow runs on Mondays at 06:00 UTC. The scheduled run
keeps the ten newest tagged image digests and their referenced manifests.
It removes older images and orphaned manifests. GitHub Release downloads
and Git tags are independent of this cleanup.

Select **Actions → GHCR Cleanup → Run workflow** on `main` to preview
the plan. A manual run always leaves package versions in place.

Review the ten newest tagged image digests in `ghcr.io/agentic-tooling/agentwiki`.
Each release's version and revision tags share a digest. Compare the planned
retentions with the platform and attestation manifests that those digests
reference. Some of these manifests have no tag. If the preview marks a
referenced manifest for deletion or reports validation errors, disable
the workflow and investigate before the next scheduled run.

## Rollback And Recovery

Releases are immutable. If a release is wrong, do not overwrite its tag,
release assets, or image tags. Create a new corrective release.

If a workflow is interrupted after native artifacts but before publication, use
manual dispatch with only the missing publication switch enabled. If the GitHub
Release exists but the image is missing, enable only `publish_container`; if the
image exists but the release is missing, enable only `publish_github_release`.

## Troubleshooting

- `no release`: only non-release-worthy subjects were found after the latest
  release tag.
- `malformed subject`: correct a PR title or commit subject before merging. If a
  malformed commit already reached `main`, investigate the failed range before
  releasing. Retrying or appending a valid commit still leaves that commit in
  the range.
- `must be an annotated tag`: recreate the tag as an annotated tag.
- `tag not found` during GitHub Release creation: the remote tag is missing;
  publication refuses to recreate it.
- `already exists; refusing to overwrite`: the requested release, tag, or image
  tag is already published. Use recovery switches only for missing outputs.
- `asset set mismatch`: rebuild artifacts; the release expects five archives,
  `install.sh`, and `SHA256SUMS` exactly.
