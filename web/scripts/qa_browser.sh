#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
export TMPDIR="${TMPDIR:-$HOME/.cache/gotmp}"
mkdir -p "$TMPDIR"
OUT_DIR="$ROOT/.cache/visual-qa"
mkdir -p "$OUT_DIR"
rm -f "$OUT_DIR"/v3-*.png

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
curl -sf "${BASE_URL}/v1/health" | grep '"version":"2.3.1"' >/dev/null
curl -sf "${BASE_URL}/v1/readyz" | grep '"status":"ready"' >/dev/null
curl -sf "${BASE_URL}/v1/metrics" | grep 'diffotter_info' >/dev/null
curl -sf "${BASE_URL}/theme-init.js" >/dev/null
HEADERS="$(curl -sI "${BASE_URL}/")"
echo "$HEADERS" | grep -iq '^x-content-type-options: nosniff'
echo "$HEADERS" | grep -iq '^x-frame-options: DENY'
echo "$HEADERS" | grep -iq '^referrer-policy: no-referrer'
CSP_HEADER="$(echo "$HEADERS" | grep -i '^content-security-policy:' | head -n1)"
echo "$CSP_HEADER" | grep -q "script-src 'self'"
if echo "$CSP_HEADER" | grep -qE "script-src[^;]*'unsafe-inline'"; then
  echo "FAIL: CSP script-src must not allow 'unsafe-inline': $CSP_HEADER" >&2
  exit 1
fi
echo "readyz_metrics_csp: OK"

# R11-06: demo mode must never expose a local checkout root.
if curl -sf "${BASE_URL}/v1/meta" | grep -q 'localRoot'; then
  echo "FAIL: demo /v1/meta leaked localRoot" >&2
  exit 1
fi
echo "demo_meta_no_localroot: OK"

# V3 API smoke assertions.
curl -sf "${BASE_URL}/v1/boot" | grep '"overview"' >/dev/null
curl -sf "${BASE_URL}/v1/overview" | grep '"lanes"' >/dev/null
curl -sf "${BASE_URL}/v1/providers" | grep '"providers"' >/dev/null
curl -sf "${BASE_URL}/v1/settings/schema" | grep '"workMode"' >/dev/null
curl -sf "${BASE_URL}/v1/settings/runtime" | grep '"fields"' >/dev/null
curl -sf "${BASE_URL}/v1/usage/summary" | grep '"totalCalls"' >/dev/null
curl -sf "${BASE_URL}/v1/budgets" | grep '"budgets"' >/dev/null
curl -sf "${BASE_URL}/v1/rules" | grep '"rules"' >/dev/null
curl -sf "${BASE_URL}/v1/workspace/completion-health" | grep '"completionRate"' >/dev/null
echo "v3_api_smoke: OK"

# Verify run export endpoints directly against the live HTTP server.
curl -sf "${BASE_URL}/v1/runs/run_pr42_latest/export?format=sarif&workspace=shadow" | grep '"version": "2.1.0"' >/dev/null
curl -sf "${BASE_URL}/v1/runs/run_pr42_latest/export?format=markdown&workspace=shadow" | grep 'DiffOtter' >/dev/null
curl -sf "${BASE_URL}/v1/runs/run_pr42_latest/export?format=json&workspace=shadow" | grep '"runId"' >/dev/null
curl -sf "${BASE_URL}/v1/runs/run_pr42_latest/export?format=prompt&workspace=shadow" | grep 'DiffOtter' >/dev/null
echo "export_endpoints: OK (sarif, markdown, json, prompt)"

# R41-07: since-last-look comparison API assertions.
curl -sf "${BASE_URL}/v1/snapshots/snap_pr42_head/since-last-look" | python3 -c '
import json,sys
d=json.load(sys.stdin)
assert d["available"] is True, d
assert d["previousSnapshotId"] == "snap_pr42_prev", d
assert d["counts"]["filesChanged"] > 0 and d["counts"]["filesAdded"] > 0, d["counts"]
assert any(f["path"] == "internal/webhook/client.go" and f["change"] == "changed" and f["addedDelta"] > 0 for f in d["files"]), d["files"]
assert d["findings"]["available"] is True and d["findings"]["addedCount"] > 0, d["findings"]
'
curl -sf "${BASE_URL}/v1/snapshots/snap_pr43_clean/since-last-look" | python3 -c '
import json,sys
d=json.load(sys.stdin)
assert d["available"] is False and "no previous snapshot" in d["reason"], d
'
echo "since_last_look_api: OK"

