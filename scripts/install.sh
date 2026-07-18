#!/bin/sh
set -eu

repo=${AGENTWIKI_REPO:-agentic-tooling/agentwiki}
version=${AGENTWIKI_VERSION:-}
install_dir=${AGENTWIKI_INSTALL_DIR:-"${HOME:-}/.local/bin"}
base_url=${AGENTWIKI_DOWNLOAD_BASE_URL:-}
print_plan=0

usage() {
  cat <<'USAGE' >&2
usage: install.sh [--version vX.Y.Z] [--install-dir DIR] [--repo OWNER/REPO] [--base-url URL]
USAGE
}

die() {
  printf '%s\n' "$*" >&2
  exit 1
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --version)
      [ "$#" -ge 2 ] || die "--version requires a value"
      version=$2
      shift 2
      ;;
    --install-dir)
      [ "$#" -ge 2 ] || die "--install-dir requires a value"
      install_dir=$2
      shift 2
      ;;
    --repo)
      [ "$#" -ge 2 ] || die "--repo requires a value"
      repo=$2
      shift 2
      ;;
    --base-url)
      [ "$#" -ge 2 ] || die "--base-url requires a value"
      base_url=$2
      shift 2
      ;;
    --print-plan)
      print_plan=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      usage
      die "unknown argument: $1"
      ;;
  esac
done

[ -n "$install_dir" ] || die "install directory is required"

is_digits() {
  case "$1" in
    ''|*[!0-9]*) return 1 ;;
    *) return 0 ;;
  esac
}

validate_component() {
  name=$1
  value=$2
  is_digits "$value" || die "$name version component must be numeric"
  case "$value" in
    0|[1-9]*)
      ;;
    *)
      die "$name version component must not have leading zeroes"
      ;;
  esac
  [ "${#value}" -le 9 ] || die "$name version component exceeds supported maximum 999999999"
  [ "$value" -le 999999999 ] || die "$name version component exceeds supported maximum 999999999"
}

validate_version() {
  value=$1
  case "$value" in
    v*.*.*)
      ;;
    *)
      die "version must match vX.Y.Z"
      ;;
  esac
  rest=${value#v}
  old_ifs=$IFS
  IFS=.
  set -- $rest
  IFS=$old_ifs
  [ "$#" -eq 3 ] || die "version must match vX.Y.Z"
  validate_component major "$1"
  validate_component minor "$2"
  validate_component patch "$3"
}

download_to_stdout() {
  url=$1
  case "$url" in
    file://*)
      [ "${AGENTWIKI_ALLOW_FILE_URL:-}" = "1" ] || die "file URLs are only allowed for local installer tests"
      cat "${url#file://}"
      return
      ;;
    https://*)
      ;;
    *)
      die "download URL must use https"
      ;;
  esac
  if command -v curl >/dev/null 2>&1; then
    if [ -n "${GITHUB_TOKEN:-}" ]; then
      curl -fsSL --proto '=https' --tlsv1.2 -H "Authorization: Bearer $GITHUB_TOKEN" "$url"
    else
      curl -fsSL --proto '=https' --tlsv1.2 "$url"
    fi
  elif command -v wget >/dev/null 2>&1; then
    if [ -n "${GITHUB_TOKEN:-}" ]; then
      wget -qO- --header="Authorization: Bearer $GITHUB_TOKEN" "$url"
    else
      wget -qO- "$url"
    fi
  else
    die "curl or wget is required"
  fi
}

download_file() {
  url=$1
  dest=$2
  case "$url" in
    file://*)
      [ "${AGENTWIKI_ALLOW_FILE_URL:-}" = "1" ] || die "file URLs are only allowed for local installer tests"
      cp "${url#file://}" "$dest"
      return
      ;;
  esac
  download_to_stdout "$url" > "$dest"
}

resolve_latest() {
  if [ -n "${AGENTWIKI_TEST_LATEST_VERSION:-}" ]; then
    printf '%s\n' "$AGENTWIKI_TEST_LATEST_VERSION"
    return
  fi
  latest_json=$(download_to_stdout "https://api.github.com/repos/$repo/releases/latest")
  latest=$(printf '%s\n' "$latest_json" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
  [ -n "$latest" ] || die "could not resolve latest AgentWiki release"
  printf '%s\n' "$latest"
}

detect_platform() {
  uname_s=${AGENTWIKI_TEST_UNAME_S:-$(uname -s)}
  uname_m=${AGENTWIKI_TEST_UNAME_M:-$(uname -m)}
  case "$uname_s" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) die "unsupported operating system: $uname_s" ;;
  esac
  case "$uname_m" in
    x86_64|amd64) arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) die "unsupported architecture: $uname_m" ;;
  esac
  printf '%s-%s\n' "$os" "$arch"
}

