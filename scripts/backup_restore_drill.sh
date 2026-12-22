#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ADMIN_DSN="${DIFFOTTER_TEST_DSN:-host=127.0.0.1 port=5434 user=diffotter password=diffotter dbname=diffotter sslmode=disable}"
BIN="$ROOT/bin/diffotter"

if [[ ! -x "$BIN" ]]; then
  echo "FAIL: $BIN missing; run just build first" >&2
  exit 1
fi

STAMP="$(date +%s)_$$"
SRC_DB="diffotter_drill_src_${STAMP}"
DST_DB="diffotter_drill_dst_${STAMP}"
DUMP_FILE="$(mktemp)"

with_db() {
  python3 - "$1" "$2" <<'PY'
import sys, urllib.parse
dsn, db = sys.argv[1], sys.argv[2]
if dsn.startswith(("postgres://", "postgresql://")):
    u = urllib.parse.urlparse(dsn)
    print(urllib.parse.urlunparse(u._replace(path="/" + db)))
else:
    parts = [p for p in dsn.split() if not p.startswith("dbname=")]
    parts.append("dbname=" + db)
    print(" ".join(parts))
PY
}

SRC_DSN="$(with_db "$ADMIN_DSN" "$SRC_DB")"
DST_DSN="$(with_db "$ADMIN_DSN" "$DST_DB")"

cleanup() {
  rm -f "$DUMP_FILE"
  psql -X -q -v ON_ERROR_STOP=0 "$ADMIN_DSN" -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname IN ('$SRC_DB','$DST_DB');" >/dev/null 2>&1 || true
  psql -X -q -v ON_ERROR_STOP=0 "$ADMIN_DSN" -c "DROP DATABASE IF EXISTS $SRC_DB;" >/dev/null 2>&1 || true
  psql -X -q -v ON_ERROR_STOP=0 "$ADMIN_DSN" -c "DROP DATABASE IF EXISTS $DST_DB;" >/dev/null 2>&1 || true
}
trap cleanup EXIT

psql -X -q -v ON_ERROR_STOP=1 "$ADMIN_DSN" -c "CREATE DATABASE $SRC_DB;"
psql -X -q -v ON_ERROR_STOP=1 "$ADMIN_DSN" -c "CREATE DATABASE $DST_DB;"

# Apply embedded migrations to source DB.
"$BIN" migrate --dsn "$SRC_DSN" >/dev/null

# Seed representative records across tables.
psql -X -q -v ON_ERROR_STOP=1 "$SRC_DSN" <<'SQL'
INSERT INTO workspaces (id, name) VALUES ('w_drill', 'drill-ws');
INSERT INTO installations (id, account_login, account_type, repository_selection, permissions, access_state)
VALUES (1, 'drill-org', 'Organization', 'selected', '{"metadata":"read","contents":"read","pull_requests":"read"}'::jsonb, 'active');
INSERT INTO repositories (id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state)
VALUES ('r_drill', 'w_drill', 1, '777', 'drill-org', 'api', 'drill-org/api', 'selected', 'active');
INSERT INTO snapshots (id, repository_id, pull_request_number, pr_title, pr_author, base_ref, head_ref, mode, base, head, patch_digest, complete)
VALUES ('s_drill', 'r_drill', 1, 'Drill PR', 'alice', 'main', 'feat/drill', 'base', repeat('1', 40), repeat('2', 40), 'sha256:drill', true);
INSERT INTO runs (id, snapshot_id, policy_revision, policy_source, state, verdict)
VALUES ('run_drill', 's_drill', 'local-review-v1', 'built-in', 'completed', 'needs_attention');
INSERT INTO findings (id, run_id, severity, category, message, evidence, disposition, version)
VALUES ('f_drill', 'run_drill', 'warning', 'security', 'drill finding', '[{"path":"a.go","side":"new","startLine":1,"endLine":1}]'::jsonb, 'accepted', 2);
INSERT INTO finding_audits (id, finding_id, actor, previous_disposition, new_disposition, note)
VALUES ('fa_drill', 'f_drill', 'alice', 'open', 'accepted', 'confirmed');
INSERT INTO learned_rules (id, workspace_id, repository_id, category, path_pattern, reason, status, proposed_by)
VALUES ('lr_drill', 'w_drill', 'r_drill', 'debug-leftover', '*.ts', 'drill rule', 'approved', 'alice');
SQL

# Dump and restore into second disposable database.
pg_dump --no-owner --no-privileges "$SRC_DSN" > "$DUMP_FILE"
psql -X -q -v ON_ERROR_STOP=1 "$DST_DSN" -f "$DUMP_FILE" >/dev/null

count_query="SELECT table_name || ':' || (xpath('/row/cnt/text()', query_to_xml(format('SELECT count(*) AS cnt FROM %I.%I', table_schema, table_name), false, true, '')))[1]::text::int AS row_stat FROM information_schema.tables WHERE table_schema='public' AND table_type='BASE TABLE' ORDER BY table_name;"
SRC_COUNTS="$(psql -X -t -A -v ON_ERROR_STOP=1 "$SRC_DSN" -c "$count_query")"
DST_COUNTS="$(psql -X -t -A -v ON_ERROR_STOP=1 "$DST_DSN" -c "$count_query")"

if [[ "$SRC_COUNTS" != "$DST_COUNTS" ]]; then
  echo "FAIL: restored row counts mismatch" >&2
  diff <(echo "$SRC_COUNTS") <(echo "$DST_COUNTS") >&2 || true
  exit 1
fi

echo "backup_restore_drill: PASS ($(echo "$SRC_COUNTS" | wc -l) tables verified)"
echo "$SRC_COUNTS"