# R30-16: grounded review Q&A API assertions against the live demo server.
ASK_HEAD="a94f3c2d88b1e60722c3481a95d11e8f7b02c410"
curl -sf -X POST "${BASE_URL}/v1/runs/run_pr42_latest/ask" -H 'Content-Type: application/json' \
  -d '{"question":"Summarize this review"}' | grep '"status":"answered"' >/dev/null
curl -sf -X POST "${BASE_URL}/v1/runs/run_pr42_latest/ask" -H 'Content-Type: application/json' \
  -d '{"question":"Summarize this review"}' | grep "${ASK_HEAD}" >/dev/null
curl -sf -X POST "${BASE_URL}/v1/runs/run_pr42_latest/ask" -H 'Content-Type: application/json' \
  -d '{"question":"explain finding f_pr42_01"}' | grep '"status":"answered"' >/dev/null
curl -sf -X POST "${BASE_URL}/v1/runs/run_pr42_latest/ask" -H 'Content-Type: application/json' \
  -d '{"question":"blorp zqx wibble"}' | grep '"refusalReason":"unsupported_question"' >/dev/null
STALE_BODY="$(curl -sf -X POST "${BASE_URL}/v1/runs/run_pr42_latest/ask" -H 'Content-Type: application/json' \
  -d '{"question":"Summarize this review","expectedHead":"9999999999999999999999999999999999999999"}')"
echo "$STALE_BODY" | grep '"refusalReason":"stale_head"' >/dev/null
echo "ask_api: OK"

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
}

# Verify initial boot on Overview (single /v1/boot hydration + river + PR list).
$AB set viewport 1440 900 >/dev/null
$AB open "${BASE_URL}/#/overview" >/dev/null
$AB wait --load networkidle >/dev/null
$AB wait '[data-testid="overview-page"]' >/dev/null
$AB wait '[data-testid="overview-river"]' >/dev/null
$AB wait '[data-testid="overview-pr-list"]' >/dev/null
echo "overview_boot: OK"

# Assert zero duplicate /v1/overview calls right after boot.
OVERVIEW_HITS="$($AB eval "performance.getEntriesByType('resource').filter(e => e.name.includes('/v1/overview')).length")"
BOOT_HITS="$($AB eval "performance.getEntriesByType('resource').filter(e => e.name.includes('/v1/boot')).length")"
echo "startup_requests: boot=${BOOT_HITS} overview=${OVERVIEW_HITS}"
if [[ "${BOOT_HITS:-0}" -lt 1 ]]; then
  echo "FAIL: expected at least 1 /v1/boot request" >&2
  exit 1
fi
if [[ "${OVERVIEW_HITS:-0}" -gt 0 ]]; then
  echo "FAIL: expected 0 duplicate /v1/overview calls on initial /v1/boot startup, got ${OVERVIEW_HITS}" >&2
  exit 1
fi

# Verify legacy hash redirects land on the consolidated V3 destinations.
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
check_redirect "queue" "reviews" '[data-testid="reviews-page"]'
check_redirect "workbench" "reviews" '[data-testid="reviews-page"]'
check_redirect "desk/snap_pr42_head" "review/snap_pr42_head" '[data-testid="review-desk"]'
check_redirect "digest" "quality" '[data-testid="quality-page"]'
check_redirect "posture" "quality" '[data-testid="quality-page"]'
check_redirect "setup" "settings/providers" '[data-testid="settings-page"]'
check_redirect "policy" "settings/review" '[data-testid="settings-page"]'
check_redirect "studio" "settings/review" '[data-testid="settings-page"]'
check_redirect "installations" "settings/projects" '[data-testid="settings-page"]'
check_redirect "connect" "settings/agents" '[data-testid="settings-page"]'

