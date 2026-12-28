#!/bin/sh
# DiffOtter CLI installer (Linux and macOS).
#
#   curl -fsSL https://raw.githubusercontent.com/Dvorinka/DiffOtter/main/scripts/install-cli.sh | sh
#
# Downloads the matching release binary, verifies it against the release
# SHA256SUMS before extracting anything, and installs `diffotter` into
# $HOME/.local/bin by default. Options:
#   --version vX.Y.Z   install a pinned release instead of the latest
#   --prefix DIR       install into DIR/bin (default: $HOME/.local)
#   --bin-dir DIR      install directly into DIR
#   --dry-run          print the plan without downloading or installing
#   -h, --help         show this help
# Environment overrides:
#   DIFFOTTER_VERSION, DIFFOTTER_PREFIX, DIFFOTTER_OS, DIFFOTTER_ARCH,
#   DIFFOTTER_RELEASE_BASE_URL (default: GitHub releases download URL)
set -eu

REPO="Dvorinka/DiffOtter"
VERSION="${DIFFOTTER_VERSION:-}"
PREFIX="${DIFFOTTER_PREFIX:-$HOME/.local}"
BIN_DIR=""
DRY_RUN=0
RELEASE_BASE="${DIFFOTTER_RELEASE_BASE_URL:-}"

usage() {
  sed -n '2,12p' "$0" | sed 's/^# \{0,1\}//'
  exit 0
}

die() {
  echo "error: $*" >&2
  exit 1
}

need() {
  command -v "$1" >/dev/null 2>&1 || die "required tool '$1' not found - install it and re-run"
}

while [ $# -gt 0 ]; do
  case "$1" in
  --version)
    [ $# -ge 2 ] || die "--version needs a value, e.g. --version v2.3.1"
    VERSION="$2"
    shift
    ;;
  --version=*) VERSION="${1#--version=}" ;;
  --prefix)
    [ $# -ge 2 ] || die "--prefix needs a directory"
    PREFIX="$2"
    shift
    ;;
  --prefix=*) PREFIX="${1#--prefix=}" ;;
  --bin-dir)
    [ $# -ge 2 ] || die "--bin-dir needs a directory"
    BIN_DIR="$2"
    shift
    ;;
  --bin-dir=*) BIN_DIR="${1#--bin-dir=}" ;;
  --dry-run) DRY_RUN=1 ;;
  -h | --help) usage ;;
  *)
    echo "error: unknown argument: $1 (try --help)" >&2
    exit 2
    ;;
  esac
  shift
done

os=$(uname -s)
arch=$(uname -m)
[ -n "${DIFFOTTER_OS:-}" ] && os="$DIFFOTTER_OS"
[ -n "${DIFFOTTER_ARCH:-}" ] && arch="$DIFFOTTER_ARCH"
case "$os" in
Linux) os=linux ;;
Darwin) os=darwin ;;
linux | darwin) ;;
*)
  die "unsupported OS '$os' - this installer supports Linux and macOS releases; on Windows download the .zip archive from the release page"
  ;;
esac
case "$arch" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) die "unsupported architecture '$arch' (amd64/arm64 only)" ;;
esac

need curl
need tar

