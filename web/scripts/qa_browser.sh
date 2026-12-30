#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
export TMPDIR="${TMPDIR:-$HOME/.cache/gotmp}"
mkdir -p "$TMPDIR"
OUT_DIR="$ROOT/.cache/visual-qa"
mkdir -p "$OUT_DIR"
rm -f "$OUT_DIR"/v5-*.png

QA_CFG_DIR="$(mktemp -d)"
export DIFFOTTER_CONFIG="${QA_CFG_DIR}/.diffotter.config.json"
export DIFFOTTER_ENV_FILE="${QA_CFG_DIR}/operator.env"

PORT="${DIFFOTTER_QA_PORT:-18891}"
BASE_URL="http://127.0.0.1:${PORT}"
AB="agent-browser --session diffotter-qa"

"$ROOT/bin/diffotter" api serve --demo --listen "127.0.0.1:${PORT}" > "$ROOT/.cache/qa-server.log" 2>&1 &
SRV_PID=$!
cleanup() {
  kill "$SRV_PID" 2>/dev/null || true
  $AB close 2>/dev/null || true
  rm -rf "$QA_CFG_DIR"
}
trap cleanup EXIT

for _ in $(seq 1 40); do
  if curl -sf "${BASE_URL}/v1/health" >/dev/null; then
    break
  fi
  sleep 0.15
done
curl -sf "${BASE_URL}/v1/health" | grep '"version":"3.2.0"' >/dev/null
curl -sf "${BASE_URL}/v1/readyz" | grep '"status":"ready"' >/dev/null
curl -sf "${BASE_URL}/v1/metrics" | grep 'diffotter_info' >/dev/null
curl -sf "${BASE_URL}/theme-init.js" >/dev/null
HEADERS="$(curl -sI "${BASE_URL}/")"
echo "$HEADERS" | grep -iq '^x-content-type-options: nosniff'
echo "$HEADERS" | grep -iq '^x-frame-options: DENY'
echo "$HEADERS" | grep -iq '^referrer-policy: no-referrer'
CSP_HEADER="$(echo "$HEADERS" | grep -i '^content-security-policy:' | head -n1)"
echo "$CSP_HEADER" | grep -q "script-src 'self'"
echo "readyz_metrics_csp: OK"

if curl -sf "${BASE_URL}/v1/meta" | grep -q 'localRoot'; then
  echo "FAIL: demo /v1/meta leaked localRoot" >&2
  exit 1
fi
echo "demo_meta_no_localroot: OK"

curl -sf "${BASE_URL}/v1/boot" | grep '"overview"' >/dev/null
curl -sf "${BASE_URL}/v1/overview" | grep '"lanes"' >/dev/null
curl -sf "${BASE_URL}/v1/providers" | grep '"providers"' >/dev/null
curl -sf "${BASE_URL}/v1/settings/schema" | grep '"workMode"' >/dev/null
curl -sf "${BASE_URL}/v1/settings/runtime" | grep '"fields"' >/dev/null
curl -sf "${BASE_URL}/v1/usage/summary" | grep '"totalCalls"' >/dev/null
curl -sf "${BASE_URL}/v1/budgets" | grep '"budgets"' >/dev/null
curl -sf "${BASE_URL}/v1/rules" | grep '"rules"' >/dev/null
curl -sf "${BASE_URL}/v1/workspace/completion-health" | grep '"completionRate"' >/dev/null
curl -sf "${BASE_URL}/v1/workspace/cockpit" | grep '"implementationRate"' >/dev/null
curl -sf "${BASE_URL}/v1/providers/presets" | grep '"presets"' >/dev/null
echo "v3_api_smoke: OK"

