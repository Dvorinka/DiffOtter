#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
export TMPDIR="${TMPDIR:-$HOME/.cache/gotmp}"
mkdir -p "$TMPDIR"
OUT_DIR="$ROOT/.cache/visual-qa"
mkdir -p "$OUT_DIR"
rm -f "$OUT_DIR"/large-review-*.png

PORT="${DIFFOTTER_LARGE_QA_PORT:-18897}"
BASE_URL="http://127.0.0.1:${PORT}"
AB="agent-browser --session diffotter-large-qa"
TMP_REPO="$(mktemp -d)"
STATE_DIR="$(mktemp -d)"
CFG_DIR="$(mktemp -d)"
STATE_FILE="$STATE_DIR/state.json"
SRV_PID=""

export DIFFOTTER_CONFIG="${CFG_DIR}/.diffotter.config.json"
export DIFFOTTER_ENV_FILE="${CFG_DIR}/operator.env"

cleanup() {
  if [[ -n "$SRV_PID" ]]; then
    kill "$SRV_PID" 2>/dev/null || true
    wait "$SRV_PID" 2>/dev/null || true
  fi
  $AB close 2>/dev/null || true
  rm -rf "$TMP_REPO" "$STATE_DIR" "$CFG_DIR"
}
trap cleanup EXIT

if [[ ! -x "$ROOT/bin/diffotter" ]]; then
  echo "FAIL: bin/diffotter missing; run 'just build' first" >&2
  exit 1
fi

python3 "$ROOT/web/scripts/gen_large_review_fixture.py" "$TMP_REPO"

(
  cd "$TMP_REPO"
  exec "$ROOT/bin/diffotter" ui --local --staged --state-file "$STATE_FILE" --listen "127.0.0.1:${PORT}" > "$ROOT/.cache/qa-large-review-server.log" 2>&1
) &
SRV_PID=$!

for _ in $(seq 1 80); do
  if curl -sf "${BASE_URL}/v1/health" >/dev/null; then
    break
  fi
  sleep 0.15
done
curl -sf "${BASE_URL}/v1/health" | grep '"version":"3.1.0"' >/dev/null
LOCAL_FULL="$(curl -sf "${BASE_URL}/v1/repos?workspace=local" | python3 -c 'import json,sys; print(json.load(sys.stdin)["repositories"][0]["fullName"])')"
SNAP="$(curl -sf "${BASE_URL}/v1/repos/${LOCAL_FULL}/pulls?workspace=local" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["revisions"][0]["snapshotId"])')"
if [[ -z "$SNAP" ]]; then
  echo "FAIL: could not resolve the synthetic large-review snapshot" >&2
  exit 1
fi
echo "large_fixture_snapshot: $SNAP"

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

select_option() {
  local trigger="$1"
  local prefix="$2"
  $AB click "$trigger" >/dev/null
  $AB wait --fn "document.querySelectorAll('[role=\"option\"]').length > 0" >/dev/null
  $AB wait 100 >/dev/null
  local out
  out="$($AB eval "(() => { const opts = [...document.querySelectorAll('[role=\"option\"]')]; const t = opts.find((o) => o.textContent.trim().startsWith('$prefix')); if (!t) throw new Error('missing option $prefix'); t.click(); return 'OK'; })()")"
  if [[ "$out" != *"OK"* ]]; then
    echo "FAIL: select option $prefix: $out" >&2
    exit 1
  fi
  $AB wait 220 >/dev/null
}

$AB set viewport 1440 900 >/dev/null
$AB open "${BASE_URL}/#/review/${SNAP}" >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait '[data-testid="large-review-overview"]' >/dev/null
$AB wait '[data-testid="file-list"]' >/dev/null
ensure_theme dark
$AB wait 400 >/dev/null

