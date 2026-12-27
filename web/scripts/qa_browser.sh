#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
export TMPDIR="${TMPDIR:-$HOME/.cache/gotmp}"
mkdir -p "$TMPDIR"
OUT_DIR="$ROOT/.cache/visual-qa"
mkdir -p "$OUT_DIR"
rm -f "$OUT_DIR"/denied-*.png "$OUT_DIR"/desk-*.png "$OUT_DIR"/digest-*.png \
  "$OUT_DIR"/posture-*.png "$OUT_DIR"/queue-*.png \
  "$OUT_DIR"/empty-*.png "$OUT_DIR"/inbox-*.png "$OUT_DIR"/installations-*.png \
  "$OUT_DIR"/pilot-*.png "$OUT_DIR"/policy-*.png "$OUT_DIR"/publish-*.png \
  "$OUT_DIR"/setup-*.png "$OUT_DIR"/workbench-*.png "$OUT_DIR"/team-*.png \
  "$OUT_DIR"/landing-*.png "$OUT_DIR"/studio-*.png

QA_CFG_DIR="$(mktemp -d)"
export DIFFOTTER_CONFIG="${QA_CFG_DIR}/.diffotter.config.json"

PORT="${DIFFOTTER_QA_PORT:-18891}"
BASE_URL="http://127.0.0.1:${PORT}"
AB="agent-browser --session diffotter-qa"

"$ROOT/bin/diffotter" api serve --demo --listen "127.0.0.1:${PORT}" > "$ROOT/.cache/qa-server.log" 2>&1 &
SRV_PID=$!
TEAM_SRV_PID=""
QA_PG_DIR=""
QA_PG_SOCK=""
QA_PG_BIN=""
cleanup() {
  kill "$SRV_PID" 2>/dev/null || true
  if [[ -n "$TEAM_SRV_PID" ]]; then kill "$TEAM_SRV_PID" 2>/dev/null || true; fi
  if [[ -n "$QA_PG_BIN" && -n "$QA_PG_DIR" ]]; then
    "$QA_PG_BIN/pg_ctl" -D "$QA_PG_DIR/db" -m fast -w stop >/dev/null 2>&1 || true
  fi
  $AB close 2>/dev/null || true
  rm -rf "$QA_CFG_DIR"
  if [[ -n "$QA_PG_DIR" ]]; then rm -rf "$QA_PG_DIR"; fi
  if [[ -n "$QA_PG_SOCK" ]]; then rm -rf "$QA_PG_SOCK"; fi
}
trap cleanup EXIT

for _ in $(seq 1 40); do
  if curl -sf "${BASE_URL}/v1/health" >/dev/null; then
    break
  fi
  sleep 0.15
done
curl -sf "${BASE_URL}/v1/health" | grep '"version":"2.2.0"' >/dev/null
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

# Verify run export endpoints directly against the live HTTP server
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
  -d '{"question":"explain finding f_pr42_01"}' | grep '"kind":"file"' >/dev/null
curl -sf -X POST "${BASE_URL}/v1/runs/run_pr42_latest/ask" -H 'Content-Type: application/json' \
  -d '{"question":"blorp zqx wibble"}' | grep '"refusalReason":"unsupported_question"' >/dev/null
curl -sf -X POST "${BASE_URL}/v1/runs/run_pr42_latest/ask" -H 'Content-Type: application/json' \
  -d '{"question":"explain finding f_zzz_999"}' | grep '"refusalReason":"unknown_finding"' >/dev/null
# Stale head pin refuses without leaking the stored head.
STALE_BODY="$(curl -sf -X POST "${BASE_URL}/v1/runs/run_pr42_latest/ask" -H 'Content-Type: application/json' \
  -d '{"question":"Summarize this review","expectedHead":"9999999999999999999999999999999999999999"}')"
echo "$STALE_BODY" | grep '"refusalReason":"stale_head"' >/dev/null
if echo "$STALE_BODY" | grep "${ASK_HEAD}" >/dev/null; then
  echo "FAIL: stale_head refusal leaked the stored head SHA" >&2
  exit 1
fi
# Matching pins answer; oversized question is 400; unknown run is 404.
curl -sf -X POST "${BASE_URL}/v1/runs/run_pr42_latest/ask" -H 'Content-Type: application/json' \
  -d "{\"question\":\"Summarize this review\",\"expectedHead\":\"${ASK_HEAD}\"}" | grep '"status":"answered"' >/dev/null
LONG_Q="$(printf 'a%.0s' $(seq 1 2001))"
CODE="$(curl -s -o /dev/null -w '%{http_code}' -X POST "${BASE_URL}/v1/runs/run_pr42_latest/ask" -H 'Content-Type: application/json' \
  -d "{\"question\":\"${LONG_Q}\"}")"
[[ "$CODE" == "400" ]] || { echo "FAIL: oversized question returned $CODE, want 400" >&2; exit 1; }
CODE="$(curl -s -o /dev/null -w '%{http_code}' -X POST "${BASE_URL}/v1/runs/run_missing/ask" -H 'Content-Type: application/json' \
  -d '{"question":"Summarize"}')"
[[ "$CODE" == "404" ]] || { echo "FAIL: unknown run returned $CODE, want 404" >&2; exit 1; }
# Provider request refused when unconfigured.
curl -sf -X POST "${BASE_URL}/v1/runs/run_pr42_latest/ask" -H 'Content-Type: application/json' \
  -d '{"question":"Summarize this review","provider":true}' | grep '"refusalReason":"provider_not_configured"' >/dev/null
echo "ask_api: OK (answered, citations, refusals, stale_head, bounds, provider)"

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

scan_axe_matrix() {
  local label route sel theme geom w h
  while IFS='|' read -r label route sel; do
    [[ -z "$label" ]] && continue
    for theme in light dark; do
      $AB set viewport 1440 900 >/dev/null
      $AB open "${BASE_URL}/#/${route}" >/dev/null
      $AB wait "$sel" >/dev/null
      ensure_theme "$theme"
      $AB wait 250 >/dev/null
      for geom in "1440 900" "390 844" "320 640"; do
        w="${geom%% *}"
        h="${geom##* }"
        $AB set viewport "$w" "$h" >/dev/null
        $AB wait 200 >/dev/null
        check_axe "${label}-${theme}-${w}"
      done
    done
  done <<'EOF'
inbox|inbox|[data-testid="inbox-list"]
queue|queue|[data-testid="queue-page"]
desk|desk/snap_pr42_head|[data-testid="review-desk"]
workbench|workbench|[data-testid="workbench-results"]
digest|digest|[data-testid="digest-page"]
posture|posture|[data-testid="posture-page"]
policy|policy|[data-testid="policy-page"]
installations|installations|[data-testid="installations-page"]
pilot|pilot|[data-testid="pilot-page"]
setup|setup|[data-testid="setup-page"]
studio|studio|[data-testid="studio-page"]
look|look|[data-testid="look-page"]
EOF
  $AB set viewport 1440 900 >/dev/null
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

pick_select() {
  local testid="$1" value="$2"
  $AB eval "document.querySelector('[data-testid=\"${testid}\"]')?.click()" >/dev/null
  $AB wait --fn "!!document.querySelector('[data-select-popover=\"${testid}\"]')" >/dev/null
  $AB eval "(() => { const target = Array.from(document.querySelectorAll('[data-select-value]')).find((el) => el.getAttribute('data-select-value') === '${value}'); if (!target) throw new Error('option not found: ${value}'); target.click(); return ''; })()" >/dev/null
  $AB wait --fn "!document.querySelector('[data-select-popover=\"${testid}\"]')" >/dev/null
}
pick_select_index() {
  local testid="$1" idx="$2"
  $AB eval "document.querySelector('[data-testid=\"${testid}\"]')?.click()" >/dev/null
  $AB wait --fn "!!document.querySelector('[data-select-popover=\"${testid}\"]')" >/dev/null
  $AB eval "(() => { const options = Array.from(document.querySelectorAll('[data-select-value]')); if (!options[${idx}]) throw new Error('option index missing: ${idx}'); options[${idx}].click(); return ''; })()" >/dev/null
  $AB wait --fn "!document.querySelector('[data-select-popover=\"${testid}\"]')" >/dev/null
}

tab_to_testid() {
  local prefix="$1"
  local max="${2:-220}"
  local cur
  for _ in $(seq 1 "$max"); do
    cur="$($AB eval "document.activeElement?.getAttribute('data-testid') || ''")"
    case "$cur" in
      *"$prefix"*) return 0 ;;
    esac
    $AB press Tab >/dev/null
  done
  echo "FAIL: keyboard Tab never reached testid prefix $prefix (active=${cur:-none}, matches=$($AB eval "document.querySelectorAll('[data-testid*=\"${prefix}\"]').length"))" >&2
  exit 1
}

dismiss_toast() {
  $AB eval "(() => { const btn = document.querySelector('[data-testid=\"toast-dismiss\"]'); if (btn) btn.click(); })()" >/dev/null || true
  $AB wait 120 >/dev/null
}

$AB set viewport 1440 900 >/dev/null
$AB open "$BASE_URL" >/dev/null
$AB wait --load networkidle >/dev/null
$AB wait '[data-testid="inbox-list"]' >/dev/null

# Verify PR metadata title renders on Inbox
INBOX_HAS_TITLE="$($AB eval "document.body.innerText.includes('Add 30s webhook HTTP timeout')")"
echo "inbox_pr_title: $INBOX_HAS_TITLE"
if [[ "$INBOX_HAS_TITLE" != "true" ]]; then
  echo "FAIL: expected PR #42 title on Inbox" >&2
  exit 1
fi

# Verify spectrum click-filtering and compact toggle on Inbox
ensure_theme light
$AB wait 350 >/dev/null
check_no_overflow inbox-desktop-light
check_a11y inbox
$AB press Tab >/dev/null
TAB_ACTIVE="$($AB eval "document.activeElement ? document.activeElement.tagName : 'NONE'")"
TAB_ACTIVE="${TAB_ACTIVE//\"/}"
echo "keyboard_tab_focus: $TAB_ACTIVE"
if [[ "$TAB_ACTIVE" == "BODY" || "$TAB_ACTIVE" == "NONE" ]]; then
  echo "FAIL: keyboard Tab did not move focus off document.body" >&2
  exit 1
fi
$AB screenshot --full "$OUT_DIR/inbox-desktop-light.png"

$AB click '[data-testid="sidebar-collapse-btn"]' >/dev/null
$AB wait 220 >/dev/null
$AB click '[data-testid="sidebar-collapse-btn"]' >/dev/null
$AB wait 220 >/dev/null

$AB click '[data-testid="inbox-view-compact"]' >/dev/null
$AB wait 150 >/dev/null
$AB click '[aria-label="Card view"]' >/dev/null
$AB wait 150 >/dev/null

$AB click '[data-testid="spectrum-attention"]' >/dev/null
$AB wait 180 >/dev/null
ATT_ROWS="$($AB eval "document.querySelectorAll('[data-testid^=\"revision-row-\"]').length")"
echo "spectrum_attention_rows: $ATT_ROWS"
if [[ "${ATT_ROWS:-0}" -ne 2 ]]; then
  echo "FAIL: expected 2 rows (PR #42 current and PR #48 completed prev run) after clicking spectrum-attention, got $ATT_ROWS" >&2
  exit 1
fi
$AB click '[data-testid="spectrum-attention"]' >/dev/null
$AB wait 180 >/dev/null

# Verify Inbox Quick-Peek slide-over drawer with Change Flow diagram
$AB click '[data-testid="peek-row-snap_pr42_head"]' >/dev/null
$AB wait '[data-testid="inbox-peek-sheet"]' >/dev/null
$AB wait '[data-testid="inbox-peek-sheet"] [data-testid="change-flow-diagram"]' >/dev/null
$AB wait 450 >/dev/null
$AB screenshot "$OUT_DIR/inbox-peek-desktop-light.png"
echo "inbox_quick_peek: OK"
$AB press Escape >/dev/null
$AB wait 180 >/dev/null

# Command palette & shortcuts dialog smoke
$AB click '[data-testid="cmd-palette-btn"]' >/dev/null
$AB wait '[data-testid="cmd-palette-dialog"]' >/dev/null
$AB press Escape >/dev/null
$AB wait 120 >/dev/null
$AB click '[data-testid="open-shortcuts-btn"]' >/dev/null
$AB wait '[data-testid="shortcuts-dialog"]' >/dev/null
$AB press Escape >/dev/null
$AB wait 120 >/dev/null

# Display preferences popover smoke & persistence
$AB click '[data-testid="display-prefs-btn"]' >/dev/null
$AB wait '[data-testid="display-prefs-popover"]' >/dev/null
$AB click '[data-testid="prefs-size-lg"]' >/dev/null
$AB click '[data-testid="prefs-density-compact"]' >/dev/null
$AB wait 120 >/dev/null
DENSITY="$($AB eval "document.documentElement.dataset.density")"
echo "display_prefs_density: $DENSITY"
if [[ "$DENSITY" != *"compact"* ]]; then
  echo "FAIL: expected compact density after toggle, got $DENSITY" >&2
  exit 1
fi
$AB click '[data-testid="prefs-reset-btn"]' >/dev/null
$AB wait 120 >/dev/null
$AB press Escape >/dev/null
$AB wait 120 >/dev/null
echo "display_prefs_popover: OK"

ensure_theme dark
$AB wait 300 >/dev/null
check_no_overflow inbox-desktop-dark
$AB screenshot --full "$OUT_DIR/inbox-desktop-dark.png"

# Laptop 1280x800 check
$AB set viewport 1280 800 >/dev/null
ensure_theme light
$AB wait 250 >/dev/null
check_no_overflow inbox-laptop-light
$AB screenshot "$OUT_DIR/inbox-laptop-light.png"
$AB set viewport 1440 900 >/dev/null
$AB wait 200 >/dev/null

# Review Desk PR #42
ensure_theme light
$AB click '[data-testid="revision-row-snap_pr42_head"]' >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait 400 >/dev/null

# R11-06: editor links exist only in local mode, never in demo.
HAS_EDITOR_LINK="$($AB eval "Boolean(document.querySelector('[data-testid=\"open-in-editor\"]'))")"
echo "demo_desk_editor_link_absent: $([[ "$HAS_EDITOR_LINK" == "false" ]] && echo OK || echo FAIL)"
if [[ "$HAS_EDITOR_LINK" != "false" ]]; then
  echo "FAIL: demo Review Desk must not render an Open in editor link" >&2
  exit 1
fi

# Verify PR metadata title and linked issues render on Review Desk
DESK_HAS_TITLE="$($AB eval "document.body.innerText.includes('Add 30s webhook HTTP timeout')")"
echo "desk_pr_title: $DESK_HAS_TITLE"
if [[ "$DESK_HAS_TITLE" != "true" ]]; then
  echo "FAIL: expected PR #42 title on Review Desk" >&2
  exit 1
fi
DESK_HAS_ISSUE="$($AB eval "Boolean(document.querySelector('[data-testid=\"linked-issues\"]')?.innerText.includes('#108'))")"
echo "desk_linked_issues: $DESK_HAS_ISSUE"
if [[ "$DESK_HAS_ISSUE" != "true" ]]; then
  echo "FAIL: expected linked issue #108 on Review Desk" >&2
  exit 1
fi

# Verify minimap tick jump
MM_COUNT="$($AB eval "document.querySelectorAll('[data-testid^=\"minimap-tick-\"]').length")"
echo "desk_minimap_ticks: $MM_COUNT"
if [[ "${MM_COUNT:-0}" -lt 1 ]]; then
  echo "FAIL: expected finding minimap tick(s) in Review Desk" >&2
  exit 1
fi
$AB eval "(() => { const el = document.querySelector('[data-testid^=\"minimap-tick-\"]'); if (el) el.click(); })()" >/dev/null
$AB wait 350 >/dev/null
HL_COUNT="$($AB eval "document.querySelectorAll('[data-highlighted=\"true\"]').length")"
echo "highlighted_lines: $HL_COUNT"
if [[ "${HL_COUNT:-0}" -lt 1 ]]; then
  echo "FAIL: expected highlighted diff line" >&2
  exit 1
fi

pick_select disposition-select accepted
$AB fill '[data-testid="disposition-note"]' 'Confirmed via browser visual QA.' >/dev/null
# The evidence pane is a nested sticky scroll region; make sure the save control is on screen before clicking.
$AB eval "document.querySelector('[data-testid=\"disposition-save-btn\"]').scrollIntoView({ behavior: 'instant', block: 'center' })" >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="disposition-save-btn"]' >/dev/null
$AB wait '[data-testid="audit-list"]' >/dev/null

BEFORE="$($AB eval "document.querySelector('[data-testid=\"file-review-progress\"]')?.textContent || ''")"
$AB click '[data-testid="file-reviewed-internal/webhook/client.go"]' >/dev/null
# Wait for the saved state itself; a fixed delay loses on a loaded machine.
$AB wait --fn "document.querySelector('[data-testid=\"file-review-progress\"]')?.textContent !== $BEFORE" >/dev/null || true
AFTER="$($AB eval "document.querySelector('[data-testid=\"file-review-progress\"]')?.textContent || ''")"
echo "file_review_progress: $BEFORE -> $AFTER"
if [[ "$BEFORE" == "$AFTER" ]]; then
  echo "FAIL: file review progress did not update" >&2
  exit 1
fi
# Select the multi-hunk webhook client file explicitly for inline/collapse checks.
$AB click '[data-testid="file-select-internal/webhook/client.go"]' >/dev/null
$AB wait 250 >/dev/null

$AB hover '#diff-new-24' >/dev/null
$AB click '[data-testid="add-note-new-24"]' >/dev/null
$AB fill '[data-testid="note-body-input"]' 'QA note: remove InsecureSkipVerify before merge.' >/dev/null
$AB click '[data-testid="note-submit-btn"]' >/dev/null
$AB wait 250 >/dev/null
dismiss_toast

# Verify Review Desk Details drawer, Focus mode, and inline Fix guidance
$AB click '[data-testid="desk-details-toggle"]' >/dev/null
$AB wait '[data-testid="desk-details-panel"]' >/dev/null
$AB wait '[data-testid="copy-cli-btn"]' >/dev/null
$AB wait '[data-testid="export-controls"]' >/dev/null
$AB click '[data-testid="desk-details-toggle"]' >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="focus-mode-btn"]' >/dev/null
$AB wait 150 >/dev/null
WALKTHROUGH_HIDDEN="$($AB eval "!document.querySelector('[data-testid=\"walkthrough-summary\"]')")"
echo "desk_focus_mode_hidden: $WALKTHROUGH_HIDDEN"
if [[ "$WALKTHROUGH_HIDDEN" != "true" ]]; then
  echo "FAIL: expected focus mode to hide walkthrough-summary" >&2
  exit 1
fi
$AB click '[data-testid="focus-mode-btn"]' >/dev/null
$AB wait 150 >/dev/null
$AB eval "(() => { const el = document.querySelector('[data-testid^=\"inline-fix-toggle-\"]'); if (el) el.click(); })()" >/dev/null
$AB wait '[data-testid^="inline-fix-body-"]' >/dev/null
$AB wait 150 >/dev/null
COPY_PROMPT_COUNT="$($AB eval "document.querySelectorAll('[data-testid^=\"inline-copy-prompt-\"]').length")"
echo "desk_inline_copy_prompt_btns: $COPY_PROMPT_COUNT"
if [[ "${COPY_PROMPT_COUNT:-0}" -lt 1 ]]; then
  echo "FAIL: expected inline copy prompt button on Review Desk" >&2
  exit 1
fi
echo "desk_inline_fix_guidance: OK"

# Verify diff search bar and collapse-all hunks toggle
$AB click '[data-testid="diff-search-toggle"]' >/dev/null
$AB wait '[data-testid="diff-search-input"]' >/dev/null
$AB fill '[data-testid="diff-search-input"]' 'InsecureSkipVerify' >/dev/null
$AB wait '[data-testid="diff-search-count"]' >/dev/null
SEARCH_CNT="$($AB eval "document.querySelector('[data-testid=\"diff-search-count\"]')?.textContent || ''")"
echo "desk_diff_search: $SEARCH_CNT"
$AB click '[data-testid="diff-search-next"]' >/dev/null
$AB wait 120 >/dev/null
echo "desk_diff_search_nav: OK"
$AB click '[data-testid="diff-search-toggle"]' >/dev/null
if [[ "$($AB eval "Boolean(document.querySelector('[data-testid=\"diff-collapse-all-hunks\"]'))")" != "true" ]]; then
  echo "FAIL: expected multi-hunk file with collapse-all control" >&2
  exit 1