# Verify interactive controls on Review Desk, Reviews ("Try a patch"), and Review Look.
$AB open "${BASE_URL}/#/review/snap_pr42_head" >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait '[data-testid="rerun-btn"]' >/dev/null
$AB wait '[data-testid="copy-for-agent-btn"]' >/dev/null
echo "review_desk_v3_controls: OK"

$AB open "${BASE_URL}/#/reviews" >/dev/null
$AB wait '[data-testid="reviews-page"]' >/dev/null
$AB click '[data-testid="reviews-tab-patch"]' >/dev/null
$AB wait 250 >/dev/null
$AB click '[data-testid="reviews-tab-queue"]' >/dev/null
$AB wait 200 >/dev/null
echo "reviews_tabs: OK"

$AB open "${BASE_URL}/#/look" >/dev/null
$AB wait '[data-testid="look-page"]' >/dev/null
$AB wait '[data-testid="look-compare-btn"]' >/dev/null
$AB click '[data-testid="look-compare-btn"]' >/dev/null
$AB wait '[data-testid="look-compare-grid"]' >/dev/null
$AB click '[data-testid="look-compare-btn"]' >/dev/null
echo "look_compare_toggle: OK"

# Full 6-destination + Settings matrix across 1440 light/dark, 390 light/dark, 320 light.
scan_v3_matrix() {
  local label route sel shot
  while IFS='|' read -r label route sel shot; do
    [[ -z "$label" ]] && continue
    for theme in light dark; do
      $AB set viewport 1440 900 >/dev/null
      $AB open "${BASE_URL}/#/${route}" >/dev/null
      $AB wait "$sel" >/dev/null
      ensure_theme "$theme"
      $AB wait 250 >/dev/null
      check_a11y "${label}-${theme}-1440"
      check_no_overflow "${label}-${theme}-1440"
      check_axe "${label}-${theme}-1440"
      if [[ "$shot" == "1" ]]; then
        $AB screenshot --full "$OUT_DIR/v3-${label}-1440-${theme}.png"
      fi

      $AB set viewport 390 844 >/dev/null
      $AB wait 200 >/dev/null
      check_no_overflow "${label}-${theme}-390"
      check_axe "${label}-${theme}-390"
      if [[ "$shot" == "1" && "$theme" == "light" ]]; then
        $AB screenshot --full "$OUT_DIR/v3-${label}-390-light.png"
      fi

      if [[ "$theme" == "light" ]]; then
        $AB set viewport 320 700 >/dev/null
        $AB wait 200 >/dev/null
        check_no_overflow "${label}-light-320"
        check_axe "${label}-light-320"
      fi
    done
  done <<'EOF'
overview|overview|[data-testid="overview-page"]|1
reviews|reviews|[data-testid="reviews-page"]|1
review|review/snap_pr42_head|[data-testid="review-desk"]|1
look|look|[data-testid="look-page"]|1
quality|quality|[data-testid="quality-page"]|1
usage|usage|[data-testid="usage-page"]|1
settings-providers|settings/providers|[data-testid="settings-page"]|1
settings-review|settings/review|[data-testid="settings-page"]|1
settings-budget|settings/budget|[data-testid="settings-page"]|1
settings-projects|settings/projects|[data-testid="settings-page"]|0
settings-agents|settings/agents|[data-testid="settings-page"]|0
settings-server|settings/server|[data-testid="settings-page"]|1
EOF
  $AB set viewport 1440 900 >/dev/null
}

scan_v3_matrix

echo "=== CONSOLE ERRORS ==="
ERRORS="$($AB errors)"
echo "$ERRORS"
if [[ -n "$ERRORS" && "$ERRORS" != "[]" && "$ERRORS" != "No errors" ]]; then
  echo "FAIL: browser console/page errors detected" >&2
  exit 1
fi
echo "=== V3 SCREENSHOTS ==="
ls -lh "$OUT_DIR"/v3-*.png