assert_js "large_overview_summary" <<'JS'
(() => {
  const files = document.querySelector('[data-testid="review-file-count"]')?.textContent?.trim();
  const lines = document.querySelector('[data-testid="review-line-count"]')?.textContent?.trim();
  const chunks = [...document.querySelectorAll('[data-testid^="review-chunk-"]')]
    .map((e) => e.dataset.testid)
    .filter((id) => /^review-chunk-\d+$/.test(id));
  const text = document.body.innerText;
  if (files !== '97 files') throw new Error('file count: ' + files);
  if (lines !== '7,230 changed lines') throw new Error('line count: ' + lines);
  if (document.querySelector('.current')) throw new Error('97-cell current strip is still rendered');
  if (document.querySelector('[data-testid="reading-pace-strip"]')) throw new Error('estimate strip still rendered');
  if (text.includes('min left')) throw new Error('alarming estimate copy still present');
  if (chunks.length !== 10) throw new Error('expected 10 chunks, got ' + chunks.length);
  const bar = document.querySelector('[data-testid="review-progress-bar"]');
  if (!bar || bar.getAttribute('role') !== 'progressbar') throw new Error('missing progressbar');
  if (!bar.getAttribute('aria-valuetext')?.includes('0 of 97 files read')) throw new Error('progress text: ' + bar.getAttribute('aria-valuetext'));
  const status = document.querySelector('[data-testid="large-review-chunk-status"]')?.textContent?.trim() || '';
  if (!status.startsWith('Chunk 1 of 10')) throw new Error('chunk status: ' + status);
  const chunk0 = document.querySelector('[data-testid="review-chunk-0"]');
  if (chunk0?.getAttribute('aria-current') !== 'step') throw new Error('chunk 0 is not current');
  return 'OK summary chunks=10';
})()
JS

$AB screenshot "$OUT_DIR/large-review-1440-dark.png" >/dev/null

assert_js "file_list_selection_and_targets" <<'JS'
(() => {
  const active = document.querySelector('[data-testid="file-row-internal/api/intel_query.go"]');
  if (!active) throw new Error('finding file not first in the impact-ordered list');
  if (active.getAttribute('data-active') !== 'true') throw new Error('finding file is not selected first');
  const list = document.querySelector('[data-testid="file-list"]');
  const row = document.querySelector('[data-testid="file-row-internal/api/intel_query.go"]');
  const lr = list.getBoundingClientRect();
  const rr = row.getBoundingClientRect();
  if (Math.abs(rr.width - lr.width) > 1) throw new Error('row is not full width: ' + rr.width + ' vs ' + lr.width);
  const shadow = getComputedStyle(row).boxShadow;
  if (!shadow.includes('inset') || !shadow.includes('2px')) throw new Error('missing selected accent bar: ' + shadow);
  const rows = document.querySelectorAll('[data-testid^="file-row-"]').length;
  if (rows >= 97 || rows < 40) throw new Error('expected low-signal collapse, visible rows=' + rows);
  const toggle = document.querySelector('[data-testid="file-low-signal-toggle"]')?.textContent || '';
  if (!toggle.startsWith('Show low-signal (35)')) throw new Error('low-signal toggle: ' + toggle);
  const select = document.querySelector('[data-testid="file-type-filter"]')?.textContent || '';
  if (!select.includes('All changes (97)')) throw new Error('type filter: ' + select);
  return 'OK rows=' + rows;
})()
JS

# Full-path tooltip and pointer focus clean-up.
$AB hover '[data-testid="file-select-apps/web/src/components/intelligence/feed-settings.tsx"]' >/dev/null
$AB wait 220 >/dev/null
assert_js "file_row_tooltip" <<'JS'
(() => {
  const tip = document.querySelector('[role="tooltip"]');
  if (!tip) throw new Error('no full-path tooltip');
  if (!tip.textContent.includes('apps/web/src/components/intelligence/feed-settings.tsx')) throw new Error('tooltip text: ' + tip.textContent);
  return 'OK tooltip';
})()
JS
$AB click '[data-testid="file-select-apps/web/src/components/intelligence/feed-settings.tsx"]' >/dev/null
$AB wait 300 >/dev/null
assert_js "pointer_selected_state_clean" <<'JS'
(() => {
  const btn = document.querySelector('[data-testid="file-select-apps/web/src/components/intelligence/feed-settings.tsx"]');
  const row = btn.closest('.file-row');
  const s = getComputedStyle(btn);
  if (btn.matches(':focus-visible')) throw new Error('pointer focus incorrectly shows focus-visible ring');
  if (s.outlineStyle !== 'none') throw new Error('pointer focus shows outline: ' + s.outline);
  if (row?.getAttribute('data-active') !== 'true') throw new Error('selected row not marked');
  const rs = getComputedStyle(row).boxShadow;
  if (!rs.includes('inset') || !rs.includes('2px')) throw new Error('missing accent bar');
  const aside = document.querySelector('aside[aria-label="Files"]').getBoundingClientRect();
  const rr = row.getBoundingClientRect();
  if (rr.left < aside.left || rr.right > aside.right + 1) throw new Error('row clipped');
  return 'OK pointer';
})()
JS

