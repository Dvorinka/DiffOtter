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
INSERT INTO workspaces (id, name, retention_days) VALUES ('w_drill', 'drill-ws', 14);
INSERT INTO installations (id, account_login, account_type, repository_selection, permissions, access_state)
VALUES (1, 'drill-org', 'Organization', 'selected', '{"metadata":"read","contents":"read","pull_requests":"read"}'::jsonb, 'active');
INSERT INTO repositories (id, workspace_id, installation_id, provider_repository_id, owner, name, full_name, repository_selection, access_state)
VALUES ('r_drill', 'w_drill', 1, '777', 'drill-org', 'api', 'drill-org/api', 'selected', 'active');
INSERT INTO snapshots (id, repository_id, pull_request_number, pr_title, pr_author, base_ref, head_ref, mode, base, head, patch_digest, complete)
VALUES ('s_drill', 'r_drill', 1, 'Drill PR', 'alice', 'main', 'feat/drill', 'base', repeat('1', 40), repeat('2', 40), 'sha256:drill', true);
INSERT INTO runs (id, snapshot_id, policy_revision, policy_source, state, verdict, merge_risk, premerge_checks, support_summary)
VALUES ('run_drill', 's_drill', 'local-review-v1', 'built-in', 'completed', 'needs_attention', '{"level":3,"levelName":"Moderate","score":4,"reasons":["drill reason"]}'::jsonb, '[{"id":"tests_updated","title":"Tests updated","kind":"tests_updated","mode":"warning","status":"pass","detail":"drill check"}]'::jsonb, '{"provider":"jev","model":"typesafe/jev-1.14","status":"completed","checkedCount":1,"verifiedCount":1,"actionableCount":1,"likelyFalsePositiveCount":0,"needsContextCount":0,"abstainedCount":0,"skippedCount":0,"unavailableCount":0,"usageKnown":true,"costKnown":true,"costUsd":0.001,"advisoryOnly":true}'::jsonb);
INSERT INTO findings (id, run_id, severity, category, message, evidence, disposition, version, support)
VALUES ('f_drill', 'run_drill', 'warning', 'security', 'drill finding', '[{"path":"a.go","side":"new","startLine":1,"endLine":1}]'::jsonb, 'accepted', 2, '{"provider":"jev","model":"typesafe/jev-1.14","status":"verified","assessment":"actionable","confidence":0.91,"probability":0.91,"advisory":true}'::jsonb);
INSERT INTO finding_audits (id, finding_id, actor, previous_disposition, new_disposition, note)
VALUES ('fa_drill', 'f_drill', 'alice', 'open', 'accepted', 'confirmed');
INSERT INTO learned_rules (id, workspace_id, repository_id, category, path_pattern, reason, status, proposed_by)
VALUES ('lr_drill', 'w_drill', 'r_drill', 'debug-leftover', '*.ts', 'drill rule', 'approved', 'alice');
INSERT INTO principals (id, name, token_hash) VALUES ('p_drill', 'alice', 'sha256:drill-principal');
INSERT INTO memberships (id, principal_id, workspace_id, capability) VALUES ('m_drill', 'p_drill', 'w_drill', 'review');
INSERT INTO audit_events (id, workspace_id, principal_id, principal_name, action, target_type, target_id, outcome, detail)
VALUES ('ae_drill', 'w_drill', 'p_drill', 'alice', 'retention.export', 'repository', 'r_drill', 'success', '{"format":"json"}'::jsonb);
INSERT INTO command_replies (id, forge, repository_id, pull_number, comment_id, head_sha, command, finding_id, outcome, state, reply_body, idempotency_key, last_error, created_at, updated_at)
VALUES ('cr_drill', 'github', 'r_drill', 1, 55, repeat('2', 40), 'explain', 'f_drill', 'answered', 'previewed', 'DiffOtter explain drill reply', 'github:cmd:55:drill:explain:f_drill', 'skipped: global publishing opt-in is disabled', now(), now());
INSERT INTO premerge_check_ignores (run_id, check_id, actor, reason)
VALUES ('run_drill', 'tests_updated', 'alice', 'drill ignore reason');
INSERT INTO webhook_outbox (id, destination_id, destination_url, event_type, payload, payload_sha256, dedupe_key, state, attempts, last_error, created_at)
VALUES ('ob_drill', 'drill-dst', 'https://127.0.0.1:9999/hook', 'review_summary', '{"schemaVersion":1}'::jsonb, 'sha256:drill', 'run:run_drill:dst:drill-dst:event:review_summary', 'pending', 0, '', now());
INSERT INTO policy_overrides (workspace_id, repository_id, policy, updated_by, actor_id)
VALUES ('w_drill', NULL, '{"schemaVersion":1,"profile":"chill"}'::jsonb, 'alice', 'p_drill');
INSERT INTO policy_overrides (workspace_id, repository_id, policy, updated_by)
VALUES ('w_drill', 'r_drill', '{"schemaVersion":1,"failOn":"error"}'::jsonb, 'alice');
INSERT INTO publish_intents (id, run_id, snapshot_id, head_sha, mode, state, summary_body, inline_count, actor, idempotency_key, attempts, created_at, updated_at)
VALUES ('pi_fix_drill', 'run_drill', 's_drill', repeat('2', 40), 'fix_pr', 'published', 'diffotter fix PR drill', 1, 'worker', 'run_drill:head:fix_pr', 1, now(), now());
INSERT INTO queue_saved_views (id, workspace_id, name, filters, created_by, actor_id)
VALUES ('qv_drill', 'w_drill', 'drill-view', '{"state":"attention","minRiskLevel":3}'::jsonb, 'alice', 'p_drill');
INSERT INTO review_looks (id, workspace_id, name, appearance, created_by, actor_id)
VALUES ('look_drill', 'w_drill', 'drill-look', '{"look":"charts","labels":true}'::jsonb, 'alice', 'p_drill');
INSERT INTO providers (id, workspace_id, name, protocol, base_url, enabled, position)
VALUES ('prov_drill', 'w_drill', 'drill-openai', 'openai_chat', 'https://api.example.com/v1/chat/completions', true, 0);
INSERT INTO provider_models (provider_id, model_id, display_name, input_price_per_1m, output_price_per_1m, price_source)
VALUES ('prov_drill', 'model-drill', 'Drill Model', 0.5, 1.5, 'manual');
INSERT INTO provider_routing (id, workspace_id, step, provider_ids)
VALUES ('prr_drill', 'w_drill', 'default', '["prov_drill"]'::jsonb);
INSERT INTO provider_calls (id, workspace_id, repository_id, snapshot_id, run_id, step, attempt, provider_id, provider_name, protocol, model, input_tokens, output_tokens, outcome, cost_usd, cost_known, cost_source)
VALUES ('pcall_drill', 'w_drill', 'r_drill', 's_drill', 'run_drill', 'first_read', 1, 'prov_drill', 'drill-openai', 'openai_chat', 'model-drill', 100, 20, 'ok', 0.00008, true, 'price_list');
INSERT INTO budgets (id, workspace_id, monthly_limit_usd, warn_percent, exceeded_action, enabled)
VALUES ('bud_drill', 'w_drill', 25.0, 80, 'free_or_local', true);
INSERT INTO budget_reservations (id, budget_id, run_id, reserved_usd, settled_usd, state, expires_at)
VALUES ('bres_drill', 'bud_drill', 'run_drill', 0.01, 0.00008, 'settled', now() + interval '15 minutes');
INSERT INTO custom_rules (id, workspace_id, repository_id, rule_key, title, category, severity, instruction, mode, source, enabled)
VALUES ('crule_drill', 'w_drill', 'r_drill', 'custom.drill', 'Drill custom rule', 'security', 'warning', 'Check drill invariant.', 'active', 'custom', true);
INSERT INTO rule_stats (workspace_id, rule_key, total_findings, fixed_count, dismissed_count, merged_open_count, suggested_pause)
VALUES ('w_drill', 'custom.drill', 5, 3, 1, 1, false);
INSERT INTO runtime_settings (key, value, secret, updated_by)
VALUES ('logProbes', 'false', false, 'drill');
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

