#!/bin/sh
set -eu

usage() {
	cat <<'USAGE'
Usage:
  scripts/harness-troubleshoot.sh inspect [--repo PATH]
  scripts/harness-troubleshoot.sh live --harness claude|codex|opencode --yes

Inspect mode reads existing .agentwiki/runs audit records, or legacy
.personalwiki/runs records when that is the only active state. It does not
print prompts, raw stdout/stderr, model Markdown, or make provider calls.

Live mode is an explicit smoke test. It may consume provider usage. It creates a
temporary Git repository with a tiny non-secret fixture, runs the local
AgentWiki binary end to end, reports whether architecture.md used one initial
invocation or an initial+repair pair, and removes the temporary repository.

Set AGENTWIKI_BIN to choose the binary. Default: agentwiki.
USAGE
}

die() {
	printf '%s\n' "$*" >&2
	exit 1
}

need_cmd() {
	command -v "$1" >/dev/null 2>&1 || die "missing required command: $1"
}

inspect_mode() {
	repo=.
	while [ "$#" -gt 0 ]; do
		case "$1" in
			--repo)
				[ "$#" -ge 2 ] || die "--repo requires a path"
				repo=$2
				shift 2
				;;
			-h|--help)
				usage
				exit 0
				;;
			*)
				die "inspect: unexpected argument: $1"
				;;
		esac
	done
	need_cmd go
	script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
	go run "$script_dir/harness-audit-inspect" --repo "$repo"
}

live_mode() {
	harness=
	yes=
	while [ "$#" -gt 0 ]; do
		case "$1" in
			--harness)
				[ "$#" -ge 2 ] || die "--harness requires claude, codex, or opencode"
				harness=$2
				shift 2
				;;
			--yes)
				yes=1
				shift
				;;
			-h|--help)
				usage
				exit 0
				;;
			*)
				die "live: unexpected argument: $1"
				;;
		esac
	done
	case "$harness" in
		claude|codex|opencode) ;;
		*) die "live: --harness must be claude, codex, or opencode" ;;
	esac
	[ "$yes" = "1" ] || die "live mode may consume provider usage; rerun with --yes to opt in"
	need_cmd git
	need_cmd go
	need_cmd mktemp
	bin=${AGENTWIKI_BIN:-agentwiki}
	bin_path=$(command -v "$bin" 2>/dev/null || true)
	if [ -z "$bin_path" ] && [ -x "$bin" ]; then
		case "$bin" in
			/*) bin_path=$bin ;;
			*) bin_path=$(pwd)/$bin ;;
		esac
	fi
	[ -n "$bin_path" ] || die "AgentWiki binary not found: $bin (set AGENTWIKI_BIN)"

	tmp=$(mktemp -d "${TMPDIR:-/tmp}/agentwiki-harness-smoke.XXXXXX")
	trap 'rm -rf "$tmp"' EXIT HUP INT TERM

	printf '%s\n' "WARNING: live mode may consume provider usage for harness '$harness'." >&2
	status=0
	failed=
	git -C "$tmp" init >/dev/null 2>&1 || { status=$?; failed="git init"; }
	if [ "$status" -eq 0 ]; then
		git -C "$tmp" config user.email agentwiki-smoke@example.invalid || { status=$?; failed="git config user.email"; }
	fi
	if [ "$status" -eq 0 ]; then
		git -C "$tmp" config user.name "AgentWiki Smoke" || { status=$?; failed="git config user.name"; }
	fi
	cat >"$tmp/main.go" <<'EOF'
package main

func main() {}
EOF
	if [ "$status" -eq 0 ]; then
		git -C "$tmp" add main.go || { status=$?; failed="git add"; }
	fi
	if [ "$status" -eq 0 ]; then
		git -C "$tmp" commit -m "fixture" >/dev/null 2>&1 || { status=$?; failed="git commit"; }
	fi
	if [ "$status" -eq 0 ]; then
		(cd "$tmp" && "$bin_path" init --harness "$harness" >/dev/null) || { status=$?; failed="agentwiki init"; }
	fi
	if [ "$status" -eq 0 ]; then
		(cd "$tmp" && "$bin_path" generate >/dev/null) || { status=$?; failed="agentwiki generate"; }
	fi
	if [ "$status" -eq 0 ]; then
		(cd "$tmp" && "$bin_path" verify --strict >/dev/null) || { status=$?; failed="agentwiki verify"; }
	fi

	inspect_output=
	if inspect_output=$(inspect_mode --repo "$tmp" 2>&1); then
		count=$(printf '%s\n' "$inspect_output" | sed '/^$/d' | wc -l | tr -d ' ')
	else
		count=0
		if [ "$status" -eq 0 ]; then
			status=1
			failed="audit inspect"
		fi
	fi
	if [ "$status" -eq 0 ] && [ "$count" = "1" ]; then
		printf '%s\n' "live smoke passed: architecture.md used one initial harness invocation"
	elif [ "$status" -eq 0 ] && [ "$count" = "2" ]; then
		printf '%s\n' "live smoke passed: architecture.md used initial+repair harness invocations"
	elif [ "$status" -eq 0 ]; then
		printf '%s\n' "live smoke passed: architecture.md recorded $count harness invocations"
	else
		printf '%s\n' "live smoke failed during $failed with status $status; recorded $count harness invocations" >&2
	fi
	if [ -n "$inspect_output" ]; then
		printf '%s\n' "$inspect_output"
	fi
	return "$status"
}

case "${1:-}" in
	inspect)
	shift
	inspect_mode "$@"
	;;
	live)
	shift
	live_mode "$@"
	;;
	-h|--help|"")
	usage
	;;
	*)
		die "unknown mode: $1"
		;;
esac
