#!/bin/sh
set -eu

usage() {
	cat <<'USAGE'
Usage:
  scripts/container-smoke.sh [IMAGE]

Runs a deterministic AgentWiki container smoke test against IMAGE.
Default IMAGE: agentwiki:dev
USAGE
}

die() {
	printf '%s\n' "$*" >&2
	exit 1
}

need_cmd() {
	command -v "$1" >/dev/null 2>&1 || die "missing required command: $1"
}

image=${1:-agentwiki:dev}
if [ "$#" -gt 1 ]; then
	usage >&2
	exit 2
fi
case "$image" in
	-h|--help)
		usage
		exit 0
		;;
esac

need_cmd docker
need_cmd git
need_cmd id
need_cmd mktemp

tmp=$(mktemp -d "${TMPDIR:-/tmp}/agentwiki-container-smoke.XXXXXX")
trap 'rm -rf "$tmp"' EXIT HUP INT TERM

repo="$tmp/repo"
neg_repo="$tmp/negative"
mkdir -p "$repo" "$neg_repo"

uid=$(id -u)
gid=$(id -g)

image_user=$(docker image inspect -f '{{.Config.User}}' "$image")
case "$image_user" in
	""|"0"|"0:0"|"root"|"root:root")
		die "image default user must be non-root, got ${image_user:-<empty>}"
		;;
esac

runtime_uid=$(docker run --rm --entrypoint sh "$image" -c 'id -u')
[ "$runtime_uid" != "0" ] || die "container runtime user is root"

init_fixture() {
	fixture=$1
	git -C "$fixture" init >/dev/null 2>&1
	git -C "$fixture" config user.email agentwiki-container@example.invalid
	git -C "$fixture" config user.name "AgentWiki Container Smoke"
	cat >"$fixture/go.mod" <<'EOF'
module example.com/fixture

go 1.27.5
EOF
	mkdir -p "$fixture/cmd/fixture"
	cat >"$fixture/cmd/fixture/main.go" <<'EOF'
package main

import "fmt"

func main() {
	fmt.Println("fixture")
}
EOF
	git -C "$fixture" add go.mod cmd/fixture/main.go
	git -C "$fixture" commit -m "fixture" >/dev/null 2>&1
}

run_agentwiki() {
	docker run --rm \
		--user "$uid:$gid" \
		-e HOME=/tmp \
		-e GIT_CONFIG_COUNT=1 \
		-e GIT_CONFIG_KEY_0=safe.directory \
		-e GIT_CONFIG_VALUE_0=/workspace \
		-v "$repo:/workspace" \
		"$image" "$@"
}

run_agentwiki_negative() {
	docker run --rm \
		--user "$uid:$gid" \
		-e HOME=/tmp \
		-e GIT_CONFIG_COUNT=1 \
		-e GIT_CONFIG_KEY_0=safe.directory \
		-e GIT_CONFIG_VALUE_0=/workspace \
		-v "$neg_repo:/workspace" \
		"$image" "$@"
}

init_fixture "$repo"
run_agentwiki init --harness none >/dev/null
run_agentwiki generate >/dev/null
run_agentwiki update --plan >/dev/null
run_agentwiki verify --strict >/dev/null

[ -s "$repo/.agentwiki/config.yaml" ] || die "missing generated config"
[ -s "$repo/.agentwiki/index/repo.json" ] || die "missing generated repo index"
[ -s "$repo/.agentwiki/index/files.jsonl" ] || die "missing generated files index"
[ -s "$repo/.agentwiki/wiki/quickstart.md" ] || die "missing generated quickstart"
[ -s "$repo/.agentwiki/wiki/source-map.md" ] || die "missing generated source map"

case "$(uname -s)" in
	Linux)
		owner=$(stat -c '%u:%g' "$repo/.agentwiki/wiki/quickstart.md")
		[ "$owner" = "$uid:$gid" ] || die "generated file owner $owner, want $uid:$gid"
		;;
esac

init_fixture "$neg_repo"
run_agentwiki_negative init --harness none >/dev/null
neg_output="$tmp/negative-output.txt"
if run_agentwiki_negative generate --harness codex >"$neg_output" 2>&1; then
	die "generate --harness codex unexpectedly succeeded without bundled codex"
fi
if ! grep -q 'codex not available' "$neg_output"; then
	printf '%s\n' "negative harness output:" >&2
	sed 's/^/  /' "$neg_output" >&2
	die "generate --harness codex did not fail with a clear availability error"
fi
[ ! -e "$neg_repo/.agentwiki/wiki/architecture.md" ] || die "codex failure wrote architecture.md"

printf '%s\n' "container smoke passed for $image"
