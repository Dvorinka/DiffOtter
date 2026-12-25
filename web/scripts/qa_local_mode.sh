#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
export TMPDIR="${TMPDIR:-$HOME/.cache/gotmp}"
mkdir -p "$TMPDIR"
OUT_DIR="$ROOT/.cache/visual-qa"
mkdir -p "$OUT_DIR"
rm -f "$OUT_DIR"/local-mode-*.png

PORT="${DIFFOTTER_LOCAL_QA_PORT:-18896}"
BASE_URL="http://127.0.0.1:${PORT}"
AB="agent-browser --session diffotter-local-qa"
TMP_REPO="$(mktemp -d)"
STATE_DIR="$(mktemp -d)"
STATE_FILE="$STATE_DIR/state.json"
SRV_PID=""

cleanup() {
  if [[ -n "$SRV_PID" ]]; then
    kill "$SRV_PID" 2>/dev/null || true
  fi
  $AB close 2>/dev/null || true
  rm -rf "$TMP_REPO" "$STATE_DIR"
}
trap cleanup EXIT

(
  cd "$TMP_REPO"
  git init -q
  git branch -m main 2>/dev/null || true
  git config user.email "qa@example.com"
  git config user.name "QA Bot"
  cat > app.go <<'EOF'
package main

import (
	"database/sql"
	"net/http"
)

func fetch(db *sql.DB, id string) (*sql.Rows, error) {
	return db.Query("SELECT id FROM items WHERE id = $1", id)
}

func main() {
	_ = &http.Client{}
}
EOF
  git add app.go
  git commit -q -m "initial baseline"

  "$ROOT/bin/diffotter" init >/dev/null
  "$ROOT/bin/diffotter" config validate >/dev/null

  # Introduce a real staged Go AST issue
  cat > handler.go <<'EOF'
package main

import (
	"database/sql"
	"net/http"
	"os"
)

func handler(db *sql.DB, ids []string, email string) error {
	rows, err := db.Query("SELECT id FROM users WHERE email = '" + email + "'")
	if err != nil {
		return err
	}
	for _, id := range ids {
		f, _ := os.Open(id)
		defer f.Close()
	}
	_ = &http.Client{}
	_ = rows
	return nil
}
EOF
  git add handler.go

  # Introduce a real unstaged change
  printf '\n// unstaged local edit\n' >> app.go
)

(
  cd "$TMP_REPO"
  # exec, so cleanup kills the server itself and not just this subshell
  exec "$ROOT/bin/diffotter" ui --local --state-file "$STATE_FILE" --listen "127.0.0.1:${PORT}" > "$ROOT/.cache/qa-local-server.log" 2>&1
) &
SRV_PID=$!

for _ in $(seq 1 40); do
  if curl -sf "${BASE_URL}/v1/health" >/dev/null; then
    break
  fi
  sleep 0.15
done
curl -sf "${BASE_URL}/v1/meta" | grep '"mode":"local"' >/dev/null
curl -sf "${BASE_URL}/v1/meta" | grep '"localStatePersisted":true' >/dev/null

ensure_axe() {
  local loaded
  loaded="$($AB eval "typeof axe !== 'undefined'")"
  if [[ "$loaded" != "true" ]]; then
    cat "$ROOT/web/node_modules/axe-core/axe.min.js" | $AB eval --stdin >/dev/null
  fi
}

check_axe_local() {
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
  return bad.length === 0 ? "AXE_OK" : JSON.stringify(bad.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length, help: v.help, targets: v.nodes.map((n) => n.target) })));
})()
JS
)"
  echo "axe[$label]: $out"
  if [[ "$out" != *"AXE_OK"* ]]; then
    echo "FAIL: serious/critical axe violations on $label" >&2
    exit 1
  fi
}

check_no_overflow_local() {
  local label="$1"
  local out
  out="$($AB eval "(() => { const s = document.documentElement.scrollWidth, w = window.innerWidth; if (s > w + 1) throw new Error('OVERFLOW ${label}: ' + s + '>' + w); return 'OK ' + s + '/' + w; })()")"
  echo "overflow[$label]: $out"
  if [[ "$out" != *"OK "* ]]; then
    echo "FAIL: overflow check failed for $label" >&2
    exit 1
  fi
}

