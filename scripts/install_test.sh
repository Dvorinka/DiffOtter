#!/usr/bin/env bash
# Fixture tests for scripts/install-cli.sh and scripts/install-app.sh (no network).
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

mkdir -p "$tmp/dt-pkg" "$tmp/dt-rel/v0.0.1"
printf '#!/bin/sh\necho "diffotter 0.0.1"\n' > "$tmp/dt-pkg/diffotter"; chmod +x "$tmp/dt-pkg/diffotter"
tar -czf "$tmp/dt-rel/v0.0.1/diffotter_0.0.1_linux_amd64.tar.gz" -C "$tmp/dt-pkg" diffotter
(cd "$tmp/dt-rel/v0.0.1" && sha256sum diffotter_0.0.1_linux_amd64.tar.gz > SHA256SUMS)
DIFFOTTER_RELEASE_BASE_URL="file://$tmp/dt-rel" DIFFOTTER_OS=linux DIFFOTTER_ARCH=amd64 \
  "$here/install-cli.sh" --version v0.0.1 --prefix "$tmp/pfx" >/dev/null
[[ -x "$tmp/pfx/bin/diffotter" ]] || { echo "FAIL: install-cli did not install binary" >&2; exit 1; }
printf '%064d  diffotter_0.0.1_linux_amd64.tar.gz
' 0 > "$tmp/dt-rel/v0.0.1/SHA256SUMS"
if DIFFOTTER_RELEASE_BASE_URL="file://$tmp/dt-rel" DIFFOTTER_OS=linux DIFFOTTER_ARCH=amd64 \
  "$here/install-cli.sh" --version v0.0.1 --prefix "$tmp/bad" >/dev/null 2>&1; then
  echo "FAIL: install-cli accepted a bad checksum" >&2; exit 1
fi
[[ ! -e "$tmp/bad/bin/diffotter" ]] || { echo "FAIL: install-cli installed after mismatch" >&2; exit 1; }

mkdir -p "$tmp/src/DiffOtter-0.0.1" "$tmp/app-rel"
printf 'services: {}\n' > "$tmp/src/DiffOtter-0.0.1/docker-compose.yml"
printf 'POSTGRES_PASSWORD=replace-me\nDIFFOTTER_API_TOKEN=\nDIFFOTTER_API_URL=http://127.0.0.1:8080\nDIFFOTTER_API_PORT=8080\nDIFFOTTER_WEBHOOK_PORT=8787\n' > "$tmp/src/DiffOtter-0.0.1/.env.example"
tar -czf "$tmp/app-rel/v0.0.1.tar.gz" -C "$tmp/src" DiffOtter-0.0.1
DIFFOTTER_RELEASE_BASE_URL="file://$tmp/app-rel" "$here/install-app.sh" --version v0.0.1 --dir "$tmp/app" --no-start >/dev/null
[[ -f "$tmp/app/docker-compose.yml" && -f "$tmp/app/.env" ]] || { echo "FAIL: install-app did not prepare checkout" >&2; exit 1; }
grep -q '^POSTGRES_PASSWORD=.' "$tmp/app/.env"
! grep -q 'replace-me' "$tmp/app/.env"
[[ -n "$(awk -F= '$1=="DIFFOTTER_API_TOKEN"{print $2}' "$tmp/app/.env")" ]] || { echo "FAIL: API token not generated" >&2; exit 1; }
"$here/install-app.sh" --help >/dev/null
"$here/install-cli.sh" --help >/dev/null
echo "DiffOtter installer tests passed"