fi
$AB click '[data-testid="diff-collapse-all-hunks"]' >/dev/null
$AB wait 150 >/dev/null
COLLAPSED_VISIBLE="$($AB eval "document.querySelectorAll('[id^=\"diff-new-\"], [id^=\"diff-old-\"]').length")"
if [[ "$COLLAPSED_VISIBLE" != "0" ]]; then
  echo "FAIL: collapse-all did not hide diff lines: $COLLAPSED_VISIBLE remain" >&2
  exit 1
fi
$AB click '[data-testid="diff-collapse-all-hunks"]' >/dev/null
$AB wait 150 >/dev/null
RESTORED_VISIBLE="$($AB eval "document.querySelectorAll('[id^=\"diff-new-\"], [id^=\"diff-old-\"]').length")"
if [[ "${RESTORED_VISIBLE:-0}" -lt 1 ]]; then
  echo "FAIL: expand-all did not restore diff lines" >&2
  exit 1
fi
echo "desk_collapse_all_hunks: OK (0 hidden -> $RESTORED_VISIBLE restored)"

# Verify file filter + clear button, wrap toggle
$AB fill '[data-testid="file-filter-input"]' 'client' >/dev/null
$AB wait 150 >/dev/null
FILTERED_COUNT="$($AB eval "document.querySelectorAll('[data-testid^=\"file-reviewed-\"]').length")"
echo "filtered_files: $FILTERED_COUNT"
if [[ "${FILTERED_COUNT:-0}" -ne 1 ]]; then
  echo "FAIL: expected 1 filtered file for 'client', got $FILTERED_COUNT" >&2
  exit 1
fi
$AB click '[data-testid="file-filter-clear"]' >/dev/null
$AB wait 150 >/dev/null
RESTORED_COUNT="$($AB eval "document.querySelectorAll('[data-testid^=\"file-reviewed-\"]').length")"
echo "restored_files: $RESTORED_COUNT"
if [[ "${RESTORED_COUNT:-0}" -lt 2 ]]; then
  echo "FAIL: expected file filter clear to restore files, got $RESTORED_COUNT" >&2
  exit 1
fi

$AB eval "document.querySelector('[data-testid=\"diff-wrap-toggle\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="diff-wrap-toggle"]' >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="diff-wrap-toggle"]' >/dev/null
$AB wait 150 >/dev/null

check_no_overflow desk-unified-desktop-light
check_a11y desk
$AB screenshot --full "$OUT_DIR/desk-unified-desktop-light.png"

ensure_theme dark
$AB click '[data-testid="diff-mode-split"]' >/dev/null
$AB wait 350 >/dev/null
dismiss_toast
check_no_overflow desk-split-desktop-dark
$AB screenshot --full "$OUT_DIR/desk-split-desktop-dark.png"

# Verify inline quick-triage button inside DiffViewer
$AB eval "(() => { const el = document.querySelector('[data-testid^=\"inline-triage-accept-\"]'); if (el) el.click(); })()" >/dev/null
$AB wait 250 >/dev/null
dismiss_toast

# Verify Change Flow interactive SVG diagram in Review Desk
$AB eval "document.querySelector('[data-testid=\"walkthrough-tab-flow\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="walkthrough-tab-flow"]' >/dev/null
$AB wait '[data-testid="change-flow-diagram"]' >/dev/null
$AB wait 250 >/dev/null
check_no_overflow desk-flow-desktop-dark
$AB screenshot "$OUT_DIR/desk-flow-desktop-dark.png"
$AB eval "(() => { const el = document.querySelector('[data-testid^=\"flow-file-\"]'); if (el) el.click(); })()" >/dev/null
$AB wait 200 >/dev/null
echo "desk_change_flow: OK"

# Merge risk and pre-merge checks panel (R30-11 deterministic demo seed)
# The flow-file click above scrolls the diff container, so bring the tab bar back into view first.
$AB eval "document.querySelector('[data-testid=\"walkthrough-tab-summary\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="walkthrough-tab-summary"]' >/dev/null
$AB wait '[data-testid="pre-review-panel"]' >/dev/null
$AB wait 250 >/dev/null
MERGE_RISK_OK="$($AB eval "(() => { const el = document.querySelector('[data-testid=\"merge-risk-level\"]'); if (!el) return false; return /Level [1-5] \(/.test(el.textContent || ''); })()")"
echo "merge_risk_level: $MERGE_RISK_OK"
if [[ "$MERGE_RISK_OK" != "true" ]]; then
  echo "FAIL: merge risk Level N (name) not rendered in Review Desk" >&2
  exit 1
fi
CHECKS_OK="$($AB eval "(() => { const items = document.querySelectorAll('li[data-testid^=\"pre-merge-check-\"]'); if (items.length < 3) return false; const t = document.querySelector('[data-testid=\"pre-review-panel\"]')?.textContent || ''; return t.includes('Pre-merge checks') && t.includes('mode'); })()")"
echo "pre_merge_checks_list: $CHECKS_OK"
if [[ "$CHECKS_OK" != "true" ]]; then
  echo "FAIL: pre-merge checks list with mode/status not rendered" >&2
  exit 1
fi
IGNORED_OK="$($AB eval "(() => { const el = document.querySelector('[data-testid=\"pre-merge-check-tests_updated-ignored\"]'); return !!el && (el.textContent || '').includes('ignored by'); })()")"
echo "pre_merge_check_ignored_info: $IGNORED_OK"
if [[ "$IGNORED_OK" != "true" ]]; then
  echo "FAIL: seeded ignored check info not rendered (status must be kept, never pass)" >&2
  exit 1
fi
RERUN_BTN_OK="$($AB eval "(() => { const el = document.querySelector('[data-testid=\"rerun-checks\"]'); return !!el; })()")"
echo "rerun_checks_control: $RERUN_BTN_OK"
if [[ "$RERUN_BTN_OK" != "true" ]]; then
  echo "FAIL: rerun checks control missing for operate caller" >&2
  exit 1
fi
check_no_overflow desk-prereview-desktop-dark
$AB screenshot "$OUT_DIR/desk-prereview-desktop-dark.png"

# Finishing-touch recipes panel (R30-15 deterministic demo seed)
# The panel sits in the summary walkthrough tab, right after the pre-review panel.
# The segmented tab control toggles, so click only when the summary pane is closed.
$AB eval "(() => { const panel = document.querySelector('[data-testid=\"finishing-touches-panel\"]'); if (panel && panel.getBoundingClientRect().width > 0) return true; const t = document.querySelector('[data-testid=\"walkthrough-tab-summary\"]'); if (t) { t.scrollIntoView({ block: 'center', behavior: 'instant' }); t.click(); } return true; })()" >/dev/null
$AB wait 250 >/dev/null
$AB wait '[data-testid="finishing-touches-panel"]' >/dev/null
$AB wait 250 >/dev/null
FT_PANEL_OK="$($AB eval "(() => { const panel = document.querySelector('[data-testid=\"finishing-touches-panel\"]'); if (!panel) return false; const t = panel.textContent || ''; return t.includes('Finishing touches') && t.includes('Human approval only'); })()")"
echo "finishing_touches_panel: $FT_PANEL_OK"
if [[ "$FT_PANEL_OK" != "true" ]]; then
  echo "FAIL: finishing touches panel with human-approval-only wording not rendered" >&2
  exit 1
fi
FT_CARDS_OK="$($AB eval "(() => { const cards = document.querySelectorAll('li[data-testid^=\"finishing-touch-recipe_\"]'); if (cards.length < 2) return false; const kinds = new Set(); const statuses = new Set(); for (const c of cards) { const k = c.querySelector('[data-testid$=\"-kind\"]'); const s = c.querySelector('[data-testid$=\"-status\"]'); if (k) kinds.add(k.textContent); if (s) statuses.add(s.textContent); } return kinds.has('Patch') && kinds.has('Prompt') && statuses.has('Available'); })()")"
echo "finishing_touches_cards: $FT_CARDS_OK"
if [[ "$FT_CARDS_OK" != "true" ]]; then
  echo "FAIL: finishing touch cards must include at least one available patch and one available prompt recipe" >&2
  exit 1
fi
FT_PATCH_BODY_OK="$($AB eval "(() => { const el = document.querySelector('[data-testid=\"finishing-touch-recipe_format-cleanup-body\"]'); if (!el) return false; const t = el.textContent || ''; return t.includes('@@') && t.includes('--- a/') && t.includes('+++ b/'); })()")"
echo "finishing_touches_patch_body: $FT_PATCH_BODY_OK"
if [[ "$FT_PATCH_BODY_OK" != "true" ]]; then
  echo "FAIL: patch recipe body must show a unified diff hunk" >&2
  exit 1
fi
FT_PROMPT_BODY_OK="$($AB eval "(() => { const el = document.querySelector('[data-testid=\"finishing-touch-recipe_import-cleanup-body\"]'); if (!el) return false; return (el.textContent || '').length > 20; })()")"
echo "finishing_touches_prompt_body: $FT_PROMPT_BODY_OK"
if [[ "$FT_PROMPT_BODY_OK" != "true" ]]; then
  echo "FAIL: prompt recipe body must show supervised prompt text" >&2
  exit 1
fi
FT_COPY_OK="$($AB eval "(() => { const btn = document.querySelector('[data-testid=\"finishing-touch-recipe_format-cleanup-copy\"]'); return !!btn && (btn.getAttribute('aria-label') || '').includes('Copy'); })()")"
echo "finishing_touches_copy_control: $FT_COPY_OK"
if [[ "$FT_COPY_OK" != "true" ]]; then
  echo "FAIL: copy control with accessible label missing on patch recipe" >&2
  exit 1
fi
FT_DOWNLOAD_OK="$($AB eval "(() => { const btn = document.querySelector('[data-testid=\"finishing-touch-recipe_format-cleanup-download\"]'); return !!btn && (btn.getAttribute('aria-label') || '').includes('Download'); })()")"
echo "finishing_touches_download_control: $FT_DOWNLOAD_OK"
if [[ "$FT_DOWNLOAD_OK" != "true" ]]; then
  echo "FAIL: download control with accessible label missing on patch recipe" >&2
  exit 1
fi
FT_NO_APPLY_OK="$($AB eval "(() => { const panel = document.querySelector('[data-testid=\"finishing-touches-panel\"]'); if (!panel) return false; const btns = [...panel.querySelectorAll('button')]; return !btns.some((b) => /apply/i.test(b.textContent || '') || /apply/i.test(b.getAttribute('aria-label') || '')); })()")"
echo "finishing_touches_no_apply: $FT_NO_APPLY_OK"
if [[ "$FT_NO_APPLY_OK" != "true" ]]; then
  echo "FAIL: finishing touches panel must not contain any Apply control" >&2
  exit 1
fi
check_no_overflow desk-finishing-touches-desktop-dark
check_a11y desk
$AB screenshot "$OUT_DIR/desk-finishing-touches-desktop-dark.png"

# Change stack navigator and Explain Change (R30-12 deterministic demo seed)
# Ensure the stack tab is open (the segmented control toggles, so click only when closed).
$AB eval "(() => { const panel = document.querySelector('[data-testid=\"change-stack-panel\"]'); if (panel && panel.getBoundingClientRect().width > 0) return true; const t = document.querySelector('[data-testid=\"walkthrough-tab-stack\"]'); if (t) { t.scrollIntoView({ block: 'center', behavior: 'instant' }); t.click(); } return true; })()" >/dev/null
$AB wait 250 >/dev/null
$AB wait '[data-testid="change-stack-panel"]' >/dev/null
$AB wait 250 >/dev/null
STACK_LAYERS_OK="$($AB eval "(() => { const tabs = document.querySelectorAll('[role=\"tab\"][data-testid^=\"change-stack-layer-\"]'); if (tabs.length < 2) return false; const withCounts = [...tabs].every((t) => /\\d/.test(t.textContent || '')); return withCounts; })()")"
echo "change_stack_layers: $STACK_LAYERS_OK"
if [[ "$STACK_LAYERS_OK" != "true" ]]; then
  echo "FAIL: change stack layer tabs with counts not rendered" >&2
  exit 1
fi
STACK_FILES_OK="$($AB eval "(() => { const panel = document.querySelector('[data-testid^=\"change-stack-layer-panel-\"]'); if (!panel) return false; const files = panel.querySelectorAll('[data-testid^=\"change-stack-file-\"]'); const summary = panel.querySelector('[data-testid^=\"change-stack-layer-summary-\"]'); return files.length >= 1 && !!summary && (summary.textContent || '').length > 10; })()")"
echo "change_stack_layer_files: $STACK_FILES_OK"
if [[ "$STACK_FILES_OK" != "true" ]]; then
  echo "FAIL: change stack layer panel must show walkthrough summary and files" >&2
  exit 1
fi
# Keyboard: arrow keys move the layer tab selection (async: wait for React re-render).
STACK_KEYBOARD_OK="$($AB eval "(async () => { const tabs = [...document.querySelectorAll('[role=\"tab\"][data-testid^=\"change-stack-layer-\"]')]; if (tabs.length < 2) return false; const before = document.querySelector('[role=\"tab\"][aria-selected=\"true\"]'); if (!before) return false; const idx = tabs.indexOf(before); before.focus(); before.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true })); await new Promise((r) => setTimeout(r, 150)); const selected = document.querySelector('[role=\"tab\"][aria-selected=\"true\"]'); return !!selected && selected === tabs[(idx + 1) % tabs.length]; })()")"
echo "change_stack_keyboard: $STACK_KEYBOARD_OK"
if [[ "$STACK_KEYBOARD_OK" != "true" ]]; then
  echo "FAIL: arrow-key navigation must move the change stack layer selection" >&2
  exit 1
fi
STACK_IMPACT_OK="$($AB eval "(() => { const go = document.querySelector('[data-testid=\"change-stack-impact-go\"]'); const dep = document.querySelector('[data-testid=\"change-stack-impact-dependents\"]'); const blast = document.querySelector('[data-testid=\"change-stack-impact-blast\"]'); if (!go || !dep || !blast) return false; return (dep.textContent || '').includes('not_analysed'); })()")"
echo "change_stack_impact: $STACK_IMPACT_OK"
if [[ "$STACK_IMPACT_OK" != "true" ]]; then
  echo "FAIL: impact rows missing or direct dependents not explicitly not_analysed" >&2
  exit 1
fi
# Ensure the Explain Change panel is closed, then open it via the button.
$AB eval "(() => { const b = document.querySelector('[data-testid=\"explain-change-btn\"]'); if (b && b.getAttribute('aria-expanded') === 'true') b.click(); return true; })()" >/dev/null
$AB wait 200 >/dev/null
$AB eval "document.querySelector('[data-testid=\"explain-change-btn\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="explain-change-btn"]' >/dev/null
$AB wait '[data-testid="explain-change-panel"]' >/dev/null
EXPLAIN_OK="$($AB eval "(() => { const panel = document.querySelector('[data-testid=\"explain-change-panel\"]'); if (!panel) return false; const lines = panel.querySelectorAll('[data-testid^=\"explain-change-line-\"]'); if (lines.length < 3) return false; const text = panel.textContent || ''; return text.includes('Explain Change') && (text.includes('layer') || text.includes('Layer')); })()")"
echo "explain_change_panel: $EXPLAIN_OK"
if [[ "$EXPLAIN_OK" != "true" ]]; then
  echo "FAIL: Explain Change panel must render grounded lines" >&2
  exit 1
fi
check_no_overflow desk-changestack-desktop-dark
check_axe desk-changestack-desktop-dark
$AB screenshot "$OUT_DIR/desk-changestack-desktop-dark.png"

# R30-16: grounded Q&A ask drawer (desktop dark).
$AB eval "document.querySelector('[data-testid=\"ask-open-btn\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="ask-open-btn"]' >/dev/null
$AB wait '[data-testid="ask-drawer"]' >/dev/null
$AB wait 250 >/dev/null
ASK_SHA_OK="$($AB eval "(() => { const el = document.querySelector('[data-testid=\"ask-sha\"]'); return !!el && (el.textContent || '').includes('Grounded to head'); })()")"
echo "ask_drawer_sha: $ASK_SHA_OK"
if [[ "$ASK_SHA_OK" != "true" ]]; then
  echo "FAIL: ask drawer must display the exact reviewed head" >&2
  exit 1
fi
# Suggested chip asks a grounded question; answer + citations render.
$AB click '[data-testid="ask-chip-summary"]' >/dev/null
$AB wait '[data-testid="ask-answer"]' >/dev/null
$AB wait 250 >/dev/null
ASK_ANSWER_OK="$($AB eval "(() => { const st = document.querySelector('[data-testid=\"ask-status\"]'); const ans = document.querySelector('[data-testid=\"ask-answer\"]'); const cits = document.querySelectorAll('[data-testid^=\"ask-citation-\"]'); if (!st || !ans) return false; const t = (ans.textContent || ''); return (st.textContent || '').includes('Answered') && t.includes('Grounded answer') && t.includes('a94f3c2d') && cits.length >= 1; })()")"
echo "ask_drawer_answer: $ASK_ANSWER_OK"
if [[ "$ASK_ANSWER_OK" != "true" ]]; then
  echo "FAIL: ask drawer must render a grounded answer with the head SHA echo and citations" >&2
  exit 1
fi
ASK_HISTORY_OK="$($AB eval "(() => { const h = document.querySelectorAll('[data-testid^=\"ask-history-\"]'); return h.length >= 1; })()")"
echo "ask_drawer_history: $ASK_HISTORY_OK"
if [[ "$ASK_HISTORY_OK" != "true" ]]; then
  echo "FAIL: ask drawer must keep bounded in-memory history" >&2
  exit 1
fi
# Clicking a finding citation closes the drawer and opens the finding.
ASK_CIT_CLICK_OK="$($AB eval "(async () => { const btns = [...document.querySelectorAll('[data-testid^=\"ask-citation-\"]')]; const b = btns.find((x) => (x.textContent || '').includes('f_pr42')); if (!b) return 'no-finding-citation'; b.click(); await new Promise((r) => setTimeout(r, 400)); const drawer = document.querySelector('[data-testid=\"ask-drawer\"]'); return !drawer ? 'true' : 'drawer-still-open'; })()")"
echo "ask_drawer_citation_click: $ASK_CIT_CLICK_OK"
if [[ "$ASK_CIT_CLICK_OK" != '"true"' ]]; then
  echo "FAIL: finding citation must close the drawer and navigate ($ASK_CIT_CLICK_OK)" >&2
  exit 1
fi
# Reopen; a gibberish question is refused explicitly.
$AB eval "document.querySelector('[data-testid=\"ask-open-btn\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="ask-open-btn"]' >/dev/null
$AB wait '[data-testid="ask-drawer"]' >/dev/null
$AB wait 250 >/dev/null
$AB fill '[data-testid="ask-input"]' 'zzz qqq blorp' >/dev/null
$AB click '[data-testid="ask-submit"]' >/dev/null
$AB wait '[data-testid="ask-refusal"]' >/dev/null
$AB wait 250 >/dev/null
ASK_REFUSAL_OK="$($AB eval "(() => { const r = document.querySelector('[data-testid=\"ask-refusal\"]'); const reason = document.querySelector('[data-testid=\"ask-refusal-reason\"]'); return !!r && !!reason && (reason.textContent || '').includes('unsupported_question'); })()")"
echo "ask_drawer_refusal: $ASK_REFUSAL_OK"
if [[ "$ASK_REFUSAL_OK" != "true" ]]; then
  echo "FAIL: gibberish question must be refused with an explicit reason" >&2
  exit 1
fi
# Keyboard: Escape closes the drawer and focus returns to the trigger.
$AB press Escape >/dev/null 2>&1 || true
$AB wait 300 >/dev/null
ASK_ESC_OK="$($AB eval "(() => { const drawer = document.querySelector('[data-testid=\"ask-drawer\"]'); const active = document.activeElement; const returned = active && active.getAttribute('data-testid') === 'ask-open-btn'; return !drawer && returned ? 'true' : 'false drawer=' + !!drawer + ' focus=' + (active ? (active.getAttribute('data-testid') || active.tagName) : 'none'); })()")"
echo "ask_drawer_escape_focus: $ASK_ESC_OK"
if [[ "$ASK_ESC_OK" != '"true"' ]]; then
  echo "FAIL: Escape must close the ask drawer and return focus to the trigger ($ASK_ESC_OK)" >&2
  exit 1
