#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
export TMPDIR="${TMPDIR:-$HOME/.cache/gotmp}"
mkdir -p "$TMPDIR"
OUT_DIR="$ROOT/.cache/visual-qa"
mkdir -p "$OUT_DIR"
rm -f "$OUT_DIR"/providers-*.png

PORT_LEGACY="${DIFFOTTER_PROVIDERS_QA_PORT:-18898}"
PORT_DEMO="${DIFFOTTER_PROVIDERS_DEMO_QA_PORT:-18899}"
BASE_LEGACY="http://127.0.0.1:${PORT_LEGACY}"
BASE_DEMO="http://127.0.0.1:${PORT_DEMO}"
AB="agent-browser --session diffotter-providers-qa"
TMP_REPO="$(mktemp -d)"
STATE_DIR="$(mktemp -d)"
CFG_LEGACY="$(mktemp -d)"
CFG_DEMO="$(mktemp -d)"
STATE_FILE="$STATE_DIR/state.json"
SRV_LEGACY=""
SRV_DEMO=""

cleanup() {
  for pid in "$SRV_LEGACY" "$SRV_DEMO"; do
    if [[ -n "$pid" ]]; then
      kill "$pid" 2>/dev/null || true
      wait "$pid" 2>/dev/null || true
    fi
  done
  $AB close 2>/dev/null || true
  rm -rf "$TMP_REPO" "$STATE_DIR" "$CFG_LEGACY" "$CFG_DEMO"
}
trap cleanup EXIT

if [[ ! -x "$ROOT/bin/diffotter" ]]; then
  echo "FAIL: bin/diffotter missing; run 'just build' first" >&2
  exit 1
fi

(
  cd "$TMP_REPO"
  git init -q
  git branch -m main 2>/dev/null || true
  git config user.email "qa@example.com"
  git config user.name "QA Bot"
  printf 'print("hello")\n' > sample.py
  git add sample.py
  git commit -q -m "baseline"
  printf 'print("hello world")\n' > sample.py
  git add sample.py
)

(
  cd "$TMP_REPO"
  exec env \
    DIFFOTTER_CONFIG="${CFG_LEGACY}/config.json" \
    DIFFOTTER_ENV_FILE="${CFG_LEGACY}/operator.env" \
    DIFFOTTER_PROVIDER_URL="https://openrouter.ai/api/v1/chat/completions" \
    DIFFOTTER_PROVIDER_MODEL="vendor/primary:free" \
    DIFFOTTER_PROVIDER_API_KEY="sk-or-providers-qa-secret" \
    DIFFOTTER_PROVIDER_FREE_ONLY="true" \
    DIFFOTTER_PROVIDER_FALLBACK_MODELS="vendor/fallback-a:free,vendor/fallback-b:free" \
    "$ROOT/bin/diffotter" ui --local --staged --state-file "$STATE_FILE" --listen "127.0.0.1:${PORT_LEGACY}" > "$ROOT/.cache/qa-providers-legacy.log" 2>&1
) &
SRV_LEGACY=$!

(
  exec env \
    DIFFOTTER_CONFIG="${CFG_DEMO}/config.json" \
    DIFFOTTER_ENV_FILE="${CFG_DEMO}/operator.env" \
    "$ROOT/bin/diffotter" api serve --demo --listen "127.0.0.1:${PORT_DEMO}" > "$ROOT/.cache/qa-providers-demo.log" 2>&1
) &
SRV_DEMO=$!

for _ in $(seq 1 80); do
  if curl -sf "${BASE_LEGACY}/v1/health" >/dev/null && curl -sf "${BASE_DEMO}/v1/health" >/dev/null; then
    break
  fi
  sleep 0.15
done
curl -sf "${BASE_LEGACY}/v1/health" | grep '"version":"3.2.0"' >/dev/null
curl -sf "${BASE_DEMO}/v1/health" | grep '"version":"3.2.0"' >/dev/null