ensure_theme_local() {
  local want="$1" is_dark
  is_dark="$($AB eval "document.documentElement.classList.contains('dark')")"
  if [[ "$want" == "dark" && "$is_dark" != "true" ]]; then
    $AB click '[data-testid="theme-toggle"]' >/dev/null
    $AB wait 250 >/dev/null
  elif [[ "$want" == "light" && "$is_dark" != "false" ]]; then
    $AB click '[data-testid="theme-toggle"]' >/dev/null
    $AB wait 250 >/dev/null
  fi
}

$AB set viewport 1440 900 >/dev/null
$AB open "$BASE_URL" >/dev/null
$AB wait --load networkidle >/dev/null
$AB wait '[data-testid="inbox-page"]' >/dev/null
$AB wait '[data-testid="local-scope-staged"]' >/dev/null

# Ensure light theme
IS_DARK="$($AB eval "document.documentElement.classList.contains('dark')")"
if [[ "$IS_DARK" == "true" ]]; then
  $AB click '[data-testid="theme-toggle"]' >/dev/null
  $AB wait 250 >/dev/null
fi

# Switch to Staged scope directly from the segmented control in header
$AB click '[data-testid="local-scope-staged"]' >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait 400 >/dev/null
STAGED_FINDINGS="$($AB eval "document.querySelectorAll('[data-testid^=\"finding-card-\"]').length")"
echo "local_staged_findings: $STAGED_FINDINGS"
$AB wait '[data-testid="local-state-saved"]' >/dev/null
STATE_BADGE="$($AB eval "document.querySelector('[data-testid=\"local-state-saved\"]')?.textContent?.trim() || ''")"
echo "local_state_saved_badge: $STATE_BADGE"
if [[ "$STATE_BADGE" != *"Local state saved"* ]]; then
  echo "FAIL: expected Local state saved badge in --state-file local mode" >&2
  exit 1
fi
if [[ "${STAGED_FINDINGS:-0}" -lt 2 ]]; then
  echo "FAIL: expected >= 2 staged Go AST findings in local mode, got $STAGED_FINDINGS" >&2
  exit 1
fi

OUT_L="$($AB eval "(() => { const s = document.documentElement.scrollWidth, w = window.innerWidth; if (s > w + 1) throw new Error('OVERFLOW local-light: ' + s + '>' + w); return 'OK ' + s + '/' + w; })()")"
echo "overflow[local-mode-desk-light]: $OUT_L"
$AB screenshot --full "$OUT_DIR/local-mode-desk-light.png"

$AB click '[data-testid="theme-toggle"]' >/dev/null
$AB wait 300 >/dev/null
OUT_D="$($AB eval "(() => { const s = document.documentElement.scrollWidth, w = window.innerWidth; if (s > w + 1) throw new Error('OVERFLOW local-dark: ' + s + '>' + w); return 'OK ' + s + '/' + w; })()")"
echo "overflow[local-mode-desk-dark]: $OUT_D"
$AB screenshot --full "$OUT_DIR/local-mode-desk-dark.png"

# --- R11-06: Open in editor links (local mode only) ---
# agent-browser eval JSON-quotes string results; strip the surrounding quotes.
ab_eval_str() {
  $AB eval "$1" | sed -e 's/^"//' -e 's/"$//'
}

EXPECTED_ROOT="$(cd "$TMP_REPO" && git rev-parse --show-toplevel)"
META_JSON="$(curl -sf "${BASE_URL}/v1/meta")"
if ! echo "$META_JSON" | grep -qF "\"localRoot\":\"${EXPECTED_ROOT}\""; then
  echo "FAIL: local /v1/meta missing localRoot=$EXPECTED_ROOT: $META_JSON" >&2
  exit 1
fi
echo "local_meta_root: OK"

$AB wait '[data-testid="open-in-editor"]' >/dev/null
HREF_VSCODE="$(ab_eval_str "document.querySelector('[data-testid=\"open-in-editor\"]').getAttribute('href')")"
echo "editor_href_vscode: $HREF_VSCODE"
case "$HREF_VSCODE" in
  "vscode://file${EXPECTED_ROOT}/"*) : ;;
  *) echo "FAIL: unexpected VS Code editor href: $HREF_VSCODE" >&2; exit 1 ;;