fi
# Overflow + axe with the drawer open, desktop dark then light.
$AB eval "document.querySelector('[data-testid=\"ask-open-btn\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="ask-open-btn"]' >/dev/null
$AB wait '[data-testid="ask-drawer"]' >/dev/null
$AB wait 250 >/dev/null
check_no_overflow desk-ask-desktop-dark
check_axe desk-ask-desktop-dark
$AB screenshot "$OUT_DIR/desk-ask-desktop-dark.png"
# Close the modal drawer before switching theme (the drawer covers the shell toggle), then reopen it for light mode.
$AB press Escape >/dev/null 2>&1 || true
$AB wait 300 >/dev/null
ensure_theme light
$AB wait 250 >/dev/null
$AB eval "document.querySelector('[data-testid=\"ask-open-btn\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="ask-open-btn"]' >/dev/null
$AB wait '[data-testid="ask-drawer"]' >/dev/null
$AB wait 250 >/dev/null
check_no_overflow desk-ask-desktop-light
check_axe desk-ask-desktop-light
$AB screenshot "$OUT_DIR/desk-ask-desktop-light.png"
$AB press Escape >/dev/null 2>&1 || true
$AB wait 300 >/dev/null
ensure_theme dark
$AB wait 250 >/dev/null
# Mobile 390px with the drawer open (opened through the about sheet, the
# mobile-native path), dark then light.
$AB set viewport 390 844 >/dev/null
$AB wait 250 >/dev/null
ensure_theme dark
$AB wait 250 >/dev/null
$AB click '[data-testid="desk-more-btn"]' >/dev/null
$AB wait '[data-testid="desk-sheet-about"]' >/dev/null
$AB wait 300 >/dev/null
$AB click '[data-testid="about-ask-btn"]' >/dev/null
$AB wait '[data-testid="ask-drawer"]' >/dev/null
$AB wait 300 >/dev/null
$AB click '[data-testid="ask-chip-risk"]' >/dev/null
$AB wait '[data-testid="ask-answer"]' >/dev/null
$AB wait 300 >/dev/null
ASK_MOBILE_OK="$($AB eval "(() => { const st = document.querySelector('[data-testid=\"ask-status\"]'); const ans = document.querySelector('[data-testid=\"ask-answer\"]'); return !!st && !!ans && (st.textContent || '').includes('Answered') && (ans.textContent || '').includes('merge risk'); })()")"
echo "ask_drawer_mobile_answer: $ASK_MOBILE_OK"
if [[ "$ASK_MOBILE_OK" != "true" ]]; then
  echo "FAIL: ask drawer must answer on mobile 390px" >&2
  exit 1
fi
check_no_overflow desk-ask-mobile-dark
check_axe desk-ask-mobile-dark
$AB screenshot "$OUT_DIR/desk-ask-mobile-dark.png"
# Close the modal drawer before switching theme, then reopen via the about sheet for mobile light.
# The desk hides the shell header/theme toggle below md, so switch theme at desktop width first.
$AB press Escape >/dev/null 2>&1 || true
$AB wait 300 >/dev/null
$AB set viewport 1440 900 >/dev/null
$AB wait 250 >/dev/null
ensure_theme light
$AB wait 250 >/dev/null
$AB set viewport 390 844 >/dev/null
$AB wait 250 >/dev/null
$AB click '[data-testid="desk-more-btn"]' >/dev/null
$AB wait '[data-testid="desk-sheet-about"]' >/dev/null
$AB wait 300 >/dev/null
$AB click '[data-testid="about-ask-btn"]' >/dev/null
$AB wait '[data-testid="ask-drawer"]' >/dev/null
$AB wait 300 >/dev/null
check_no_overflow desk-ask-mobile-light
check_axe desk-ask-mobile-light
$AB screenshot "$OUT_DIR/desk-ask-mobile-light.png"
# Restore desktop dark and close the drawer for the following sections.
$AB press Escape >/dev/null 2>&1 || true
$AB wait 250 >/dev/null
$AB set viewport 1440 900 >/dev/null
$AB wait 250 >/dev/null
ensure_theme dark
$AB wait 250 >/dev/null
$AB set viewport 390 844 >/dev/null
$AB wait 250 >/dev/null

# Mobile 390px: the about sheet carries the same stack pane; no overflow, axe clean.
$AB click '[data-testid="desk-more-btn"]' >/dev/null
$AB wait '[data-testid="desk-sheet-about"]' >/dev/null
$AB wait 300 >/dev/null
# The sheet shares the walkthrough tab state with the desktop pane; open the
# stack tab only when the sheet does not already show the stack panel.
$AB eval "(() => { const panel = document.querySelector('[data-testid=\"desk-sheet-about\"] [data-testid=\"change-stack-panel\"]'); if (panel) return true; const t = document.querySelector('[data-testid=\"desk-sheet-about\"] [data-testid=\"walkthrough-tab-stack\"]'); if (t) { t.click(); return true; } return true; })()" >/dev/null
$AB wait 300 >/dev/null
$AB wait '[data-testid="desk-sheet-about"] [data-testid="change-stack-panel"]' >/dev/null
check_no_overflow desk-changestack-mobile-dark
check_axe desk-changestack-mobile-dark
$AB screenshot "$OUT_DIR/desk-changestack-mobile-dark.png"
# Light theme pass on mobile: close sheet, switch theme at desktop width, reopen.
$AB press Escape >/dev/null 2>&1 || true
$AB wait 300 >/dev/null
$AB set viewport 1440 900 >/dev/null
$AB wait 250 >/dev/null
ensure_theme light
$AB wait 250 >/dev/null
$AB set viewport 390 844 >/dev/null
$AB wait 250 >/dev/null
$AB click '[data-testid="desk-more-btn"]' >/dev/null
$AB wait '[data-testid="desk-sheet-about"]' >/dev/null
$AB wait 300 >/dev/null
$AB eval "(() => { const panel = document.querySelector('[data-testid=\"desk-sheet-about\"] [data-testid=\"change-stack-panel\"]'); if (panel) return true; const t = document.querySelector('[data-testid=\"desk-sheet-about\"] [data-testid=\"walkthrough-tab-stack\"]'); if (t) t.click(); return true; })()" >/dev/null
$AB wait 300 >/dev/null
$AB wait '[data-testid="desk-sheet-about"] [data-testid="change-stack-panel"]' >/dev/null
check_no_overflow desk-changestack-mobile-light
check_axe desk-changestack-mobile-light
$AB screenshot "$OUT_DIR/desk-changestack-mobile-light.png"

# Mobile 390px: finishing touches panel in the about sheet; no overflow, axe clean.
$AB eval "(() => { const t = document.querySelector('[data-testid=\"desk-sheet-about\"] [data-testid=\"walkthrough-tab-summary\"]'); if (t && t.getAttribute('aria-pressed') !== 'true') t.click(); return true; })()" >/dev/null
$AB wait 300 >/dev/null
$AB wait '[data-testid="desk-sheet-about"] [data-testid="finishing-touches-panel"]' >/dev/null
check_no_overflow desk-finishing-touches-mobile-light
check_axe desk-finishing-touches-mobile-light
$AB screenshot "$OUT_DIR/desk-finishing-touches-mobile-light.png"
# Dark theme pass on mobile: close sheet, switch theme at desktop width, reopen.
$AB press Escape >/dev/null 2>&1 || true
$AB wait 300 >/dev/null
$AB set viewport 1440 900 >/dev/null
$AB wait 250 >/dev/null
ensure_theme dark
$AB wait 250 >/dev/null
$AB set viewport 390 844 >/dev/null
$AB wait 250 >/dev/null
$AB click '[data-testid="desk-more-btn"]' >/dev/null
$AB wait '[data-testid="desk-sheet-about"]' >/dev/null
$AB wait 300 >/dev/null
$AB eval "(() => { const t = document.querySelector('[data-testid=\"desk-sheet-about\"] [data-testid=\"walkthrough-tab-summary\"]'); if (t && t.getAttribute('aria-pressed') !== 'true') t.click(); return true; })()" >/dev/null
$AB wait 300 >/dev/null
$AB wait '[data-testid="desk-sheet-about"] [data-testid="finishing-touches-panel"]' >/dev/null
check_no_overflow desk-finishing-touches-mobile-dark
$AB screenshot "$OUT_DIR/desk-finishing-touches-mobile-dark.png"

$AB set viewport 1440 900 >/dev/null
$AB wait 250 >/dev/null
# Close the sheet and restore the summary tab for the following steps.
$AB press Escape >/dev/null 2>&1 || true
$AB wait 250 >/dev/null
$AB eval "(() => { const t = document.querySelector('[data-testid=\"walkthrough-tab-summary\"]'); if (!t) return true; if (t.getAttribute('aria-pressed') !== 'true') { t.scrollIntoView({ block: 'center', behavior: 'instant' }); t.click(); } return true; })()" >/dev/null
$AB wait 200 >/dev/null

# Opening a finding scrolls smoothly; settle at the top so the click does not chase a moving button.
$AB wait 700 >/dev/null
$AB eval "document.querySelector('[data-testid=\"publish-preview-btn\"]').scrollIntoView({ behavior: 'instant', block: 'center' })" >/dev/null
$AB wait 200 >/dev/null
$AB click '[data-testid="publish-preview-btn"]' >/dev/null
$AB wait '[data-testid="publish-preview-sheet"]' >/dev/null
SHADOW_DISABLED="$($AB eval "document.querySelector('[data-testid=\"publish-check-btn\"]')?.disabled && document.querySelector('[data-testid=\"publish-review-btn\"]')?.disabled")"
echo "publish_buttons_disabled_in_shadow: $SHADOW_DISABLED"
if [[ "$SHADOW_DISABLED" != "true" ]]; then
  echo "FAIL: expected publish buttons disabled in shadow mode" >&2
  exit 1
fi
$AB click '[data-testid="generate-preview-btn"]' >/dev/null
$AB wait '[data-testid^="publish-intent-"]' >/dev/null
$AB wait 250 >/dev/null
PREVIEW_BODY_OK="$($AB eval "(() => { const pre = document.querySelector('[data-testid^=\"publish-intent-body-\"]'); const label = document.querySelector('[data-testid^=\"publish-intent-exact-label-\"]'); if (!pre || !label) return false; const t = pre.textContent || ''; const required = ['octo/payments-api PR #42', '## Findings', 'Findings are advisory', '## What changed'].every((s) => t.includes(s)); const markers = (t.match(/<!-- diffotter:run=/g) || []).length; return required && markers === 1; })()")"
echo "publish_preview_exact_body: $PREVIEW_BODY_OK"
if [[ "$PREVIEW_BODY_OK" != "true" ]]; then
  echo "FAIL: preview sheet does not show the exact current review body (identity, findings, what changed, one marker)" >&2
  exit 1
fi
PREVIEW_META_OK="$($AB eval "Boolean(document.querySelector('[data-testid=\"publish-preview-commit\"]') && document.querySelector('[data-testid=\"publish-preview-previous-head\"]') && document.querySelector('[data-testid=\"publish-preview-current-head\"]') && document.querySelector('[data-testid=\"publish-gates\"]') && document.querySelector('[data-testid=\"publish-preview-freshness\"]'))")"
echo "publish_preview_commit_gates: $PREVIEW_META_OK"
if [[ "$PREVIEW_META_OK" != "true" ]]; then
  echo "FAIL: preview sheet is missing commit freshness or publishing gates" >&2
  exit 1
fi
PREVIEW_READER_OK="$($AB eval "(() => { const article = document.querySelector('[data-testid^=\"publish-intent-\"]'); const rendered = article?.querySelector('[data-testid^=\"publish-intent-rendered-\"]'); const pre = article?.querySelector('[data-testid^=\"publish-intent-body-\"]'); const readBtn = article?.querySelector('[data-testid^=\"publish-intent-view-read-\"]'); if (!rendered || !pre || !readBtn || readBtn.getAttribute('aria-pressed') !== 'true') return false; return Boolean(rendered.offsetParent !== null && pre.offsetParent === null && rendered.querySelector('h2') && rendered.querySelector('ul')); })()")"
echo "publish_preview_rendered_reader: $PREVIEW_READER_OK"
if [[ "$PREVIEW_READER_OK" != "true" ]]; then
  echo "FAIL: preview sheet did not show the safe rendered reading view by default" >&2
  exit 1
fi
$AB click '[data-testid^="publish-intent-view-source-"]' >/dev/null
$AB wait 180 >/dev/null
PREVIEW_SOURCE_OK="$($AB eval "(() => { const article = document.querySelector('[data-testid^=\"publish-intent-\"]'); const rendered = article?.querySelector('[data-testid^=\"publish-intent-rendered-\"]'); const pre = article?.querySelector('[data-testid^=\"publish-intent-body-\"]'); const sourceBtn = article?.querySelector('[data-testid^=\"publish-intent-view-source-\"]'); return Boolean(rendered && rendered.offsetParent === null && pre && pre.offsetParent !== null && sourceBtn && sourceBtn.getAttribute('aria-pressed') === 'true' && (pre.textContent || '').includes('## Findings') && (pre.textContent || '').includes('<!-- diffotter:run=')); })()")"
echo "publish_preview_exact_source_toggle: $PREVIEW_SOURCE_OK"
if [[ "$PREVIEW_SOURCE_OK" != "true" ]]; then
  echo "FAIL: exact source toggle did not show the untouched pre" >&2
  exit 1
fi
$AB click '[data-testid^="publish-intent-view-read-"]' >/dev/null
$AB wait 180 >/dev/null
PREVIEW_READ_RESTORED="$($AB eval "(() => { const rendered = document.querySelector('[data-testid^=\"publish-intent-\"] [data-testid^=\"publish-intent-rendered-\"]'); return Boolean(rendered && rendered.offsetParent !== null); })()")"
echo "publish_preview_reading_restored: $PREVIEW_READ_RESTORED"
if [[ "$PREVIEW_READ_RESTORED" != "true" ]]; then
  echo "FAIL: reading view did not restore after toggling source" >&2
  exit 1
fi
$AB fill '[data-testid="preview-policy-json"]' '{"schemaVersion":1,"output":{"tone":"concise","sections":{"walkthrough":false,"finishingTouches":false}}}' >/dev/null
$AB click '[data-testid="generate-preview-btn"]' >/dev/null
$AB wait --fn "Array.from(document.querySelectorAll('[data-testid^=\"publish-intent-body-\"]')).some((el) => (el.textContent || '').includes('Review guidance') && !(el.textContent || '').includes('## Walkthrough'))" >/dev/null
CUSTOM_PREVIEW_OK="$($AB eval "Array.from(document.querySelectorAll('[data-testid^=\"publish-intent-body-\"]')).some((el) => { const t = el.textContent || ''; return t.includes('Tone: concise') && t.includes('## Summary') && t.includes('## Findings') && !t.includes('## Walkthrough') && !t.includes('## Finishing touches') && (t.match(/<!-- diffotter:run=/g) || []).length === 1; })")"
echo "publish_preview_custom_output: $CUSTOM_PREVIEW_OK"
if [[ "$CUSTOM_PREVIEW_OK" != "true" ]]; then
  echo "FAIL: custom output preview assertions failed" >&2
  exit 1
fi
dismiss_toast
$AB screenshot "$OUT_DIR/publish-preview-desktop-dark.png"
$AB press Escape >/dev/null
$AB wait 180 >/dev/null

# Supporting decision model: advisory-only UI on Setup and Review Desk.
$AB set viewport 1440 900 >/dev/null
ensure_theme light
$AB open "${BASE_URL}/#/desk/snap_pr42_head?finding=f_pr42_extra" >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait '[data-testid="finding-support"]' >/dev/null
$AB wait 250 >/dev/null
SUPPORT_WHY_OK="$($AB eval "(() => {
  const why = document.querySelector('[data-testid=\"finding-why\"]');
  const support = why?.querySelector('[data-testid=\"finding-support\"]');
  const advisory = why?.querySelector('[data-testid=\"finding-support-advisory\"]');
  const badge = why?.querySelector('[data-testid=\"finding-support-badge\"]');
  const model = why?.querySelector('[data-testid=\"finding-support-model\"]');
  return Boolean(
    support &&
    advisory &&
    badge &&
    model &&
    (advisory.textContent || '').includes('Advisory only - does not suppress findings or change the verdict.') &&
    (badge.textContent || '').trim() === 'Actionable' &&
    (model.textContent || '').includes('typesafe/jev-1.14')
  );
})()")"
echo "support_finding_why: $SUPPORT_WHY_OK"
if [[ "$SUPPORT_WHY_OK" != "true" ]]; then
  echo "FAIL: finding support advisory block missing inside finding-why" >&2
  exit 1
fi
INLINE_SUPPORT_OK="$($AB eval "Boolean(document.querySelector('[data-testid=\"inline-finding-support-f_pr42_extra\"]'))")"
echo "support_inline_pill: $INLINE_SUPPORT_OK"
if [[ "$INLINE_SUPPORT_OK" != "true" ]]; then
  echo "FAIL: inline advisory support pill missing on finding card" >&2
  exit 1
fi
$AB eval "(() => { if (!document.querySelector('[data-testid=\"details-support\"]')) { document.querySelector('[data-testid=\"desk-details-toggle\"]')?.click(); } return true; })()" >/dev/null
$AB wait '[data-testid="details-support"]' >/dev/null
$AB wait 200 >/dev/null
DETAILS_SUPPORT="$($AB eval "document.querySelector('[data-testid=\"details-support\"]')?.textContent?.trim() || ''")"
echo "support_details_row: $DETAILS_SUPPORT"
if [[ "$DETAILS_SUPPORT" != *"completed"* || "$DETAILS_SUPPORT" != *"1 checked"* || "$DETAILS_SUPPORT" != *"\$0.000420"* ]]; then
  echo "FAIL: details support row missing status/counts/exact cost: $DETAILS_SUPPORT" >&2
  exit 1