ensure_axe() {
  if [[ "$($AB eval "typeof axe !== 'undefined'")" != "true" ]]; then
    cat "$ROOT/web/node_modules/axe-core/axe.min.js" | $AB eval --stdin >/dev/null
  fi
}

check_axe() {
  local label="$1"
  ensure_axe
  local out
  out="$(cat <<'JS' | $AB eval --stdin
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
  out="$($AB eval "(() => { const s = document.documentElement.scrollWidth, w = window.innerWidth; if (s > w + 1) throw new Error('OVERFLOW ${label}: ' + s + '>' + w); return 'OK ' + s + '/' + w; })()")"
  echo "overflow[$label]: $out"
  if [[ "$out" != *"OK "* ]]; then
    echo "FAIL: overflow check failed for $label" >&2
    exit 1
  fi
}

ensure_theme() {
  local want="$1"
  local is_dark
  is_dark="$($AB eval "document.documentElement.classList.contains('dark')")"
  if [[ "$want" == "dark" && "$is_dark" != "true" ]]; then
    $AB click '[data-testid="theme-toggle"]' >/dev/null
    $AB wait 250 >/dev/null
  elif [[ "$want" == "light" && "$is_dark" != "false" ]]; then
    $AB click '[data-testid="theme-toggle"]' >/dev/null
    $AB wait 250 >/dev/null
  fi
  $AB hover 'h1' >/dev/null 2>&1 || true
}

assert_js() {
  local label="$1"
  local out
  out="$($AB eval --stdin)"
  echo "$label: $out"
  if [[ "$out" != *"OK"* ]]; then
    echo "FAIL: $label -> $out" >&2
    exit 1
  fi
}

# 1. Legacy OpenRouter ENV setup is visible and active on the fresh local server.
$AB set viewport 1440 900 >/dev/null
$AB open "${BASE_LEGACY}/#/settings/providers" >/dev/null
$AB wait '[data-testid="settings-providers"]' >/dev/null
$AB wait 700 >/dev/null
ensure_theme dark

assert_js "legacy_openrouter_visible" <<'JS'
(() => {
  const card = document.querySelector('[data-testid="providers-legacy"]');
  if (!card) throw new Error('missing operator/legacy provider card');
  const text = card.innerText;
  for (const needle of ['OpenRouter', 'Active', 'Operator ENV / config', 'Zero-price only', 'vendor/primary:free', 'vendor/fallback-a:free', 'vendor/fallback-b:free']) {
    if (!text.includes(needle)) throw new Error('legacy card missing ' + needle);
  }
  const source = document.querySelector('[data-testid="provider-stat-source"]')?.innerText || '';
  if (!source.includes('Operator ENV') || !source.includes('3 models')) throw new Error('active setup stat: ' + source);
  const legacyLogo = card.querySelector('[data-testid="provider-logo-openrouter"] .provider-logo');
  if (!legacyLogo) throw new Error('missing OpenRouter logo');
  const mask = getComputedStyle(legacyLogo).maskImage || getComputedStyle(legacyLogo).webkitMaskImage;
  if (!mask.includes('/brand/providers/openrouter.svg')) throw new Error('logo mask: ' + mask);
  const chain = card.querySelector('[data-testid="legacy-fallback-chain"]');
  if (!chain || chain.querySelectorAll('li').length !== 3) throw new Error('fallback chain rows missing');
  if (!chain.querySelector('[data-testid="model-icon-custom"] .provider-logo')) throw new Error('fallback model icon missing');
  if (!card.innerText.includes('Configured fallback chain')) throw new Error('fallback chain heading missing');
  if (document.querySelectorAll('[data-testid^="preset-"]').length !== 16) throw new Error('preset count mismatch');
  return 'OK legacy active OpenRouter';
})()
JS
META_LEGACY="$(curl -sf "${BASE_LEGACY}/v1/meta")"
for needle in '"providerSource":"environment"' '"providerName":"OpenRouter"' '"primaryModel":"vendor/primary:free"' '"modelCount":3' '"providerFreeOnly":true' '"fallbackModels":["vendor/fallback-a:free","vendor/fallback-b:free"]'; do
  if [[ "$META_LEGACY" != *"$needle"* ]]; then
    echo "FAIL: /v1/meta missing $needle: $META_LEGACY" >&2
    exit 1
  fi
