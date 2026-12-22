#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT_DIR="$ROOT/.cache/visual-qa"
mkdir -p "$OUT_DIR"
rm -f "$OUT_DIR"/denied-*.png "$OUT_DIR"/desk-*.png "$OUT_DIR"/digest-*.png \
  "$OUT_DIR"/empty-*.png "$OUT_DIR"/inbox-*.png "$OUT_DIR"/installations-*.png \
  "$OUT_DIR"/pilot-*.png "$OUT_DIR"/policy-*.png "$OUT_DIR"/publish-*.png \
  "$OUT_DIR"/setup-*.png "$OUT_DIR"/workbench-*.png

QA_CFG_DIR="$(mktemp -d)"
export DIFFOTTER_CONFIG="${QA_CFG_DIR}/.diffotter.config.json"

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
curl -sf "${BASE_URL}/v1/health" | grep '"version":"1.0.0"' >/dev/null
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

# Verify run export endpoints directly against the live HTTP server
curl -sf "${BASE_URL}/v1/runs/run_pr42_latest/export?format=sarif&workspace=shadow" | grep '"version": "2.1.0"' >/dev/null
curl -sf "${BASE_URL}/v1/runs/run_pr42_latest/export?format=markdown&workspace=shadow" | grep 'DiffOtter' >/dev/null
curl -sf "${BASE_URL}/v1/runs/run_pr42_latest/export?format=json&workspace=shadow" | grep '"runId"' >/dev/null
curl -sf "${BASE_URL}/v1/runs/run_pr42_latest/export?format=prompt&workspace=shadow" | grep 'DiffOtter' >/dev/null
echo "export_endpoints: OK (sarif, markdown, json, prompt)"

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
if [[ "${ATT_ROWS:-0}" -ne 1 ]]; then
  echo "FAIL: expected 1 row after clicking spectrum-attention, got $ATT_ROWS" >&2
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

$AB select '[data-testid="disposition-select"]' accepted >/dev/null
$AB fill '[data-testid="disposition-note"]' 'Confirmed via browser visual QA.' >/dev/null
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
if [[ "$($AB eval "Boolean(document.querySelector('[data-testid=\"diff-collapse-all-hunks\"]'))")" == "true" ]]; then
  $AB click '[data-testid="diff-collapse-all-hunks"]' >/dev/null
  $AB wait 120 >/dev/null
  $AB click '[data-testid="diff-collapse-all-hunks"]' >/dev/null
  $AB wait 120 >/dev/null
  echo "desk_collapse_all_hunks: OK"
else
  echo "desk_collapse_all_hunks: skipped (single-hunk file)"
fi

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

$AB eval "document.querySelector('[data-testid=\"diff-wrap-toggle\"]')?.scrollIntoView({ block: 'center' })" >/dev/null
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
$AB eval "document.querySelector('[data-testid=\"walkthrough-tab-flow\"]')?.scrollIntoView({ block: 'center' })" >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="walkthrough-tab-flow"]' >/dev/null
$AB wait '[data-testid="change-flow-diagram"]' >/dev/null
$AB wait 250 >/dev/null
check_no_overflow desk-flow-desktop-dark
$AB screenshot "$OUT_DIR/desk-flow-desktop-dark.png"
$AB eval "(() => { const el = document.querySelector('[data-testid^=\"flow-file-\"]'); if (el) el.click(); })()" >/dev/null
$AB wait 200 >/dev/null
echo "desk_change_flow: OK"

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
dismiss_toast
$AB screenshot "$OUT_DIR/publish-preview-desktop-dark.png"
$AB press Escape >/dev/null
$AB wait 180 >/dev/null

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

$AB eval "document.querySelector('[data-testid=\"preset-infra\"]')?.scrollIntoView({ block: 'center' })" >/dev/null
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
for hashroute in digest workbench policy pilot installations; do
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
echo "hash_deep_links: OK (6 routes)"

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
$AB click '[data-testid="analyzer-scope-go-ast"]' >/dev/null
$AB wait 150 >/dev/null
$AB click '[data-testid="analyzer-scope-all"]' >/dev/null
$AB wait 150 >/dev/null
check_no_overflow policy-desktop-dark
$AB screenshot --full "$OUT_DIR/policy-desktop-dark.png"