fi
check_no_overflow support-desk-desktop-light
check_a11y support-desk-desktop-light
check_axe support-desk-desktop-light
$AB eval "(() => { const el = Array.from(document.querySelectorAll('[data-testid=\"finding-why\"]')).find((e) => e.getBoundingClientRect().width > 0); if (!el) return true; let p = el.parentElement; while (p) { const s = getComputedStyle(p); if ((s.overflowY === 'auto' || s.overflowY === 'scroll') && p.scrollHeight > p.clientHeight + 4) { const r = el.getBoundingClientRect(), pr = p.getBoundingClientRect(); p.scrollTop += (r.top - pr.top) - Math.max(40, (p.clientHeight - r.height) / 2); } p = p.parentElement; } return true; })()" >/dev/null
$AB wait 150 >/dev/null
$AB screenshot "$OUT_DIR/desk-finding-support-desktop-light.png"
ensure_theme dark
$AB wait 250 >/dev/null
check_no_overflow support-desk-desktop-dark
check_axe support-desk-desktop-dark
$AB eval "(() => { const el = Array.from(document.querySelectorAll('[data-testid=\"finding-why\"]')).find((e) => e.getBoundingClientRect().width > 0); if (!el) return true; let p = el.parentElement; while (p) { const s = getComputedStyle(p); if ((s.overflowY === 'auto' || s.overflowY === 'scroll') && p.scrollHeight > p.clientHeight + 4) { const r = el.getBoundingClientRect(), pr = p.getBoundingClientRect(); p.scrollTop += (r.top - pr.top) - Math.max(40, (p.clientHeight - r.height) / 2); } p = p.parentElement; } return true; })()" >/dev/null
$AB wait 150 >/dev/null
$AB screenshot "$OUT_DIR/desk-finding-support-desktop-dark.png"
ensure_theme light
$AB set viewport 390 844 >/dev/null
$AB wait 250 >/dev/null
$AB click '[data-testid="desk-more-btn"]' >/dev/null
$AB wait '[data-testid="desk-sheet-about"]' >/dev/null
$AB eval "document.querySelector('[data-testid=\"about-evidence\"]')?.click()" >/dev/null
$AB wait '[data-testid="desk-sheet-evidence"] [data-testid="finding-support"]' >/dev/null
$AB wait 200 >/dev/null
check_no_overflow support-desk-mobile-light
check_axe support-desk-mobile-light
$AB eval "(() => { const el = Array.from(document.querySelectorAll('[data-testid=\"finding-why\"]')).find((e) => e.getBoundingClientRect().width > 0); if (!el) return true; let p = el.parentElement; while (p) { const s = getComputedStyle(p); if ((s.overflowY === 'auto' || s.overflowY === 'scroll') && p.scrollHeight > p.clientHeight + 4) { const r = el.getBoundingClientRect(), pr = p.getBoundingClientRect(); p.scrollTop += (r.top - pr.top) - Math.max(40, (p.clientHeight - r.height) / 2); } p = p.parentElement; } return true; })()" >/dev/null
$AB wait 150 >/dev/null
$AB screenshot "$OUT_DIR/desk-finding-support-mobile-light.png"
$AB press Escape >/dev/null
$AB wait 200 >/dev/null
$AB open "${BASE_URL}/#/setup" >/dev/null
$AB wait '[data-testid="setup-page"]' >/dev/null
ensure_theme dark
$AB wait 200 >/dev/null
$AB open "${BASE_URL}/#/desk/snap_pr42_head?finding=f_pr42_extra" >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait 250 >/dev/null
$AB click '[data-testid="desk-more-btn"]' >/dev/null
$AB wait '[data-testid="desk-sheet-about"]' >/dev/null
$AB eval "document.querySelector('[data-testid=\"about-evidence\"]')?.click()" >/dev/null
$AB wait '[data-testid="desk-sheet-evidence"] [data-testid="finding-support"]' >/dev/null
$AB wait 200 >/dev/null
check_no_overflow support-desk-mobile-dark
check_axe support-desk-mobile-dark
$AB eval "(() => { const el = Array.from(document.querySelectorAll('[data-testid=\"finding-why\"]')).find((e) => e.getBoundingClientRect().width > 0); if (!el) return true; let p = el.parentElement; while (p) { const s = getComputedStyle(p); if ((s.overflowY === 'auto' || s.overflowY === 'scroll') && p.scrollHeight > p.clientHeight + 4) { const r = el.getBoundingClientRect(), pr = p.getBoundingClientRect(); p.scrollTop += (r.top - pr.top) - Math.max(40, (p.clientHeight - r.height) / 2); } p = p.parentElement; } return true; })()" >/dev/null
$AB wait 150 >/dev/null
$AB screenshot "$OUT_DIR/desk-finding-support-mobile-dark.png"
$AB press Escape >/dev/null
$AB wait 200 >/dev/null
$AB open "${BASE_URL}/#/setup" >/dev/null
$AB wait '[data-testid="setup-page"]' >/dev/null
ensure_theme light
$AB wait 200 >/dev/null
$AB set viewport 1440 900 >/dev/null
$AB open "${BASE_URL}/#/desk/snap_pr42_head" >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait 250 >/dev/null
echo "support_desk_advisory_ui: OK"


# Rerun check
$AB click '[data-testid="rerun-btn"]' >/dev/null
$AB wait 300 >/dev/null
dismiss_toast

# Patch Workbench Light & Dark + all 3 presets
ensure_theme light
$AB click '[data-testid="nav-workbench"]' >/dev/null
$AB wait '[data-testid="workbench-results"]' >/dev/null
$AB wait 350 >/dev/null
EMPH_COUNT="$($AB eval "document.querySelectorAll('.diff-emph-add, .diff-emph-del').length")"
echo "workbench_intraline_emph: $EMPH_COUNT"
if [[ "${EMPH_COUNT:-0}" -lt 1 ]]; then
  echo "FAIL: expected intraline emphasis spans in Patch Workbench" >&2
  exit 1
fi
$AB eval "(() => { const el = document.querySelector('[data-testid^=\"wb-finding-\"]'); if (el) el.click(); })()" >/dev/null
$AB wait 300 >/dev/null
WB_HL="$($AB eval "document.querySelectorAll('[data-highlighted=\"true\"]').length")"
echo "workbench_highlighted_lines: $WB_HL"
if [[ "${WB_HL:-0}" -lt 1 ]]; then
  echo "FAIL: expected highlighted line after clicking workbench finding" >&2
  exit 1
fi
$AB eval "window.scrollTo(0, 0)" >/dev/null
$AB wait 120 >/dev/null
check_no_overflow workbench-desktop-light
$AB screenshot --full "$OUT_DIR/workbench-desktop-light.png"

ensure_theme dark
$AB wait 250 >/dev/null
$AB eval "window.scrollTo(0, 0)" >/dev/null
$AB wait 120 >/dev/null
check_no_overflow workbench-desktop-dark
$AB screenshot --full "$OUT_DIR/workbench-desktop-dark.png"

$AB eval "document.querySelector('[data-testid=\"preset-infra\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="preset-infra"]' >/dev/null
$AB wait '[data-testid="workbench-results"]' >/dev/null
$AB wait 250 >/dev/null
INFRA_FINDINGS="$($AB eval "document.querySelectorAll('[data-testid^=\"wb-finding-\"]').length")"
echo "workbench_infra_findings: $INFRA_FINDINGS"
if [[ "${INFRA_FINDINGS:-0}" -lt 1 ]]; then
  echo "FAIL: expected infra preset findings" >&2
  exit 1
fi
$AB click '[data-testid="preset-web-sql"]' >/dev/null
$AB wait '[data-testid="workbench-results"]' >/dev/null
$AB wait 250 >/dev/null
WEBSQL_FINDINGS="$($AB eval "document.querySelectorAll('[data-testid^=\"wb-finding-\"]').length")"
echo "workbench_websql_findings: $WEBSQL_FINDINGS"
if [[ "${WEBSQL_FINDINGS:-0}" -lt 1 ]]; then
  echo "FAIL: expected web-sql preset findings" >&2
  exit 1
fi
$AB click '[data-testid="preset-py-cors"]' >/dev/null
$AB wait '[data-testid="workbench-results"]' >/dev/null
$AB wait 250 >/dev/null
PYCORS_FINDINGS="$($AB eval "document.querySelectorAll('[data-testid^=\"wb-finding-\"]').length")"
echo "workbench_pycors_findings: $PYCORS_FINDINGS"
if [[ "${PYCORS_FINDINGS:-0}" -lt 1 ]]; then
  echo "FAIL: expected py-cors preset findings" >&2
  exit 1
fi
$AB wait '[data-testid="workbench-copy-prompt"]' >/dev/null
echo "workbench_copy_prompt: OK"
$AB click '[data-testid="workbench-tab-flow"]' >/dev/null
$AB wait '[data-testid="change-flow-diagram"]' >/dev/null
echo "workbench_change_flow: OK"

# Hash deep-link checks
for hashroute in digest posture workbench policy pilot installations; do
  $AB open "${BASE_URL}/#/${hashroute}" >/dev/null
  $AB wait "[data-testid=\"${hashroute}-page\"]" >/dev/null
done
$AB open "${BASE_URL}/#/desk/snap_pr42_head" >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB open "${BASE_URL}/#/inbox" >/dev/null
$AB wait '[data-testid="inbox-list"]' >/dev/null

# Verify PR metadata title renders on Inbox
INBOX_HAS_TITLE="$($AB eval "document.body.innerText.includes('Add 30s webhook HTTP timeout')")"
echo "inbox_pr_title: $INBOX_HAS_TITLE"
if [[ "$INBOX_HAS_TITLE" != "true" ]]; then
  echo "FAIL: expected PR #42 title on Inbox" >&2
  exit 1
fi
echo "hash_deep_links: OK (7 routes)"

# Installations Light
ensure_theme light
$AB click '[data-testid="nav-installations"]' >/dev/null
$AB wait '[data-testid="installations-page"]' >/dev/null
$AB wait '[data-testid="deliveries-panel"]' >/dev/null
$AB wait '[data-testid="github-app-manifest-panel"]' >/dev/null
$AB eval "document.querySelector('[data-testid=\"github-app-manifest-panel\"] button')?.click()" >/dev/null
$AB wait '[data-testid="copy-manifest-btn"]' >/dev/null
echo "installations_deliveries_and_manifest: OK"
$AB click '[data-testid^="repo-delete-"]' >/dev/null
$AB wait '[data-testid="repo-delete-dialog"]' >/dev/null
DEL_EMPTY_DISABLED="$($AB eval "document.querySelector('[data-testid=\"repo-delete-confirm-btn\"]')?.disabled === true")"
$AB fill '[data-testid="repo-delete-confirm-input"]' 'wrong/repo' >/dev/null
$AB wait 100 >/dev/null
DEL_WRONG_DISABLED="$($AB eval "document.querySelector('[data-testid=\"repo-delete-confirm-btn\"]')?.disabled === true")"
echo "repo_delete_guard: empty_disabled=$DEL_EMPTY_DISABLED wrong_disabled=$DEL_WRONG_DISABLED"
if [[ "$DEL_EMPTY_DISABLED" != "true" || "$DEL_WRONG_DISABLED" != "true" ]]; then
  echo "FAIL: repo delete confirm button must stay disabled until exact fullName matches" >&2
  exit 1
fi
$AB press Escape >/dev/null
$AB wait 180 >/dev/null
$AB wait 250 >/dev/null
check_no_overflow installations-desktop-light
check_a11y installations
$AB screenshot --full "$OUT_DIR/installations-desktop-light.png"

# Policy Dark (Validator, Hierarchy, Learned Rules)
ensure_theme dark
$AB click '[data-testid="nav-policy"]' >/dev/null
$AB wait '[data-testid="policy-page"]' >/dev/null
$AB click '[data-testid="policy-validate-btn"]' >/dev/null
$AB wait '[data-testid="policy-match-result"]' >/dev/null
$AB wait 250 >/dev/null
POLICY_PROFILE="$($AB eval "document.querySelector('[data-testid=\"policy-profile-line\"]')?.innerText || ''")"
if [[ "$POLICY_PROFILE" != *"Profile: chill"* || "$POLICY_PROFILE" != *"minSeverity: warning (source: profile)"* || "$POLICY_PROFILE" != *"failOn source: policy"* ]]; then
  echo "FAIL: policy validate profile/source line = $POLICY_PROFILE" >&2
  exit 1
fi
$AB click '[data-testid="analyzer-scope-go-ast"]' >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="analyzer-scope-all"]' >/dev/null
$AB wait 150 >/dev/null
check_no_overflow policy-desktop-dark
$AB screenshot --full "$OUT_DIR/policy-desktop-dark.png"

$AB click '[data-testid="policy-tab-hierarchy"]' >/dev/null
$AB wait '[data-testid="policy-explain-result"]' >/dev/null
$AB wait 200 >/dev/null
POLICY_EXPLAIN="$($AB eval "document.querySelector('[data-testid=\"policy-profile-result\"]')?.innerText || ''")"
if [[ "$POLICY_EXPLAIN" != *"Profile: chill"* || "$POLICY_EXPLAIN" != *"source: repository layer"* || "$POLICY_EXPLAIN" != *"minSeverity: warning"* ]]; then
  echo "FAIL: policy explain profile/source line = $POLICY_EXPLAIN" >&2
  exit 1
fi
$AB screenshot "$OUT_DIR/policy-hierarchy-desktop-dark.png"

# Suggestions tab: demo mode never reads the filesystem, so the panel must
# show a clear unavailable state (the real flow is unit/API tested in local mode).
$AB click '[data-testid="policy-tab-suggestions"]' >/dev/null
$AB wait '[data-testid="policy-suggestions-unavailable"]' >/dev/null
$AB wait 200 >/dev/null
POLICY_SUGGEST="$($AB eval "document.querySelector('[data-testid=\"policy-suggestions-unavailable\"]')?.innerText || ''")"
if [[ "$POLICY_SUGGEST" != *"unavailable"* || "$POLICY_SUGGEST" != *"local mode"* ]]; then
  echo "FAIL: policy suggestions unavailable state = $POLICY_SUGGEST" >&2
  exit 1
fi
$AB screenshot "$OUT_DIR/policy-suggestions-desktop-dark.png"

$AB click '[data-testid="policy-tab-learnings"]' >/dev/null
$AB wait '[data-testid="learned-rules-list"]' >/dev/null
$AB click '[data-testid="approve-rule-lr_demo_1"]' >/dev/null
$AB wait 300 >/dev/null
dismiss_toast
$AB screenshot "$OUT_DIR/policy-learnings-desktop-dark.png"

# R30-18: review settings studio API assertions against the live demo server.
# The demo MemStore supports overrides, so save/delete is exercised safely and
# restored afterwards to avoid polluting later QA.
STUDIO_GET="$(curl -sf "${BASE_URL}/v1/settings/studio?workspace=shadow")"
echo "$STUDIO_GET" | grep '"scope":"workspace"' >/dev/null
echo "$STUDIO_GET" | grep '"retention"' >/dev/null
echo "$STUDIO_GET" | grep '"connectedTools"' >/dev/null
echo "$STUDIO_GET" | grep '"tokenSet"' >/dev/null
echo "$STUDIO_GET" | grep '"secretSet"' >/dev/null
if echo "$STUDIO_GET" | grep -qiE 'super-secret|BEGIN [A-Z ]*PRIVATE KEY|"token":"[^"]+"'; then
  echo "FAIL: studio GET leaked a secret value" >&2
  exit 1
fi
echo "studio_get_redacted: OK"

# Invalid override is rejected with 400 and zero writes.
STUDIO_BAD="$(curl -s -o /dev/null -w '%{http_code}' -X PUT "${BASE_URL}/v1/settings/studio" -H 'Content-Type: application/json' \
  -d '{"workspace":"shadow","policyJson":"{\"schemaVersion\":1,\"bogus\":true}"}')"
if [[ "$STUDIO_BAD" != "400" ]]; then
  echo "FAIL: studio invalid put status = $STUDIO_BAD, want 400" >&2
  exit 1
fi
STUDIO_OVERSIZED="$(curl -s -o /dev/null -w '%{http_code}' -X PUT "${BASE_URL}/v1/settings/studio" -H 'Content-Type: application/json' \
  -d "{\"workspace\":\"shadow\",\"policyJson\":\"{\\\"schemaVersion\\\":1,\\\"pad\\\":\\\"$(python3 -c 'print("x"*70000)')\\\"}\"}")"
if [[ "$STUDIO_OVERSIZED" != "400" ]]; then
  echo "FAIL: studio oversized put status = $STUDIO_OVERSIZED, want 400" >&2
  exit 1
fi
echo "studio_validation_400: OK"

# Save a workspace override, verify it is effective, then delete it again.
curl -sf -X PUT "${BASE_URL}/v1/settings/studio" -H 'Content-Type: application/json' \
  -d '{"workspace":"shadow","policyJson":"{\"schemaVersion\":1,\"profile\":\"quiet\"}"}' | grep '"scope":"workspace"' >/dev/null
STUDIO_AFTER_PUT="$(curl -sf "${BASE_URL}/v1/settings/studio?workspace=shadow")"
echo "$STUDIO_AFTER_PUT" | grep '"profile":"quiet"' >/dev/null
echo "$STUDIO_AFTER_PUT" | grep '"workspaceOverride"' >/dev/null
curl -sf -X DELETE "${BASE_URL}/v1/settings/studio?workspace=shadow" | grep '"deleted":true' >/dev/null
STUDIO_AFTER_DELETE="$(curl -sf "${BASE_URL}/v1/settings/studio?workspace=shadow")"
if echo "$STUDIO_AFTER_DELETE" | grep -q '"workspaceOverride"'; then
  echo "FAIL: studio override still present after delete" >&2
  exit 1
fi
echo "studio_save_delete_restore: OK"

# Preview: explicit no-run state, then the exact body for the demo run.
STUDIO_PREVIEW_NONE="$(curl -sf -X POST "${BASE_URL}/v1/settings/studio/preview" -H 'Content-Type: application/json' \
  -d '{"workspace":"shadow","policyJson":"{\"schemaVersion\":1}"}')"
echo "$STUDIO_PREVIEW_NONE" | grep '"previewAvailable":false' >/dev/null
echo "$STUDIO_PREVIEW_NONE" | grep '"reason":"no_review_selected"' >/dev/null
STUDIO_PREVIEW_RUN="$(curl -sf -X POST "${BASE_URL}/v1/settings/studio/preview" -H 'Content-Type: application/json' \
  -d '{"workspace":"shadow","repository":"octo/payments-api","policyJson":"{\"schemaVersion\":1,\"output\":{\"tone\":\"concise\"}}","runId":"run_pr42_latest"}')"
echo "$STUDIO_PREVIEW_RUN" | grep '"previewAvailable":true' >/dev/null
echo "$STUDIO_PREVIEW_RUN" | grep '"body":"' >/dev/null
echo "studio_preview_api: OK"

# Studio browser flow (desktop dark first, matching the policy section theme).
$AB click '[data-testid="nav-studio"]' >/dev/null
$AB wait '[data-testid="studio-page"]' >/dev/null
$AB wait '[data-testid="studio-effective-table"]' >/dev/null
STUDIO_PROFILE_SOURCE="$($AB eval "document.querySelector('[data-testid=\"studio-effective-profile-source\"]')?.textContent || ''")"
echo "studio_profile_source: $STUDIO_PROFILE_SOURCE"
if [[ "$STUDIO_PROFILE_SOURCE" != *"built-in"* ]]; then
  echo "FAIL: studio effective profile source = $STUDIO_PROFILE_SOURCE" >&2
  exit 1
fi
# Retention tab content is inside a tab panel; switch to it first.
$AB click '[data-testid="studio-tab-retention"]' >/dev/null
$AB wait '[data-testid="studio-retention-display"]' >/dev/null
STUDIO_RETENTION="$($AB eval "document.querySelector('[data-testid=\"studio-retention-display\"]')?.textContent || ''")"
if [[ "$STUDIO_RETENTION" != *"30"* ]]; then
  echo "FAIL: studio retention display = $STUDIO_RETENTION" >&2
  exit 1
fi
$AB click '[data-testid="studio-tab-tools"]' >/dev/null
$AB wait '[data-testid="studio-tools-panel"]' >/dev/null
STUDIO_TOOLS="$($AB eval "document.querySelector('[data-testid=\"studio-tools-panel\"]')?.innerText || ''")"
if echo "$STUDIO_TOOLS" | grep -qiE 'super-secret|PRIVATE KEY'; then
  echo "FAIL: studio tools panel leaked a secret" >&2
  exit 1
fi
$AB screenshot "$OUT_DIR/studio-tools-desktop-dark.png"

# Overrides tab: validation error, then save + delete restore through the UI.
$AB click '[data-testid="studio-tab-overrides"]' >/dev/null
$AB wait '[data-testid="studio-policy-editor"]' >/dev/null
$AB fill '[data-testid="studio-policy-editor"]' '{"schemaVersion":1,"bogus":true}' >/dev/null
$AB click '[data-testid="studio-validate-btn"]' >/dev/null
$AB wait '[data-testid="studio-validation-errors"]' >/dev/null
$AB fill '[data-testid="studio-policy-editor"]' '{"schemaVersion":1,"profile":"quiet"}' >/dev/null
$AB click '[data-testid="studio-validate-btn"]' >/dev/null
$AB wait '[data-testid="studio-validation-ok"]' >/dev/null
$AB click '[data-testid="studio-confirm-save"]' >/dev/null
$AB click '[data-testid="studio-save-override"]' >/dev/null
$AB wait 400 >/dev/null
STUDIO_SAVE_STATUS="$($AB eval "document.querySelector('[data-testid=\"studio-status-text\"]')?.textContent || ''")"
if [[ "$STUDIO_SAVE_STATUS" != *"saved"* && "$STUDIO_SAVE_STATUS" != *"Saved"* ]]; then
  echo "FAIL: studio save status = $STUDIO_SAVE_STATUS" >&2
  exit 1
fi
$AB wait '[data-testid="studio-override-current"]' >/dev/null
dismiss_toast
# Restore: delete the override again so later QA sees a clean demo store.
$AB click '[data-testid="studio-confirm-delete"]' >/dev/null
$AB click '[data-testid="studio-delete-override"]' >/dev/null
$AB wait 400 >/dev/null
$AB wait '[data-testid="studio-override-none"]' >/dev/null
dismiss_toast
echo "studio_ui_save_delete: OK"

# Preview tab: no-run state, then an exact body for the demo run.
$AB click '[data-testid="studio-tab-preview"]' >/dev/null
$AB wait '[data-testid="studio-preview-panel"]' >/dev/null
$AB click '[data-testid="studio-preview-button"]' >/dev/null
$AB wait '[data-testid="studio-preview-no-run"]' >/dev/null
STUDIO_NO_RUN="$($AB eval "document.querySelector('[data-testid=\"studio-preview-reason\"]')?.textContent || ''")"
if [[ "$STUDIO_NO_RUN" != *"No review selected"* ]]; then
  echo "FAIL: studio no-run reason = $STUDIO_NO_RUN" >&2
  exit 1