done
echo "meta_legacy_chain: OK"
$AB screenshot "$OUT_DIR/providers-legacy-1440-dark.png" >/dev/null
check_no_overflow "providers-legacy-1440-dark"
check_axe "providers-legacy-1440-dark"

# Catalog category/search filter and modal with logo.
$AB click '[data-testid="provider-catalog-local"]' >/dev/null
$AB wait 250 >/dev/null
assert_js "catalog_local_filter" <<'JS'
(() => {
  const ids = [...document.querySelectorAll('[data-testid^="preset-"]')].map((e) => e.dataset.testid);
  if (ids.length !== 3) throw new Error('local presets: ' + ids.join(','));
  if (!ids.includes('preset-ollama') || !ids.includes('preset-lmstudio') || !ids.includes('preset-local-command')) throw new Error('local presets missing');
  return 'OK local=3';
})()
JS
$AB click '[data-testid="provider-catalog-all"]' >/dev/null
$AB fill '[data-testid="provider-preset-search"]' 'openrouter' >/dev/null
$AB wait 250 >/dev/null
assert_js "catalog_search" <<'JS'
(() => {
  const ids = [...document.querySelectorAll('[data-testid^="preset-"]')].map((e) => e.dataset.testid);
  if (ids.length !== 1 || ids[0] !== 'preset-openrouter') throw new Error('search results: ' + ids.join(','));
  return 'OK search';
})()
JS
$AB click '[data-testid="preset-openrouter"]' >/dev/null
$AB wait '[data-testid="provider-connect-dialog"]' >/dev/null
$AB wait 250 >/dev/null
assert_js "openrouter_modal" <<'JS'
(() => {
  const dlg = document.querySelector('[data-testid="provider-connect-dialog"]');
  if (!dlg) throw new Error('missing dialog');
  if (!dlg.innerText.includes('Connect OpenRouter')) throw new Error('dialog title');
  if (!dlg.querySelector('[data-testid="provider-logo-openrouter"]')) throw new Error('missing modal logo');
  const freeOnly = dlg.querySelector('[aria-label="Zero-price models only"]');
  if (freeOnly?.getAttribute('aria-checked') !== 'true') throw new Error('openrouter should default to zero-price only');
  return 'OK modal';
})()
JS
check_axe "providers-modal"
$AB press Escape >/dev/null
$AB wait 250 >/dev/null
$AB eval "document.querySelector('main').scrollTop = 0" >/dev/null
$AB wait 150 >/dev/null
$AB fill '[data-testid="provider-preset-search"]' '' >/dev/null
$AB wait 250 >/dev/null

# Routing tab legacy chain + axe.
$AB click '[data-testid="providers-tab-routing"]' >/dev/null
$AB wait 450 >/dev/null
assert_js "legacy_routing_chain" <<'JS'
(() => {
  const panel = document.querySelector('[data-testid="legacy-routing"]');
  if (!panel) throw new Error('missing legacy routing panel');
  const text = panel.innerText;
  for (const m of ['vendor/primary:free', 'vendor/fallback-a:free', 'vendor/fallback-b:free']) {
    if (!text.includes(m)) throw new Error('routing missing ' + m);
  }
  return 'OK routing';
})()
JS
$AB screenshot "$OUT_DIR/providers-legacy-routing-1440-dark.png" >/dev/null
check_axe "providers-legacy-routing"