MIGRATIONS="$(psql -X -t -A -v ON_ERROR_STOP=1 "$DST_DSN" -c 'SELECT count(*) FROM diffotter_schema_migrations;')"
EXPECTED_MIGRATIONS="$(ls -1 internal/store/migrations/[0-9]*.sql | wc -l | tr -d ' ')"
if [[ "$MIGRATIONS" != "$EXPECTED_MIGRATIONS" ]]; then
  echo "FAIL: migration ledger has $MIGRATIONS rows, want $EXPECTED_MIGRATIONS" >&2
  exit 1
fi
FIX_MODE="$(psql -X -t -A -v ON_ERROR_STOP=1 "$DST_DSN" -c "SELECT mode FROM publish_intents WHERE id='pi_fix_drill';")"
if [[ "$FIX_MODE" != "fix_pr" ]]; then
  echo "FAIL: restored fix_pr publish intent mode is '$FIX_MODE', want fix_pr" >&2
  exit 1
fi
RETENTION="$(psql -X -t -A -v ON_ERROR_STOP=1 "$DST_DSN" -c "SELECT retention_days FROM workspaces WHERE id='w_drill';")"
if [[ "$RETENTION" != "14" ]]; then
  echo "FAIL: restored workspace retention_days is '$RETENTION', want 14" >&2
  exit 1
fi
SUPPORT_JSON="$(psql -X -t -A -v ON_ERROR_STOP=1 "$DST_DSN" -c "SELECT support->>'assessment' FROM findings WHERE id='f_drill';")"
if [[ "$SUPPORT_JSON" != "actionable" ]]; then
  echo "FAIL: restored finding support assessment is '$SUPPORT_JSON', want actionable" >&2
  exit 1
fi
SUMMARY_JSON="$(psql -X -t -A -v ON_ERROR_STOP=1 "$DST_DSN" -c "SELECT support_summary->>'status' FROM runs WHERE id='run_drill';")"
if [[ "$SUMMARY_JSON" != "completed" ]]; then
  echo "FAIL: restored run support_summary status is '$SUMMARY_JSON', want completed" >&2
  exit 1
fi

echo "backup_restore_drill: PASS ($(echo "$SRC_COUNTS" | wc -l) tables verified, $MIGRATIONS migrations)"
echo "$SRC_COUNTS"