fi
pick_select studio-preview-repo-select octo/payments-api
$AB wait 400 >/dev/null
pick_select_index studio-preview-revision-select 1
$AB wait 400 >/dev/null
pick_select_index studio-preview-run-select 1
$AB click '[data-testid="studio-preview-button"]' >/dev/null
$AB wait '[data-testid="studio-preview-body"]' >/dev/null
STUDIO_BODY_LEN="$($AB eval "(document.querySelector('[data-testid=\"studio-preview-body\"]')?.textContent || '').length")"
if [[ "$STUDIO_BODY_LEN" -lt 100 ]]; then
  echo "FAIL: studio preview body too short: $STUDIO_BODY_LEN" >&2
  exit 1
fi
$AB screenshot --full "$OUT_DIR/studio-preview-desktop-dark.png"
check_no_overflow studio-desktop-dark
check_a11y studio
check_axe studio-desktop-dark

# Studio mobile light + dark: overflow and axe.
$AB set viewport 390 844 >/dev/null
ensure_theme light
$AB wait 250 >/dev/null
check_no_overflow studio-mobile-light
check_axe studio-mobile-light
$AB screenshot --full "$OUT_DIR/studio-mobile-light.png"
ensure_theme dark
$AB wait 250 >/dev/null
check_no_overflow studio-mobile-dark
check_axe studio-mobile-dark
$AB screenshot --full "$OUT_DIR/studio-mobile-dark.png"
$AB set viewport 1440 900 >/dev/null
ensure_theme light
$AB wait 250 >/dev/null
check_no_overflow studio-desktop-light
check_axe studio-desktop-light
$AB screenshot --full "$OUT_DIR/studio-desktop-light.png"
echo "studio_browser_flow: OK"

# Digest Light & Dark + Precision ring check
apply_digest_range() {
  $AB eval "(() => {
    const setVal = (sel, val) => {
      const el = document.querySelector(sel);
      if (!el) throw new Error('missing ' + sel);
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
      setter.call(el, val);
      el.dispatchEvent(new Event('input', { bubbles: true }));
      el.dispatchEvent(new Event('change', { bubbles: true }));
    };
    setVal('[data-testid=\"digest-from\"]', '$1');
    setVal('[data-testid=\"digest-to\"]', '$2');
    document.querySelector('[data-testid=\"digest-apply-range\"]').click();
    return 'OK';
  })()" >/dev/null
}
ensure_theme light
$AB click '[data-testid="nav-digest"]' >/dev/null
$AB wait '[data-testid="digest-page"]' >/dev/null
$AB wait '[data-testid="precision-ring-value"]' >/dev/null
$AB wait 300 >/dev/null
RING_VAL="$($AB eval "document.querySelector('[data-testid=\"precision-ring-value\"]')?.textContent || ''")"
echo "digest_precision_ring: $RING_VAL"
$AB wait '[data-testid="digest-trends-table"]' >/dev/null
TREND_ROWS="$($AB eval "document.querySelectorAll('[data-testid^=\"digest-trend-row-\"]').length")"
echo "digest_trend_rows: $TREND_ROWS"
if [[ "$TREND_ROWS" -lt 1 ]]; then echo "FAIL: digest trend table has no rows" >&2; exit 1; fi
apply_digest_range 2030-01-01 2030-01-02
$AB wait '[data-testid="digest-trends-empty"]' >/dev/null
check_no_overflow digest-empty-range-desktop-light
apply_digest_range 2026-12-21 2026-12-21
$AB wait '[data-testid="digest-trends-table"]' >/dev/null
$AB wait 150 >/dev/null
RANGE_NOTE="$($AB eval "document.querySelector('[data-testid=\"digest-range-note\"]')?.innerText || ''")"
if [[ "$RANGE_NOTE" != *"2026-12-21"* ]]; then echo "FAIL: digest range note = $RANGE_NOTE" >&2; exit 1; fi
$AB eval "document.querySelector('[data-testid=\"digest-clear-range\"]').click()" >/dev/null
$AB wait '[data-testid="digest-trends-table"]' >/dev/null
$AB wait 150 >/dev/null
ALL_TIME_NOTE="$($AB eval "document.querySelector('[data-testid=\"digest-range-note\"]')?.innerText || ''")"
if [[ "$ALL_TIME_NOTE" != *"all recorded history"* ]]; then echo "FAIL: digest all-time note = $ALL_TIME_NOTE" >&2; exit 1; fi
check_no_overflow digest-desktop-light
$AB screenshot --full "$OUT_DIR/digest-desktop-light.png"

ensure_theme dark
$AB wait 250 >/dev/null
check_no_overflow digest-desktop-dark
$AB screenshot --full "$OUT_DIR/digest-desktop-dark.png"

# Digest mobile light/dark
$AB set viewport 390 844 >/dev/null
ensure_theme light
$AB wait 250 >/dev/null
check_no_overflow digest-mobile-light
$AB screenshot --full "$OUT_DIR/digest-mobile-light.png"
ensure_theme dark
$AB wait 250 >/dev/null
check_no_overflow digest-mobile-dark
$AB screenshot --full "$OUT_DIR/digest-mobile-dark.png"
$AB set viewport 1440 900 >/dev/null
$AB wait 200 >/dev/null

# Security Posture page: nav, chart/table fallback, range filter, empty state,
# coverage banner, SBOM status, desktop/mobile light/dark overflow + axe.
ensure_theme light
$AB click '[data-testid="nav-posture"]' >/dev/null
$AB wait '[data-testid="posture-page"]' >/dev/null
$AB wait '[data-testid="posture-coverage-banner"]' >/dev/null
$AB wait 300 >/dev/null

# Coverage state banner is present and explicit.
COVERAGE_STATE="$($AB eval "document.querySelector('[data-testid=\"posture-coverage-banner\"]')?.getAttribute('data-coverage-state') || ''")"
echo "posture_coverage_state: $COVERAGE_STATE"
if [[ -z "$COVERAGE_STATE" ]]; then echo "FAIL: posture coverage state missing" >&2; exit 1; fi

# Severity chart has role=img with descriptive label, and table fallback exists.
SEVERITY_CHART_ROLE="$($AB eval "document.querySelector('[data-testid=\"posture-severity-chart\"]')?.getAttribute('role') || ''")"
if [[ "$SEVERITY_CHART_ROLE" != '"img"' ]]; then echo "FAIL: posture severity chart role = $SEVERITY_CHART_ROLE" >&2; exit 1; fi
$AB wait '[data-testid="posture-severity-table"]' >/dev/null
echo "posture_severity_chart_table: OK"

# SBOM status is explicit.
$AB wait '[data-testid="posture-sbom-status"]' >/dev/null
SBOM_STATUS="$($AB eval "document.querySelector('[data-testid=\"posture-sbom-status\"]')?.textContent || ''")"
echo "posture_sbom_status: $SBOM_STATUS"
if [[ -z "$SBOM_STATUS" ]]; then echo "FAIL: posture SBOM status missing" >&2; exit 1; fi

# Top rules and top files panels render.
$AB wait '[data-testid="posture-top-rules"]' >/dev/null
$AB wait '[data-testid="posture-top-files"]' >/dev/null
echo "posture_top_lists: OK"

# Aging panel renders.
$AB wait '[data-testid="posture-aging"]' >/dev/null
echo "posture_aging: OK"

# Range filter: empty future range shows explicit empty state.
apply_posture_range() {
  $AB eval "(() => {
    const setVal = (sel, val) => {
      const el = document.querySelector(sel);
      if (!el) throw new Error('missing ' + sel);
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
      setter.call(el, val);
      el.dispatchEvent(new Event('input', { bubbles: true }));
      el.dispatchEvent(new Event('change', { bubbles: true }));
    };
    setVal('[data-testid=\"posture-from\"]', '$1');
    setVal('[data-testid=\"posture-to\"]', '$2');
    document.querySelector('[data-testid=\"posture-apply-range\"]').click();
    return 'OK';
  })()" >/dev/null
}
apply_posture_range 2030-01-01 2030-01-02
$AB wait '[data-testid="posture-empty"]' >/dev/null
check_no_overflow posture-empty-range-desktop-light
echo "posture_empty_range: OK"

# Clear range returns to all-time data.
$AB eval "document.querySelector('[data-testid=\"posture-clear-range\"]').click()" >/dev/null
$AB wait '[data-testid="posture-coverage-banner"]' >/dev/null
$AB wait 150 >/dev/null
check_no_overflow posture-desktop-light
$AB screenshot --full "$OUT_DIR/posture-desktop-light.png"

# Axe check on posture page (desktop light).
check_axe posture-desktop-light

ensure_theme dark
$AB wait 250 >/dev/null
check_no_overflow posture-desktop-dark
check_axe posture-desktop-dark
$AB screenshot --full "$OUT_DIR/posture-desktop-dark.png"

# Posture mobile light/dark.
$AB set viewport 390 844 >/dev/null
ensure_theme light
$AB wait 250 >/dev/null
check_no_overflow posture-mobile-light
check_axe posture-mobile-light
$AB screenshot --full "$OUT_DIR/posture-mobile-light.png"
ensure_theme dark
$AB wait 250 >/dev/null
check_no_overflow posture-mobile-dark
$AB screenshot --full "$OUT_DIR/posture-mobile-dark.png"
$AB set viewport 1440 900 >/dev/null
$AB wait 200 >/dev/null

# R30-19: triage and risk queue API assertions against the live demo server.
QUEUE_GET="$(curl -sf "${BASE_URL}/v1/workspace/queue?workspace=shadow")"
echo "$QUEUE_GET" | python3 -c '
import json, sys
q = json.load(sys.stdin)
assert q["readOnly"] is True, "readOnly must be true"
assert q["total"] >= 5, "demo queue must be populated"
items = q["items"]
assert [i["rank"] for i in items] == list(range(1, len(items) + 1)), "ranks sequential"
scores = [i["priorityScore"] for i in items]
assert scores == sorted(scores, reverse=True), "priority score descending"
for i in items:
    assert i["reasons"], "why-rank reasons present"
    assert sum(r["weight"] for r in i["reasons"]) == i["priorityScore"], "score equals reason weight sum"
    blob = json.dumps(i).lower().replace("authorassociation", "")
    assert "author" not in blob, "no author identity in items"
stale = [i for i in items if i["pullRequestNumber"] == 48]
assert stale and stale[0]["staleHead"] is True, "demo PR 48 stale head flagged"
assert stale[0]["state"] != "ready", "stale item never ready"
assert q["ageReference"] and q["ageReferenceSource"] == "latest_recorded", "deterministic age reference"
assert any(v["name"] == "Needs attention" for v in q["savedViews"]), "demo saved view listed"
print("queue_api_shape: OK")
'
QUEUE_GET2="$(curl -sf "${BASE_URL}/v1/workspace/queue?workspace=shadow")"
if [[ "$QUEUE_GET" != "$QUEUE_GET2" ]]; then
  echo "FAIL: queue response is not deterministic across calls" >&2
  exit 1
fi
echo "queue_api_deterministic: OK"

# Queue filters: state, min risk, repository, author association, asOf.
curl -sf "${BASE_URL}/v1/workspace/queue?workspace=shadow&state=blocked" | python3 -c '
import json, sys
q = json.load(sys.stdin)
assert q["total"] >= 1, "demo has blocked items"
assert all(i["state"] == "blocked" for i in q["items"]), "state filter"
assert q["filters"]["state"] == "blocked", "applied filters echo"
print("queue_filter_state: OK")
'
curl -sf "${BASE_URL}/v1/workspace/queue?workspace=shadow&minRiskLevel=4" | python3 -c '
import json, sys
q = json.load(sys.stdin)
assert all(i["riskLevel"] >= 4 for i in q["items"]), "minRiskLevel filter"
print("queue_filter_risk: OK")
'
curl -sf "${BASE_URL}/v1/workspace/queue?workspace=shadow&repository=octo/empty-service" | python3 -c '
import json, sys
q = json.load(sys.stdin)
assert q["isEmpty"] is True and q["total"] == 0, "empty repository is an explicit empty state"
print("queue_filter_empty: OK")
'
curl -sf "${BASE_URL}/v1/workspace/queue?workspace=shadow&asOf=2026-12-25T00:00:00Z" | python3 -c '
import json, sys
q = json.load(sys.stdin)
assert q["ageReferenceSource"] == "as_of" and q["ageReference"] == "2026-12-25T00:00:00Z", "explicit asOf reference"
print("queue_asof: OK")
'
for bad in "state=bogus" "minRiskLevel=9" "repository=no-slash" "authorAssociation=alice" "asOf=not-a-date"; do
  code="$(curl -s -o /dev/null -w '%{http_code}' "${BASE_URL}/v1/workspace/queue?workspace=shadow&${bad}")"
  if [[ "$code" != "400" ]]; then
    echo "FAIL: queue invalid filter ${bad} status = $code, want 400" >&2
    exit 1
  fi
done
code="$(curl -s -o /dev/null -w '%{http_code}' "${BASE_URL}/v1/workspace/queue?workspace=shadow&view=no-such-view")"
if [[ "$code" != "404" ]]; then
  echo "FAIL: queue unknown view status = $code, want 404" >&2
  exit 1
fi
echo "queue_filter_validation: OK"

# Saved views over the API: create, apply, duplicate 409, delete, 404 repeat.
QUEUE_VIEW_CREATE="$(curl -sf -X POST "${BASE_URL}/v1/workspace/queue/views?workspace=shadow" -H 'Content-Type: application/json' \
  -d '{"name":"QA api view","filters":{"state":"attention"}}')"
QUEUE_VIEW_ID="$(echo "$QUEUE_VIEW_CREATE" | python3 -c 'import json,sys; print(json.load(sys.stdin)["view"]["id"])')"
echo "$QUEUE_VIEW_CREATE" | grep '"name":"QA api view"' >/dev/null
curl -sf "${BASE_URL}/v1/workspace/queue?workspace=shadow&view=${QUEUE_VIEW_ID}" | python3 -c '
import json, sys
q = json.load(sys.stdin)
assert q["appliedView"], "appliedView echoed"
assert q["total"] >= 1 and all(i["state"] == "attention" for i in q["items"]), "view filters applied"
print("queue_view_apply: OK")
'
code="$(curl -s -o /dev/null -w '%{http_code}' -X POST "${BASE_URL}/v1/workspace/queue/views?workspace=shadow" -H 'Content-Type: application/json' \
  -d '{"name":"QA api view","filters":{}}')"
if [[ "$code" != "409" ]]; then
  echo "FAIL: queue duplicate view status = $code, want 409" >&2
  exit 1
fi
code="$(curl -s -o /dev/null -w '%{http_code}' -X POST "${BASE_URL}/v1/workspace/queue/views?workspace=shadow" -H 'Content-Type: application/json' \
  -d '{"name":"bad","filters":{"state":"bogus"}}')"
if [[ "$code" != "400" ]]; then
  echo "FAIL: queue invalid view status = $code, want 400" >&2
  exit 1
fi
curl -sf -X DELETE "${BASE_URL}/v1/workspace/queue/views/${QUEUE_VIEW_ID}?workspace=shadow" | grep '"deleted":true' >/dev/null
code="$(curl -s -o /dev/null -w '%{http_code}' -X DELETE "${BASE_URL}/v1/workspace/queue/views/${QUEUE_VIEW_ID}?workspace=shadow")"
if [[ "$code" != "404" ]]; then
  echo "FAIL: queue delete repeat status = $code, want 404" >&2
  exit 1
fi
echo "queue_views_crud: OK"

# Triage queue browser flow: nav, ranking, why-rank, filters, saved views,
# keyboard open, empty state, desktop/mobile light/dark overflow + axe.
ensure_theme light
$AB click '[data-testid="nav-queue"]' >/dev/null
$AB wait '[data-testid="queue-page"]' >/dev/null
$AB wait '[data-testid="queue-item"]' >/dev/null
$AB wait 300 >/dev/null

QUEUE_RANKS_OK="$($AB eval "(() => { const items = Array.from(document.querySelectorAll('[data-testid=\"queue-item\"]')); const ranks = items.map((el) => Number(el.getAttribute('data-rank'))); return items.length >= 5 && ranks.every((r, i) => r === i + 1); })()")"
echo "queue_ranks_sequential: $QUEUE_RANKS_OK"
if [[ "$QUEUE_RANKS_OK" != "true" ]]; then
  echo "FAIL: queue ranks are not sequential from 1" >&2
  exit 1
fi
QUEUE_READONLY="$($AB eval "document.querySelector('[data-testid=\"queue-readonly-note\"]')?.textContent || ''")"
if [[ "$QUEUE_READONLY" != *"never auto-merges"* ]]; then
  echo "FAIL: queue read-only notice missing: $QUEUE_READONLY" >&2
  exit 1
fi
QUEUE_AGE_REF="$($AB eval "document.querySelector('[data-testid=\"queue-age-reference\"]')?.textContent || ''")"
if [[ "$QUEUE_AGE_REF" != *"Age reference"* ]]; then
  echo "FAIL: queue age reference label missing: $QUEUE_AGE_REF" >&2
  exit 1
fi
echo "queue_nav_readonly_ageref: OK"

# Why-this-rank expands with coded, weighted reasons.
$AB eval "document.querySelector('[data-testid=\"queue-why-toggle\"]').click()" >/dev/null
$AB wait '[data-testid="queue-why-list"]' >/dev/null
QUEUE_WHY_OK="$($AB eval "(() => { const codes = Array.from(document.querySelectorAll('[data-testid=\"queue-why-code\"]')); const weights = Array.from(document.querySelectorAll('[data-testid=\"queue-why-weight\"]')); const details = Array.from(document.querySelectorAll('[data-testid=\"queue-why-detail\"]')); return codes.length > 0 && weights.length === codes.length && details.length === codes.length && weights.every((w) => /^\\+\\d+$/.test((w.textContent || '').trim())); })()")"
echo "queue_why_rank: $QUEUE_WHY_OK"
if [[ "$QUEUE_WHY_OK" != "true" ]]; then
  echo "FAIL: why-this-rank reasons missing codes/weights/details" >&2
  exit 1
fi
$AB eval "document.querySelector('[data-testid=\"queue-why-toggle\"]').click()" >/dev/null

# State filter through the UI.
pick_select queue-filter-state blocked
$AB click '[data-testid="queue-apply-filters"]' >/dev/null
$AB wait --fn "(() => { const items = Array.from(document.querySelectorAll('[data-testid=\"queue-item\"]')); return items.length >= 1 && items.every((el) => el.getAttribute('data-state') === 'blocked'); })()" >/dev/null
echo "queue_ui_filter_state: OK"
$AB click '[data-testid="queue-clear-filters"]' >/dev/null
$AB wait --fn "document.querySelectorAll('[data-testid=\"queue-item\"]').length >= 5" >/dev/null

# Saved view apply through the UI (seeded demo view).
pick_select queue-view-select qview_demo_attention
$AB wait --fn "(() => { const items = Array.from(document.querySelectorAll('[data-testid=\"queue-item\"]')); return items.length >= 1 && items.every((el) => el.getAttribute('data-state') === 'attention'); })()" >/dev/null
echo "queue_ui_view_apply: OK"

# Saved view create through the UI, then delete with two-step confirmation.
$AB click '[data-testid="queue-clear-filters"]' >/dev/null
$AB wait --fn "document.querySelectorAll('[data-testid=\"queue-item\"]').length >= 5" >/dev/null
$AB fill '[data-testid="queue-view-name"]' 'QA browser view' >/dev/null
$AB click '[data-testid="queue-view-save"]' >/dev/null
$AB eval "document.querySelector('[data-testid=\"queue-view-select\"]')?.click()" >/dev/null
$AB wait --fn "!!document.querySelector('[data-select-popover=\"queue-view-select\"]')" >/dev/null
$AB wait --fn "Array.from(document.querySelectorAll('[data-select-value]')).some((o) => (o.textContent || '').includes('QA browser view'))" >/dev/null
echo "queue_ui_view_save: OK"
$AB eval "(() => { const opt = Array.from(document.querySelectorAll('[data-select-value]')).find((o) => (o.textContent || '').includes('QA browser view')); if (!opt) throw new Error('created view option missing'); opt.click(); return ''; })()" >/dev/null
$AB wait 300 >/dev/null
$AB click '[data-testid="queue-view-delete"]' >/dev/null
$AB wait --fn "(document.querySelector('[data-testid=\"queue-view-delete\"]')?.textContent || '').includes('Confirm')" >/dev/null
$AB click '[data-testid="queue-view-delete"]' >/dev/null
$AB eval "document.querySelector('[data-testid=\"queue-view-select\"]')?.click()" >/dev/null
$AB wait --fn "!!document.querySelector('[data-select-popover=\"queue-view-select\"]')" >/dev/null
$AB wait --fn "!Array.from(document.querySelectorAll('[data-select-value]')).some((o) => (o.textContent || '').includes('QA browser view'))" >/dev/null
$AB press Escape >/dev/null
echo "queue_ui_view_delete: OK"

