#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT_DIR="${DIFFOTTER_QA_OUT:-$HOME/.cache/diffotter-phase2-work/browser}"
mkdir -p "$OUT_DIR"
rm -f "$OUT_DIR"/connect-*.png "$OUT_DIR"/setup-route-*.png "$OUT_DIR"/server.log
CFG_DIR="$OUT_DIR/cfg"
mkdir -p "$CFG_DIR"
export DIFFOTTER_CONFIG="$CFG_DIR/.diffotter.config.json"
rm -f "$DIFFOTTER_CONFIG"

ab_bin="$(command -v agent-browser || true)"
if [[ -z "$ab_bin" && -x "$HOME/.vite-plus/bin/agent-browser" ]]; then ab_bin="$HOME/.vite-plus/bin/agent-browser"; fi
if [[ -z "$ab_bin" ]]; then echo "FAIL: agent-browser not found" >&2; exit 1; fi
ab="$ab_bin --session diffotter-agentqa"

PORT="${DIFFOTTER_QA_PORT:-18897}"
BASE_URL="http://127.0.0.1:${PORT}"

"$ROOT/bin/diffotter" api serve --demo --listen "127.0.0.1:${PORT}" > "$OUT_DIR/server.log" 2>&1 &
SRV_PID=$!
cleanup() {
  kill "$SRV_PID" 2>/dev/null || true
  $ab close 2>/dev/null || true
}
trap cleanup EXIT

for _ in $(seq 1 60); do
  if curl -sf "${BASE_URL}/v1/health" >/dev/null; then break; fi
  sleep 0.15
done
curl -sf "${BASE_URL}/v1/health" >/dev/null

ensure_axe() {
  local loaded
  loaded="$($ab eval "typeof axe !== 'undefined'")"
  if [[ "$loaded" != "true" ]]; then
    cat "$ROOT/web/node_modules/axe-core/axe.min.js" | $ab eval --stdin >/dev/null
  fi
}

check_axe() {
  local label="$1"
  ensure_axe
  local out
  out="$(cat <<'JS' | $ab eval --stdin
(async () => {
  const res = await axe.run(document, {
    runOnly: { type: "tag", values: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"] },
    resultTypes: ["violations"],
  });
  const bad = res.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  return bad.length === 0 ? "AXE_OK" : JSON.stringify(bad.map((v) => ({
    id: v.id, impact: v.impact, nodes: v.nodes.length, help: v.help,
    targets: v.nodes.slice(0, 3).map((n) => n.target),
  })));
})()
JS
)"
  echo "axe[$label]: $out"
  if [[ "$out" != *"AXE_OK"* ]]; then
    echo "FAIL: serious/critical axe violations on $label" >&2
    exit 1
  fi
}

check_no_overflow() {
  local label="$1"
  local out
  out="$($ab eval "(() => { const w = window.innerWidth, s = document.documentElement.scrollWidth, main = document.querySelector('main'); const ms = main ? main.scrollWidth : s; if (s > w + 1 || ms > w + 1) throw new Error('OVERFLOW ${label}: doc ' + s + '/main ' + ms + '>' + w); return 'OK ' + s + '/main ' + ms + '/' + w; })()")"
  echo "overflow[$label]: $out"
  if [[ "$out" != *"OK "* ]]; then
    echo "FAIL: overflow check failed for $label" >&2
    exit 1
  fi
}

