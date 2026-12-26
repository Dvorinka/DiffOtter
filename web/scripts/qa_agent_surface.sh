#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT_DIR="${DIFFOTTER_QA_OUT:-$HOME/.cache/diffotter-phase2-work/browser}"
mkdir -p "$OUT_DIR"
rm -f "$OUT_DIR"/connect-*.png "$OUT_DIR"/setup-route-*.png "$OUT_DIR"/server.log
CFG_DIR="$OUT_DIR/cfg"
CLI_HOME="$OUT_DIR/cli-home"
CLI_XDG="$OUT_DIR/cli-xdg"
CLI_TMP="$OUT_DIR/cli-tmp"
mkdir -p "$CFG_DIR" "$CLI_HOME" "$CLI_XDG/config" "$CLI_XDG/cache" "$CLI_XDG/data" "$CLI_XDG/state" "$CLI_TMP" "$OUT_DIR/cli-gnupg"
chmod 700 "$CLI_HOME" "$CLI_XDG" "$CLI_TMP" "$OUT_DIR/cli-gnupg"
export DIFFOTTER_CONFIG="$CFG_DIR/.diffotter.config.json"
rm -f "$DIFFOTTER_CONFIG"

ab_bin="$(command -v agent-browser || true)"
if [[ -z "$ab_bin" && -x "$HOME/.vite-plus/bin/agent-browser" ]]; then ab_bin="$HOME/.vite-plus/bin/agent-browser"; fi
if [[ -z "$ab_bin" ]]; then echo "FAIL: agent-browser not found" >&2; exit 1; fi
ab="$ab_bin --session diffotter-agentqa"

PORT="${DIFFOTTER_QA_PORT:-18897}"
BASE_URL="http://127.0.0.1:${PORT}"

env HOME="$CLI_HOME" XDG_CONFIG_HOME="$CLI_XDG/config" XDG_CACHE_HOME="$CLI_XDG/cache" \
  XDG_DATA_HOME="$CLI_XDG/data" XDG_STATE_HOME="$CLI_XDG/state" TMPDIR="$CLI_TMP" \
  GNUPGHOME="$OUT_DIR/cli-gnupg" SSH_AUTH_SOCK="$OUT_DIR/cli-ssh.sock" \
  DIFFOTTER_CONFIG="$DIFFOTTER_CONFIG" DIFFOTTER_HOME="$CLI_HOME" \
  "$ROOT/bin/diffotter" api serve --demo --listen "127.0.0.1:${PORT}" > "$OUT_DIR/server.log" 2>&1 &
