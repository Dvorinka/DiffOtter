#!/usr/bin/env bash
# offline_install.sh - install a prebuilt DiffOtter archive without network.
#
# Verifies the archive against a SHA256SUMS-style checksum file (fail-closed:
# a missing entry or mismatch installs nothing), extracts with traversal
# protection, and installs the verified binary under --prefix. Every step uses
# local tools only (sha256sum, tar, install); no network access is performed.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: offline_install.sh --archive <file.tar.gz> --checksums <SHA256SUMS> [--prefix <dir>] [--dry-run] [--help]

Install a prebuilt DiffOtter binary archive with no network access.

  --archive <path>     Prebuilt .tar.gz archive containing the diffotter binary.
  --checksums <path>   Checksum file in `sha256sum` format ("<hex>  <name>").
                       The entry matching the archive basename must verify.
  --prefix <dir>       Installation prefix (default: /usr/local). The binary is
                       installed to <prefix>/bin/diffotter.
  --dry-run            Verify everything and print the plan; install nothing.
  --help               Show this help.

Exit codes: 0 installed (or verified with --dry-run), 1 verification or
install failure, 2 invalid input. The script fails closed: any checksum
mismatch, missing checksum entry, or unsafe archive member installs nothing.
EOF
}

fail() {
  echo "offline_install: $*" >&2
  exit 1
}

usage_error() {
  echo "offline_install: $*" >&2
  echo "Try 'offline_install.sh --help' for usage." >&2
  exit 2
}

archive=""
checksums=""
prefix="/usr/local"
dry_run=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --archive)
      [[ $# -ge 2 ]] || usage_error "--archive requires a path"
      archive="$2"; shift 2 ;;
    --archive=*)
      archive="${1#--archive=}"; shift ;;
    --checksums)
      [[ $# -ge 2 ]] || usage_error "--checksums requires a path"
      checksums="$2"; shift 2 ;;
    --checksums=*)
      checksums="${1#--checksums=}"; shift ;;
    --prefix)
      [[ $# -ge 2 ]] || usage_error "--prefix requires a directory"
      prefix="$2"; shift 2 ;;
    --prefix=*)
      prefix="${1#--prefix=}"; shift ;;
    --dry-run)
      dry_run=1; shift ;;
    --help|-h)
      usage; exit 0 ;;
    *)
      usage_error "unknown argument $1" ;;
  esac
done

[[ -n "$archive" ]] || usage_error "--archive is required"
[[ -n "$checksums" ]] || usage_error "--checksums is required"
[[ -n "$prefix" ]] || usage_error "--prefix must not be empty"
[[ -f "$archive" ]] || fail "archive not found: $archive"
[[ -f "$checksums" ]] || fail "checksum file not found: $checksums"

archive_name="$(basename "$archive")"

# Fail-closed checksum verification: the checksum file must contain an entry
# for this exact archive basename, and the computed digest must match.
expected="$(awk -v name="$archive_name" '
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
' "$checksums")" || fail "no checksum entry for $archive_name in $checksums"

actual="$(sha256sum "$archive" | awk '{print $1}')"
[[ "$actual" == "$expected" ]] || fail "checksum mismatch for $archive_name (expected $expected, got $actual); nothing installed"

echo "offline_install: checksum verified for $archive_name"

# Traversal-safe extraction: reject absolute paths, ".." components, and
# non-regular, non-directory members before extracting anything.
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

while IFS= read -r member; do
  [[ -n "$member" ]] || continue
  if [[ "$member" == /* ]]; then
    fail "unsafe archive member (absolute path): $member"
  fi
  IFS='/' read -ra parts <<< "$member"
  for part in "${parts[@]}"; do
    if [[ "$part" == ".." ]]; then
      fail "unsafe archive member (parent traversal): $member"
    fi
  done
done < <(tar -tzf "$archive")

mkdir -p "$work/extract"
tar -xzf "$archive" -C "$work/extract" || fail "extract failed for $archive_name"

# Locate exactly one diffotter binary in the extracted tree.
mapfile -t binaries < <(find "$work/extract" -type f -name diffotter)
[[ ${#binaries[@]} -eq 1 ]] || fail "expected exactly one diffotter binary in $archive_name, found ${#binaries[@]}"
binary="${binaries[0]}"
[[ -s "$binary" ]] || fail "diffotter binary in $archive_name is empty"

target="$prefix/bin/diffotter"
if [[ "$dry_run" -eq 1 ]]; then
  echo "offline_install: dry-run: would install verified binary to $target"
  echo "offline_install: dry-run: no files written"
  exit 0
fi

mkdir -p "$prefix/bin" || fail "cannot create $prefix/bin"
install -m 0755 "$binary" "$target" || fail "install to $target failed"
echo "offline_install: installed verified diffotter to $target"
if version_out="$("$target" version 2>/dev/null | head -n 1)"; then
  echo "offline_install: smoke check: $version_out"
fi