check_a11y() {
  local label="$1"
  local out
  out="$($ab eval "(() => {
    const h1 = document.querySelectorAll('h1');
    if (h1.length !== 1) throw new Error('A11Y ${label}: h1 count ' + h1.length);
    const badBtns = [];
    for (const el of document.querySelectorAll('button')) {
      if (el.offsetParent === null) continue;
      const txt = (el.textContent || '').trim();
      const label = (el.getAttribute('aria-label') || '').trim();
      const lby = (el.getAttribute('aria-labelledby') || '').trim();
      const title = (el.getAttribute('title') || '').trim();
      if (!txt && !label && !lby && !title) badBtns.push(el.dataset.testid || el.outerHTML.slice(0, 80));
    }
    if (badBtns.length) throw new Error('A11Y ${label}: unlabeled buttons: ' + badBtns.join(', '));
    const badFields = [];
    for (const el of document.querySelectorAll('input, select, textarea')) {
      const r = el.getBoundingClientRect();
      if (r.width === 0 || r.height === 0 || el.type === 'hidden') continue;
      const hasLabel = (el.labels && el.labels.length > 0);
      const label = (el.getAttribute('aria-label') || '').trim();
      const lby = (el.getAttribute('aria-labelledby') || '').trim();
      const title = (el.getAttribute('title') || '').trim();
      if (!hasLabel && !label && !lby && !title) badFields.push(el.dataset.testid || el.id || el.tagName);
    }
    if (badFields.length) throw new Error('A11Y ${label}: unlabeled fields: ' + badFields.join(', '));
    return 'OK';
  })()")"
  echo "a11y[$label]: $out"
  if [[ "$out" != *"OK"* ]]; then echo "FAIL: a11y check failed for $label" >&2; exit 1; fi
}

ensure_theme() {
  local want="$1"
  local is_dark
  is_dark="$($ab eval "document.documentElement.classList.contains('dark')")"
  if [[ "$want" == "dark" && "$is_dark" != "true" ]]; then
    $ab click '[data-testid="theme-toggle"]' >/dev/null
    $ab wait 250 >/dev/null
  elif [[ "$want" == "light" && "$is_dark" != "false" ]]; then
    $ab click '[data-testid="theme-toggle"]' >/dev/null
    $ab wait 250 >/dev/null
  fi
}

set_input() {
  local sel="$1" val="$2"
  $ab eval "(() => { const el = document.querySelector(${sel@Q}); if (!el) throw new Error('missing input'); const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value').set; setter.call(el, ${val@Q}); el.dispatchEvent(new Event('input', { bubbles: true })); })()" >/dev/null
}

# ---------- Setup route-tree editor ----------
$ab set viewport 1440 900 >/dev/null
$ab open "${BASE_URL}/#/setup" >/dev/null
$ab wait '[data-testid="setup-page"]' >/dev/null
$ab wait '[data-testid="setup-provider-tree"]' >/dev/null
ensure_theme light
$ab wait 250 >/dev/null

build_route_tree() {
  if [[ "$($ab eval "Boolean(document.querySelector('[data-testid=\"setup-provider-preset-ollama\"]'))")" == "true" ]]; then
    $ab click '[data-testid="setup-provider-preset-ollama"]' >/dev/null
    $ab wait 250 >/dev/null
  fi
  if [[ "$($ab eval "Boolean(document.querySelector('[data-testid=\"setup-route-add-primary-empty\"]'))")" == "true" ]]; then
    $ab click '[data-testid="setup-route-add-primary-empty"]' >/dev/null
  fi
  $ab wait '[data-testid="setup-route-primary"]' >/dev/null
  set_input '[data-testid="setup-provider-model"]' 'qwen2.5-coder:32b'
  set_input '[data-testid="setup-provider-url"]' 'http://127.0.0.1:11434/v1/chat/completions'
  if [[ "$($ab eval "document.querySelectorAll('.provider-route').length")" -lt 2 ]]; then
    $ab click '[data-testid="setup-route-add-primary"]' >/dev/null
    $ab wait --fn "document.querySelectorAll('.provider-route').length >= 2" >/dev/null
  fi
  set_input '.provider-route:not(.provider-route-root) input[data-testid^="setup-route-model-"]' 'local/fallback-model'
  $ab wait 250 >/dev/null
}