# Keyboard focus gets an inset ring on the file button.
$AB press Tab >/dev/null
assert_js "keyboard_focus_ring" <<'JS'
(() => {
  const btn = document.querySelector('[data-testid="file-select-apps/web/src/components/intelligence/feed-settings.tsx"]');
  btn.focus();
  const s = getComputedStyle(btn);
  if (!btn.matches(':focus-visible')) throw new Error('keyboard focus not focus-visible');
  if (s.outlineStyle !== 'none') throw new Error('file button should use inset ring, not outline: ' + s.outline);
  if (!s.boxShadow.includes('2px') || !s.boxShadow.includes('inset')) throw new Error('missing inset focus ring: ' + s.boxShadow);
  return 'OK keyboard ring';
})()
JS

# Mark read -> progress and chunk advance, then uncheck -> back to unread.
$AB click '[data-testid="file-select-internal/api/intel_query.go"]' >/dev/null
$AB wait 300 >/dev/null
$AB click '[data-testid="large-review-mark-next"]' >/dev/null
$AB wait 900 >/dev/null
assert_js "mark_read_progress" <<'JS'
(() => {
  const progress = document.querySelector('[data-testid="file-review-progress"]')?.textContent?.trim() || '';
  if (!progress.startsWith('1 of 97')) throw new Error('progress: ' + progress);
  const bar = document.querySelector('[data-testid="review-progress-bar"]');
  if (Number(bar.getAttribute('aria-valuenow')) <= 0) throw new Error('progressbar did not advance');
  const checked = document.querySelector('[data-testid="file-reviewed-internal/api/intel_query.go"]');
  if (checked?.getAttribute('aria-checked') !== 'true') throw new Error('marked file checkbox not checked');
  const chunk = document.querySelector('[data-testid="review-chunk-0"]')?.textContent?.replace(/\s+/g, ' ').trim() || '';
  if (!chunk.includes('1/10 read')) throw new Error('chunk read count: ' + chunk);
  const active = document.querySelector('[aria-current="true"][data-testid^="file-select-"]')?.dataset?.testid || '';
  if (!active || active.includes('intel_query.go')) throw new Error('selection did not advance: ' + active);
  return 'OK progress=' + progress;
})()
JS
$AB eval "document.querySelector('[data-testid=\"file-reviewed-internal/api/intel_query.go\"]').click()" >/dev/null
$AB wait 900 >/dev/null
assert_js "mark_unread_progress" <<'JS'
(() => {
  const progress = document.querySelector('[data-testid="file-review-progress"]')?.textContent?.trim() || '';
  if (!progress.startsWith('0 of 97')) throw new Error('progress after uncheck: ' + progress);
  const checked = document.querySelector('[data-testid="file-reviewed-internal/api/intel_query.go"]');
  if (checked?.getAttribute('aria-checked') !== 'false') throw new Error('unchecked state mismatch');
  return 'OK unread';
})()
JS