# Budget tab save + edit.
$AB click '[data-testid="providers-tab-budget"]' >/dev/null
$AB wait 500 >/dev/null
$AB fill '#bud-monthly' '25' >/dev/null
$AB fill '#bud-pr' '1.50' >/dev/null
$AB click '[data-testid="budget-save-btn"]' >/dev/null
$AB wait 900 >/dev/null
assert_js "budget_save" <<'JS'
(() => {
  const row = document.querySelector('[data-testid="budget-row-workspace"]');
  if (!row) throw new Error('missing saved workspace budget row');
  const text = row.innerText;
  if (!text.includes('$25.00/mo') || !text.includes('$1.50/PR')) throw new Error('budget row: ' + text);
  if (!document.querySelector('[data-testid="budget-month-spend"]')) throw new Error('missing budget spend plate');
  return 'OK budget saved';
})()
JS
$AB screenshot "$OUT_DIR/providers-budget-1440-dark.png" >/dev/null
check_axe "providers-budget"

# Import legacy setup into managed providers, preserving 3-model order.
$AB click '[data-testid="providers-tab-list"]' >/dev/null
$AB wait 450 >/dev/null
$AB click '[data-testid="import-legacy-providers"]' >/dev/null
$AB wait 1400 >/dev/null
assert_js "import_legacy_managed" <<'JS'
(() => {
  const connected = document.querySelector('[data-testid="providers-connected"]');
  if (!connected) throw new Error('missing managed providers section after import');
  const rows = [...connected.querySelectorAll(':scope > ul > li')];
  if (rows.length !== 3) throw new Error('managed rows = ' + rows.length);
  const names = rows.map((r) => r.innerText);
  for (const m of ['OpenRouter (vendor/primary:free)', 'OpenRouter (vendor/fallback-a:free)', 'OpenRouter (vendor/fallback-b:free)']) {
    if (!names.some((n) => n.includes(m))) throw new Error('missing imported provider ' + m);
  }
  if (!rows[0].querySelector('[data-testid="provider-logo-openrouter"]')) throw new Error('missing imported provider logo');
  const legacyText = document.querySelector('[data-testid="providers-legacy"]')?.innerText || '';
  if (!legacyText.includes('Standby')) throw new Error('legacy card should be standby after import');
  const source = document.querySelector('[data-testid="provider-stat-source"]')?.innerText || '';
  if (!source.includes('Managed providers') || !source.includes('3 of 3 enabled')) throw new Error('active source stat: ' + source);
  return 'OK imported=3';
})()
JS
$AB screenshot "$OUT_DIR/providers-managed-1440-dark.png" >/dev/null
check_no_overflow "providers-managed-1440-dark"
check_axe "providers-managed-1440-dark"

# Models expand + price editor in managed provider card.
$AB eval "(() => { const b=[...document.querySelectorAll('[data-testid=\"providers-connected\"] button')].find(x=>x.textContent.trim()==='Models'); if(!b) throw new Error('no Models button'); b.click(); return 'OK'; })()" >/dev/null
$AB wait 700 >/dev/null
assert_js "imported_models_and_price_editor" <<'JS'
(() => {
  const section = document.querySelector('[data-testid="providers-connected"]');
  const text = section?.innerText || '';
  if (!text.includes('vendor/primary:free')) throw new Error('imported model not visible: ' + text.slice(0, 200));
  const edit = [...section.querySelectorAll('button')].find((b) => b.textContent.trim() === 'Edit price');
  if (!edit) throw new Error('missing model price editor');
  edit.click();
  return 'OK model price editor';
})()
JS
$AB wait 200 >/dev/null
$AB fill 'input[id$="-in"]' '0.25' >/dev/null
$AB fill 'input[id$="-out"]' '0.75' >/dev/null
$AB eval "(() => { const b=[...document.querySelectorAll('[data-testid=\"providers-connected\"] button')].find(x=>x.textContent.trim()==='Save'); if(!b) throw new Error('no save price'); b.click(); return 'OK'; })()" >/dev/null
$AB wait 1000 >/dev/null
assert_js "model_price_saved" <<'JS'
(() => {
  const text = document.querySelector('[data-testid="providers-connected"]')?.innerText || '';
  if (!text.includes('$0.25') || !text.includes('$0.75') || !text.includes('manual')) throw new Error('saved price not shown: ' + text.slice(0, 300));
  return 'OK price saved';
})()
JS