sha256_value() {
  path=$1
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$path" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$path" | awk '{print $1}'
  else
    die "sha256sum or shasum is required"
  fi
}

verify_checksum() {
  checksums=$1
  archive=$2
  archive_name=$3
  line=$(awk -v name="$archive_name" '$2 == name { print $1 }' "$checksums")
  [ -n "$line" ] || die "checksum manifest does not contain $archive_name"
  count=$(awk -v name="$archive_name" '$2 == name { count++ } END { print count + 0 }' "$checksums")
  [ "$count" -eq 1 ] || die "checksum manifest contains duplicate entries for $archive_name"
  case "$line" in
    *[!0123456789abcdef]*)
      die "checksum for $archive_name is not lowercase hex"
      ;;
  esac
  [ "${#line}" -eq 64 ] || die "checksum for $archive_name is not a SHA-256 digest"
  actual=$(sha256_value "$archive")
  [ "$actual" = "$line" ] || die "checksum mismatch for $archive_name"
}

verify_tar_contents() {
  archive=$1
  names=$(tar -tzf "$archive" | sort)
  expected=$(printf '%s\n' INSTALL.md LICENSE agentwiki | sort)
  [ "$names" = "$expected" ] || die "archive contains unexpected files"
  printf '%s\n' "$names" | while IFS= read -r name; do
    case "$name" in
      agentwiki|INSTALL.md|LICENSE)
        ;;
      */*|*'\'*|''|.|..)
        die "archive contains unsafe path: $name"
        ;;
      *)
        die "archive contains unexpected file: $name"
        ;;
    esac
  done
  tar -tvzf "$archive" | while IFS= read -r line; do
    type_char=$(printf '%s' "$line" | cut -c 1)
    entry_name=${line##* }
    case "$entry_name" in
      agentwiki|INSTALL.md|LICENSE)
        ;;
      *)
        die "archive contains unexpected file: $entry_name"
        ;;
    esac
    case "$type_char" in
      -)
        ;;
      *)
        die "archive entry $entry_name is not a regular file"
        ;;
    esac
  done
}

if [ -z "$version" ] || [ "$version" = "latest" ]; then
  version=$(resolve_latest)
fi
validate_version "$version"
target=$(detect_platform)
archive_name="agentwiki-$version-$target.tar.gz"

if [ -z "$base_url" ]; then
  base_url="https://github.com/$repo/releases/download/$version"
fi
case "$base_url" in
  */) base_url=${base_url%/} ;;
esac
archive_url="$base_url/$archive_name"
checksums_url="$base_url/SHA256SUMS"

if [ "$print_plan" -eq 1 ]; then
  printf 'version=%s\n' "$version"
  printf 'target=%s\n' "$target"
  printf 'archive=%s\n' "$archive_name"
  printf 'archive_url=%s\n' "$archive_url"
  printf 'checksums_url=%s\n' "$checksums_url"
  printf 'install_dir=%s\n' "$install_dir"
  exit 0
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/agentwiki-install.XXXXXX")
cleanup() {
  rm -rf "$tmp"
}
trap cleanup EXIT HUP INT TERM

archive_path="$tmp/$archive_name"
checksums_path="$tmp/SHA256SUMS"
extract_dir="$tmp/extract"
mkdir -p "$extract_dir"

download_file "$archive_url" "$archive_path"
download_file "$checksums_url" "$checksums_path"
verify_checksum "$checksums_path" "$archive_path" "$archive_name"
verify_tar_contents "$archive_path"
tar -xzf "$archive_path" -C "$extract_dir"
[ -f "$extract_dir/agentwiki" ] || die "archive did not extract agentwiki"
[ ! -L "$extract_dir/agentwiki" ] || die "archive extracted agentwiki as a symlink"
mkdir -p "$install_dir"
cp "$extract_dir/agentwiki" "$install_dir/agentwiki"
chmod 755 "$install_dir/agentwiki"
printf 'installed %s to %s\n' "$version" "$install_dir/agentwiki"