# Filters: low-signal collapse/expand, risk filter, tests filter, search.
$AB click '[data-testid="file-low-signal-toggle"]' >/dev/null
$AB wait 220 >/dev/null
assert_js "low_signal_expand" <<'JS'
(() => {
  const rows = document.querySelectorAll('[data-testid^="file-row-"]').length;
  if (rows !== 97) throw new Error('expected 97 rows, got ' + rows);
  const toggle = document.querySelector('[data-testid="file-low-signal-toggle"]')?.textContent || '';
  if (!toggle.startsWith('Collapse low-signal (35)')) throw new Error('toggle: ' + toggle);
  return 'OK rows=97';
})()
JS
$AB click '[data-testid="file-low-signal-toggle"]' >/dev/null
$AB wait 220 >/dev/null
select_option '[data-testid="file-type-filter"]' "With findings"
assert_js "risk_filter" <<'JS'
(() => {
  const rows = [...document.querySelectorAll('[data-testid^="file-row-"]')].map((r) => r.dataset.testid);
  if (rows.length !== 1 || rows[0] !== 'file-row-internal/api/intel_query.go') throw new Error('risk rows: ' + rows.join(','));
  return 'OK risky=1';
})()
JS
select_option '[data-testid="file-type-filter"]' "Tests"
assert_js "tests_filter" <<'JS'
(() => {
  const rows = document.querySelectorAll('[data-testid^="file-row-"]').length;
  const summary = document.querySelector('[data-testid="file-filter-summary"]')?.textContent?.trim() || '';
  if (rows !== 19) throw new Error('expected 19 test rows, got ' + rows);
  if (summary !== 'Showing 19 of 97 files') throw new Error('summary: ' + summary);
  return 'OK tests=19';
})()
JS
select_option '[data-testid="file-type-filter"]' "All changes"
$AB fill '[data-testid="file-filter-input"]' 'lock' >/dev/null
$AB wait 220 >/dev/null
assert_js "search_reaches_hidden_low_signal" <<'JS'
(() => {
  const row = document.querySelector('[data-testid="file-row-pnpm-lock.yaml"]');
  if (!row) throw new Error('search did not reveal the hidden lockfile');
  return 'OK search';
})()
JS
$AB click '[data-testid="file-filter-clear"]' >/dev/null
$AB wait 220 >/dev/null

# Sort toggle: Important first <-> Patch order.
$AB click '[data-testid="file-sort-impact"]' >/dev/null
$AB wait 250 >/dev/null
assert_js "patch_order_sort" <<'JS'
(() => {
  const btn = document.querySelector('[data-testid="file-sort-impact"]');
  if (btn.getAttribute('aria-pressed') !== 'false') throw new Error('sort not toggled to patch');
  if (!btn.textContent.includes('Patch order')) throw new Error('sort label: ' + btn.textContent);
  const first = document.querySelector('[data-testid^="file-row-"]')?.dataset?.testid || '';
  if (first !== 'file-row-.env.example') throw new Error('first patch-order row: ' + first);
  return 'OK patch order';
})()
JS
$AB click '[data-testid="file-sort-impact"]' >/dev/null
$AB wait 250 >/dev/null
assert_js "impact_order_sort" <<'JS'
(() => {
  const btn = document.querySelector('[data-testid="file-sort-impact"]');
  if (btn.getAttribute('aria-pressed') !== 'true') throw new Error('sort not toggled to impact');
  const first = document.querySelector('[data-testid^="file-row-"]')?.dataset?.testid || '';
  if (first !== 'file-row-internal/api/intel_query.go') throw new Error('first impact row: ' + first);
  return 'OK important first';
})()
JS

# Chunk navigation.
$AB click '[data-testid="review-next-chunk"]' >/dev/null
$AB wait 450 >/dev/null
assert_js "next_chunk" <<'JS'
(() => {
  const status = document.querySelector('[data-testid="large-review-chunk-status"]')?.textContent?.trim() || '';
  if (!status.startsWith('Chunk 2 of 10')) throw new Error('status: ' + status);
  if (document.querySelector('[data-testid="review-chunk-1"]')?.getAttribute('aria-current') !== 'step') throw new Error('chunk 1 not current');
  return 'OK chunk 2';
})()
JS
$AB click '[data-testid="review-prev-chunk"]' >/dev/null
$AB wait 450 >/dev/null
assert_js "prev_chunk" <<'JS'
(() => {
  const status = document.querySelector('[data-testid="large-review-chunk-status"]')?.textContent?.trim() || '';
  if (!status.startsWith('Chunk 1 of 10')) throw new Error('status: ' + status);
  return 'OK chunk 1';
})()
JS

