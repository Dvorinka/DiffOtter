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