# Build a two-route tree and run the offline simulation.
build_route_tree
ROUTE_COUNT="$($ab eval "document.querySelectorAll('.provider-route').length")"
echo "setup_route_count: $ROUTE_COUNT"
if [[ "$ROUTE_COUNT" -lt 2 ]]; then echo "FAIL: route tree did not add fallback" >&2; exit 1; fi
$ab click '[data-testid="setup-simulate"]' >/dev/null || true
$ab wait 700 >/dev/null
SIM_STEPS="$($ab eval "document.querySelectorAll('[data-testid=\"setup-simulate-step\"]').length")"
echo "setup_sim_steps: $SIM_STEPS"
if [[ "$SIM_STEPS" -lt 2 ]]; then echo "FAIL: offline simulation trace missing steps" >&2; exit 1; fi
$ab eval "document.querySelector('[data-testid=\"setup-provider-tree\"]')?.scrollIntoView({ block: 'start', behavior: 'instant' })" >/dev/null
$ab wait 150 >/dev/null
check_no_overflow setup-route-desktop-light
check_a11y setup-route-desktop-light
check_axe setup-route-desktop-light
$ab screenshot --full "$OUT_DIR/setup-route-desktop-light.png"

ensure_theme dark
$ab wait 250 >/dev/null
check_no_overflow setup-route-desktop-dark
check_axe setup-route-desktop-dark
$ab screenshot --full "$OUT_DIR/setup-route-desktop-dark.png"

# Mobile dark then mobile light.
$ab set viewport 390 844 >/dev/null
$ab open "${BASE_URL}/#/setup" >/dev/null
$ab wait '[data-testid="setup-page"]' >/dev/null
$ab wait '[data-testid="setup-provider-tree"]' >/dev/null
build_route_tree
$ab eval "document.querySelector('[data-testid=\"setup-provider-tree\"]')?.scrollIntoView({ block: 'start', behavior: 'instant' })" >/dev/null
$ab wait 350 >/dev/null
check_no_overflow setup-route-mobile-dark
check_a11y setup-route-mobile-dark
check_axe setup-route-mobile-dark
$ab screenshot --full "$OUT_DIR/setup-route-mobile-dark.png"
$ab set viewport 1440 900 >/dev/null
ensure_theme light
$ab wait 200 >/dev/null
$ab set viewport 390 844 >/dev/null
$ab open "${BASE_URL}/#/setup" >/dev/null
$ab wait '[data-testid="setup-page"]' >/dev/null
$ab wait '[data-testid="setup-provider-tree"]' >/dev/null
build_route_tree
$ab eval "document.querySelector('[data-testid=\"setup-provider-tree\"]')?.scrollIntoView({ block: 'start', behavior: 'instant' })" >/dev/null
$ab wait 350 >/dev/null
check_no_overflow setup-route-mobile-light
check_axe setup-route-mobile-light
$ab screenshot --full "$OUT_DIR/setup-route-mobile-light.png"

# ---------- Connect UI ----------
$ab set viewport 1440 900 >/dev/null
ensure_theme light
$ab open "${BASE_URL}/#/connect" >/dev/null
$ab wait '[data-testid="connect-page"]' >/dev/null
$ab wait 250 >/dev/null
check_no_overflow connect-desktop-light
check_a11y connect-desktop-light
check_axe connect-desktop-light