esac
if ! [[ "$HREF_VSCODE" =~ :[0-9]+:1$ ]]; then
  echo "FAIL: editor href missing line:column suffix: $HREF_VSCODE" >&2
  exit 1
fi
$AB eval "(() => { const a = document.querySelector('[data-testid=\"open-in-editor\"]'); if (!a || a.tagName !== 'A') throw new Error('open-in-editor is not an anchor'); const r = a.getBoundingClientRect(); if (r.width < 24 || r.height < 24) throw new Error('touch target below 24px: ' + r.width + 'x' + r.height); if (!a.getAttribute('aria-label')) throw new Error('missing aria-label'); return 'OK'; })()" >/dev/null
echo "editor_link_a11y: OK"

# Editor preset preferences in the display popover.
$AB click '[data-testid="display-prefs-btn"]' >/dev/null
$AB wait '[data-testid="display-prefs-popover"]' >/dev/null

$AB click '[data-testid="prefs-editor-jetbrains"]' >/dev/null
$AB wait 250 >/dev/null
HREF_JB="$(ab_eval_str "document.querySelector('[data-testid=\"open-in-editor\"]').getAttribute('href')")"
echo "editor_href_jetbrains: $HREF_JB"
case "$HREF_JB" in
  "jetbrains://idea/open?file=${EXPECTED_ROOT}/"*"&line="*"&column=1") : ;;
  *) echo "FAIL: unexpected JetBrains editor href: $HREF_JB" >&2; exit 1 ;;
esac

$AB click '[data-testid="prefs-editor-custom"]' >/dev/null
$AB wait '[data-testid="prefs-editor-template-input"]' >/dev/null
$AB fill '[data-testid="prefs-editor-template-input"]' 'https://editor.example.com/open?file={path}&line={line}' >/dev/null
$AB wait 250 >/dev/null
HREF_CUSTOM="$(ab_eval_str "document.querySelector('[data-testid=\"open-in-editor\"]').getAttribute('href')")"
echo "editor_href_custom: $HREF_CUSTOM"
case "$HREF_CUSTOM" in
  "https://editor.example.com/open?file=${EXPECTED_ROOT}/"*"&line="*) : ;;
  *) echo "FAIL: unexpected custom editor href: $HREF_CUSTOM" >&2; exit 1 ;;
esac

# Unsafe schemes are rejected with a visible error and a safe fallback.
$AB fill '[data-testid="prefs-editor-template-input"]' 'javascript:alert(1)' >/dev/null
$AB wait '[data-testid="prefs-editor-template-error"]' >/dev/null
echo "editor_template_error_shown: OK"
HREF_UNSAFE="$(ab_eval_str "document.querySelector('[data-testid=\"open-in-editor\"]').getAttribute('href')")"
case "$HREF_UNSAFE" in
  "vscode://file${EXPECTED_ROOT}/"*) : ;;
  *) echo "FAIL: unsafe template did not fall back to VS Code: $HREF_UNSAFE" >&2; exit 1 ;;
esac
echo "editor_unsafe_template_fallback: OK"

$AB click '[data-testid="prefs-reset-btn"]' >/dev/null
$AB wait 250 >/dev/null
HREF_RESET="$(ab_eval_str "document.querySelector('[data-testid=\"open-in-editor\"]').getAttribute('href')")"
case "$HREF_RESET" in
  "vscode://file${EXPECTED_ROOT}/"*) : ;;
  *) echo "FAIL: reset did not restore VS Code links: $HREF_RESET" >&2; exit 1 ;;
esac
$AB press Escape >/dev/null
$AB wait 250 >/dev/null
if [[ "$($AB eval "Boolean(document.querySelector('[data-testid=\"display-prefs-popover\"]'))")" == "true" ]]; then
  echo "FAIL: display prefs popover did not close on Escape" >&2
  exit 1
fi
echo "editor_prefs_reset: OK"