# Managed routing chain + failover triggers save.
$AB click '[data-testid="providers-tab-routing"]' >/dev/null
$AB wait 500 >/dev/null
assert_js "managed_routing_and_triggers" <<'JS'
(() => {
  const steps = [...document.querySelectorAll('[data-testid="providers-routing"] ol > li')];
  if (steps.length !== 3) throw new Error('routing steps = ' + steps.length);
  if (!steps[0].innerText.includes('OpenRouter (vendor/primary:free)')) throw new Error('routing order: ' + steps[0].innerText);
  const triggers = document.querySelector('[data-testid="provider-failover-triggers"]');
  if (!triggers || triggers.querySelectorAll('[role="checkbox"]').length !== 7) throw new Error('missing failover triggers');
  return 'OK chain=3 triggers=7';
})()
JS
$AB click '[aria-label="Failover on Timeout"]' >/dev/null
$AB wait 200 >/dev/null
$AB eval "(() => { const b=[...document.querySelectorAll('[data-testid=\"provider-failover-triggers\"] button')].find(x=>x.textContent.includes('Save triggers')); if(!b) throw new Error('no save triggers'); b.click(); return 'OK'; })()" >/dev/null
$AB wait 900 >/dev/null
ROUTING_JSON="$(curl -sf "${BASE_LEGACY}/v1/providers/routing?workspace=local")"
if ! echo "$ROUTING_JSON" | grep -q '"timeout":false'; then
  echo "FAIL: failover timeout condition was not saved: $ROUTING_JSON" >&2
  exit 1
fi
echo "failover_condition_saved: OK"
# Restore timeout for clean state.
$AB click '[aria-label="Failover on Timeout"]' >/dev/null
$AB wait 200 >/dev/null
$AB eval "(() => { const b=[...document.querySelectorAll('[data-testid=\"provider-failover-triggers\"] button')].find(x=>x.textContent.includes('Save triggers')); if(!b) throw new Error('no save triggers'); b.click(); return 'OK'; })()" >/dev/null
$AB wait 900 >/dev/null
$AB screenshot "$OUT_DIR/providers-routing-1440-dark.png" >/dev/null
check_axe "providers-routing-managed"

# Legacy providers page in light theme and narrow widths.
$AB click '[data-testid="providers-tab-list"]' >/dev/null
$AB wait 400 >/dev/null
ensure_theme light
$AB wait 250 >/dev/null
$AB screenshot "$OUT_DIR/providers-managed-1440-light.png" >/dev/null
check_axe "providers-managed-1440-light"
for theme in dark light; do
  $AB set viewport 390 844 >/dev/null
  ensure_theme "$theme"
  $AB wait 350 >/dev/null
  assert_js "providers_mobile_fit_${theme}" <<'JS'
(() => {
  const root = document.querySelector('[data-testid="settings-providers"]');
  if (!root) throw new Error('missing providers root');
  const r = root.getBoundingClientRect();
  if (r.right > innerWidth + 1 || r.width > innerWidth) throw new Error('providers content clipped: ' + r.left + '-' + r.right);
  const aside = document.querySelector('aside');
  if (aside && aside.getBoundingClientRect().right > innerWidth + 1) throw new Error('settings aside wider than viewport');
  return 'OK mobile fit';
})()
JS
  $AB screenshot --full "$OUT_DIR/providers-390-${theme}.png" >/dev/null
  check_no_overflow "providers-390-${theme}"
  check_axe "providers-390-${theme}"
  $AB set viewport 320 640 >/dev/null
  $AB wait 250 >/dev/null
  check_no_overflow "providers-320-${theme}"
  check_axe "providers-320-${theme}"
done
$AB set viewport 1440 900 >/dev/null