# Empty state through the repository filter (octo/empty-service has no snapshots).
pick_select queue-filter-repo octo/empty-service
$AB click '[data-testid="queue-apply-filters"]' >/dev/null
$AB wait '[data-testid="queue-empty"]' >/dev/null
echo "queue_ui_empty: OK"
$AB click '[data-testid="queue-clear-filters"]' >/dev/null
$AB wait --fn "document.querySelectorAll('[data-testid=\"queue-item\"]').length >= 5" >/dev/null

# Keyboard: focus the first item's open button, j moves down, Enter opens the Review Desk.
$AB eval "document.querySelector('[data-testid=\"queue-item-open\"]').focus()" >/dev/null
$AB press j >/dev/null
$AB wait 150 >/dev/null
QUEUE_FOCUSED_RANK="$($AB eval "document.activeElement?.closest('[data-testid=\"queue-item\"]')?.getAttribute('data-rank') || ''")"
echo "queue_keyboard_focus_rank: $QUEUE_FOCUSED_RANK"
if [[ "$QUEUE_FOCUSED_RANK" != '"2"' ]]; then
  echo "FAIL: j did not move focus to rank 2 (got $QUEUE_FOCUSED_RANK)" >&2
  exit 1
fi
$AB press Enter >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
echo "queue_keyboard_open_desk: OK"
$AB click '[data-testid="nav-queue"]' >/dev/null
$AB wait '[data-testid="queue-page"]' >/dev/null
$AB wait '[data-testid="queue-item"]' >/dev/null
$AB wait 250 >/dev/null

# Overflow + axe, desktop and mobile, light and dark.
check_no_overflow queue-desktop-light
check_axe queue-desktop-light
$AB screenshot --full "$OUT_DIR/queue-desktop-light.png"
ensure_theme dark
$AB wait 250 >/dev/null
check_no_overflow queue-desktop-dark
check_axe queue-desktop-dark
$AB screenshot --full "$OUT_DIR/queue-desktop-dark.png"
$AB set viewport 390 844 >/dev/null
ensure_theme light
$AB wait 250 >/dev/null
check_no_overflow queue-mobile-light
check_axe queue-mobile-light
$AB screenshot --full "$OUT_DIR/queue-mobile-light.png"
ensure_theme dark
$AB wait 250 >/dev/null
check_no_overflow queue-mobile-dark
check_axe queue-mobile-dark
$AB screenshot --full "$OUT_DIR/queue-mobile-dark.png"
$AB set viewport 1440 900 >/dev/null
ensure_theme light
$AB wait 200 >/dev/null

# Pilot Light (Live Go comparator)
ensure_theme light
$AB click '[data-testid="nav-pilot"]' >/dev/null
$AB wait '[data-testid="pilot-page"]' >/dev/null
$AB wait '[data-testid="pilot-compare-report"]' >/dev/null
$AB wait 300 >/dev/null
PILOT_BASELINE_CHECK="$($AB eval "(() => { const txt = document.body.innerText || ''; return txt.includes('DiffOtter and Baseline') && !/\bmira\b/i.test(txt); })()")"
echo "pilot_baseline_copy: $PILOT_BASELINE_CHECK"
if [[ "$PILOT_BASELINE_CHECK" != "true" ]]; then
  echo "FAIL: pilot page missing DiffOtter and Baseline or still mentions legacy engine name" >&2
  exit 1
fi
check_no_overflow pilot-desktop-light
$AB screenshot --full "$OUT_DIR/pilot-desktop-light.png"

# Setup page desktop light/dark + Verify + no proprietary placeholders
$AB click '[data-testid="nav-setup"]' >/dev/null
$AB wait '[data-testid="setup-page"]' >/dev/null
$AB wait 250 >/dev/null
SETUP_BAD_PH="$($AB eval "(() => { const txt = (document.body.innerHTML || '').toLowerCase(); return txt.includes('claude-sonnet') || txt.includes('claude-3'); })()")"
echo "setup_proprietary_placeholders: $SETUP_BAD_PH"
if [[ "$SETUP_BAD_PH" != "false" ]]; then
  echo "FAIL: setup page still references proprietary provider placeholder" >&2
  exit 1
fi
$AB wait '[data-testid="setup-support-panel"]' >/dev/null
SUPPORT_ZDR_DEFAULT="$($AB eval "document.querySelector('[data-testid=\"setup-support-zdr\"]')?.checked === true")"
if [[ "$SUPPORT_ZDR_DEFAULT" != "true" ]]; then
  echo "FAIL: support strict ZDR checkbox must default checked" >&2
  exit 1
fi
$AB click '[data-testid="setup-provider-preset-ollama"]' >/dev/null
PROVIDER_FILL_OK="$($AB eval "(() => { const url = document.querySelector('[data-testid=\"setup-provider-url\"]'); const model = document.querySelector('[data-testid=\"setup-provider-model\"]'); return Boolean(url && model && url.value === 'http://127.0.0.1:11434/v1/chat/completions' && model.value === 'qwen2.5-coder:32b'); })()")"
echo "setup_provider_preset_fill: $PROVIDER_FILL_OK"
if [[ "$PROVIDER_FILL_OK" != "true" ]]; then
  echo "FAIL: Ollama provider quick-fill did not populate URL/model" >&2
  exit 1
fi
$AB click '[data-testid="setup-support-preset-jev"]' >/dev/null
SUPPORT_FILL_OK="$($AB eval "(() => { const url = document.querySelector('[data-testid=\"setup-support-url\"]'); const model = document.querySelector('[data-testid=\"setup-support-model\"]'); const panel = document.querySelector('[data-testid=\"setup-support-panel\"]'); return Boolean(url && model && panel && url.value === 'https://openrouter.ai/api/v1/decisions' && model.value === 'typesafe/jev-1.14' && (panel.textContent || '').includes('Advisory only')); })()")"
echo "setup_support_quick_fill: $SUPPORT_FILL_OK"
if [[ "$SUPPORT_FILL_OK" != "true" ]]; then
  echo "FAIL: support model quick-fill did not populate URL/model or advisory note" >&2
  exit 1
fi
if [[ -f "$DIFFOTTER_CONFIG" ]]; then
  echo "FAIL: setup quick-fill unexpectedly saved the config file" >&2
  exit 1
fi
echo "setup_support_quick_fill_not_saved: OK"
check_no_overflow setup-desktop-light
check_a11y setup
$AB screenshot --full "$OUT_DIR/setup-desktop-light.png"
$AB eval "document.querySelector('[data-testid=\"setup-support-panel\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 150 >/dev/null
$AB screenshot "$OUT_DIR/setup-support-desktop-light.png"
$AB eval "window.scrollTo(0, 0)" >/dev/null
$AB click '[data-testid="setup-verify"]' >/dev/null
$AB wait '[data-testid="setup-result"]' >/dev/null
echo "setup_verify: OK"
ensure_theme dark
$AB wait 250 >/dev/null
check_no_overflow setup-desktop-dark
check_axe setup-support-desktop-dark
$AB screenshot --full "$OUT_DIR/setup-desktop-dark.png"
$AB eval "document.querySelector('[data-testid=\"setup-support-panel\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 150 >/dev/null
$AB screenshot "$OUT_DIR/setup-support-desktop-dark.png"
ensure_theme light

# Empty Inbox Light
$AB eval "location.hash='#/inbox'" >/dev/null
$AB wait '[data-testid="inbox-page"]' >/dev/null
pick_select project-filter octo/empty-service
$AB wait '[data-testid="inbox-empty"]' >/dev/null
$AB wait 250 >/dev/null
check_no_overflow empty-inbox-desktop-light
$AB screenshot --full "$OUT_DIR/empty-inbox-desktop-light.png"

# 403 Denied Light + recovery
pick_select project-filter restricted/secret-core
$AB wait '[data-testid="inbox-denied"]' >/dev/null
$AB wait 250 >/dev/null
check_no_overflow denied-403-desktop-light
$AB screenshot --full "$OUT_DIR/denied-403-desktop-light.png"
$AB click '[data-testid="recover-workspace-btn"]' >/dev/null
$AB wait '[data-testid="inbox-list"]' >/dev/null

# Verify PR metadata title renders on Inbox
INBOX_HAS_TITLE="$($AB eval "document.body.innerText.includes('Add 30s webhook HTTP timeout')")"
echo "inbox_pr_title: $INBOX_HAS_TITLE"
if [[ "$INBOX_HAS_TITLE" != "true" ]]; then
  echo "FAIL: expected PR #42 title on Inbox" >&2
  exit 1
fi

# Mobile 390x844
$AB set viewport 390 844 >/dev/null
$AB wait 300 >/dev/null
ensure_theme light
check_no_overflow inbox-mobile-light
$AB screenshot --full "$OUT_DIR/inbox-mobile-light.png"

ensure_theme dark
check_no_overflow inbox-mobile-dark
$AB screenshot --full "$OUT_DIR/inbox-mobile-dark.png"

ensure_theme light
$AB wait '[data-testid="revision-row-snap_pr42_head"]' >/dev/null
$AB eval "document.querySelector('[data-testid=\"revision-row-snap_pr42_head\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 200 >/dev/null
$AB click '[data-testid="revision-row-snap_pr42_head"]' >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait 350 >/dev/null
check_no_overflow desk-mobile-light
$AB screenshot --full "$OUT_DIR/desk-mobile-light.png"

# Phone desk: files sheet, then decide one finding in the deck and take it back
$AB click '[data-testid="dock-files"]' >/dev/null
$AB wait '[data-testid="desk-sheet-files"]' >/dev/null
$AB wait 350 >/dev/null
check_no_overflow desk-files-mobile-light
RIVERBANK_CLUSTERS="$($AB eval "document.querySelectorAll('[data-testid^=\"riverbank-cluster-\"]').length")"
echo "r40_riverbank_clusters: $RIVERBANK_CLUSTERS"
if [[ "${RIVERBANK_CLUSTERS:-0}" -lt 1 ]]; then
  echo "FAIL: expected clustered RiverBank marks in the mobile files sheet" >&2
  exit 1
fi
RIVERBANK_NO_OVERLAP="$($AB eval "(() => { for (const bank of document.querySelectorAll('.bank')) { const rects = [...bank.querySelectorAll('.patch')].map((el) => el.getBoundingClientRect()).sort((a, b) => a.top - b.top); for (let i = 1; i < rects.length; i++) { if (rects[i].top < rects[i - 1].bottom - 1) return false; } } return true; })()")"
if [[ "$RIVERBANK_NO_OVERLAP" != "true" ]]; then
  echo "FAIL: RiverBank mobile patch marks overlap" >&2
  exit 1
fi
echo "r40_riverbank_no_overlap: OK"
$AB screenshot "$OUT_DIR/desk-files-mobile-light.png"
$AB press Escape >/dev/null
$AB wait 300 >/dev/null
$AB click '[data-testid="dock-decide"]' >/dev/null
$AB wait '[data-testid="deck-card"]' >/dev/null
$AB wait 350 >/dev/null
check_no_overflow deck-mobile-light
$AB screenshot "$OUT_DIR/deck-mobile-light.png"
DECK_TITLE="document.querySelector('[data-testid=\"decide-deck\"] h2')?.innerText"
DECK_BEFORE="$($AB eval "$DECK_TITLE")"
$AB click '[data-testid="deck-accepted"]' >/dev/null
$AB wait '[data-testid="deck-undo"]' >/dev/null
DECK_AFTER="$($AB eval "$DECK_TITLE")"
$AB click '[data-testid="deck-undo"]' >/dev/null
$AB wait --fn "$DECK_TITLE === $DECK_BEFORE" >/dev/null
echo "deck_decide_and_undo: $DECK_BEFORE -> $DECK_AFTER -> $DECK_BEFORE"
if [[ "$DECK_BEFORE" == "$DECK_AFTER" ]]; then
  echo "FAIL: deciding a finding in the deck did not change the count" >&2
  exit 1
fi
# A flick that ends before any of its moves has rendered must still count.
$AB eval "(() => {
  Element.prototype.setPointerCapture = () => {};
  const el = document.querySelector('[data-testid=\"deck-card\"]');
  const { x, y } = el.getBoundingClientRect();
  const fire = (type, dx) => el.dispatchEvent(new PointerEvent(type, { bubbles: true, pointerId: 1, clientX: x + 80 + dx, clientY: y + 60 }));
  fire('pointerdown', 0); fire('pointermove', 90); fire('pointermove', 200); fire('pointerup', 200);
})()" >/dev/null
$AB wait '[data-testid="deck-undo"]' >/dev/null
$AB click '[data-testid="deck-undo"]' >/dev/null
$AB wait --fn "$DECK_TITLE === $DECK_BEFORE" >/dev/null
echo "deck_fast_flick: accepted and undone"
$AB press Escape >/dev/null
$AB wait 300 >/dev/null

$AB open "${BASE_URL}/#/workbench" >/dev/null
$AB wait '[data-testid="workbench-results"]' >/dev/null
$AB wait 350 >/dev/null
check_no_overflow workbench-mobile-light
$AB screenshot --full "$OUT_DIR/workbench-mobile-light.png"

$AB open "${BASE_URL}/#/setup" >/dev/null
$AB wait '[data-testid="setup-page"]' >/dev/null
$AB wait 300 >/dev/null
$AB wait '[data-testid="setup-support-panel"]' >/dev/null
$AB click '[data-testid="setup-support-preset-jev"]' >/dev/null
check_no_overflow setup-mobile-light
check_axe setup-support-mobile-light
$AB screenshot --full "$OUT_DIR/setup-mobile-light.png"
$AB eval "document.querySelector('[data-testid=\"setup-support-panel\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 150 >/dev/null
$AB screenshot "$OUT_DIR/setup-support-mobile-light.png"
ensure_theme dark
$AB wait 250 >/dev/null
check_no_overflow setup-mobile-dark
$AB screenshot --full "$OUT_DIR/setup-mobile-dark.png"
$AB eval "document.querySelector('[data-testid=\"setup-support-panel\"]')?.scrollIntoView({ block: 'center', behavior: 'instant' })" >/dev/null
$AB wait 150 >/dev/null
$AB screenshot "$OUT_DIR/setup-support-mobile-dark.png"
ensure_theme light

# --- R40-01..R40-07: post-v2.0.0 and R40 demo surface lock-in ---
$AB set viewport 1440 900 >/dev/null
ensure_theme light
$AB open "${BASE_URL}/#/setup" >/dev/null
$AB wait '[data-testid="setup-page"]' >/dev/null
$AB wait '[data-testid="sovereignty-panel"]' >/dev/null
$AB wait '[data-testid="sovereignty-status"]' >/dev/null
SOV_STATUS="$($AB eval "document.querySelector('[data-testid=\"sovereignty-status\"]')?.textContent?.trim() || ''")"
echo "r40_sovereignty_status: $SOV_STATUS"
if [[ "$SOV_STATUS" != *"Air-gapped"* ]]; then
  echo "FAIL: expected air-gapped sovereignty status, got $SOV_STATUS" >&2
  exit 1
fi
SOV_STORAGE="$($AB eval "document.querySelector('[data-testid=\"sovereignty-storage\"]')?.textContent?.trim() || ''")"
if [[ "$SOV_STORAGE" != *"In-memory only"* ]]; then
  echo "FAIL: expected in-memory sovereignty storage in demo, got $SOV_STORAGE" >&2
  exit 1
fi
SOV_CLEAN="$($AB eval "(() => { const p = document.querySelector('[data-testid=\"sovereignty-panel\"]'); if (!p) return false; const text = p.innerText || ''; return !/(postgres:\/\/|https?:\/\/|ghp_|sk-|PRIVATE KEY)/.test(text); })()")"
if [[ "$SOV_CLEAN" != "true" ]]; then
  echo "FAIL: sovereignty panel leaked a URL or secret-like string" >&2
  exit 1
fi
$AB click '[data-testid="sovereignty-copy-doctor"]' >/dev/null
$AB wait 120 >/dev/null
SOV_COPY="$($AB eval "document.querySelector('[data-testid=\"sovereignty-copy-doctor\"]')?.textContent?.trim() || ''")"
if [[ "$SOV_COPY" != *"Copied"* && "$SOV_COPY" != *"Copy offline audit"* ]]; then
  echo "FAIL: sovereignty copy command control missing expected label: $SOV_COPY" >&2
  exit 1
fi
curl -sf "${BASE_URL}/v1/system/sovereignty" > "$OUT_DIR/r40-sovereignty.json"
grep -q '"airGapped":true' "$OUT_DIR/r40-sovereignty.json" >/dev/null
grep -q '"builtinAnalyzers":44' "$OUT_DIR/r40-sovereignty.json" >/dev/null
grep -q '"frontendExternalOrigins":0' "$OUT_DIR/r40-sovereignty.json" >/dev/null
grep -q '"goDirectDependencies":3' "$OUT_DIR/r40-sovereignty.json" >/dev/null
if grep -qE '(postgres://|https?://|"dsn"|"token"|"secret")' "$OUT_DIR/r40-sovereignty.json"; then
  echo "FAIL: sovereignty API leaked a URL or secret field" >&2
  exit 1
fi
echo "r40_sovereignty_panel: OK"
$AB open "${BASE_URL}/#/studio" >/dev/null
$AB wait '[data-testid="studio-page"]' >/dev/null
$AB click '[data-testid="studio-tab-tools"]' >/dev/null
$AB wait '[data-testid="sovereignty-panel"]' >/dev/null
echo "r40_sovereignty_studio: OK"

# Review Desk: reading pace, category filter, mark-folder-read, batch triage, hunk nav, Jump-to.
$AB open "${BASE_URL}/#/desk/snap_pr42_head" >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait '[data-testid="reading-pace-strip"]' >/dev/null
# R41-07: since-last-look panel shows deltas and expands to files/findings.
$AB wait '[data-testid="since-last-look"][data-available="true"]' >/dev/null
SINCE_SUMMARY="$($AB eval "document.querySelector('[data-testid=\"since-last-look-toggle\"]')?.textContent?.trim() || ''")"
echo "r41_since_summary: $SINCE_SUMMARY"
if [[ "$SINCE_SUMMARY" != *"Since last look"* || "$SINCE_SUMMARY" != *"new"* ]]; then
  echo "FAIL: since-last-look summary missing deltas: $SINCE_SUMMARY" >&2
  exit 1
fi
$AB click '[data-testid="since-last-look-toggle"]' >/dev/null
$AB wait '[data-testid="since-last-look-body"]' >/dev/null
SINCE_FILES="$($AB eval "document.querySelectorAll('[data-testid=\"since-file-list\"] li').length")"
SINCE_FINDINGS="$($AB eval "document.querySelectorAll('[data-testid=\"since-findings-added\"] li').length")"
echo "r41_since_files: $SINCE_FILES findings_added: $SINCE_FINDINGS"
if [[ "${SINCE_FILES:-0}" -lt 1 || "${SINCE_FINDINGS:-0}" -lt 1 ]]; then
  echo "FAIL: since-last-look body missing files or findings" >&2
  exit 1
fi
SINCE_CLIENT="$($AB eval "Boolean(document.querySelector('[data-testid=\"since-file-internal/webhook/client.go\"]'))")"
if [[ "$SINCE_CLIENT" != "true" ]]; then
  echo "FAIL: since-last-look missing changed client.go entry" >&2
  exit 1
fi
$AB click '[data-testid="since-last-look-toggle"]' >/dev/null
$AB wait 120 >/dev/null
PACE_TEXT="$($AB eval "document.querySelector('[data-testid=\"reading-pace-strip\"]')?.textContent?.trim() || ''")"
echo "r40_reading_pace: $PACE_TEXT"
if [[ "$PACE_TEXT" != *"min left"* ]]; then
  echo "FAIL: reading pace strip missing estimated minutes: $PACE_TEXT" >&2
  exit 1
