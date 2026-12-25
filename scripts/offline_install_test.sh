#!/usr/bin/env bash
# offline_install_test.sh - synthetic-archive tests for offline_install.sh.
# Creates throwaway archives and checksum files in a temp directory; installs
# only into temp prefixes. No network access.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
script="${here}/offline_install.sh"
passed=0
failed=0

pass() { passed=$((passed + 1)); }
fail() { echo "FAIL: $*" >&2; failed=$((failed + 1)); }

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# Build a synthetic archive containing one fake diffotter binary.
payload="${tmp}/payload"
mkdir -p "${payload}/bin"
cat > "${payload}/bin/diffotter" <<'EOF'
#!/usr/bin/env bash
echo "diffotter version 0.0.0-test (synthetic)"
EOF
chmod +x "${payload}/bin/diffotter"
archive="${tmp}/diffotter-test-linux-amd64.tar.gz"
tar -czf "$archive" -C "$payload" bin

sums="${tmp}/SHA256SUMS"
(cd "$tmp" && sha256sum "$(basename "$archive")") > "$sums"

run_install() {
  local out err status
  out="$(mktemp)"; err="$(mktemp)"
  status=0
  "$script" "$@" >"$out" 2>"$err" || status=$?
  LAST_OUT="$(cat "$out")"; LAST_ERR="$(cat "$err")"; LAST_STATUS=$status
  rm -f "$out" "$err"
}

# 1. Happy path: verified archive installs the binary.
prefix="${tmp}/prefix-ok"
run_install --archive "$archive" --checksums "$sums" --prefix "$prefix"
if [[ $LAST_STATUS -ne 0 ]]; then
  fail "happy path: exit $LAST_STATUS, stderr: $LAST_ERR"
elif [[ ! -x "$prefix/bin/diffotter" ]]; then
  fail "happy path: binary not installed executable"
elif [[ "$("$prefix/bin/diffotter")" != "diffotter version 0.0.0-test (synthetic)" ]]; then
  fail "happy path: installed binary output mismatch"
else
  pass
fi

# 2. Checksum mismatch fails closed and installs nothing.
bad_sums="${tmp}/SHA256SUMS.bad"
sed 's/^[0-9a-f]/f/' "$sums" > "$bad_sums"
prefix="${tmp}/prefix-bad"
run_install --archive "$archive" --checksums "$bad_sums" --prefix "$prefix"
if [[ $LAST_STATUS -ne 1 ]]; then
  fail "checksum mismatch: exit $LAST_STATUS, want 1"
elif [[ -e "$prefix/bin/diffotter" ]]; then
  fail "checksum mismatch: binary was installed despite mismatch"
elif [[ "$LAST_ERR" != *"checksum mismatch"* ]]; then
  fail "checksum mismatch: no clear error, stderr: $LAST_ERR"
else
  pass
fi

# 3. Tampered archive (checksum computed over different bytes) fails closed.
tampered="${tmp}/tampered.tar.gz"
cp "$archive" "$tampered"
printf 'x' >> "$tampered"
prefix="${tmp}/prefix-tampered"
run_install --archive "$tampered" --checksums "$sums" --prefix "$prefix"
if [[ $LAST_STATUS -ne 1 ]]; then
  fail "tampered archive: exit $LAST_STATUS, want 1 (no checksum entry expected)"
elif [[ -e "$prefix/bin/diffotter" ]]; then
  fail "tampered archive: binary was installed"
else
  pass
fi

# 4. Checksum file without an entry for the archive fails closed.
empty_sums="${tmp}/SHA256SUMS.empty"
printf '%s  other-file.tar.gz\n' "$(sha256sum "$archive" | awk '{print $1}')" > "$empty_sums"
prefix="${tmp}/prefix-noentry"
run_install --archive "$archive" --checksums "$empty_sums" --prefix "$prefix"
if [[ $LAST_STATUS -ne 1 ]]; then
  fail "missing entry: exit $LAST_STATUS, want 1"
elif [[ -e "$prefix/bin/diffotter" ]]; then
  fail "missing entry: binary was installed"
elif [[ "$LAST_ERR" != *"no checksum entry"* ]]; then
  fail "missing entry: no clear error, stderr: $LAST_ERR"
else
  pass
fi

# 5. Parent-traversal member is rejected before extraction.
evil="${tmp}/evil-traversal.tar.gz"
python3 - "$evil" <<'PY'
import io, sys, tarfile
with tarfile.open(sys.argv[1], "w:gz") as tar:
    data = b"#!/bin/sh\necho pwned\n"
    info = tarfile.TarInfo("../evil-diffotter")
    info.size = len(data)
    tar.addfile(info, io.BytesIO(data))
    info2 = tarfile.TarInfo("bin/diffotter")
    info2.size = len(data)
    tar.addfile(info2, io.BytesIO(data))