SRV_PID=$!
cleanup() {
  kill "$SRV_PID" 2>/dev/null || true
  $ab close 2>/dev/null || true
  rm -rf "$CLI_HOME" "$CLI_XDG" "$CLI_TMP" "$OUT_DIR/cli-gnupg" "$CFG_DIR"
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

check_connect_tab_contract() {
  local label="$1"
  local active_id state
  active_id="$(ab_eval_str "document.querySelector('[role=\"tab\"][aria-selected=\"true\"]')?.id || ''")"
  state="$(ab_eval_str "(() => { const active = document.querySelector('[role=\"tab\"][aria-selected=\"true\"]'); const tabs = Array.from(document.querySelectorAll('[role=\"tab\"]')); const panel = document.getElementById('connect-client-panel'); return [tabs.length, active?.id || '', active?.tabIndex, tabs.filter(t => t !== active).every(t => t.tabIndex === -1), tabs.every(t => t.getAttribute('aria-controls') === 'connect-client-panel'), tabs.every(t => Boolean(t.id)), panel?.getAttribute('role') || '', panel?.getAttribute('aria-labelledby') || ''].join('|'); })()")"
  echo "connect_tabs[$label]: $state"
  if [[ "$state" != "6|$active_id|0|true|true|true|tabpanel|$active_id" ]]; then
    echo "FAIL: accessible tab contract failed on $label: $state" >&2; exit 1
  fi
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

ab_eval_str() {
  local v
  v="$($ab eval "$1")"
  if [[ "$v" == \"*\" ]]; then v="${v#\"}"; v="${v%\"}"; fi
  printf '%s' "$v"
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
  set_input '[data-testid="setup-route-model-route-1"]' 'local/fallback-model'
  # Build an actual nested branch: route-2 is a child of route-1, and route-3
  # is a top-level sibling so keyboard reordering can be exercised too.
  if [[ "$($ab eval "Boolean(document.querySelector('[data-testid=\"setup-route-route-2\"]'))")" == "false" ]]; then
    $ab click '[data-testid="setup-route-add-route-1"]' >/dev/null
    $ab wait '[data-testid="setup-route-route-2"]' >/dev/null
  fi
  set_input '[data-testid="setup-route-model-route-2"]' 'local/nested-model'
  if [[ "$($ab eval "Boolean(document.querySelector('[data-testid=\"setup-route-route-3\"]'))")" == "false" ]]; then
    $ab click '[data-testid="setup-route-add-primary"]' >/dev/null
    $ab wait '[data-testid="setup-route-route-3"]' >/dev/null
  fi
  set_input '[data-testid="setup-route-model-route-3"]' 'local/sibling-model'
  $ab wait 200 >/dev/null
  verify_route_tree
}

verify_route_tree() {
  local count parent2 parent3 model1 model2 model3
  count="$($ab eval "document.querySelectorAll('.provider-route').length")"
  echo "setup_route_count: $count"
  if [[ "$count" -ne 4 ]]; then echo "FAIL: expected 4 persisted routes (primary + 2 siblings + nested), got $count" >&2; exit 1; fi
  parent2="$(ab_eval_str "document.querySelector('[data-testid=\"setup-route-parent-route-2\"]')?.value || ''")"
  parent3="$(ab_eval_str "document.querySelector('[data-testid=\"setup-route-parent-route-3\"]')?.value || ''")"
  model1="$(ab_eval_str "document.querySelector('[data-testid=\"setup-route-model-route-1\"]')?.value || ''")"
  model2="$(ab_eval_str "document.querySelector('[data-testid=\"setup-route-model-route-2\"]')?.value || ''")"
  model3="$(ab_eval_str "document.querySelector('[data-testid=\"setup-route-model-route-3\"]')?.value || ''")"
  echo "setup_route_nesting: route-2-parent=$parent2 route-3-parent=$parent3"
  if [[ "$parent2" != "route-1" || "$parent3" != "primary" ]]; then
    echo "FAIL: nested route parent relationships lost" >&2; exit 1
  fi
  if [[ "$model1" != "local/fallback-model" || "$model2" != "local/nested-model" || "$model3" != "local/sibling-model" ]]; then
    echo "FAIL: route model values lost: $model1 / $model2 / $model3" >&2; exit 1
  fi
}

# Build a nested route tree, save it, reload the page and verify the loaded tree
# without rebuilding it.
build_route_tree
$ab click '[data-testid="setup-save"]' >/dev/null
$ab wait --fn "!document.querySelector('[data-testid=\"setup-save\"]').disabled" >/dev/null
$ab wait 500 >/dev/null
$ab open "${BASE_URL}/#/setup" >/dev/null
$ab wait '[data-testid="setup-page"]' >/dev/null
$ab wait '[data-testid="setup-provider-tree"]' >/dev/null
$ab wait '[data-testid="setup-route-route-2"]' >/dev/null
$ab wait 300 >/dev/null
verify_route_tree

# Keyboard behavior: Alt+ArrowUp/Down moves a sibling route and restores it.
$ab eval "(() => { const btn = document.querySelector('[data-testid=\"setup-route-up-route-3\"]'); if (!btn) throw new Error('missing route-3 move button'); btn.focus(); btn.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', altKey: true, bubbles: true, cancelable: true })); })()" >/dev/null
$ab wait 250 >/dev/null
ORDER_AFTER_UP="$(ab_eval_str "Array.from(document.querySelectorAll('.provider-route')).map(el => el.dataset.testid).join(',')")"
echo "setup_keyboard_order_up: $ORDER_AFTER_UP"
if [[ "$ORDER_AFTER_UP" != "setup-route-primary,setup-route-route-3,setup-route-route-1,setup-route-route-2" ]]; then
  echo "FAIL: Alt+ArrowUp did not reorder sibling routes: $ORDER_AFTER_UP" >&2; exit 1
fi
$ab eval "(() => { const btn = document.querySelector('[data-testid=\"setup-route-down-route-3\"]'); if (!btn) throw new Error('missing route-3 down button'); btn.focus(); btn.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', altKey: true, bubbles: true, cancelable: true })); })()" >/dev/null
$ab wait 250 >/dev/null
ORDER_RESTORED="$(ab_eval_str "Array.from(document.querySelectorAll('.provider-route')).map(el => el.dataset.testid).join(',')")"
if [[ "$ORDER_RESTORED" != "setup-route-primary,setup-route-route-1,setup-route-route-2,setup-route-route-3" ]]; then
  echo "FAIL: Alt+ArrowDown did not restore sibling order: $ORDER_RESTORED" >&2; exit 1
fi

# Offline simulation progression after real interaction.
$ab click '[data-testid="setup-simulate"]' >/dev/null
$ab wait --fn "Boolean(document.querySelector('[data-testid=\"setup-simulate-progress\"]')?.textContent?.includes('Step 1 of 4'))" >/dev/null
$ab wait --fn "document.querySelector('[data-testid=\"setup-simulate-progress\"]')?.textContent?.includes('Complete: 4 of 4')" >/dev/null
SIM_STEPS="$($ab eval "document.querySelectorAll('[data-testid=\"setup-simulate-step\"]').length")"
SIM_COMPLETE="$(ab_eval_str "Array.from(document.querySelectorAll('[data-testid=\"setup-simulate-step\"]')).map(el => el.dataset.state).join(',')")"
echo "setup_sim_steps: $SIM_STEPS states=$SIM_COMPLETE"
if [[ "$SIM_STEPS" -ne 4 || "$SIM_COMPLETE" != "fellThrough,fellThrough,fellThrough,last" ]]; then
  echo "FAIL: offline simulation did not progress through real interaction: $SIM_STEPS / $SIM_COMPLETE" >&2; exit 1
fi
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

# Reduced motion: the walkthrough appears complete with no animation, and the
# saved nested tree is loaded without rebuilding.
$ab set media light reduced-motion >/dev/null
$ab set viewport 1440 900 >/dev/null
$ab open "${BASE_URL}/#/setup" >/dev/null
$ab wait '[data-testid="setup-page"]' >/dev/null
$ab wait '[data-testid="setup-provider-tree"]' >/dev/null
$ab wait '[data-testid="setup-route-route-2"]' >/dev/null
verify_route_tree
REDUCED_MOTION="$($ab eval "matchMedia('(prefers-reduced-motion: reduce)').matches")"
if [[ "$REDUCED_MOTION" != "true" ]]; then echo "FAIL: reduced motion media emulation inactive" >&2; exit 1; fi
$ab click '[data-testid="setup-simulate"]' >/dev/null
$ab wait --fn "document.querySelector('[data-testid=\"setup-simulate-progress\"]')?.textContent?.includes('Complete: 4 of 4')" >/dev/null
if [[ "$($ab eval "Boolean(document.body.textContent?.includes('Reduced motion is on.'))")" != "true" ]]; then
  echo "FAIL: reduced motion guidance missing" >&2; exit 1
fi
if [[ "$(ab_eval_str "Array.from(document.querySelectorAll('[data-testid=\"setup-simulate-step\"]')).map(el => el.dataset.state).join(',')")" != "fellThrough,fellThrough,fellThrough,last" ]]; then
  echo "FAIL: reduced motion trace did not complete immediately" >&2; exit 1
fi
$ab set media light no-preference >/dev/null
$ab open "${BASE_URL}/#/setup" >/dev/null
$ab wait '[data-testid="setup-page"]' >/dev/null
$ab wait '[data-testid="setup-provider-tree"]' >/dev/null
$ab wait '[data-testid="setup-route-route-2"]' >/dev/null
verify_route_tree
$ab click '[data-testid="setup-simulate"]' >/dev/null
$ab wait --fn "document.querySelector('[data-testid=\"setup-simulate-progress\"]')?.textContent?.includes('Complete: 4 of 4')" >/dev/null

# Mobile dark then mobile light use the saved nested tree without rebuilding.
$ab set viewport 390 844 >/dev/null
$ab open "${BASE_URL}/#/setup" >/dev/null
$ab wait '[data-testid="setup-page"]' >/dev/null
$ab wait '[data-testid="setup-provider-tree"]' >/dev/null
$ab wait '[data-testid="setup-route-route-2"]' >/dev/null
verify_route_tree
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
$ab wait '[data-testid="setup-route-route-2"]' >/dev/null
verify_route_tree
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

# Accessible tabs: roving tabindex, Arrow/Home/End and labelled panel.
check_connect_tab_contract connect-desktop-light
$ab eval "(() => { const el = document.querySelector('[data-testid=\"connect-client-tab-claude\"]'); el.focus(); el.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true })); })()" >/dev/null
$ab wait 150 >/dev/null
if [[ "$(ab_eval_str "document.activeElement?.id + '|' + document.querySelector('[role=\"tab\"][aria-selected=\"true\"]')?.id + '|' + document.getElementById('connect-client-panel')?.getAttribute('aria-labelledby')")" != "connect-client-tab-codex|connect-client-tab-codex|connect-client-tab-codex" ]]; then
  echo "FAIL: ArrowRight tab navigation failed" >&2; exit 1
fi
$ab eval "(() => { const el = document.querySelector('[data-testid=\"connect-client-tab-codex\"]'); el.dispatchEvent(new KeyboardEvent('keydown', { key: 'End', bubbles: true, cancelable: true })); })()" >/dev/null
$ab wait 120 >/dev/null
if [[ "$(ab_eval_str "document.activeElement?.id + '|' + document.querySelector('[role=\"tab\"][aria-selected=\"true\"]')?.id")" != "connect-client-tab-http|connect-client-tab-http" ]]; then
  echo "FAIL: End tab navigation failed" >&2; exit 1
fi
$ab eval "(() => { const el = document.querySelector('[data-testid=\"connect-client-tab-http\"]'); el.dispatchEvent(new KeyboardEvent('keydown', { key: 'Home', bubbles: true, cancelable: true })); })()" >/dev/null
$ab wait 120 >/dev/null
if [[ "$(ab_eval_str "document.activeElement?.id + '|' + document.querySelector('[role=\"tab\"][aria-selected=\"true\"]')?.id")" != "connect-client-tab-claude|connect-client-tab-claude" ]]; then
  echo "FAIL: Home tab navigation failed" >&2; exit 1
fi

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
INSTALL_CMD="$(ab_eval_str "document.querySelector('[aria-label=\"MCP install command\"] code')?.textContent || ''")"
if [[ "$INSTALL_CMD" != *"/v1/mcp"* || "$INSTALL_CMD" != *'$DIFFOTTER_API_TOKEN'* || "$INSTALL_CMD" == *"$TOKEN"* || "$INSTALL_CMD" != *"diffotter mcp install codex --url"* ]]; then
  echo "FAIL: install command must use the MCP endpoint and env/stdin token guidance without secrets: $INSTALL_CMD" >&2; exit 1
fi
# Verify the copied command form against an isolated home/config on the fake
# demo server: token from env, redacted preview, mode 0600 write.
mkdir -p "$CLI_HOME/codex"
env -i PATH="$PATH" HOME="$CLI_HOME" XDG_CONFIG_HOME="$CLI_XDG/config" XDG_CACHE_HOME="$CLI_XDG/cache" \
  XDG_DATA_HOME="$CLI_XDG/data" XDG_STATE_HOME="$CLI_XDG/state" TMPDIR="$CLI_TMP" \
  GNUPGHOME="$OUT_DIR/cli-gnupg" SSH_AUTH_SOCK="$OUT_DIR/cli-ssh.sock" \
  DIFFOTTER_CONFIG="$DIFFOTTER_CONFIG" DIFFOTTER_HOME="$CLI_HOME" DIFFOTTER_API_TOKEN="$TOKEN" \
  "$ROOT/bin/diffotter" mcp install codex --url "${BASE_URL}/v1/mcp" --dry-run --json > "$OUT_DIR/mcp-install-preview.json" 2> "$OUT_DIR/mcp-install-preview.err"
if grep -q "$TOKEN" "$OUT_DIR/mcp-install-preview.json" "$OUT_DIR/mcp-install-preview.err"; then echo "FAIL: install preview leaked token" >&2; exit 1; fi
if [[ -e "$CLI_HOME/.codex/config.toml" ]]; then echo "FAIL: mcp install dry-run wrote config" >&2; exit 1; fi
env -i PATH="$PATH" HOME="$CLI_HOME" XDG_CONFIG_HOME="$CLI_XDG/config" XDG_CACHE_HOME="$CLI_XDG/cache" \
  XDG_DATA_HOME="$CLI_XDG/data" XDG_STATE_HOME="$CLI_XDG/state" TMPDIR="$CLI_TMP" \
  GNUPGHOME="$OUT_DIR/cli-gnupg" SSH_AUTH_SOCK="$OUT_DIR/cli-ssh.sock" \
  DIFFOTTER_CONFIG="$DIFFOTTER_CONFIG" DIFFOTTER_HOME="$CLI_HOME" DIFFOTTER_API_TOKEN="$TOKEN" \
  "$ROOT/bin/diffotter" mcp install codex --url "${BASE_URL}/v1/mcp" > "$OUT_DIR/mcp-install.out" 2> "$OUT_DIR/mcp-install.err"
if grep -q "$TOKEN" "$OUT_DIR/mcp-install.out" "$OUT_DIR/mcp-install.err"; then echo "FAIL: install output leaked token" >&2; exit 1; fi
if ! grep -q "${BASE_URL}/v1/mcp" "$CLI_HOME/.codex/config.toml" || ! grep -q "$TOKEN" "$CLI_HOME/.codex/config.toml"; then
  echo "FAIL: isolated codex config was not written from the copied command" >&2; exit 1
fi
if [[ "$(stat -c '%a' "$CLI_HOME/.codex/config.toml")" != "600" ]]; then echo "FAIL: isolated codex config mode is not 0600" >&2; exit 1; fi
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
check_connect_tab_contract connect-desktop-dark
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
check_connect_tab_contract connect-mobile-dark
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
check_connect_tab_contract connect-mobile-light
$ab screenshot --full "$OUT_DIR/connect-mobile-light.png"

# Revoke flow: safe initial focus, Escape/cancel focus restoration, then confirm.
$ab set viewport 1440 900 >/dev/null
$ab click '[data-testid="connect-revoke-qa-demo-agent"]' >/dev/null
$ab wait '[data-testid="connect-confirm-revoke-qa-demo-agent"]' >/dev/null
if [[ "$(ab_eval_str "document.activeElement?.dataset?.testid || ''")" != "connect-cancel-revoke-qa-demo-agent" ]]; then
  echo "FAIL: revoke confirmation did not focus safe Cancel action" >&2; exit 1
fi
$ab eval "document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))" >/dev/null
$ab wait --fn "!document.querySelector('[data-testid=\"connect-confirm-revoke-qa-demo-agent\"]')" >/dev/null
if [[ "$(ab_eval_str "document.activeElement?.dataset?.testid || ''")" != "connect-revoke-qa-demo-agent" ]]; then
  echo "FAIL: Escape did not restore focus to revoke trigger" >&2; exit 1
fi
$ab click '[data-testid="connect-revoke-qa-demo-agent"]' >/dev/null
$ab wait '[data-testid="connect-confirm-revoke-qa-demo-agent"]' >/dev/null
$ab click '[data-testid="connect-cancel-revoke-qa-demo-agent"]' >/dev/null
$ab wait --fn "!document.querySelector('[data-testid=\"connect-confirm-revoke-qa-demo-agent\"]')" >/dev/null
if [[ "$(ab_eval_str "document.activeElement?.dataset?.testid || ''")" != "connect-revoke-qa-demo-agent" ]]; then
  echo "FAIL: Cancel did not restore focus to revoke trigger" >&2; exit 1
fi
$ab click '[data-testid="connect-revoke-qa-demo-agent"]' >/dev/null
$ab wait '[data-testid="connect-confirm-revoke-qa-demo-agent"]' >/dev/null
$ab click '[data-testid="connect-confirm-revoke-btn-qa-demo-agent"]' >/dev/null
$ab wait --fn "Boolean([...document.querySelectorAll('[data-testid=\"connect-agent-row-qa-demo-agent\"]')].find(r => (r.textContent || '').includes('Revoked')))" >/dev/null
if [[ "$(ab_eval_str "document.activeElement?.dataset?.testid || ''")" != "connect-reload" ]]; then
  echo "FAIL: confirmed revoke did not move focus to a safe control" >&2; exit 1
fi
echo "connect_revoke_confirm: OK"

# Copy fallback must surface failure instead of reporting Copied.
$ab eval "(() => { Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true }); document.execCommand = () => false; })()" >/dev/null
$ab click '[data-testid="connect-copy-snippet"]' >/dev/null
$ab wait --fn "document.querySelector('[data-testid=\"toast\"]')?.textContent?.includes('Copy failed')" >/dev/null
COPY_STATE="$(ab_eval_str "(() => { const toast = document.querySelector('[data-testid=\"toast\"]')?.textContent || ''; const btn = document.querySelector('[data-testid=\"connect-copy-snippet\"]')?.textContent || ''; return toast.includes('Copy failed') + '|' + !btn.includes('Copied'); })()")"
if [[ "$COPY_STATE" != "true|true" ]]; then
  echo "FAIL: copy fallback reported success or hid failure: $COPY_STATE" >&2; exit 1
fi
echo "connect_copy_fallback: OK"

# A failed agent-list fetch shows the error state, never the empty state.
$ab network route "**/v1/connect/agents*" --abort >/dev/null
$ab reload >/dev/null
$ab wait '[data-testid="connect-page"]' >/dev/null
$ab wait '[data-testid="connect-error"]' >/dev/null
$ab wait '[data-testid="connect-agents-unavailable"]' >/dev/null
if [[ "$(ab_eval_str "Boolean(document.querySelector('[data-testid=\"connect-empty\"]'))")" == "true" ]]; then
  echo "FAIL: empty state rendered under a fetch error" >&2; exit 1
fi
echo "connect_error_empty_exclusive: OK"
$ab network unroute "**/v1/connect/agents*" >/dev/null

echo "qa_agent_surface: PASS"