fi
CAT_BEFORE="$($AB eval "document.querySelectorAll('[data-testid^=\"finding-card-\"]').length")"
$AB eval "document.querySelector('[data-testid=\"finding-category-filter\"]')?.click()" >/dev/null
$AB wait --fn "!!document.querySelector('[data-select-popover=\"finding-category-filter\"]')" >/dev/null
CAT_APPLIED="$($AB eval "(() => { const opt = Array.from(document.querySelectorAll('[data-select-value]')).find((o) => o.getAttribute('data-select-value') !== 'all'); if (!opt) return 'noopt'; const value = opt.getAttribute('data-select-value'); opt.click(); return value; })()")"
echo "r40_category_filter: $CAT_APPLIED (cards $CAT_BEFORE)"
if [[ "$CAT_APPLIED" == "missing" || "$CAT_APPLIED" == "noopt" ]]; then
  echo "FAIL: finding category filter unavailable" >&2
  exit 1
fi
$AB wait 180 >/dev/null
CAT_AFTER="$($AB eval "document.querySelectorAll('[data-testid^=\"finding-card-\"]').length")"
if [[ "${CAT_AFTER:-0}" -lt 1 || "${CAT_AFTER:-0}" -gt "${CAT_BEFORE:-0}" ]]; then
  echo "FAIL: category filter did not narrow findings: $CAT_BEFORE -> $CAT_AFTER" >&2
  exit 1
fi
$AB eval "document.querySelector('[data-testid=\"finding-category-filter\"]')?.click()" >/dev/null
$AB wait --fn "!!document.querySelector('[data-select-popover=\"finding-category-filter\"]')" >/dev/null
$AB eval "Array.from(document.querySelectorAll('[data-select-value]')).find((o) => o.getAttribute('data-select-value') === 'all')?.click()" >/dev/null
$AB wait 150 >/dev/null
echo "r40_category_filter_ok: OK"

PROGRESS_BEFORE="$($AB eval "document.querySelector('[data-testid=\"file-review-progress\"]')?.textContent?.trim() || ''")"
MARK_FOLDER="$($AB eval "(() => { const b = document.querySelector('[data-testid^=\"mark-folder-read-\"]'); if (!b) return 'missing'; const id = b.getAttribute('data-testid'); b.click(); return id; })()")"
echo "r40_mark_folder_read: $MARK_FOLDER"
if [[ "$MARK_FOLDER" == "missing" ]]; then
  echo "FAIL: mark-folder-read control missing" >&2
  exit 1
fi
$AB wait --fn "document.querySelector('[data-testid=\"file-review-progress\"]')?.textContent?.trim() !== '$PROGRESS_BEFORE'" >/dev/null || true
PROGRESS_AFTER="$($AB eval "document.querySelector('[data-testid=\"file-review-progress\"]')?.textContent?.trim() || ''")"
if [[ "$PROGRESS_BEFORE" == "$PROGRESS_AFTER" ]]; then
  echo "FAIL: mark-folder-read did not update progress: $PROGRESS_BEFORE" >&2
  exit 1
fi
echo "r40_mark_folder_read_progress: $PROGRESS_BEFORE -> $PROGRESS_AFTER"
dismiss_toast

# Batch triage: explicit confirm, audited per finding.
$AB wait '[data-testid="batch-triage-bar"]' >/dev/null
BATCH_BEFORE="$($AB eval "document.querySelector('[data-testid=\"batch-triage-count\"]')?.textContent?.trim() || ''")"
echo "r40_batch_before: $BATCH_BEFORE"
if [[ "$BATCH_BEFORE" != *"0 open"* ]]; then
  $AB click '[data-testid="batch-dismissed-btn"]' >/dev/null
  $AB wait '[data-testid="batch-confirm-panel"]' >/dev/null
  # Axe the open confirmation state across desktop/mobile widths and themes.
  for theme in light dark; do
    $AB set viewport 1440 900 >/dev/null
    ensure_theme "$theme"
    $AB wait 150 >/dev/null
    check_axe "batch-confirm-${theme}-1440"
    $AB set viewport 390 844 >/dev/null
    $AB wait 200 >/dev/null
    echo "r40_batch_mobile_${theme}: open sheet confirm=$($AB eval "Boolean(document.querySelector('[data-testid=\"batch-confirm-panel\"]'))")"
    $AB eval "(() => { const b = document.querySelector('[data-testid=\"desk-more-btn\"]'); if (!b) throw new Error('missing desk-more-btn'); b.click(); return true; })()" >/dev/null
    echo "r40_batch_mobile_${theme}: clicked more confirm=$($AB eval "Boolean(document.querySelector('[data-testid=\"batch-confirm-panel\"]'))")"
    $AB wait '[data-testid="desk-sheet-about"]' >/dev/null
    echo "r40_batch_mobile_${theme}: about open confirm=$($AB eval "Boolean(document.querySelector('[data-testid=\"batch-confirm-panel\"]'))")"
    $AB eval "(() => { const b = document.querySelector('[data-testid=\"about-evidence\"]'); if (!b) throw new Error('missing about-evidence'); b.click(); return true; })()" >/dev/null
    $AB wait '[data-testid="desk-sheet-evidence"]' >/dev/null
    echo "r40_batch_mobile_${theme}: evidence open confirm=$($AB eval "Boolean(document.querySelector('[data-testid=\"batch-confirm-panel\"]'))") bars=$($AB eval "document.querySelectorAll('[data-testid=\"batch-triage-bar\"]').length")"
    $AB wait '[data-testid="desk-sheet-evidence"] [data-testid="batch-confirm-panel"]' >/dev/null
    echo "r40_batch_mobile_${theme}: confirm panel present"
    check_axe "batch-confirm-${theme}-390"
    $AB set viewport 320 640 >/dev/null
    $AB wait 150 >/dev/null
    check_axe "batch-confirm-${theme}-320"
    $AB press Escape >/dev/null
    $AB wait 150 >/dev/null
  done
  $AB set viewport 1440 900 >/dev/null
  ensure_theme light
  $AB wait 250 >/dev/null
  $AB eval "(() => { const bs = [...document.querySelectorAll('[data-testid=\"batch-confirm-btn\"]')]; const b = bs.find((el) => { const r = el.getBoundingClientRect(); return r.width > 0 && r.height > 0; }) || bs[0]; if (!b) throw new Error('no batch-confirm-btn'); b.click(); return true; })()"
  BATCH_APPLIED=0
  for _ in $(seq 1 30); do
    BATCH_NOW="$($AB eval "document.querySelector('[data-testid=\"batch-triage-count\"]')?.textContent?.trim() || ''")"
    if [[ "$BATCH_NOW" == *"0 open"* ]]; then BATCH_APPLIED=1; break; fi
    sleep 0.2
  done
  if [[ "$BATCH_APPLIED" != "1" ]]; then
    echo "FAIL: batch confirmation did not apply: count=$BATCH_NOW toast=$($AB eval "document.querySelector('[data-testid=\"toast\"]')?.textContent || ''")" >&2
    exit 1
  fi
  dismiss_toast
fi
# The active run can be a rerun created earlier in QA; verify the finding IDs
# currently shown in the Desk rather than assuming the seeded run ID.
BATCH_FID=""
BATCH_IDS="$($AB eval "Array.from(document.querySelectorAll('[data-testid^=\"finding-card-\"]')).map((e) => e.getAttribute('data-testid').replace('finding-card-', '')).join(' ')")"
BATCH_IDS="${BATCH_IDS//\"/}"
for fid in $BATCH_IDS; do
  F_BODY="$(curl -sf "${BASE_URL}/v1/findings/${fid}")"
  if echo "$F_BODY" | grep -q '"Batch triage: dismissed"'; then
    BATCH_FID="$fid"
    break
  fi
done
if [[ -z "$BATCH_FID" ]]; then
  echo "FAIL: batch disposition note missing from the active run findings (checked: $BATCH_IDS)" >&2
  exit 1
fi
curl -sf "${BASE_URL}/v1/findings/${BATCH_FID}/audits" | grep -q 'Batch triage: dismissed' >/dev/null
echo "r40_batch_triage: OK (finding $BATCH_FID audited)"

# Jump-to palette actions: active snapshot files and display actions.
$AB click '[data-testid="cmd-palette-btn"]' >/dev/null
$AB wait '[data-testid="cmd-palette-dialog"]' >/dev/null
$AB fill '[data-testid="cmd-palette-dialog"] input[role="combobox"]' 'client.go' >/dev/null
$AB wait 120 >/dev/null
JUMP_FILE="$($AB eval "(() => { const opts = Array.from(document.querySelectorAll('[data-testid=\"cmd-palette-dialog\"] [role=option]')); return opts.some((o) => (o.textContent || '').includes('internal/webhook')); })()")"
echo "r40_jump_file_action: $JUMP_FILE"
if [[ "$JUMP_FILE" != "true" ]]; then
  echo "FAIL: Jump-to palette missing active snapshot file action" >&2
  exit 1
fi
$AB fill '[data-testid="cmd-palette-dialog"] input[role="combobox"]' 'line wrap' >/dev/null
$AB wait 120 >/dev/null
JUMP_WRAP="$($AB eval "(() => { const o = Array.from(document.querySelectorAll('[data-testid=\"cmd-palette-dialog\"] [role=option]')).find((el) => (el.textContent || '').includes('Turn line wrap')); if (!o) return false; o.click(); return true; })()")"
if [[ "$JUMP_WRAP" != "true" ]]; then
  echo "FAIL: Jump-to palette missing line wrap action" >&2
  exit 1
fi
$AB wait 150 >/dev/null
WRAP_PREF="$($AB eval "JSON.parse(localStorage.getItem('diffotter:prefs:v1') || '{}').wrapLines")"
echo "r40_jump_wrap_pref: $WRAP_PREF"
# Restore the prefs so later screenshot/QA state stays default.
$AB eval "localStorage.removeItem('diffotter:prefs:v1')" >/dev/null
$AB open "${BASE_URL}/#/desk/snap_pr42_head" >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null

# Hunk keyboard jumps: }/{ move between hunks, g g / G jump to file top/bottom.
$AB click '[data-testid="file-select-internal/webhook/client.go"]' >/dev/null
$AB wait 250 >/dev/null
$AB set media light reduce >/dev/null
$AB eval "document.getElementById('main')?.scrollTo(0, 0); window.scrollTo(0, 0)" >/dev/null
$AB wait 120 >/dev/null
HUNK_COUNT="$($AB eval "document.querySelectorAll('[data-hunk-header]').length")"
echo "r40_hunk_count: $HUNK_COUNT"
if [[ "${HUNK_COUNT:-0}" -lt 2 ]]; then
  echo "FAIL: expected multi-hunk file for hunk keyboard navigation, got $HUNK_COUNT" >&2
  exit 1
fi
$AB eval "window.dispatchEvent(new KeyboardEvent('keydown', { key: '}', bubbles: true, cancelable: true }))" >/dev/null
$AB wait 200 >/dev/null
HUNK_SCROLL="$($AB eval "Math.round(Number(window.getComputedStyle(document.getElementById('main') ?? document.body).overflowY !== 'visible' ? document.getElementById('main')?.scrollTop || window.scrollY : window.scrollY))")"
HUNK_SCROLL="${HUNK_SCROLL//\"/}"
echo "r40_hunk_next_scroll: $HUNK_SCROLL"
if [[ "${HUNK_SCROLL:-0}" -le 0 ]]; then
  echo "FAIL: } did not scroll to a hunk" >&2
  exit 1
fi
$AB eval "window.dispatchEvent(new KeyboardEvent('keydown', { key: 'G', bubbles: true, cancelable: true }))" >/dev/null
$AB wait 200 >/dev/null
BOTTOM_SCROLL="$($AB eval "Math.round(document.getElementById('main')?.scrollTop || window.scrollY)")"
BOTTOM_SCROLL="${BOTTOM_SCROLL//\"/}"
echo "r40_file_bottom_scroll: $BOTTOM_SCROLL"
if [[ "${BOTTOM_SCROLL:-0}" -le "${HUNK_SCROLL:-0}" ]]; then
  echo "FAIL: G did not move to the bottom of the file" >&2
  exit 1
fi
$AB eval "window.dispatchEvent(new KeyboardEvent('keydown', { key: 'g', bubbles: true, cancelable: true })); window.dispatchEvent(new KeyboardEvent('keydown', { key: 'g', bubbles: true, cancelable: true }))" >/dev/null
$AB wait 200 >/dev/null
TOP_SCROLL="$($AB eval "Math.round(document.getElementById('main')?.scrollTop || window.scrollY)")"
TOP_SCROLL="${TOP_SCROLL//\"/}"
echo "r40_file_top_scroll: $TOP_SCROLL"
if [[ "${TOP_SCROLL:-0}" -ge "${BOTTOM_SCROLL:-0}" ]]; then
  echo "FAIL: g g did not move to the top of the file" >&2
  exit 1
fi
$AB eval "window.dispatchEvent(new KeyboardEvent('keydown', { key: '{', bubbles: true, cancelable: true }))" >/dev/null
$AB wait 150 >/dev/null
echo "r40_hunk_keyboard_nav: OK"
$AB set media light no-preference >/dev/null

# Shortcuts dialog documents the new keys and is axe-clean at all widths/themes.
$AB click '[data-testid="open-shortcuts-btn"]' >/dev/null
$AB wait '[data-testid="shortcuts-dialog"]' >/dev/null
SHORTCUTS_TEXT="$($AB eval "document.querySelector('[data-testid=\"shortcuts-dialog\"]')?.innerText || ''")"
if [[ "$SHORTCUTS_TEXT" != *"Next or previous hunk"* || "$SHORTCUTS_TEXT" != *"Top of file"* || "$SHORTCUTS_TEXT" != *"Bottom of file"* ]]; then
  echo "FAIL: shortcuts dialog missing hunk/file keyboard documentation" >&2
  exit 1
fi
$AB press Escape >/dev/null
$AB wait 150 >/dev/null
for theme in light dark; do
  $AB set viewport 1440 900 >/dev/null
  ensure_theme "$theme"
  $AB wait 150 >/dev/null
  $AB click '[data-testid="open-shortcuts-btn"]' >/dev/null
  $AB wait '[data-testid="shortcuts-dialog"]' >/dev/null
  for geom in "1440 900" "390 844" "320 640"; do
    w="${geom%% *}"; h="${geom##* }"
    $AB set viewport "$w" "$h" >/dev/null
    $AB wait 150 >/dev/null
    check_axe "shortcuts-${theme}-${w}"
  done
  $AB press Escape >/dev/null
  $AB wait 150 >/dev/null
done
$AB set viewport 1440 900 >/dev/null
ensure_theme light
$AB wait 150 >/dev/null
echo "r40_shortcuts_dialog: OK"

# Workbench: 5 presets, latency readout, live policy comparison, invalid-policy resilience.
$AB open "${BASE_URL}/#/workbench" >/dev/null
$AB wait '[data-testid="workbench-results"]' >/dev/null
PRESET_COUNT="$($AB eval "document.querySelectorAll('[data-testid^=\"preset-\"]').length")"
echo "r40_workbench_presets: $PRESET_COUNT"
if [[ "${PRESET_COUNT:-0}" -ne 5 ]]; then
  echo "FAIL: expected 5 Workbench presets, got $PRESET_COUNT" >&2
  exit 1
fi
$AB click '[data-testid="preset-go-k8s"]' >/dev/null
$AB wait '[data-testid="workbench-results"]' >/dev/null
$AB wait '[data-testid="workbench-latency"]' >/dev/null
LATENCY_TEXT="$($AB eval "document.querySelector('[data-testid=\"workbench-latency\"]')?.textContent?.trim() || ''")"
echo "r40_workbench_latency: $LATENCY_TEXT"
if [[ "$LATENCY_TEXT" != *"Analyzed in"* || "$LATENCY_TEXT" != *"0 network calls"* ]]; then
  echo "FAIL: workbench analysisMs latency readout missing: $LATENCY_TEXT" >&2
  exit 1
fi
GO_K8S_FINDINGS="$($AB eval "document.querySelectorAll('[data-testid^=\"wb-finding-\"]').length")"
if [[ "${GO_K8S_FINDINGS:-0}" -lt 3 ]]; then
  echo "FAIL: expected 5th preset findings, got $GO_K8S_FINDINGS" >&2
  exit 1
fi
$AB wait '[data-testid="workbench-policy-diff"]' >/dev/null
$AB wait '[data-testid="policy-diff-no-custom"]' >/dev/null
$AB click '[data-testid="workbench-policy-toggle"]' >/dev/null
$AB wait '[data-testid="workbench-policy-input"]' >/dev/null
$AB fill '[data-testid="workbench-policy-input"]' '{"schemaVersion":1,"suppressions":[{"category":"security","path":"deploy/worker.yaml","reason":"QA policy diff"}]}' >/dev/null
$AB click '[data-testid="workbench-analyze-btn"]' >/dev/null
$AB wait '[data-testid="policy-diff-removed"]' >/dev/null
$AB wait '[data-testid="policy-diff-suppressed"]' >/dev/null
$AB wait '[data-testid="policy-diff-analysis-ms"]' >/dev/null
DIFF_REMOVED="$($AB eval "document.querySelector('[data-testid=\"policy-diff-removed\"]')?.innerText || ''")"
DIFF_SUPPRESSED="$($AB eval "document.querySelector('[data-testid=\"policy-diff-suppressed\"]')?.innerText || ''")"
DIFF_MS="$($AB eval "document.querySelector('[data-testid=\"policy-diff-analysis-ms\"]')?.innerText || ''")"
echo "r40_policy_diff_removed: $(echo "$DIFF_REMOVED" | head -n1)"
if ! echo "$DIFF_REMOVED" | grep -qE -- '-[1-9][0-9]*'; then
  echo "FAIL: policy diff did not report removed findings: $DIFF_REMOVED" >&2
  exit 1
fi
if ! echo "$DIFF_SUPPRESSED" | grep -q 'default,' || ! echo "$DIFF_SUPPRESSED" | grep -q 'custom'; then
  echo "FAIL: policy diff suppressed comparison missing: $DIFF_SUPPRESSED" >&2
  exit 1
fi
if ! echo "$DIFF_MS" | grep -q 'default' || ! echo "$DIFF_MS" | grep -q 'custom'; then
  echo "FAIL: policy diff analysisMs comparison missing: $DIFF_MS" >&2
  exit 1
fi
for theme in light dark; do
  $AB set viewport 1440 900 >/dev/null
  ensure_theme "$theme"
  for geom in "1440 900" "390 844" "320 640"; do
    w="${geom%% *}"; h="${geom##* }"
    $AB set viewport "$w" "$h" >/dev/null
    $AB wait 150 >/dev/null
    check_no_overflow "policy-diff-${theme}-${w}"
    check_axe "policy-diff-${theme}-${w}"
  done
done
$AB set viewport 1440 900 >/dev/null
ensure_theme light
$AB wait 150 >/dev/null
# Invalid custom policy surfaces an error calmly while keeping the default result.
$AB fill '[data-testid="workbench-policy-input"]' '{"schemaVersion":1,"bogus":true}' >/dev/null
$AB click '[data-testid="workbench-analyze-btn"]' >/dev/null
INVALID_READY=0
for _ in $(seq 1 30); do
  if [[ "$($AB eval "document.body.innerText.includes('could not be checked')")" == "true" ]]; then
    INVALID_READY=1
    break
  fi
  sleep 0.2
done
$AB wait '[data-testid="workbench-results"]' >/dev/null
INVALID_POLICY_SAFE="$($AB eval "(() => { const txt = document.body.innerText || ''; return txt.includes('could not be checked') && Boolean(document.querySelector('[data-testid=\"workbench-results\"]')); })()")"
echo "r40_invalid_policy_default_kept: $INVALID_POLICY_SAFE (ready=$INVALID_READY)"
if [[ "$INVALID_POLICY_SAFE" != "true" ]]; then
  echo "FAIL: invalid custom policy lost the default Workbench result or error message" >&2
  exit 1
fi
$AB fill '[data-testid="workbench-policy-input"]' '' >/dev/null
$AB click '[data-testid="workbench-analyze-btn"]' >/dev/null
$AB wait '[data-testid="workbench-results"]' >/dev/null
echo "r40_workbench_policy_diff: OK"