PY
(cd "$tmp" && sha256sum "$(basename "$evil")") >> "$sums"
prefix="${tmp}/prefix-evil"
run_install --archive "$evil" --checksums "$sums" --prefix "$prefix"
if [[ $LAST_STATUS -ne 1 ]]; then
  fail "traversal archive: exit $LAST_STATUS, want 1"
elif [[ -e "${tmp}/evil-diffotter" || -e "$prefix/bin/diffotter" ]]; then
  fail "traversal archive: unsafe member was extracted or installed"
elif [[ "$LAST_ERR" != *"parent traversal"* ]]; then
  fail "traversal archive: no clear error, stderr: $LAST_ERR"
else
  pass
fi

# 6. Absolute-path member is rejected before extraction.
abs_evil="${tmp}/evil-absolute.tar.gz"
python3 - "$abs_evil" <<'PY'
import io, sys, tarfile
with tarfile.open(sys.argv[1], "w:gz") as tar:
    data = b"#!/bin/sh\necho pwned\n"
    info = tarfile.TarInfo("/tmp/abs-evil-diffotter")
    info.size = len(data)
    tar.addfile(info, io.BytesIO(data))
PY
(cd "$tmp" && sha256sum "$(basename "$abs_evil")") >> "$sums"
prefix="${tmp}/prefix-abs"
run_install --archive "$abs_evil" --checksums "$sums" --prefix "$prefix"
if [[ $LAST_STATUS -ne 1 ]]; then
  fail "absolute archive: exit $LAST_STATUS, want 1"
elif [[ -e /tmp/abs-evil-diffotter || -e "$prefix/bin/diffotter" ]]; then
  fail "absolute archive: unsafe member was extracted or installed"
elif [[ "$LAST_ERR" != *"absolute path"* ]]; then
  fail "absolute archive: no clear error, stderr: $LAST_ERR"
else
  pass
fi

# 7. Dry-run verifies but installs nothing.
prefix="${tmp}/prefix-dry"
run_install --archive "$archive" --checksums "$sums" --prefix "$prefix" --dry-run
if [[ $LAST_STATUS -ne 0 ]]; then
  fail "dry-run: exit $LAST_STATUS, stderr: $LAST_ERR"
elif [[ -e "$prefix/bin/diffotter" ]]; then
  fail "dry-run: binary was installed"
elif [[ "$LAST_OUT" != *"dry-run"* ]]; then
  fail "dry-run: no plan output, stdout: $LAST_OUT"
else
  pass
fi

# 8. Dry-run still fails closed on a bad checksum.
prefix="${tmp}/prefix-dry-bad"
run_install --archive "$archive" --checksums "$bad_sums" --prefix "$prefix" --dry-run
if [[ $LAST_STATUS -ne 1 ]]; then
  fail "dry-run bad checksum: exit $LAST_STATUS, want 1"
elif [[ -e "$prefix/bin/diffotter" ]]; then
  fail "dry-run bad checksum: binary was installed"
else
  pass
fi

# 9. Usage errors exit 2.
run_install --archive "$archive"
if [[ $LAST_STATUS -ne 2 ]]; then
  fail "missing --checksums: exit $LAST_STATUS, want 2"
else
  pass
fi
run_install --checksums "$sums"
if [[ $LAST_STATUS -ne 2 ]]; then
  fail "missing --archive: exit $LAST_STATUS, want 2"
else
  pass
fi
run_install --bogus
run_install_if_unknown=$LAST_STATUS
if [[ $run_install_if_unknown -ne 2 ]]; then
  fail "unknown argument: exit $run_install_if_unknown, want 2"
else
  pass
fi
run_install --archive "${tmp}/missing.tar.gz" --checksums "$sums" --prefix "${tmp}/prefix-missing"
if [[ $LAST_STATUS -ne 1 ]]; then
  fail "missing archive file: exit $LAST_STATUS, want 1"
else
  pass
fi

# 10. --help exits 0 and prints usage.
run_install --help
if [[ $LAST_STATUS -ne 0 || "$LAST_OUT" != *"Usage: offline_install.sh"* ]]; then
  fail "--help: exit $LAST_STATUS, stdout: $LAST_OUT"
else
  pass
fi

echo "offline_install_test: $passed passed, $failed failed"
[[ $failed -eq 0 ]]