if [ -z "$VERSION" ]; then
  if [ "$DRY_RUN" = 1 ]; then
    echo "dry-run: no version pinned (set DIFFOTTER_VERSION or --version vX.Y.Z for a URL); skipping latest lookup"
    VERSION="vX.Y.Z"
  else
    loc=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest" 2>/dev/null) ||
      die "could not resolve the latest DiffOtter release - check your network, or pin one: --version v2.3.1"
    VERSION=${loc##*/tag/}
    [ -n "$VERSION" ] && [ "$VERSION" != "$loc" ] || die "could not read version from '$loc'"
  fi
fi
case "$VERSION" in v*) vnum=${VERSION#v} ;; *)
  vnum=$VERSION
  VERSION="v$VERSION"
  ;;
esac
asset="diffotter_${vnum}_${os}_${arch}.tar.gz"
if [ -n "$RELEASE_BASE" ]; then
  url="${RELEASE_BASE%/}/$VERSION/$asset"
  sumurl="${RELEASE_BASE%/}/$VERSION/SHA256SUMS"
else
  url="https://github.com/$REPO/releases/download/$VERSION/$asset"
  sumurl="https://github.com/$REPO/releases/download/$VERSION/SHA256SUMS"
fi
if [ -n "$BIN_DIR" ]; then
  bin_dir="$BIN_DIR"
else
  bin_dir="$PREFIX/bin"
fi
target="$bin_dir/diffotter"

if [ "$DRY_RUN" = 1 ]; then
  echo "dry-run: $url"
  echo "dry-run: checksums $sumurl"
  echo "dry-run: os=$os arch=$arch asset=$asset target=$target"
  exit 0
fi

if command -v sha256sum >/dev/null 2>&1; then
  SHA_TOOL="sha256sum"
elif command -v shasum >/dev/null 2>&1; then
  SHA_TOOL="shasum"
else
  die "required tool sha256sum or shasum not found - cannot verify the release archive"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM
echo "diffotter $VERSION ($os/$arch) -> $url"
curl -fsSL -o "$tmp/$asset" "$url" ||
  die "download failed (this release may not publish a binary for $os/$arch: https://github.com/$REPO/releases/tag/$VERSION)"
curl -fsSL -o "$tmp/SHA256SUMS" "$sumurl" || die "could not download SHA256SUMS for $VERSION"

expected=$(awk -v name="$asset" '
  {
    line = $0
    sub(/^[ \t]+/, "", line)
    digest = substr(line, 1, 64)
    rest = substr(line, 65)
    if (length(digest) == 64 && digest ~ /^[0-9a-fA-F]+$/ && rest ~ /^[ \t]+\*?[^ \t]/) {
      sub(/^[ \t]+\*?/, "", rest)
      if (rest == name) { print tolower(digest); found = 1; exit }
    }
  }
  END { if (!found) exit 3 }
' "$tmp/SHA256SUMS") || die "SHA256SUMS has no entry for $asset"
if [ "$SHA_TOOL" = "sha256sum" ]; then
  actual=$(sha256sum "$tmp/$asset" | awk '{print tolower($1)}')
else
  actual=$(shasum -a 256 "$tmp/$asset" | awk '{print tolower($1)}')
fi
[ "$actual" = "$expected" ] || die "checksum mismatch for $asset (expected $expected, got $actual); nothing installed"
echo "checksum verified for $asset"

tar -tzf "$tmp/$asset" > "$tmp/members" || die "could not list $asset"
while IFS= read -r member; do
  [ -n "$member" ] || continue
  case "$member" in /*) die "unsafe archive member (absolute path): $member" ;; esac
  case "/$member/" in */../*) die "unsafe archive member (parent traversal): $member" ;; esac
done < "$tmp/members"

mkdir -p "$tmp/extract"
tar -xzf "$tmp/$asset" -C "$tmp/extract" || die "could not extract $asset"
binary=""
if [ -f "$tmp/extract/diffotter" ]; then
  binary="$tmp/extract/diffotter"
else
  binary=$(find "$tmp/extract" -type f -name diffotter | head -n 1)
fi
[ -n "$binary" ] && [ -s "$binary" ] || die "$asset did not contain a diffotter binary"

mkdir -p "$bin_dir" || die "cannot create $bin_dir"
install -m 0755 "$binary" "$target" || die "could not install to $target"
echo "installed $target ($VERSION)"
case ":$PATH:" in *":$bin_dir:"*) ;; *) echo "note: $bin_dir is not on your PATH - add it or run with the full path" ;; esac
"$target" --version 2>/dev/null || true
echo "next: diffotter version --json | diffotter review --staged | diffotter ui --local --listen 127.0.0.1:8080"
echo "completions: diffotter completion bash|zsh|fish"