# Helper-level checks: compile editorLinks.ts standalone and drive it in the
# page, covering traversal rejection and template validation directly.
ESBUILD_PKG="$(find "$ROOT/web/node_modules/.pnpm" -maxdepth 1 -type d -name 'esbuild@*' 2>/dev/null | head -n1)/node_modules/esbuild"
if [[ -d "$ESBUILD_PKG" ]]; then
  HELPER_JS="$OUT_DIR/editor-links-helper.js"
  node -e "
    const esbuild = require(process.argv[1]);
    esbuild.buildSync({
      entryPoints: [process.argv[2]],
      bundle: true,
      format: 'iife',
      globalName: 'EditorLinks',
      outfile: process.argv[3],
    });
  " "$ESBUILD_PKG" "$ROOT/web/src/lib/editorLinks.ts" "$HELPER_JS"
  printf '\n;window.EditorLinks = EditorLinks;\n' >> "$HELPER_JS"
  $AB eval --stdin < "$HELPER_JS" >/dev/null

  helper_check() {
    local label="$1" expr="$2" want="$3" got
    got="$(ab_eval_str "$expr")"
    if [[ "$got" != "$want" ]]; then
      echo "FAIL: helper $label: got '$got', want '$want'" >&2
      exit 1
    fi
    echo "helper[$label]: OK"
  }

  helper_check vscode_default \
    "String(window.EditorLinks.buildEditorUrl({preset:'vscode',customTemplate:''}, '/tmp/repo', 'src/app.go', 7, 3))" \
    'vscode://file/tmp/repo/src/app.go:7:3'
  helper_check jetbrains_default \
    "String(window.EditorLinks.buildEditorUrl({preset:'jetbrains',customTemplate:''}, '/tmp/repo', 'src/app.go', 7, 3))" \
    'jetbrains://idea/open?file=/tmp/repo/src/app.go&line=7&column=3'
  helper_check custom_relpath_encoded \
    "String(window.EditorLinks.buildEditorUrl({preset:'custom',customTemplate:'https://e.test/open?p={relPath}&l={line}'}, '/tmp/repo', 'src/a b.go', 4, 1))" \
    'https://e.test/open?p=src/a%20b.go&l=4'
  helper_check unsafe_scheme_fallback \
    "String(window.EditorLinks.buildEditorUrl({preset:'custom',customTemplate:'javascript:alert(1)'}, '/tmp/repo', 'src/app.go', 1, 1))" \
    'vscode://file/tmp/repo/src/app.go:1:1'
  helper_check reject_parent_traversal \
    "String(window.EditorLinks.buildEditorUrl({preset:'vscode',customTemplate:''}, '/tmp/repo', '../etc/passwd', 1, 1))" \
    'null'
  helper_check reject_absolute_path \
    "String(window.EditorLinks.buildEditorUrl({preset:'vscode',customTemplate:''}, '/tmp/repo', '/etc/passwd', 1, 1))" \
    'null'
  helper_check reject_drive_path \
    "String(window.EditorLinks.buildEditorUrl({preset:'vscode',customTemplate:''}, '/tmp/repo', 'C:/windows/win.ini', 1, 1))" \
    'null'
  helper_check reject_mid_traversal \
    "String(window.EditorLinks.buildEditorUrl({preset:'vscode',customTemplate:''}, '/tmp/repo', 'a/../../b', 1, 1))" \
    'null'
  helper_check reject_nul_byte \
    "String(window.EditorLinks.buildEditorUrl({preset:'vscode',customTemplate:''}, '/tmp/repo', 'a\u0000b.go', 1, 1))" \
    'null'
  helper_check reject_backslash \
    "String(window.EditorLinks.buildEditorUrl({preset:'vscode',customTemplate:''}, '/tmp/repo', 'a\\\\b.go', 1, 1))" \
    'null'
  helper_check reject_empty_path \
    "String(window.EditorLinks.buildEditorUrl({preset:'vscode',customTemplate:''}, '/tmp/repo', '', 1, 1))" \
    'null'
  helper_check reject_escaping_root \
    "String(window.EditorLinks.buildEditorUrl({preset:'vscode',customTemplate:''}, '/tmp/../etc', 'a.go', 1, 1))" \
    'null'
  helper_check template_unknown_placeholder \
    "String(window.EditorLinks.validateEditorTemplate('vscode://file{file}').ok)" \
    'false'
  helper_check template_ok \
    "String(window.EditorLinks.validateEditorTemplate('vscode://file{path}:{line}:{column}').ok)" \
    'true'
  helper_check template_bad_scheme \
    "String(window.EditorLinks.validateEditorTemplate('file:///etc/passwd').ok)" \
    'false'