# Create a scoped read-only agent token.
set_input '[data-testid="connect-create-name"]' 'qa-demo-agent'
set_input '[data-testid="connect-create-description"]' 'Browser QA agent'
$ab click '[data-testid="connect-create-submit"]' >/dev/null
$ab wait '[data-testid="connect-token-once"]' >/dev/null
TOKEN="$($ab eval "document.querySelector('[data-testid=\"connect-token-value\"]')?.textContent?.trim() || ''")"
TOKEN="${TOKEN//\"/}"
if [[ "$TOKEN" != dot_* ]]; then echo "FAIL: token not shown once: $TOKEN" >&2; exit 1; fi
SNIPPET="$($ab eval "document.querySelector('[data-testid=\"connect-snippet\"]')?.textContent || ''")"
if [[ "$SNIPPET" != *"/v1/mcp"* || "$SNIPPET" != *"Bearer $TOKEN"* ]]; then echo "FAIL: snippet missing endpoint/token" >&2; exit 1; fi
$ab click '[data-testid="connect-client-tab-codex"]' >/dev/null
$ab wait 150 >/dev/null
SNIPPET2="$($ab eval "document.querySelector('[data-testid=\"connect-snippet\"]')?.textContent || ''")"
if [[ "$SNIPPET2" != *"[mcp_servers.diffotter]"* ]]; then echo "FAIL: codex snippet missing section" >&2; exit 1; fi
$ab click '[data-testid="connect-copy-snippet"]' >/dev/null
$ab wait 150 >/dev/null
echo "connect_create_and_snippets: OK"

# Simulate a real agent connection over Streamable HTTP, then refresh last-connected.
INIT_BODY='{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"qa-browser-agent","version":"1"}}}'
curl -sf -X POST "${BASE_URL}/v1/mcp" -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream" -d "$INIT_BODY" >/dev/null
$ab click '[data-testid="connect-reload"]' >/dev/null
$ab wait 300 >/dev/null
LAST="$($ab eval "document.querySelector('[data-testid=\"connect-agent-last-connected-qa-demo-agent\"]')?.textContent?.trim() || ''")"
echo "connect_last_connected: $LAST"
if [[ "$LAST" == *"Never connected"* || -z "$LAST" ]]; then echo "FAIL: last connected timestamp missing" >&2; exit 1; fi
check_no_overflow connect-desktop-light-populated
check_a11y connect-desktop-light-populated
check_axe connect-desktop-light-populated
$ab screenshot --full "$OUT_DIR/connect-desktop-light.png"

ensure_theme dark
$ab wait 250 >/dev/null
check_no_overflow connect-desktop-dark
check_axe connect-desktop-dark
$ab screenshot --full "$OUT_DIR/connect-desktop-dark.png"

# Mobile dark then light with populated agents.
$ab set viewport 390 844 >/dev/null
$ab open "${BASE_URL}/#/connect" >/dev/null
$ab wait '[data-testid="connect-page"]' >/dev/null
$ab wait '[data-testid="connect-agents-panel"]' >/dev/null
$ab wait 350 >/dev/null
check_no_overflow connect-mobile-dark
check_a11y connect-mobile-dark
check_axe connect-mobile-dark
$ab screenshot --full "$OUT_DIR/connect-mobile-dark.png"
$ab set viewport 1440 900 >/dev/null
ensure_theme light
$ab wait 200 >/dev/null
$ab set viewport 390 844 >/dev/null
$ab open "${BASE_URL}/#/connect" >/dev/null
$ab wait '[data-testid="connect-page"]' >/dev/null
$ab wait '[data-testid="connect-agents-panel"]' >/dev/null
$ab wait 350 >/dev/null
check_no_overflow connect-mobile-light
check_axe connect-mobile-light
$ab screenshot --full "$OUT_DIR/connect-mobile-light.png"

# Revoke flow: preview then explicit confirm.
$ab set viewport 1440 900 >/dev/null
$ab click '[data-testid="connect-revoke-qa-demo-agent"]' >/dev/null
$ab wait '[data-testid="connect-confirm-revoke-qa-demo-agent"]' >/dev/null
$ab click '[data-testid="connect-confirm-revoke-btn-qa-demo-agent"]' >/dev/null
$ab wait --fn "Boolean([...document.querySelectorAll('[data-testid=\"connect-agent-row-qa-demo-agent\"]')].find(r => (r.textContent || '').includes('Revoked')))" >/dev/null
echo "connect_revoke_confirm: OK"

echo "qa_agent_surface: PASS"
