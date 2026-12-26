#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
FIXTURE_DIR="$HOME/.cache/diffotter-work/publish-preview-fixture"
OUT_DIR="$HOME/.cache/diffotter-work/publish-preview-visual"
mkdir -p "$OUT_DIR"
rm -f "$OUT_DIR"/preview-*.png

if [[ ! -f "$FIXTURE_DIR/index.html" ]]; then
  echo "Fixture build missing at $FIXTURE_DIR; run: heavy 6 node web/scripts/build_publish_preview_fixture.mjs" >&2
  exit 1
fi

PORT="18895"
BASE="http://127.0.0.1:${PORT}"
AB="agent-browser --session diffotter-preview-fixture"

python3 -m http.server "$PORT" --bind 127.0.0.1 --directory "$FIXTURE_DIR" > "$OUT_DIR/server.log" 2>&1 &
SRV_PID=$!
cleanup() {
  kill "$SRV_PID" 2>/dev/null || true
  $AB close 2>/dev/null || true
}
trap cleanup EXIT

for _ in $(seq 1 40); do
  if curl -sf "${BASE}/" >/dev/null; then break; fi
  sleep 0.15
done
curl -sf "${BASE}/" | grep -q 'Review Desk publish preview fixture' >/dev/null
echo "fixture_server: OK"