else
  echo "WARN: esbuild not found; skipping editor helper checks" >&2
fi

# --- R40-02/R40-04: --state-file persistence across restart through the live UI ---
$AB click '[data-testid="file-reviewed-handler.go"]' >/dev/null
$AB wait --fn "document.querySelector('[data-testid=\"file-reviewed-handler.go\"]')?.checked === true" >/dev/null
if [[ ! -f "$STATE_FILE" ]]; then
  echo "FAIL: --state-file was not written after marking a file reviewed" >&2
  exit 1
fi
STATE_MODE="$(stat -c '%a' "$STATE_FILE")"
if [[ "$STATE_MODE" != "600" ]]; then
  echo "FAIL: state file mode = $STATE_MODE, want 600" >&2
  exit 1
fi

# Restart the local server against the same state file and verify persisted review state.
kill "$SRV_PID" 2>/dev/null || true
wait "$SRV_PID" 2>/dev/null || true
SRV_PID=""
(
  cd "$TMP_REPO"
  exec "$ROOT/bin/diffotter" ui --local --staged --state-file "$STATE_FILE" --listen "127.0.0.1:${PORT}" > "$ROOT/.cache/qa-local-server.log" 2>&1
) &
SRV_PID=$!
for _ in $(seq 1 60); do
  if curl -sf "${BASE_URL}/v1/health" >/dev/null; then break; fi
  sleep 0.15
done
curl -sf "${BASE_URL}/v1/meta" | grep '"localStatePersisted":true' >/dev/null
LOCAL_FULL="$(curl -sf "${BASE_URL}/v1/repos?workspace=local" | python3 -c 'import json,sys; print(json.load(sys.stdin)["repositories"][0]["fullName"])')"
RESTART_SNAP="$(curl -sf "${BASE_URL}/v1/repos/${LOCAL_FULL}/pulls?workspace=local" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["revisions"][0]["snapshotId"])')"
$AB open "${BASE_URL}/#/desk/${RESTART_SNAP}" >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait '[data-testid="local-state-saved"]' >/dev/null
$AB wait --fn "document.querySelector('[data-testid=\"file-reviewed-handler.go\"]')?.checked === true" >/dev/null
echo "local_state_file_restart_persistence: OK"

# --- R40-06: clean-tree Staged/Base switcher in local mode ---
(cd "$TMP_REPO" && git add -A && git commit -q -m "clean baseline")
$AB click '[data-testid="local-scope-working_tree"]' >/dev/null
$AB wait '[data-testid="local-clean-switcher"]' >/dev/null
$AB wait '[data-testid="local-clean-switch-staged"]' >/dev/null
$AB wait '[data-testid="local-clean-switch-base"]' >/dev/null
echo "local_clean_tree_switcher: OK"
# Axe clean-tree switcher across 1440/390/320 light and dark.
for theme in light dark; do
  $AB set viewport 1440 900 >/dev/null
  ensure_theme_local "$theme"
  for geom in "1440 900" "390 844" "320 640"; do
    w="${geom%% *}"; h="${geom##* }"
    $AB set viewport "$w" "$h" >/dev/null
    $AB wait 180 >/dev/null
    check_no_overflow_local "local-clean-${theme}-${w}"
    check_axe_local "local-clean-${theme}-${w}"
  done