# Diff readability and attached next-unread footer.
assert_js "diff_readability" <<'JS'
(() => {
  const viewer = document.querySelector('[data-testid="diff-viewer"]');
  const pre = viewer?.querySelector('pre');
  const s = pre ? getComputedStyle(pre) : null;
  if (!s) throw new Error('missing diff code');
  if (parseFloat(s.fontSize) < 13.5) throw new Error('code font too small: ' + s.fontSize);
  if (parseFloat(s.lineHeight) < 21) throw new Error('code line-height too small: ' + s.lineHeight);
  const footer = document.querySelector('[data-testid="diff-footer"] [data-testid="desk-next-file"]');
  if (!footer) throw new Error('next-unread bar is not attached to the diff footer');
  return 'OK code=' + s.fontSize + '/' + s.lineHeight;
})()
JS
$AB click '[data-testid="diff-mode-split"]' >/dev/null
$AB wait 350 >/dev/null
assert_js "split_mode" <<'JS'
(() => {
  if (document.querySelector('[data-testid="diff-mode-split"]')?.getAttribute('aria-pressed') !== 'true') throw new Error('split not active');
  const pre = document.querySelector('[data-testid="diff-viewer"] pre');
  const size = getComputedStyle(pre).fontSize;
  if (parseFloat(size) < 13) throw new Error('split code font too small: ' + size);
  return 'OK split ' + size;
})()
JS
$AB click '[data-testid="diff-mode-unified"]' >/dev/null
$AB wait 250 >/dev/null

# Right inspector: tabs, no empty placeholder, filters fallback, collapse/expand.
assert_js "inspector_tabs_and_finding" <<'JS'
(() => {
  const tabs = [...document.querySelectorAll('[data-testid^="inspector-tab-"]')].map((t) => t.textContent.trim());
  if (!tabs.some((t) => t.startsWith('Findings 1')) || !tabs.includes('Guide') || !tabs.includes('Run')) {
    throw new Error('tabs: ' + tabs.join('|'));
  }
  if (document.querySelectorAll('[data-testid^="finding-card-"]').length !== 1) throw new Error('expected one finding card');
  if (document.body.innerText.includes('Nothing yet. The run is still going.')) throw new Error('old empty placeholder copy still present');
  return 'OK tabs=' + tabs.join(',');
})()
JS
$AB click '[data-testid="evidence-collapse-btn"]' >/dev/null
$AB wait 300 >/dev/null
assert_js "inspector_collapse" <<'JS'
(() => {
  const aside = document.querySelector('aside[aria-label="Evidence"]');
  if (aside.getAttribute('data-evidence-collapsed') !== 'true') throw new Error('not marked collapsed');
  if (!document.querySelector('[data-testid="evidence-rail"]')) throw new Error('missing rail');
  if (!document.querySelector('[data-testid="evidence-expand-btn"]')) throw new Error('missing expand button');
  const width = aside.getBoundingClientRect().width;
  const viewer = document.querySelector('[data-testid="diff-viewer"]').getBoundingClientRect().width;
  if (width > 60) throw new Error('collapsed width: ' + width);
  if (viewer < 900) throw new Error('diff did not gain space: ' + viewer);
  return 'OK closed width=' + width + ' viewer=' + viewer;
})()
JS
$AB click '[data-testid="evidence-expand-btn"]' >/dev/null
$AB wait 300 >/dev/null
assert_js "inspector_expand" <<'JS'
(() => {
  const aside = document.querySelector('aside[aria-label="Evidence"]');
  if (aside.getAttribute('data-evidence-collapsed') !== 'false') throw new Error('did not expand');
  if (aside.getBoundingClientRect().width < 280) throw new Error('expanded width too small');
  return 'OK expanded width=' + aside.getBoundingClientRect().width;
})()
JS
$AB click '[data-testid="inspector-tab-run"]' >/dev/null
$AB wait 200 >/dev/null
assert_js "inspector_run_tab" <<'JS'
(() => {
  if (!document.body.innerText.includes('Outcome')) throw new Error('run tab content missing');
  return 'OK run';
})()
JS
$AB click '[data-testid="inspector-tab-tour"]' >/dev/null
$AB wait 200 >/dev/null
assert_js "inspector_guide_tab" <<'JS'
(() => {
  if (!document.body.innerText.includes('Step 1 of')) throw new Error('guide content missing');
  return 'OK guide';
})()
JS
$AB click '[data-testid="inspector-tab-findings"]' >/dev/null
$AB wait 200 >/dev/null
select_option '[aria-label="Filter findings by severity"]' "Errors only"
assert_js "inspector_filtered_empty_guidance" <<'JS'
(() => {
  const empty = document.querySelector('[data-testid="findings-empty"]');
  if (!empty) throw new Error('missing compact empty state');
  if (!empty.innerText.includes('No findings match the active filters.')) throw new Error('unexpected empty copy');
  if (!empty.querySelector('[data-testid^="priority-file-"]')) throw new Error('missing priority files guidance');
  return 'OK filtered empty guidance';
})()
JS
select_option '[aria-label="Filter findings by severity"]' "All severities"