# 2. Demo provider cards + spend/usage stats.
$AB open "${BASE_DEMO}/#/settings/providers" >/dev/null
$AB wait '[data-testid="providers-connected"]' >/dev/null
$AB wait '[data-testid="provider-preset-catalog"]' >/dev/null
ensure_theme dark
$AB wait 600 >/dev/null
assert_js "demo_managed_providers_and_stats" <<'JS'
(() => {
  const rows = [...document.querySelectorAll('[data-testid="providers-connected"] > ul > li')];
  if (rows.length !== 3) throw new Error('demo provider rows = ' + rows.length);
  if (rows.filter((r) => r.querySelector('[data-testid^="provider-logo-"]')).length !== 3) throw new Error('demo provider logos missing');
  const spend = document.querySelector('[data-testid="provider-stat-spend"]')?.innerText || '';
  if (!spend.includes('$') || !spend.includes('calls')) throw new Error('demo spend stat: ' + spend);
  const reliability = document.querySelector('[data-testid="provider-stat-reliability"]')?.innerText || '';
  if (!reliability.includes('100%')) throw new Error('demo reliability stat: ' + reliability);
  return 'OK demo providers + stats';
})()
JS
$AB screenshot "$OUT_DIR/providers-demo-1440-dark.png" >/dev/null
check_no_overflow "providers-demo-1440-dark"
check_axe "providers-demo-1440-dark"
ensure_theme light
$AB wait 250 >/dev/null
$AB screenshot "$OUT_DIR/providers-demo-1440-light.png" >/dev/null
check_axe "providers-demo-1440-light"

$AB open "${BASE_DEMO}/#/stats/spend" >/dev/null
$AB wait '[data-testid="usage-page"]' >/dev/null
ensure_theme dark
$AB wait 700 >/dev/null
assert_js "usage_provider_breakdown_and_reliability" <<'JS'
(() => {
  const strip = document.querySelector('[data-testid="usage-reliability-strip"]');
  if (!strip) throw new Error('missing reliability strip');
  const text = strip.innerText;
  for (const needle of ['success rate', 'avg latency', 'tokens', 'priced calls']) {
    if (!text.includes(needle)) throw new Error('reliability strip missing ' + needle);
  }
  const tabs = [...document.querySelectorAll('[role="group"][aria-label="Usage breakdown"] button')].map((b) => b.textContent.trim());
  if (!tabs.includes('By provider')) throw new Error('missing By provider tab: ' + tabs.join('|'));
  const tab = [...document.querySelectorAll('[role="group"][aria-label="Usage breakdown"] button')].find((b) => b.textContent.trim() === 'By provider');
  tab.click();
  return 'OK reliability + provider tab';
})()
JS
$AB wait 300 >/dev/null
assert_js "usage_provider_table" <<'JS'
(() => {
  const table = document.querySelector('[aria-label="Usage breakdown table"]');
  if (!table) throw new Error('missing provider breakdown table');
  if (!table.querySelectorAll('tbody tr').length) throw new Error('provider breakdown table is empty');
  const headers = [...table.querySelectorAll('th')].map((h) => h.textContent.trim());
  if (!headers.includes('Avg latency')) throw new Error('missing Avg latency column: ' + headers.join('|'));
  return 'OK provider rows';
})()
JS
$AB screenshot "$OUT_DIR/providers-usage-1440-dark.png" >/dev/null
check_no_overflow "providers-usage-1440-dark"
check_axe "providers-usage-1440-dark"
ensure_theme light
$AB wait 250 >/dev/null
check_axe "providers-usage-1440-light"
for theme in dark light; do
  $AB set viewport 390 844 >/dev/null
  ensure_theme "$theme"
  $AB wait 300 >/dev/null
  check_no_overflow "providers-usage-390-${theme}"
  check_axe "providers-usage-390-${theme}"
done
$AB set viewport 1440 900 >/dev/null

echo "=== PROVIDERS CONSOLE ERRORS ==="
ERRORS="$($AB errors)"
echo "$ERRORS"
if [[ -n "$ERRORS" && "$ERRORS" != "[]" && "$ERRORS" != "No errors" ]]; then
  echo "FAIL: browser console/page errors detected" >&2
  exit 1
fi
echo "=== PROVIDERS SCREENSHOTS ==="
ls -lh "$OUT_DIR"/providers-*.png