done
$AB set viewport 1440 900 >/dev/null
ensure_theme_local light
$AB click '[data-testid="local-clean-switch-staged"]' >/dev/null
$AB wait --fn "document.querySelector('[data-testid=\"local-scope-staged\"]')?.getAttribute('aria-pressed') === 'true'" >/dev/null
$AB wait --fn "document.body.innerText.includes('Nothing staged yet')" >/dev/null
$AB wait '[data-testid="local-clean-switch-working"]' >/dev/null
echo "local_clean_tree_switch_staged: OK"
$AB click '[data-testid="local-clean-switch-working"]' >/dev/null
$AB wait --fn "document.querySelector('[data-testid=\"local-scope-working_tree\"]')?.getAttribute('aria-pressed') === 'true'" >/dev/null
$AB wait --fn "document.body.innerText.includes('Clean working tree')" >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait '[data-testid="local-auto-refresh-toggle"]' >/dev/null
# R40-04/R40-07: opt-in local auto-refresh detects checkout changes and emits a calm refresh.
$AB click '[data-testid="local-auto-refresh-toggle"]' >/dev/null
$AB wait --fn "document.querySelector('[data-testid=\"local-auto-refresh-toggle\"]')?.getAttribute('aria-pressed') === 'true'" >/dev/null
$AB open "${BASE_URL}/#/inbox" >/dev/null
$AB wait '[data-testid="inbox-page"]' >/dev/null
$AB wait '[data-testid="local-auto-refresh-toggle"]' >/dev/null
$AB wait --fn "document.querySelectorAll('[data-testid^=\"revision-row-\"]').length > 0" >/dev/null
sleep 2
REV_BEFORE="$($AB eval "document.querySelectorAll('[data-testid^=\"revision-row-\"]').length")"
SNAPS_BEFORE="$(curl -sf "${BASE_URL}/v1/repos/${LOCAL_FULL}/pulls?workspace=local" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["count"])')"
printf '\n// auto-refresh probe edit\n' >> "$TMP_REPO/app.go"
AUTO_REFRESHED=0
for _ in $(seq 1 40); do
  SNAPS_NOW="$(curl -sf "${BASE_URL}/v1/repos/${LOCAL_FULL}/pulls?workspace=local" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["count"])' 2>/dev/null || echo "$SNAPS_BEFORE")"
  if [[ "${SNAPS_NOW:-0}" -gt "${SNAPS_BEFORE:-0}" ]]; then
    AUTO_REFRESHED=1
    break
  fi
  sleep 0.25
done
if [[ "$AUTO_REFRESHED" != "1" ]]; then
  echo "FAIL: local checkout watcher did not recapture after checkout change" >&2
  exit 1
fi
$AB wait --fn "document.querySelectorAll('[data-testid^=\"revision-row-\"]').length > ${REV_BEFORE:-0}" >/dev/null || true
REV_AFTER="$($AB eval "document.querySelectorAll('[data-testid^=\"revision-row-\"]').length")"
echo "local_auto_refresh_revisions: $REV_BEFORE -> $REV_AFTER"
if [[ "${REV_AFTER:-0}" -le "${REV_BEFORE:-0}" ]]; then
  echo "FAIL: local auto-refresh did not update the inbox without a manual capture" >&2
  exit 1
fi
$AB click '[data-testid="local-auto-refresh-toggle"]' >/dev/null
$AB wait --fn "document.querySelector('[data-testid=\"local-auto-refresh-toggle\"]')?.getAttribute('aria-pressed') === 'false'" >/dev/null
echo "local_auto_refresh: OK"

# Axe the local desk with state badge and auto-refresh controls at 1440/390/320 light/dark.
$AB open "${BASE_URL}/#/desk/${RESTART_SNAP}" >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
for theme in light dark; do
  $AB set viewport 1440 900 >/dev/null
  ensure_theme_local "$theme"
  for geom in "1440 900" "390 844" "320 640"; do
    w="${geom%% *}"; h="${geom##* }"
    $AB set viewport "$w" "$h" >/dev/null
    $AB wait 180 >/dev/null
    check_no_overflow_local "local-desk-r40-${theme}-${w}"
    check_axe_local "local-desk-r40-${theme}-${w}"
  done
done
$AB set viewport 1440 900 >/dev/null
ensure_theme_local light

# Manual re-capture smoke still works after the auto-refresh toggle is off.
printf '\nfunc badTLS() { /* InsecureSkipVerify: true */ }\n' >> "$TMP_REPO/app.go"
$AB click '[data-testid="local-scope-working_tree"]' >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait 350 >/dev/null
$AB click '[data-testid="local-recapture-btn"]' >/dev/null
$AB wait '[data-testid="review-desk"]' >/dev/null
$AB wait 350 >/dev/null
echo "local_recapture: OK"

echo "=== LOCAL CONSOLE ERRORS ==="
$AB errors
echo "=== LOCAL SCREENSHOTS ==="
ls -lh "$OUT_DIR"/local-mode-*.png