# Workspace screenshots at 1440 (scroll the main panel) in dark and light.
$AB eval "document.querySelector('main').scrollTop = 500" >/dev/null
$AB wait 200 >/dev/null
$AB screenshot "$OUT_DIR/large-review-workspace-1440-dark.png" >/dev/null
check_no_overflow "large-review-1440-dark"
check_axe "large-review-1440-dark"
$AB eval "document.querySelector('main').scrollTop = 0" >/dev/null

ensure_theme light
$AB wait 300 >/dev/null
$AB screenshot "$OUT_DIR/large-review-1440-light.png" >/dev/null
$AB eval "document.querySelector('main').scrollTop = 500" >/dev/null
$AB wait 200 >/dev/null
$AB screenshot "$OUT_DIR/large-review-workspace-1440-light.png" >/dev/null
check_no_overflow "large-review-1440-light"
check_axe "large-review-1440-light"
$AB eval "document.querySelector('main').scrollTop = 0" >/dev/null

# Collapsed inspector screenshot (dark) for evidence.
ensure_theme dark
$AB click '[data-testid="evidence-collapse-btn"]' >/dev/null
$AB wait 250 >/dev/null
$AB eval "document.querySelector('main').scrollTop = 500" >/dev/null
$AB wait 150 >/dev/null
$AB screenshot "$OUT_DIR/large-review-collapsed-1440-dark.png" >/dev/null
$AB click '[data-testid="evidence-expand-btn"]' >/dev/null
$AB wait 250 >/dev/null
$AB eval "document.querySelector('main').scrollTop = 0" >/dev/null

# Narrow widths: 390 and 320, dark and light.
for theme in dark light; do
  $AB set viewport 390 844 >/dev/null
  ensure_theme "$theme"
  $AB wait 350 >/dev/null
  $AB eval "document.querySelector('main').scrollTop = 0" >/dev/null
  $AB screenshot --full "$OUT_DIR/large-review-390-${theme}.png" >/dev/null
  check_no_overflow "large-review-390-${theme}"
  check_axe "large-review-390-${theme}"
  $AB eval "document.querySelector('main').scrollTop = 420" >/dev/null
  $AB wait 180 >/dev/null
  $AB screenshot "$OUT_DIR/large-review-workspace-390-${theme}.png" >/dev/null
  $AB set viewport 320 640 >/dev/null
  $AB wait 250 >/dev/null
  check_no_overflow "large-review-320-${theme}"
  check_axe "large-review-320-${theme}"
done
$AB set viewport 1440 900 >/dev/null

echo "=== LARGE REVIEW CONSOLE ERRORS ==="
ERRORS="$($AB errors)"
echo "$ERRORS"
if [[ -n "$ERRORS" && "$ERRORS" != "[]" && "$ERRORS" != "No errors" ]]; then
  echo "FAIL: browser console/page errors detected" >&2
  exit 1
fi
echo "=== LARGE REVIEW SCREENSHOTS ==="
ls -lh "$OUT_DIR"/large-review-*.png
