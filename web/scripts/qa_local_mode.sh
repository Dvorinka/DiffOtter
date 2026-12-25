#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT_DIR="$ROOT/.cache/visual-qa"
mkdir -p "$OUT_DIR"
rm -f "$OUT_DIR"/local-mode-*.png

PORT="${DIFFOTTER_LOCAL_QA_PORT:-18896}"
BASE_URL="http://127.0.0.1:${PORT}"
AB="agent-browser --session diffotter-local-qa"
TMP_REPO="$(mktemp -d)"
SRV_PID=""

cleanup() {
  if [[ -n "$SRV_PID" ]]; then
    kill "$SRV_PID" 2>/dev/null || true
  fi
  $AB close 2>/dev/null || true
  rm -rf "$TMP_REPO"
}
trap cleanup EXIT

(
  cd "$TMP_REPO"
  git init -q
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
  exec "$ROOT/bin/diffotter" ui --local --listen "127.0.0.1:${PORT}" > "$ROOT/.cache/qa-local-server.log" 2>&1
) &
SRV_PID=$!

for _ in $(seq 1 40); do
  if curl -sf "${BASE_URL}/v1/health" >/dev/null; then
    break
  fi
  sleep 0.15
done
curl -sf "${BASE_URL}/v1/meta" | grep '"mode":"local"' >/dev/null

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

# Edit working tree file on disk, switch to working_tree and click Re-capture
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