check_a11y() {
  local label="$1"
  local out
  out="$($AB eval "(() => {
    const main = document.querySelector('main');
    if (!main) throw new Error('A11Y ${label}: missing <main> landmark');
    const h1s = [...document.querySelectorAll('h1')].filter((el) => {
      const s = getComputedStyle(el);
      const r = el.getBoundingClientRect();
      return s.display !== 'none' && s.visibility !== 'hidden' && r.width > 0 && r.height > 0;
    });
    if (h1s.length !== 1) throw new Error('A11Y ${label}: expected 1 visible <h1>, got ' + h1s.length);
    const badBtns = [];
    for (const el of document.querySelectorAll('button')) {
      const r = el.getBoundingClientRect();
      if (r.width === 0 || r.height === 0) continue;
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
    return 'OK h1=1 btns=ok fields=ok';
  })()")"
  echo "a11y[$label]: $out"
  if [[ "$out" != *"OK "* ]]; then
    echo "FAIL: a11y check failed for $label" >&2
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

ensure_axe() {
  local loaded
  loaded="$($AB eval "typeof axe !== 'undefined'")"
  if [[ "$loaded" != "true" ]]; then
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

# Initial boot check: Watch mode Reviews + zero duplicate /v1/overview.
$AB set viewport 1440 900 >/dev/null
$AB open "${BASE_URL}/#/overview" >/dev/null
$AB wait --load networkidle >/dev/null
$AB wait '[data-testid="overview-page"]' >/dev/null
$AB wait '[data-testid="overview-filter-bar"]' >/dev/null
$AB wait '[data-testid="overview-river"]' >/dev/null
$AB wait '[data-testid="overview-pr-list"]' >/dev/null
$AB wait '[data-testid="reviews-tab-prs"]' >/dev/null
$AB wait '[data-testid="reviews-tab-cli"]' >/dev/null
$AB wait '[data-testid="overview-connections"]' >/dev/null
$AB wait '[data-testid="overview-usage-stats"]' >/dev/null
echo "overview_connections_stats: OK"
OVERVIEW_HITS="$($AB eval "performance.getEntriesByType('resource').filter(e => e.name.includes('/v1/overview')).length")"
BOOT_HITS="$($AB eval "performance.getEntriesByType('resource').filter(e => e.name.includes('/v1/boot')).length")"
echo "startup_requests: boot=${BOOT_HITS} overview=${OVERVIEW_HITS}"
if [[ "${BOOT_HITS:-0}" -lt 1 || "${OVERVIEW_HITS:-0}" -gt 0 ]]; then
  echo "FAIL: expected boot>=1 and overview=0, got boot=${BOOT_HITS} overview=${OVERVIEW_HITS}" >&2
  exit 1
fi

# Verify Worktrees destination is reachable from primary navigation.
$AB click '[data-testid="nav-worktrees"]' >/dev/null
$AB wait '[data-testid="worktrees-page"]' >/dev/null
$AB wait '[data-testid="worktrees-connections"]' >/dev/null
$AB wait '[data-testid="worktrees-local"]' >/dev/null
check_a11y "worktrees-desktop"
check_no_overflow "worktrees-desktop"
check_axe "worktrees-desktop"
echo "worktrees_nav: OK"
$AB click '[data-testid="nav-overview"]' >/dev/null
$AB wait '[data-testid="overview-page"]' >/dev/null
echo "worktrees_back_to_overview: OK"

# Verify legacy hash redirects land on the 4-destination shell (Review look inside Settings).
check_redirect() {
  local from="$1" want="$2" sel="$3"
  $AB open "${BASE_URL}/#/${from}" >/dev/null
  $AB wait "$sel" >/dev/null
  $AB wait 150 >/dev/null
  local got
  got="$($AB eval "window.location.hash")"
  case "$got" in
    *"#/${want}"*) echo "redirect[${from} -> ${want}]: OK" ;;
    *) echo "FAIL: redirect ${from}: got hash ${got}, want #/${want}" >&2; exit 1 ;;
  esac
}
check_redirect "inbox" "overview" '[data-testid="overview-page"]'
check_redirect "reviews" "overview" '[data-testid="overview-page"]'
check_redirect "queue" "overview" '[data-testid="overview-page"]'
check_redirect "workbench" "overview" '[data-testid="overview-page"]'
check_redirect "pilot" "overview" '[data-testid="overview-page"]'
check_redirect "desk/snap_pr42_head" "review/snap_pr42_head" '[data-testid="review-desk"]'
check_redirect "quality" "stats" '[data-testid="stats-page"]'
check_redirect "digest" "stats/security" '[data-testid="stats-page"]'
check_redirect "posture" "stats/security" '[data-testid="stats-page"]'
check_redirect "usage" "stats/spend" '[data-testid="stats-page"]'
check_redirect "look" "settings/look" '[data-testid="look-page"]'
check_redirect "setup" "settings/providers" '[data-testid="settings-providers"]'
check_redirect "policy" "settings/review" '[data-testid="settings-review"]'
check_redirect "studio" "settings/review" '[data-testid="settings-review"]'
check_redirect "installations" "settings/repositories" '[data-testid="settings-repositories"]'
check_redirect "connect" "settings/integrations" '[data-testid="settings-integrations"]'
check_redirect "settings/budget" "settings/providers" '[data-testid="settings-budget"]'
check_redirect "settings/projects" "settings/repositories" '[data-testid="settings-repositories"]'
check_redirect "settings/agents" "settings/integrations" '[data-testid="settings-agents"]'

# Verify Reviews CLI tab and empty terminal snippet view.
$AB open "${BASE_URL}/#/overview" >/dev/null
$AB wait '[data-testid="mode-watch"]' >/dev/null
$AB click '[data-testid="mode-watch"]' >/dev/null
$AB wait '[data-testid="overview-pr-list"]' >/dev/null
$AB click '[data-testid="reviews-tab-cli"]' >/dev/null
$AB wait '[data-testid="overview-cli-list"]' >/dev/null
$AB screenshot --full "$OUT_DIR/v5-reviews-cli-1440-light.png"
check_a11y "reviews-cli-light-1440"
check_no_overflow "reviews-cli-light-1440"
check_axe "reviews-cli-light-1440"
$AB click '[data-testid="reviews-tab-prs"]' >/dev/null
echo "reviews_cli_tab: OK"

# Verify Watch <-> Act lens switching on BOTH Reviews and Review Desk.
$AB click '[data-testid="mode-act"]' >/dev/null
$AB wait '[data-testid="act-tab-queue"]' >/dev/null
$AB wait '[data-testid="act-tab-patch"]' >/dev/null
$AB screenshot --full "$OUT_DIR/v5-reviews-act-1440-light.png"
check_a11y "reviews-act-light-1440"
check_no_overflow "reviews-act-light-1440"
check_axe "reviews-act-light-1440"
$AB click '[data-testid="act-tab-patch"]' >/dev/null
$AB wait 250 >/dev/null
check_a11y "reviews-patch-light-1440"
$AB click '[data-testid="act-tab-queue"]' >/dev/null
echo "overview_act_desk: OK"

$AB open "${BASE_URL}/#/review/snap_pr42_head" >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait '[data-testid="batch-triage-bar"]' >/dev/null
echo "review_act_batch_visible: OK"

$AB click '[data-testid="mode-watch"]' >/dev/null
$AB wait 200 >/dev/null
BATCH_HIDDEN="$($AB eval "!document.querySelector('[data-testid=\"batch-triage-bar\"]')")"
if [[ "$BATCH_HIDDEN" != "true" ]]; then
  echo "FAIL: batch-triage-bar should be hidden in Watch mode" >&2
  exit 1
fi
echo "review_watch_readonly: OK"

# Verify provider preset connect modal opens cleanly.
$AB open "${BASE_URL}/#/settings/providers" >/dev/null
$AB wait '[data-testid="provider-preset-catalog"]' >/dev/null
$AB wait '[data-testid="providers-connected"]' >/dev/null
$AB wait 200 >/dev/null
$AB click '[data-testid="preset-anthropic"]' >/dev/null
$AB wait '[data-testid="provider-connect-dialog"]' >/dev/null
check_axe "provider-connect-dialog"
$AB press Escape >/dev/null
$AB wait 150 >/dev/null
echo "provider_preset_dialog: OK"

# Full 3-destination + Settings matrix across 1440 light/dark, 390 light/dark, 320 light.
scan_v5_matrix() {
  local label route sel shot
  while IFS='|' read -r label route sel shot; do
    [[ -z "$label" ]] && continue
    for theme in light dark; do
      $AB set viewport 1440 900 >/dev/null
      $AB open "${BASE_URL}/#/${route}" >/dev/null
      $AB wait "$sel" >/dev/null
      ensure_theme "$theme"
      $AB wait 300 >/dev/null
      $AB eval "document.querySelector('h1')?.click?.()" >/dev/null || true
      check_a11y "${label}-${theme}-1440"
      check_no_overflow "${label}-${theme}-1440"
      check_axe "${label}-${theme}-1440"
      if [[ "$shot" == "1" ]]; then
        $AB screenshot --full "$OUT_DIR/v5-${label}-1440-${theme}.png"
      fi

      $AB set viewport 390 844 >/dev/null
      $AB wait 220 >/dev/null
      check_no_overflow "${label}-${theme}-390"
      check_axe "${label}-${theme}-390"
      if [[ "$shot" == "1" && "$theme" == "light" ]]; then
        $AB screenshot --full "$OUT_DIR/v5-${label}-390-light.png"
      fi

      if [[ "$theme" == "light" ]]; then
        $AB set viewport 320 700 >/dev/null
        $AB wait 220 >/dev/null
        check_no_overflow "${label}-light-320"
        check_axe "${label}-light-320"
      fi
    done
  done <<'EOF'
reviews|overview|[data-testid="overview-pr-list"]|1
worktrees|worktrees|[data-testid="worktrees-page"]|1
review|review/snap_pr42_head|[data-testid="review-desk"]|1
dashboard|stats|[data-testid="stats-daily-chart"]|1
dashboard-delivered|stats/delivered|[data-testid="stats-page"]|1
dashboard-productivity|stats/productivity|[data-testid="stats-page"]|1
dashboard-hotspots|stats/hotspots|[data-testid="stats-page"]|0
dashboard-debt|stats/debt|[data-testid="stats-page"]|0
dashboard-spend|stats/spend|[data-testid="usage-total-spend"]|1
dashboard-security|stats/security|[data-testid="stats-page"]|0
settings-providers|settings/providers|[data-testid="provider-preset-catalog"]|1
settings-repos|settings/repositories|[data-testid="settings-repositories"]|1
settings-integrations|settings/integrations|[data-testid="settings-integrations"]|1
settings-review|settings/review|[data-testid="settings-review"]|1
settings-approval|settings/approval|[data-testid="settings-approval"]|1
settings-look|settings/look|[data-testid="look-page"]|1
settings-server|settings/server|[data-testid="settings-server"]|0
EOF
  $AB set viewport 1440 900 >/dev/null
}

scan_v5_matrix

echo "=== CONSOLE ERRORS ==="
ERRORS="$($AB errors)"
echo "$ERRORS"
if [[ -n "$ERRORS" && "$ERRORS" != "[]" && "$ERRORS" != "No errors" ]]; then
  echo "FAIL: browser console/page errors detected" >&2
  exit 1
fi
echo "=== V5 SCREENSHOTS ==="
ls -lh "$OUT_DIR"/v5-*.png