# SSE endpoint: workspace-scoped stream emits bounded ID-only invalidation events.
SSE_LOG="$OUT_DIR/r40-sse-demo.log"
rm -f "$SSE_LOG"
(curl -sN --max-time 4 "${BASE_URL}/v1/events/stream?workspace=shadow" > "$SSE_LOG" 2>/dev/null || true) &
SSE_CLIENT_PID=$!
$AB wait 120 >/dev/null
sleep 0.4
curl -sf -X POST "${BASE_URL}/v1/snapshots/snap_pr42_head/notes" -H 'Content-Type: application/json' \
  -d '{"path":"internal/webhook/client.go","side":"new","startLine":24,"endLine":24,"body":"R40 SSE probe note","author":"qa"}' >/dev/null
wait "$SSE_CLIENT_PID" 2>/dev/null || true
if ! grep -q ': connected' "$SSE_LOG"; then
  echo "FAIL: SSE stream did not connect: $(cat "$SSE_LOG")" >&2
  exit 1
fi
if ! grep -q 'snapshot.updated' "$SSE_LOG"; then
  echo "FAIL: SSE stream did not receive snapshot.updated event: $(cat "$SSE_LOG")" >&2
  exit 1
fi
if grep -q 'R40 SSE probe note' "$SSE_LOG"; then
  echo "FAIL: SSE event leaked note content" >&2
  exit 1
fi
echo "r40_sse_stream: OK"

# Reduced-motion & 320x640 WCAG 2.2 AA reflow checks
$AB set media light reduced-motion >/dev/null
$AB set viewport 320 640 >/dev/null
$AB open "${BASE_URL}/#/inbox" >/dev/null
$AB wait '[data-testid="inbox-list"]' >/dev/null
$AB wait 250 >/dev/null
REDUCED_MOTION="$($AB eval "matchMedia('(prefers-reduced-motion: reduce)').matches")"
echo "prefers_reduced_motion: $REDUCED_MOTION"
if [[ "$REDUCED_MOTION" != "true" ]]; then
  echo "FAIL: expected prefers-reduced-motion media emulation to be active" >&2
  exit 1
fi
check_no_overflow inbox-reflow-320

$AB open "${BASE_URL}/#/desk/snap_pr42_head" >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait 250 >/dev/null
check_no_overflow desk-reflow-320

$AB open "${BASE_URL}/#/setup" >/dev/null
$AB wait '[data-testid="setup-page"]' >/dev/null
$AB wait 250 >/dev/null
check_no_overflow setup-reflow-320

# 200% zoom equivalent (1440x900 viewport at 720x450 CSS pixels)
$AB set media light no-preference >/dev/null
$AB set viewport 720 450 >/dev/null
for zroute in inbox desk/snap_pr42_head setup; do
  $AB open "${BASE_URL}/#/${zroute}" >/dev/null
  $AB wait 300 >/dev/null
  check_no_overflow "zoom200-${zroute//\//-}"
done

# Automated WCAG 2.2 AA axe-core scan: 8 views x 2 themes x 3 widths,
# failing on serious and critical results. axe-core is a devDependency only.
scan_axe_matrix

# Keyboard-only walk on the demo: open a PR, move findings, set a disposition,
# add a note, trap/restore focus in a sheet, and export.
$AB set viewport 1440 900 >/dev/null
ensure_theme light
$AB open "${BASE_URL}/#/inbox" >/dev/null
$AB wait '[data-testid="inbox-list"]' >/dev/null
$AB wait 300 >/dev/null
$AB press Enter >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait 350 >/dev/null
$AB press u >/dev/null
$AB wait 200 >/dev/null
DESK_VIA_KEYBOARD="$($AB eval "Boolean(document.querySelector('[data-testid=\"review-desk\"]'))")"
if [[ "$DESK_VIA_KEYBOARD" != "true" ]]; then
  echo "FAIL: keyboard Enter did not open a pull request" >&2
  exit 1
fi
$AB press n >/dev/null
$AB wait 250 >/dev/null
K_FINDING_1="$($AB eval "document.querySelector('[data-testid^=\"finding-card-\"][aria-expanded=\"true\"]')?.getAttribute('data-testid') || ''")"
$AB press n >/dev/null
$AB wait 250 >/dev/null
K_FINDING_2="$($AB eval "document.querySelector('[data-testid^=\"finding-card-\"][aria-expanded=\"true\"]')?.getAttribute('data-testid') || ''")"
echo "keyboard_findings: $K_FINDING_1 -> $K_FINDING_2"
if [[ -z "$K_FINDING_1" || -z "$K_FINDING_2" || "$K_FINDING_1" == "$K_FINDING_2" ]]; then
  echo "FAIL: keyboard n did not move between findings" >&2
  exit 1
fi
EVIDENCE_OK="$($AB eval "(() => { const card = document.querySelector('[data-testid^=\"finding-card-\"][aria-expanded=\"true\"]'); const inline = document.querySelector('[data-testid^=\"inline-finding-\"][data-selected=\"true\"]'); return Boolean(card && card.innerText.trim().length > 20 && inline); })()")"
if [[ "$EVIDENCE_OK" != "true" ]]; then
  echo "FAIL: keyboard-selected finding evidence not shown" >&2
  exit 1
fi
$AB press w >/dev/null
$AB wait 280 >/dev/null
WHY_OK="$($AB eval "(() => { const why = document.querySelector('[data-testid=\"finding-why\"]'); return Boolean(why && document.activeElement === why && why.textContent.includes('Why this finding') && why.textContent.includes('anchored at')); })()")"
if [[ "$WHY_OK" != "true" ]]; then
  echo "FAIL: keyboard w did not focus finding why evidence" >&2
  exit 1
fi
echo "r41_finding_why_key: OK"
$AB press a >/dev/null
$AB wait 150 >/dev/null
tab_to_testid disposition-select 260
K_DISP="$($AB eval "document.querySelector('[data-testid=\"disposition-select\"]')?.getAttribute('data-selected-value') === 'accepted'")"
if [[ "$K_DISP" != "true" ]]; then
  echo "FAIL: keyboard disposition shortcut did not set accepted: $K_DISP" >&2
  exit 1
fi
tab_to_testid disposition-save-btn 80
$AB press Enter >/dev/null
$AB wait 350 >/dev/null
K_SAVED="$($AB eval "document.body.innerText.includes('Saved as accepted')")"
if [[ "$K_SAVED" != "true" ]]; then
  echo "FAIL: keyboard disposition save did not confirm" >&2
  exit 1
fi
dismiss_toast
$AB click '[data-testid="file-select-internal/webhook/client.go"]' >/dev/null
$AB wait 250 >/dev/null
BEFORE_NOTES="$($AB eval "document.querySelectorAll('[data-testid^=\"inline-note-\"]').length")"
tab_to_testid add-note-new-24 320
$AB press Enter >/dev/null
$AB wait '[data-testid="note-body-input"]' >/dev/null
$AB keyboard type 'Keyboard-only note.' >/dev/null
tab_to_testid note-submit-btn 20
$AB press Enter >/dev/null
$AB wait 350 >/dev/null
AFTER_NOTES="$($AB eval "document.querySelectorAll('[data-testid^=\"inline-note-\"]').length")"
echo "keyboard_note: $BEFORE_NOTES -> $AFTER_NOTES"
if [[ "${AFTER_NOTES:-0}" -le "${BEFORE_NOTES:-0}" ]]; then
  echo "FAIL: keyboard note was not saved" >&2
  exit 1
fi
dismiss_toast
tab_to_testid publish-preview-btn 420
$AB press Enter >/dev/null
$AB wait '[data-testid="publish-preview-sheet"]' >/dev/null
TRAPPED="true"
for _ in $(seq 1 8); do
  $AB press Tab >/dev/null
  INSIDE="$($AB eval "Boolean(document.activeElement?.closest('[role=\"dialog\"]'))")"
  if [[ "$INSIDE" != "true" ]]; then TRAPPED="false"; break; fi
done
if [[ "$TRAPPED" != "true" ]]; then
  echo "FAIL: focus escaped open sheet" >&2
  exit 1
fi
$AB press Escape >/dev/null
$AB wait 250 >/dev/null
FOCUS_RETURNED="$($AB eval "document.activeElement?.getAttribute('data-testid') || ''")"
echo "keyboard_sheet_focus_return: $FOCUS_RETURNED"
case "$FOCUS_RETURNED" in
  *publish-preview-btn*) ;;
  *) echo "FAIL: closing sheet did not restore focus to trigger: $FOCUS_RETURNED" >&2; exit 1 ;;
esac
tab_to_testid desk-details-toggle 420
$AB press Enter >/dev/null
$AB wait '[data-testid="desk-details-panel"]' >/dev/null
tab_to_testid export-sarif-btn 120
$AB press Enter >/dev/null
$AB wait 350 >/dev/null
K_EXPORT_FOCUS="$($AB eval "document.activeElement?.getAttribute('data-testid') || ''")"
case "$K_EXPORT_FOCUS" in
  *export-sarif-btn*) ;;
  *) echo "FAIL: keyboard export lost focus: $K_EXPORT_FOCUS" >&2; exit 1 ;;
esac
echo "keyboard_walk: OK"

# Team mode: signed-in principal, read-only UI, and revocation returning to sign-in.
QA_PG_BIN="$(ls -d /usr/lib/postgresql/*/bin 2>/dev/null | tail -1 || true)"
if [[ -n "$QA_PG_BIN" && -x "$QA_PG_BIN/initdb" && -x "$QA_PG_BIN/pg_ctl" ]]; then
  TEAM_PORT="${DIFFOTTER_QA_TEAM_PORT:-18892}"
  PG_PORT="${DIFFOTTER_QA_PG_PORT:-15459}"
  QA_PG_DIR="$(mktemp -d "$ROOT/.cache/qa-pg.XXXXXX")"
  QA_PG_SOCK="$(mktemp -d /tmp/qa-pg.XXXXXX)"
  "$QA_PG_BIN/initdb" -A trust -U diffotter --no-locale -D "$QA_PG_DIR/db" >/dev/null
  "$QA_PG_BIN/pg_ctl" -D "$QA_PG_DIR/db" -l "$QA_PG_DIR/log" \
    -o "-k $QA_PG_SOCK -p $PG_PORT -c listen_addresses='' -c fsync=off" -w start >/dev/null
  PG_ADMIN="host=$QA_PG_SOCK port=$PG_PORT user=diffotter dbname=postgres sslmode=disable"
  QA_DB="diffotter_qa_team_$$"
  psql -X -q -v ON_ERROR_STOP=1 "$PG_ADMIN" -c "CREATE DATABASE $QA_DB;"
  TEAM_DSN="host=$QA_PG_SOCK port=$PG_PORT user=diffotter dbname=$QA_DB sslmode=disable"
  "$ROOT/bin/diffotter" migrate --dsn "$TEAM_DSN" >/dev/null
  psql -X -q -v ON_ERROR_STOP=1 "$TEAM_DSN" <<'SQL'
INSERT INTO workspaces (id, name) VALUES ('shadow', 'team');
INSERT INTO installations (id, account_login, account_type, repository_selection, permissions, access_state)
VALUES (99, 'octo', 'Organization', 'selected', '{"metadata":"read","contents":"read","pull_requests":"read"}'::jsonb, 'active');
INSERT INTO repositories (id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state)
VALUES ('r_team', 'shadow', 99, '999001', 'octo', 'team-app', 'octo/team-app', 'selected', 'active');
INSERT INTO snapshots (id, repository_id, pull_request_number, pr_title, pr_author, base_ref, head_ref, mode, base, head, patch_digest, complete)
VALUES ('s_team', 'r_team', 7, 'Team mode fixture PR', 'alice', 'main', 'feature', 'base', repeat('1', 40), repeat('2', 40), 'sha256:team', true);
INSERT INTO runs (id, snapshot_id, policy_revision, policy_source, state, verdict)
VALUES ('run_team', 's_team', 'local-review-v1', 'built-in', 'completed', 'clean');
SQL
  CREATE_OUT="$("$ROOT/bin/diffotter" principal create qa-reader --dsn "$TEAM_DSN" 2>/dev/null)"
  TEAM_TOKEN="$(printf '%s\n' "$CREATE_OUT" | sed -n 's/^token=//p')"
  "$ROOT/bin/diffotter" principal grant qa-reader --workspace shadow --capability read --dsn "$TEAM_DSN" >/dev/null
  TEAM_BASE="http://127.0.0.1:${TEAM_PORT}"
  DIFFOTTER_TEAM_MODE=true DIFFOTTER_API_TOKEN="qa-operator-token" \
    "$ROOT/bin/diffotter" api serve --dsn "$TEAM_DSN" --listen "127.0.0.1:${TEAM_PORT}" \
    >"$ROOT/.cache/qa-team-server.log" 2>&1 &
  TEAM_SRV_PID=$!
  for _ in $(seq 1 50); do
    if curl -sf "${TEAM_BASE}/v1/health" >/dev/null; then break; fi
    sleep 0.1
  done
  $AB set viewport 1440 900 >/dev/null
  $AB set media light no-preference >/dev/null
  $AB open "${TEAM_BASE}/#/inbox" >/dev/null
  $AB wait '[data-testid="signin-screen"]' >/dev/null
  $AB wait '[data-testid="landing-preview"]' >/dev/null
  $AB click '[data-testid="landing-step-desk"]' >/dev/null
  $AB wait 120 >/dev/null
  LANDING_DESK="$($AB eval "document.querySelector('[data-testid=\"landing-preview\"]')?.textContent?.includes('internal/webhook/client.go') || false")"
  if [[ "$LANDING_DESK" != "true" ]]; then
    echo "FAIL: landing preview desk tab did not render: $LANDING_DESK" >&2
    exit 1
  fi
  $AB click '[data-testid="landing-step-proof"]' >/dev/null
  $AB wait 100 >/dev/null
  LANDING_PROOF="$($AB eval "document.querySelector('[data-testid=\"landing-preview\"]')?.textContent?.includes('Base commit') || false")"
  if [[ "$LANDING_PROOF" != "true" ]]; then
    echo "FAIL: landing preview proof tab did not render: $LANDING_PROOF" >&2
    exit 1
  fi
  $AB click '[data-testid="landing-step-inbox"]' >/dev/null
  $AB click '[data-testid="landing-theme-toggle"]' >/dev/null
  $AB wait 100 >/dev/null
  LANDING_DARK="$($AB eval "document.documentElement.classList.contains('dark')")"
  if [[ "$LANDING_DARK" != "true" ]]; then
    echo "FAIL: landing theme toggle did not switch to dark: $LANDING_DARK" >&2
    exit 1
  fi
  $AB screenshot --full "$OUT_DIR/landing-dark.png"
  check_axe landing-dark
  $AB click '[data-testid="landing-theme-toggle"]' >/dev/null
  $AB wait 100 >/dev/null
  $AB click '[data-testid="signin-token-visibility"]' >/dev/null
  LANDING_TOKEN_VISIBLE="$($AB eval "document.querySelector('[data-testid=\"signin-token-input\"]')?.type === 'text'")"
  if [[ "$LANDING_TOKEN_VISIBLE" != "true" ]]; then
    echo "FAIL: sign-in token visibility toggle did not reveal input: $LANDING_TOKEN_VISIBLE" >&2
    exit 1
  fi
  $AB click '[data-testid="signin-token-visibility"]' >/dev/null
  $AB screenshot --full "$OUT_DIR/landing-light.png"
  check_axe landing-light
  $AB set viewport 390 844 >/dev/null
  $AB wait 140 >/dev/null
  LANDING_OVERFLOW="$($AB eval "document.documentElement.scrollWidth <= window.innerWidth + 1")"
  if [[ "$LANDING_OVERFLOW" != "true" ]]; then
    echo "FAIL: landing page overflows at 390px: $LANDING_OVERFLOW" >&2
    exit 1
  fi
  $AB screenshot --full "$OUT_DIR/landing-mobile.png"
  $AB set viewport 1440 900 >/dev/null
  $AB wait 100 >/dev/null
  $AB focus '[data-testid="signin-token-input"]' >/dev/null
  SIGNIN_FOCUS="$($AB eval "document.activeElement?.getAttribute('data-testid') || ''")"
  if [[ "$SIGNIN_FOCUS" != *"signin-token-input"* ]]; then
    echo "FAIL: sign-in token input is not keyboard focused: $SIGNIN_FOCUS" >&2
    exit 1
  fi
  $AB keyboard type "$TEAM_TOKEN" >/dev/null
  $AB press Enter >/dev/null
  $AB wait '[data-testid="caller-name"]' >/dev/null
  CALLER_TEXT="$($AB eval "document.querySelector('[data-testid=\"caller-name\"]')?.textContent || ''")"
  echo "team_caller_name: $CALLER_TEXT"
  case "$CALLER_TEXT" in
    *qa-reader*) ;;
    *) echo "FAIL: signed-in caller name did not show qa-reader: $CALLER_TEXT" >&2; exit 1 ;;
  esac
  READER_NAV="$($AB eval "document.querySelectorAll('[data-testid=\"nav-installations\"], [data-testid=\"nav-setup\"], [data-testid=\"nav-workbench\"]').length")"
  echo "team_read_only_nav_count: $READER_NAV"
  if [[ "$READER_NAV" != "0" ]]; then
    echo "FAIL: read-only principal saw restricted nav elements: $READER_NAV" >&2
    exit 1
  fi
  $AB open "${TEAM_BASE}/#/desk/s_team" >/dev/null
  $AB wait '[data-testid="review-desk"]' >/dev/null
  $AB wait '[data-testid="read-only-badge"]' >/dev/null
  READ_ONLY_BADGE="$($AB eval "document.querySelector('[data-testid=\"read-only-badge\"]')?.textContent || ''")"
  READ_ONLY_ACTION_COUNT="$($AB eval "document.querySelectorAll('[data-testid=\"rerun-btn\"], [data-testid=\"publish-preview-btn\"]').length")"
  echo "team_read_only_desk: $READ_ONLY_BADGE actions=$READ_ONLY_ACTION_COUNT"
  case "$READ_ONLY_BADGE" in
    *"Read-only access"*) ;;
    *) echo "FAIL: read-only badge missing: $READ_ONLY_BADGE" >&2; exit 1 ;;
  esac
  if [[ "$READ_ONLY_ACTION_COUNT" != "0" ]]; then
    echo "FAIL: read-only desk actions not hidden: $READ_ONLY_ACTION_COUNT" >&2
    exit 1
  fi
  $AB screenshot --full "$OUT_DIR/team-read-only-desk.png"
  "$ROOT/bin/diffotter" principal revoke qa-reader --dsn "$TEAM_DSN" >/dev/null
  $AB open "${TEAM_BASE}/?revoked=1#/inbox" >/dev/null
  $AB wait '[data-testid="signin-screen"]' >/dev/null
  REVOKED_ERROR="$($AB eval "document.querySelector('[data-testid=\"signin-error\"]')?.textContent || ''")"
  echo "team_revoked_error: $REVOKED_ERROR"
  case "$REVOKED_ERROR" in
    *revoked*) ;;
    *) echo "FAIL: revoked session did not return to sign-in with a revoked message: $REVOKED_ERROR" >&2; exit 1 ;;
  esac
  # Operator sign-in still exposes the operator pages.
  $AB focus '[data-testid="signin-token-input"]' >/dev/null
  $AB keyboard type "qa-operator-token" >/dev/null
  $AB press Enter >/dev/null
  $AB wait '[data-testid="caller-name"]' >/dev/null
  OP_CALLER="$($AB eval "document.querySelector('[data-testid=\"caller-name\"]')?.textContent || ''")"
  OP_NAV="$($AB eval "document.querySelectorAll('[data-testid=\"nav-installations\"], [data-testid=\"nav-setup\"]').length")"
  echo "team_operator_signed_in: $OP_CALLER nav=$OP_NAV"
  case "$OP_CALLER" in
    *operator*) ;;
    *) echo "FAIL: operator sign-in name missing: $OP_CALLER" >&2; exit 1 ;;
  esac
  if [[ "$OP_NAV" != "2" ]]; then
    echo "FAIL: operator pages hidden for operator: $OP_NAV" >&2
    exit 1
  fi
  kill "$TEAM_SRV_PID" 2>/dev/null || true
  TEAM_SRV_PID=""
else
  echo "team_mode_browser_flow: skipped (no local PostgreSQL binaries)"
fi

echo "=== CONSOLE ERRORS ==="
$AB errors
echo "=== SCREENSHOTS ==="
ls -lh "$OUT_DIR"