$AB click '[data-testid="policy-tab-hierarchy"]' >/dev/null
$AB wait '[data-testid="policy-explain-result"]' >/dev/null
$AB wait 200 >/dev/null
$AB screenshot "$OUT_DIR/policy-hierarchy-desktop-dark.png"

$AB click '[data-testid="policy-tab-learnings"]' >/dev/null
$AB wait '[data-testid="learned-rules-list"]' >/dev/null
$AB click '[data-testid="approve-rule-lr_demo_1"]' >/dev/null
$AB wait 300 >/dev/null
dismiss_toast
$AB screenshot "$OUT_DIR/policy-learnings-desktop-dark.png"

# Digest Light & Dark + Precision ring check
ensure_theme light
$AB click '[data-testid="nav-digest"]' >/dev/null
$AB wait '[data-testid="digest-page"]' >/dev/null
$AB wait '[data-testid="precision-ring-value"]' >/dev/null
$AB wait 300 >/dev/null
RING_VAL="$($AB eval "document.querySelector('[data-testid=\"precision-ring-value\"]')?.textContent || ''")"
echo "digest_precision_ring: $RING_VAL"
check_no_overflow digest-desktop-light
$AB screenshot --full "$OUT_DIR/digest-desktop-light.png"

ensure_theme dark
$AB wait 250 >/dev/null
check_no_overflow digest-desktop-dark
$AB screenshot --full "$OUT_DIR/digest-desktop-dark.png"

# Pilot Light (Live Go comparator)
ensure_theme light
$AB click '[data-testid="nav-pilot"]' >/dev/null
$AB wait '[data-testid="pilot-page"]' >/dev/null
$AB wait '[data-testid="pilot-compare-report"]' >/dev/null
$AB wait 300 >/dev/null
check_no_overflow pilot-desktop-light
$AB screenshot --full "$OUT_DIR/pilot-desktop-light.png"

# Setup page desktop light/dark + Verify + no proprietary placeholders
$AB click '[data-testid="nav-setup"]' >/dev/null
$AB wait '[data-testid="setup-page"]' >/dev/null
$AB wait 250 >/dev/null
SETUP_BAD_PH="$($AB eval "(() => { const txt = (document.body.innerHTML || '').toLowerCase(); return txt.includes('openrouter') || txt.includes('claude-sonnet'); })()")"
echo "setup_proprietary_placeholders: $SETUP_BAD_PH"
if [[ "$SETUP_BAD_PH" != "false" ]]; then
  echo "FAIL: setup page still references proprietary provider placeholder" >&2
  exit 1
fi
check_no_overflow setup-desktop-light
check_a11y setup
$AB screenshot --full "$OUT_DIR/setup-desktop-light.png"
$AB click '[data-testid="setup-verify"]' >/dev/null
$AB wait '[data-testid="setup-result"]' >/dev/null
echo "setup_verify: OK"
ensure_theme dark
$AB wait 250 >/dev/null
check_no_overflow setup-desktop-dark
$AB screenshot --full "$OUT_DIR/setup-desktop-dark.png"
ensure_theme light

# Empty Inbox Light
$AB select '[data-testid="repo-switcher"]' 'octo/empty-service' >/dev/null
$AB wait '[data-testid="inbox-empty"]' >/dev/null
$AB wait 250 >/dev/null
check_no_overflow empty-inbox-desktop-light
$AB screenshot --full "$OUT_DIR/empty-inbox-desktop-light.png"

# 403 Denied Light + recovery
$AB select '[data-testid="repo-switcher"]' 'restricted/secret-core' >/dev/null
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
$AB eval "document.querySelector('[data-testid=\"revision-row-snap_pr42_head\"]')?.scrollIntoView({ block: 'center' })" >/dev/null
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
check_no_overflow setup-mobile-light
$AB screenshot --full "$OUT_DIR/setup-mobile-light.png"
ensure_theme dark
$AB wait 250 >/dev/null
check_no_overflow setup-mobile-dark
$AB screenshot --full "$OUT_DIR/setup-mobile-dark.png"
ensure_theme light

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

echo "=== CONSOLE ERRORS ==="
$AB errors
echo "=== SCREENSHOTS ==="
ls -lh "$OUT_DIR"