assert_eval() {
  local label="$1" expr="$2" expected="$3"
  local got
  got="$($AB eval "$expr")"
  if [[ "$got" != "$expected" ]]; then
    echo "FAIL: $label expected $expected got $got ($expr)" >&2
    exit 1
  fi
  echo "$label: $got"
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

FIXTURES=(clean actionable incomplete previous long hero-edge picture-edge charts)
for fixture in "${FIXTURES[@]}"; do
  for theme in light dark; do
    for size in "390 844" "1440 900"; do
      set -- $size
      width="$1"
      height="$2"
      $AB set viewport "$width" "$height" >/dev/null
      $AB open "${BASE}/?fixture=${fixture}&theme=${theme}" >/dev/null
      $AB wait '[data-testid="publish-preview-sheet"]' >/dev/null
      $AB wait --fn "Array.from(document.images).every((img) => img.complete)" >/dev/null
      $AB wait 150 >/dev/null
      assert_eval "[$fixture/$width/$theme] no horizontal overflow" \
        "(() => { const sheet = document.querySelector('[data-testid=\"publish-preview-sheet\"]'); return document.documentElement.scrollWidth <= window.innerWidth + 1 && document.body.scrollWidth <= window.innerWidth + 1 && (!sheet || sheet.scrollWidth <= sheet.clientWidth + 1); })()" \
        "true"
      assert_eval "[$fixture/$width/$theme] no remote image elements" \
        "Array.from(document.querySelectorAll('img')).every((img) => !/^https?:/.test(img.getAttribute('src') || ''))" \
        "true"
      assert_eval "[$fixture/$width/$theme] no remote resource entries" \
        "performance.getEntriesByType('resource').every((r) => !/^https?:/.test(r.name) || r.name.startsWith('${BASE}'))" \
        "true"
      check_axe "${fixture}-${width}-${theme}"
      $AB screenshot "$OUT_DIR/preview-${fixture}-${width}-${theme}.png"
      echo "screenshot: preview-${fixture}-${width}-${theme}.png"
      $AB eval "(() => { const target = document.querySelector('[data-testid^=\"publish-intent-rendered-\"]') || document.querySelector('[data-testid=\"preview-incomplete-alert\"]') || document.querySelector('[data-testid^=\"publish-intent-freshness-\"]'); if (target) target.scrollIntoView({ block: 'start' }); return true; })()" >/dev/null
      $AB wait 120 >/dev/null
      $AB screenshot "$OUT_DIR/preview-${fixture}-${width}-${theme}-reader.png"
      echo "screenshot: preview-${fixture}-${width}-${theme}-reader.png"
      if [[ "$fixture" == "long" ]]; then
        $AB eval "(() => { const target = document.querySelector('[data-testid=\"preview-table\"]'); if (target) target.scrollIntoView({ block: 'start' }); return true; })()" >/dev/null
        $AB wait 120 >/dev/null
        $AB screenshot "$OUT_DIR/preview-${fixture}-${width}-${theme}-reader2.png"
        echo "screenshot: preview-${fixture}-${width}-${theme}-reader2.png"
        $AB eval "(() => { const target = document.querySelector('[data-testid=\"preview-diff-block\"]'); if (target) target.scrollIntoView({ block: 'start' }); return true; })()" >/dev/null
        $AB wait 120 >/dev/null
        $AB screenshot "$OUT_DIR/preview-${fixture}-${width}-${theme}-reader3.png"
        echo "screenshot: preview-${fixture}-${width}-${theme}-reader3.png"
      fi
    done
  done
done

# Focused rendered-reading assertions on the production component (fixture server).
$AB set viewport 1440 900 >/dev/null
$AB open "${BASE}/?fixture=clean&theme=light" >/dev/null
$AB wait '[data-testid="publish-preview-sheet"]' >/dev/null
$AB wait 150 >/dev/null
assert_eval "clean rendered headings/details/table/diff/notice" \
  "(() => { const r = document.querySelector('[data-testid=\"publish-intent-rendered-pi_clean\"]'); return Boolean(r && r.querySelector('h2') && r.querySelector('details') && r.querySelector('[data-testid=\"preview-table\"]') && r.querySelector('[data-testid=\"preview-diff-block\"]') && r.querySelector('[data-testid=\"preview-notice\"]') && r.querySelector('[data-testid=\"preview-review-hero\"]')); })()" \
  "true"
assert_eval "clean reading view visible and source hidden initially" \
  "(() => { const r = document.querySelector('[data-testid=\"publish-intent-rendered-pi_clean\"]'); const pre = document.querySelector('[data-testid=\"publish-intent-body-pi_clean\"]'); return Boolean(r && r.offsetParent !== null && pre && pre.offsetParent === null); })()" \
  "true"
$AB click '[data-testid="publish-intent-view-source-pi_clean"]' >/dev/null
assert_eval "clean exact source toggles visible with untouched body" \
  "(() => { const r = document.querySelector('[data-testid=\"publish-intent-rendered-pi_clean\"]'); const pre = document.querySelector('[data-testid=\"publish-intent-body-pi_clean\"]'); return Boolean(r && r.offsetParent === null && pre && pre.offsetParent !== null && (pre.textContent || '').includes('## Review summary') && (pre.textContent || '').includes('<!-- diffotter:run=run_fixture_clean') && !(pre.textContent || '').includes('&lt;')); })()" \
  "true"
$AB click '[data-testid="publish-intent-copy-pi_clean"]' >/dev/null
assert_eval "clean copy callback receives the untouched exact source" \
  "(() => { const copied = window.__lastCopied || ''; const pre = document.querySelector('[data-testid=\"publish-intent-body-pi_clean\"]'); return Boolean(pre && copied === pre.textContent && copied.includes('## Review summary') && copied.includes('<!-- diffotter:run=run_fixture_clean') && copied.includes('<picture>') && copied.includes('https://static.diffotter.example/review/review-hero-light.png') && copied.includes('srcset=\"https://static.diffotter.example/review/review-hero-dark.png\"')); })()" \
  "true"
$AB click '[data-testid="publish-intent-view-read-pi_clean"]' >/dev/null
assert_eval "clean reading view restored after source toggle" \
  "(() => { const r = document.querySelector('[data-testid=\"publish-intent-rendered-pi_clean\"]'); return Boolean(r && r.offsetParent !== null); })()" \
  "true"

$AB open "${BASE}/?fixture=actionable&theme=light" >/dev/null
$AB wait '[data-testid="publish-preview-sheet"]' >/dev/null
assert_eval "actionable gates allow one action" \
  "(() => { const status = document.querySelector('[data-testid=\"publish-gates-status\"]'); const check = document.querySelector('[data-testid=\"publish-check-btn\"]'); const review = document.querySelector('[data-testid=\"publish-review-btn\"]'); return Boolean(status && (status.textContent || '').includes('One publish action available') && check && !check.disabled && review && review.disabled); })()" \
  "true"
assert_eval "actionable diff suggestion and warning notice render" \
  "(() => { const r = document.querySelector('[data-testid=\"publish-intent-rendered-pi_actionable\"]'); return Boolean(r && r.querySelector('[data-testid=\"preview-diff-block\"]') && r.querySelector('[data-notice-kind=\"warning\"]')); })()" \
  "true"

$AB open "${BASE}/?fixture=incomplete&theme=light" >/dev/null
$AB wait '[data-testid="publish-preview-sheet"]' >/dev/null
assert_eval "incomplete warning, blockers and disabled preview action" \
  "(() => { const alert = document.querySelector('[data-testid=\"preview-incomplete-alert\"]'); const blockers = document.querySelector('[data-testid=\"publish-gate-blockers\"]'); const generate = document.querySelector('[data-testid=\"generate-preview-btn\"]'); const status = document.querySelector('[data-testid=\"publish-gates-status\"]'); return Boolean(alert && blockers && (blockers.textContent || '').includes('synthetic patch unavailable') && generate && generate.disabled && status && (status.textContent || '').includes('Publishing blocked')); })()" \
  "true"

$AB open "${BASE}/?fixture=previous&theme=light" >/dev/null
$AB wait '[data-testid="publish-preview-sheet"]' >/dev/null
assert_eval "previous-head stale preview and older commit warnings" \
  "(() => { const older = document.querySelector('[data-testid=\"publish-preview-older-commit\"]'); const stale = document.querySelector('[data-testid=\"publish-intent-freshness-pi_previous\"]'); const unknown = document.querySelector('[data-testid=\"publish-intent-state-pi_previous\"]'); return Boolean(older && stale && stale.getAttribute('data-freshness') === 'stale' && unknown && (unknown.textContent || '').toLowerCase().includes('unknown')); })()" \
  "true"
assert_eval "previous fixture shows previous and current heads" \
  "(() => { const prev = document.querySelector('[data-testid=\"publish-preview-previous-head\"]'); const cur = document.querySelector('[data-testid=\"publish-preview-current-head\"]'); return Boolean(prev && cur && (prev.textContent || '').includes('aaaaaaaa') && (cur.textContent || '').includes('b2b2b2b2')); })()" \
  "true"

$AB open "${BASE}/?fixture=hero-edge&theme=light" >/dev/null
$AB wait '[data-testid="publish-preview-sheet"]' >/dev/null
$AB wait --fn "Array.from(document.images).every((img) => img.complete)" >/dev/null
assert_eval "hero exact pair renders one user-visible bundled light image" \
  "(() => { const hero = document.querySelector('[data-testid=\"preview-review-hero\"]'); if (!hero) return false; const imgs = Array.from(hero.querySelectorAll('img')); const light = imgs.find((img) => img.getAttribute('data-theme-variant') === 'light'); const dark = imgs.find((img) => img.getAttribute('data-theme-variant') === 'dark'); const visible = imgs.filter((img) => img.getBoundingClientRect().width > 0); return Boolean(imgs.length === 2 && light && dark && visible.length === 1 && visible[0] === light && light.getBoundingClientRect().width > 0 && dark.getBoundingClientRect().width === 0 && light.getAttribute('src') === '/brand/review-hero-light.png' && dark.getAttribute('src') === '/brand/review-hero-dark.png'); })()" \
  "true"
assert_eval "hero fallback lines and unknown HTML stay inert text" \
  "(() => { const r = document.querySelector('[data-testid=\"publish-intent-rendered-pi_hero_edge\"]'); const text = r ? r.textContent || '' : ''; const literalImgs = (text.match(/<img /g) || []).length; return Boolean(r && text.includes('Single line fallback:') && text.includes('https://example.invalid/static/review-hero-light.png#gh-light-mode-only') && text.includes('<script>alert(\"never\")</script>') && literalImgs === 4 && !Array.from(document.scripts).some((s) => (s.textContent || '').includes('never'))); })()" \
  "true"
assert_eval "hero source keeps untouched exact pair and marker" \
  "(() => { const pre = document.querySelector('[data-testid=\"publish-intent-body-pi_hero_edge\"]'); const t = pre ? pre.textContent || '' : ''; const pair = '<img src=\"https://example.invalid/static/review-hero-light.png#gh-light-mode-only\" alt=\"\" width=\"360\">\\n<img src=\"https://example.invalid/static/review-hero-dark.png#gh-dark-mode-only\" alt=\"\" width=\"360\">'; return t.includes(pair) && (t.match(/review-hero-light\\.png#gh-light-mode-only/g) || []).length === 4 && (t.match(/review-hero-dark\\.png#gh-dark-mode-only/g) || []).length === 2 && t.includes('<!-- diffotter:run=run_fixture_hero'); })()" \
  "true"
$AB open "${BASE}/?fixture=hero-edge&theme=dark" >/dev/null
$AB wait '[data-testid="publish-preview-sheet"]' >/dev/null
$AB wait --fn "Array.from(document.images).every((img) => img.complete)" >/dev/null
assert_eval "hero exact pair renders one user-visible bundled dark image" \
  "(() => { const hero = document.querySelector('[data-testid=\"preview-review-hero\"]'); if (!hero) return false; const imgs = Array.from(hero.querySelectorAll('img')); const light = imgs.find((img) => img.getAttribute('data-theme-variant') === 'light'); const dark = imgs.find((img) => img.getAttribute('data-theme-variant') === 'dark'); const visible = imgs.filter((img) => img.getBoundingClientRect().width > 0); return Boolean(imgs.length === 2 && light && dark && visible.length === 1 && visible[0] === dark && light.getBoundingClientRect().width === 0 && dark.getBoundingClientRect().width > 0 && dark.getBoundingClientRect().width <= 360); })()" \
  "true"

$AB open "${BASE}/?fixture=picture-edge&theme=light" >/dev/null
$AB wait '[data-testid="publish-preview-sheet"]' >/dev/null
$AB wait --fn "Array.from(document.images).every((img) => img.complete)" >/dev/null
assert_eval "picture edge renders three state heroes with one visible light image each" \
  "(() => { const blocks = Array.from(document.querySelectorAll('[data-testid=\"preview-review-hero\"]')); const states = blocks.map((b) => b.getAttribute('data-hero-state')); const visible = blocks.map((b) => Array.from(b.querySelectorAll('img')).filter((img) => img.getBoundingClientRect().width > 0).map((img) => img.getAttribute('src'))); return Boolean(blocks.length === 3 && states.join(',') === 'attention,incomplete,clean' && blocks.every((b) => b.querySelectorAll('img').length === 2) && visible.every((v) => v.length === 1) && visible[0][0] === '/brand/review-hero-attention-light.png' && visible[1][0] === '/brand/review-hero-incomplete-light.png' && visible[2][0] === '/brand/review-hero-light.png'); })()" \
  "true"
assert_eval "malformed picture fallback stays text and source keeps raw URLs" \
  "(() => { const r = document.querySelector('[data-testid=\"publish-intent-rendered-pi_picture_edge\"]'); const text = r ? r.textContent || '' : ''; const pre = document.querySelector('[data-testid=\"publish-intent-body-pi_picture_edge\"]'); const src = pre ? pre.textContent || '' : ''; return Boolean(r && text.includes('Malformed picture fallback:') && text.includes('srcset=\"https://static.diffotter.example/review/review-hero-attention-dark.png\"') && (src.match(/<picture>/g) || []).length === 4 && src.includes('<!-- diffotter:run=run_fixture_picture')); })()" \
  "true"
$AB open "${BASE}/?fixture=picture-edge&theme=dark" >/dev/null
$AB wait '[data-testid="publish-preview-sheet"]' >/dev/null
$AB wait --fn "Array.from(document.images).every((img) => img.complete)" >/dev/null
assert_eval "picture edge renders three state heroes with one visible dark image each" \
  "(() => { const blocks = Array.from(document.querySelectorAll('[data-testid=\"preview-review-hero\"]')); const visible = blocks.map((b) => Array.from(b.querySelectorAll('img')).filter((img) => img.getBoundingClientRect().width > 0).map((img) => img.getAttribute('src'))); return Boolean(blocks.length === 3 && visible.every((v) => v.length === 1) && visible[0][0] === '/brand/review-hero-attention-dark.png' && visible[1][0] === '/brand/review-hero-incomplete-dark.png' && visible[2][0] === '/brand/review-hero-dark.png'); })()" \
  "true"

$AB open "${BASE}/?fixture=charts&theme=light" >/dev/null
$AB wait '[data-testid="publish-preview-sheet"]' >/dev/null
$AB wait --fn "Array.from(document.images).every((img) => img.complete)" >/dev/null
assert_eval "charts render two panel charts and fifteen local inline chart images in light" \
  "(() => { const r = document.querySelector('[data-testid=\"publish-intent-rendered-pi_charts\"]'); if (!r) return false; const hero = r.querySelector('[data-testid=\"preview-review-hero\"]'); const blocks = Array.from(r.querySelectorAll('[data-testid=\"preview-review-chart\"]')); const visible = blocks.map((b) => Array.from(b.querySelectorAll('img')).filter((img) => img.getBoundingClientRect().width > 0).map((img) => img.getAttribute('src'))); const inline = Array.from(r.querySelectorAll('img[data-preview-chart-image=\"true\"]')); const linked = r.querySelector('a[href=\"https://example.com/client#L16\"] img'); return Boolean(hero && hero.getAttribute('data-hero-state') === 'attention' && blocks.length === 2 && blocks.every((b) => b.querySelectorAll('img').length === 2) && visible.length === 2 && visible.every((v) => v.length === 1) && visible[0][0] === '/brand/charts/risk-5-light.svg' && visible[1][0] === '/brand/charts/coverage-6-light.svg' && inline.length === 15 && inline.every((img) => (img.getAttribute('src') || '').startsWith('/brand/charts/')) && linked && linked.getAttribute('src') === '/brand/charts/current-error-6.svg'); })()" \
  "true"
assert_eval "charts malformed fallback stays text and exact source keeps raw chart URLs" \
  "(() => { const r = document.querySelector('[data-testid=\"publish-intent-rendered-pi_charts\"]'); const text = r ? r.textContent || '' : ''; const pre = document.querySelector('[data-testid=\"publish-intent-body-pi_charts\"]'); const src = pre ? pre.textContent || '' : ''; return Boolean(r && text.includes('Malformed chart fallback:') && text.includes('srcset=\"https://static.diffotter.example/review/charts/risk-9-dark.svg\"') && text.includes('Unsafe inline chart fallback:') && text.includes('https://evil.test/logo.svg') && (src.match(/<picture>/g) || []).length === 4 && src.includes('https://static.diffotter.example/review/charts/risk-5-light.svg') && src.includes('<!-- diffotter:run=run_fixture_charts')); })()" \
  "true"
$AB open "${BASE}/?fixture=charts&theme=dark" >/dev/null
$AB wait '[data-testid="publish-preview-sheet"]' >/dev/null
$AB wait --fn "Array.from(document.images).every((img) => img.complete)" >/dev/null
assert_eval "charts render two panel charts as dark variants in dark theme" \
  "(() => { const blocks = Array.from(document.querySelectorAll('[data-testid=\"preview-review-chart\"]')); const visible = blocks.map((b) => Array.from(b.querySelectorAll('img')).filter((img) => img.getBoundingClientRect().width > 0).map((img) => img.getAttribute('src'))); return Boolean(blocks.length === 2 && visible.length === 2 && visible.every((v) => v.length === 1) && visible[0][0] === '/brand/charts/risk-5-dark.svg' && visible[1][0] === '/brand/charts/coverage-6-dark.svg'); })()" \
  "true"
assert_eval "charts dark theme keeps local images visible without remote sources" \
  "(() => { const r = document.querySelector('[data-testid=\"publish-intent-rendered-pi_charts\"]'); const imgs = r ? Array.from(r.querySelectorAll('img')) : []; return Boolean(r && imgs.length >= 19 && imgs.every((img) => !/^https?:/.test(img.getAttribute('src') || ''))); })()" \
  "true"

echo "publish_preview_fixture: PASS"
