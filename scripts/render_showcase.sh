#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BIN="${DIFFOTTER_BIN:-$ROOT/bin/diffotter}"
RAW_DIR="${RAW_DIR:-$ROOT/.cache/showcase-raw}"
OUT_DIR="${OUT_DIR:-$ROOT/docs/screenshots}"
DEMO_PORT="${SHOWCASE_DEMO_PORT:-18841}"
AUTH_PORT="${SHOWCASE_AUTH_PORT:-18842}"
DEMO_URL="http://127.0.0.1:${DEMO_PORT}"
AUTH_URL="http://127.0.0.1:${AUTH_PORT}"
CFG_DIR="$(mktemp -d)"

if [[ ! -x "$BIN" ]]; then
  echo "render_showcase: missing binary at $BIN (run 'just build-all' first)" >&2
  exit 1
fi

DEMO_PID=""
AUTH_PID=""
cleanup() {
  if [[ -n "$DEMO_PID" ]]; then kill "$DEMO_PID" 2>/dev/null || true; fi
  if [[ -n "$AUTH_PID" ]]; then kill "$AUTH_PID" 2>/dev/null || true; fi
  rm -rf "$CFG_DIR"
}
trap cleanup EXIT

DIFFOTTER_CONFIG="$CFG_DIR/demo.json" "$BIN" api serve --demo --listen "127.0.0.1:${DEMO_PORT}" >/dev/null 2>&1 &
DEMO_PID=$!

DIFFOTTER_CONFIG="$CFG_DIR/auth.json" DIFFOTTER_API_TOKEN="showcase-local-preview-token" \
  "$BIN" api serve --demo --listen "127.0.0.1:${AUTH_PORT}" >/dev/null 2>&1 &
AUTH_PID=$!

for url in "$DEMO_URL" "$AUTH_URL"; do
  ready=0
  for _ in $(seq 1 40); do
    if curl -sf "${url}/v1/health" >/dev/null; then
      ready=1
      break
    fi
    sleep 0.15
  done
  if [[ "$ready" -ne 1 ]]; then
    echo "render_showcase: server failed to become ready at $url" >&2
    exit 1
  fi
done

mkdir -p "$RAW_DIR" "$OUT_DIR"
DEMO_URL="$DEMO_URL" AUTH_URL="$AUTH_URL" RAW_DIR="$RAW_DIR" node "$ROOT/scripts/showcase/capture.mjs"
RAW_DIR="$RAW_DIR" OUT_DIR="$OUT_DIR" node "$ROOT/scripts/showcase/compose.mjs"
echo "render_showcase: done -> $OUT_DIR"
