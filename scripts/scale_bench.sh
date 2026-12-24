#!/usr/bin/env bash
# R20-05 scale benchmark: seeds 1,000 synthetic deliveries into a disposable
# PostgreSQL database and runs 1, 2 and 4 diffotter worker processes
# concurrently against the same queue. Captures throughput, per-delivery
# p50/p95 latency, database load (pg_stat_database deltas, connections,
# locks, deadlocks) and worker RSS memory. Outputs machine-readable JSON
# plus a summary table.
#
# Usage:
#   bash scripts/scale_bench.sh [--count N] [--workers "1 2 4"] [--keep]
#   DIFFOTTER_BENCH_DSN="host=... port=... user=... dbname=..." \
#     bash scripts/scale_bench.sh
#
# Environment:
#   DIFFOTTER_BENCH_DSN  Use an existing Postgres instead of starting a
#                        disposable PostgreSQL 18 instance. The script
#                        creates and drops per-run databases on that server.
#   DIFFOTTER_BENCH_PG_BIN  PostgreSQL binary directory (default: newest
#                        under /usr/lib/postgresql/*/bin).
#
# The benchmark is deterministic and offline: synthetic pull_request
# deliveries are processed in shadow mode (no forge API, no model provider),
# each producing an incomplete snapshot and a pending run.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

COUNT=1000
WORKERS="1 2 4"
KEEP=0
OUTPUT_DIR=""

while [[ $# -gt 0 ]]; do
    case "$1" in
        --count) COUNT="$2"; shift 2 ;;
        --workers) WORKERS="$2"; shift 2 ;;
        --keep) KEEP=1; shift ;;
        --output-dir) OUTPUT_DIR="$2"; shift 2 ;;
        *) echo "unknown argument: $1" >&2; exit 2 ;;
    esac
done

if [[ -z "$OUTPUT_DIR" ]]; then
    OUTPUT_DIR=$(mktemp -d /tmp/diffotter-scale-bench.XXXXXX)
fi
mkdir -p "$OUTPUT_DIR"

# The T3 Code agent environment sets LD_LIBRARY_PATH to a bundled libstdc++
# that is incompatible with the system PostgreSQL binaries. Unset it for all
# PostgreSQL and diffotter invocations.
unset LD_LIBRARY_PATH

PG_BIN="${DIFFOTTER_BENCH_PG_BIN:-}"
if [[ -z "$PG_BIN" ]]; then
    PG_BIN=$(ls -d /usr/lib/postgresql/*/bin 2>/dev/null | sort -V | tail -1)
fi
if [[ -z "$PG_BIN" || ! -x "$PG_BIN/initdb" ]]; then
    echo "scale-bench: no PostgreSQL binaries found; set DIFFOTTER_BENCH_PG_BIN" >&2
    exit 1
fi

PG_DIR=""
PG_SOCK=""
BASE_DSN=""
STARTED_PG=0

cleanup() {
    # Stop any remaining background processes.
    jobs -p | xargs -r kill 2>/dev/null || true
    if [[ "$STARTED_PG" == "1" && -n "$PG_DIR" ]]; then
        "$PG_BIN/pg_ctl" -D "$PG_DIR/db" -m fast -w stop >/dev/null 2>&1 || true
        rm -rf "$PG_DIR" "$PG_SOCK"
    fi
    if [[ "$KEEP" == "0" ]]; then
        rm -rf "$OUTPUT_DIR"
    else
        echo "scale-bench: evidence kept in $OUTPUT_DIR" >&2
    fi
}
trap cleanup EXIT

log() { echo "scale-bench: $*" >&2; }

# ---------------------------------------------------------------------------
# Setup: build binaries, start disposable Postgres if no DSN was provided.
# ---------------------------------------------------------------------------

log "building diffotter and seeder binaries"
mkdir -p "$OUTPUT_DIR/bin"
(cd "$REPO_ROOT" && go build -o "$OUTPUT_DIR/bin/diffotter" ./cmd/diffotter)
(cd "$REPO_ROOT" && go build -o "$OUTPUT_DIR/bin/seeder" ./scripts/scale_bench_seeder.go)
DIFFOTTER="$OUTPUT_DIR/bin/diffotter"
SEEDER="$OUTPUT_DIR/bin/seeder"

if [[ -n "${DIFFOTTER_BENCH_DSN:-}" ]]; then
    BASE_DSN="$DIFFOTTER_BENCH_DSN"
    log "using provided DSN server"
else
    PG_DIR=$(mktemp -d "$HOME/.cache/dopg-scalebench.XXXXXX")
    PG_SOCK=$(mktemp -d /tmp/dopg-scalebench.XXXXXX)
    log "starting disposable PostgreSQL at $PG_SOCK"
    "$PG_BIN/initdb" -A trust -U diffotter --no-locale -D "$PG_DIR/db" >/dev/null
    "$PG_BIN/pg_ctl" -D "$PG_DIR/db" -l "$PG_DIR/log" \
        -o "-k $PG_SOCK -p 15463 -c listen_addresses='' -c fsync=off" -w start >/dev/null
    STARTED_PG=1
    BASE_DSN="host=$PG_SOCK port=15463 user=diffotter dbname=postgres sslmode=disable"
fi

# ---------------------------------------------------------------------------
# Helper functions.
# ---------------------------------------------------------------------------

# db_dsn <dbname> prints a DSN for the named database on the benchmark server.
db_dsn() {
    if [[ -n "$PG_SOCK" ]]; then
        echo "host=$PG_SOCK port=15463 user=diffotter dbname=$1 sslmode=disable"
    else
        # Replace the dbname in the provided DSN.
        echo "$BASE_DSN" | sed -E "s/dbname=[^ ]+/dbname=$1/"
    fi
}

# sql <dsn> <query> runs a query and returns tuples-only output.
sql() {
    psql "$1" -t -A -c "$2" 2>/dev/null
}

# rss_kb <pid> prints the RSS of a process in KiB, or 0 if it has exited.
rss_kb() {
    local pid="$1"
    if [[ -r "/proc/$pid/status" ]]; then
        awk '/^VmRSS:/ {print $2}' "/proc/$pid/status" 2>/dev/null || echo 0
    else
        echo 0
    fi
}

# percentile <file> <p> computes the p-th percentile of numeric values (one
# per line) using linear interpolation.
percentile() {
    local file="$1" p="$2"
    sort -n "$file" | awk -v p="$p" '
        { vals[NR] = $1 }
        END {
            if (NR == 0) { print 0; exit }
            rank = (p / 100) * (NR - 1)
            lo = int(rank)
            hi = lo + 1
            if (hi > NR) hi = NR
            frac = rank - lo
            printf "%.3f", vals[lo+1] + (vals[hi+1] - vals[lo+1]) * frac
        }'
}

# ---------------------------------------------------------------------------
# Run one benchmark iteration with N workers.
# ---------------------------------------------------------------------------

run_iteration() {
    local nworkers="$1"
    local run_dir="$OUTPUT_DIR/workers-$nworkers"
    local dbname="diffotter_bench_w${nworkers}"
    mkdir -p "$run_dir"
    log "=== $nworkers worker(s): creating fresh database $dbname ==="

    # Drop and recreate the per-run database.
    sql "$BASE_DSN" "DROP DATABASE IF EXISTS $dbname" >/dev/null 2>&1 || true
    sql "$BASE_DSN" "CREATE DATABASE $dbname" >/dev/null
    local dsn
    dsn=$(db_dsn "$dbname")

    # Seed: migrate + workspace + installation + repository + deliveries.
    log "seeding $COUNT deliveries"
    "$SEEDER" seed --dsn "$dsn" --count "$COUNT" > "$run_dir/seed.json"

    # Capture exact created_at for each delivery for latency computation.
    sql "$dsn" "SELECT delivery_id, EXTRACT(EPOCH FROM created_at) FROM deliveries ORDER BY created_at" \
        > "$run_dir/created_at.tsv"

    # Database stats before the run.
    "$SEEDER" dbstats --dsn "$dsn" > "$run_dir/dbstats-before.json"

    # Start the state-transition watcher.
    "$SEEDER" watch --dsn "$dsn" --interval 25 > "$run_dir/transitions.jsonl" 2>/dev/null &
    local watch_pid=$!

    # Record wall-clock start (epoch seconds with sub-second precision).
    local start_epoch
    start_epoch=$(date +%s.%N)

    # Start N workers in watch mode.
    local worker_pids=()
    for ((i = 0; i < nworkers; i++)); do
        DIFFOTTER_CONFIG="$run_dir/no-config-$i.json" \
            "$DIFFOTTER" worker --dsn "$dsn" --watch --poll-interval 50ms \
            > "$run_dir/worker-$i.log" 2>&1 &
        worker_pids+=($!)
    done
    log "started ${#worker_pids[@]} worker(s), pids: ${worker_pids[*]}"

    # Sample worker RSS every 100ms until all deliveries are terminal.
    local max_rss_total=0
    local sample_count=0
    local rss_samples="$run_dir/rss-samples.txt"
    : > "$rss_samples"
    local done_count=0
    local last_report=0
    while true; do
        local total_rss=0
        for pid in "${worker_pids[@]}"; do
            local rss
            rss=$(rss_kb "$pid")
            total_rss=$((total_rss + rss))
        done
        echo "$total_rss" >> "$rss_samples"
        if [[ "$total_rss" -gt "$max_rss_total" ]]; then
            max_rss_total=$total_rss
        fi
        sample_count=$((sample_count + 1))

        # Check terminal delivery count.
        done_count=$(sql "$dsn" \
            "SELECT count(*) FROM deliveries WHERE work_state IN ('done','dead')" 2>/dev/null || echo 0)
        # Progress report every 200 deliveries.
        if [[ "$done_count" -ge $((last_report + 200)) ]]; then
            log "  $done_count/$COUNT terminal"
            last_report=$done_count
        fi
        if [[ "$done_count" -ge "$COUNT" ]]; then
            break
        fi
        # Bail out if all workers have exited unexpectedly.
        local alive=0
        for pid in "${worker_pids[@]}"; do
            if kill -0 "$pid" 2>/dev/null; then alive=$((alive + 1)); fi
        done
        if [[ "$alive" -eq 0 ]]; then
            log "  all workers exited with $done_count/$COUNT terminal"
            break
        fi
        sleep 0.1
    done

    local end_epoch
    end_epoch=$(date +%s.%N)

    # Stop workers gracefully.
    for pid in "${worker_pids[@]}"; do
        kill -TERM "$pid" 2>/dev/null || true
    done
    for pid in "${worker_pids[@]}"; do
        wait "$pid" 2>/dev/null || true
    done
    kill "$watch_pid" 2>/dev/null || true
    wait "$watch_pid" 2>/dev/null || true

    # Database stats after the run.
    "$SEEDER" dbstats --dsn "$dsn" > "$run_dir/dbstats-after.json"

    # Final delivery state breakdown.
    sql "$dsn" "SELECT work_state, count(*) FROM deliveries GROUP BY work_state ORDER BY work_state" \
        > "$run_dir/final-states.tsv"

    # Compute wall time and throughput.
    local wall_seconds
    wall_seconds=$(echo "$end_epoch - $start_epoch" | bc -l)
    local throughput
    throughput=$(echo "scale=4; $COUNT / $wall_seconds" | bc -l)

    # Compute per-delivery latency from transitions + created_at.
    # For each delivery, latency = first 'done'/'dead' observation - created_at.
    python3 - "$run_dir" "$COUNT" <<'PYEOF' > "$run_dir/latency-stats.json"
import json, sys

run_dir, expected = sys.argv[1], int(sys.argv[2])

created = {}
with open(f"{run_dir}/created_at.tsv") as f:
    for line in f:
        parts = line.strip().split("|")
        if len(parts) == 2:
            created[parts[0]] = float(parts[1])

from datetime import datetime, timezone

def parse_ts(s):
    return datetime.fromisoformat(s.replace("Z", "+00:00")).timestamp()

first_terminal = {}
with open(f"{run_dir}/transitions.jsonl") as f:
    for line in f:
        line = line.strip()
        if not line:
            continue
        try:
            entry = json.loads(line)
        except json.JSONDecodeError:
            continue
        if entry["state"] in ("done", "dead"):
            did = entry["deliveryId"]
            if did not in first_terminal:
                first_terminal[did] = parse_ts(entry["observedAt"])

latencies = []
for did, created_at in created.items():
    if did in first_terminal:
        latencies.append(first_terminal[did] - created_at)

latencies.sort()
n = len(latencies)

def pct(p):
    if n == 0:
        return 0.0
    rank = (p / 100) * (n - 1)
    lo = int(rank)
    hi = min(lo + 1, n - 1)
    frac = rank - lo
    return latencies[lo] + (latencies[hi] - latencies[lo]) * frac

result = {
    "deliveriesWithLatency": n,
    "expectedDeliveries": expected,
    "p50Seconds": round(pct(50), 4),
    "p95Seconds": round(pct(95), 4),
    "p99Seconds": round(pct(99), 4),
    "minSeconds": round(latencies[0], 4) if n else 0,
    "maxSeconds": round(latencies[-1], 4) if n else 0,
    "meanSeconds": round(sum(latencies) / n, 4) if n else 0,
}
print(json.dumps(result))
PYEOF

    # Compute RSS stats.
    local rss_max_kb rss_mean_kb
    rss_max_kb=$(sort -n "$rss_samples" | tail -1)
    rss_mean_kb=$(awk '{s+=$1; n++} END {if (n>0) printf "%.0f", s/n; else print 0}' "$rss_samples")

    # Compute dbstats deltas.
    python3 - "$run_dir" <<'PYEOF' > "$run_dir/dbstats-delta.json"
import json, sys

run_dir = sys.argv[1]
with open(f"{run_dir}/dbstats-before.json") as f:
    before = json.load(f)
with open(f"{run_dir}/dbstats-after.json") as f:
    after = json.load(f)

delta = {}
for key in ("xactCommit", "xactRollback", "blksRead", "blksHit", "tupReturned",
            "tupFetched", "tupInserted", "tupUpdated", "tupDeleted", "conflicts",
            "deadlocks"):
    delta[key] = after["database"].get(key, 0) - before["database"].get(key, 0)

result = {
    "xactCommitDelta": delta["xactCommit"],
    "xactRollbackDelta": delta["xactRollback"],
    "tupInsertedDelta": delta["tupInserted"],
    "tupUpdatedDelta": delta["tupUpdated"],
    "tupDeletedDelta": delta["tupDeleted"],
    "tupFetchedDelta": delta["tupFetched"],
    "blksReadDelta": delta["blksRead"],
    "blksHitDelta": delta["blksHit"],
    "deadlocksDelta": delta["deadlocks"],
    "conflictsDelta": delta["conflicts"],
    "connectionsAfter": after["connections"]["total"],
    "locksAfter": after["locks"]["count"],
    "finalDeliveryStates": after["deliveries"],
}
print(json.dumps(result))
PYEOF

    # Assemble the per-iteration result JSON.
    python3 - "$run_dir" "$nworkers" "$COUNT" "$wall_seconds" "$throughput" \
        "$rss_max_kb" "$rss_mean_kb" "$sample_count" <<'PYEOF' > "$run_dir/result.json"
import json, sys

run_dir, nworkers, count, wall, throughput, rss_max, rss_mean, samples = (
    sys.argv[1], int(sys.argv[2]), int(sys.argv[3]), float(sys.argv[4]),
    float(sys.argv[5]), int(sys.argv[6]), int(sys.argv[7]), int(sys.argv[8]))

with open(f"{run_dir}/latency-stats.json") as f:
    latency = json.load(f)
with open(f"{run_dir}/dbstats-delta.json") as f:
    dbdelta = json.load(f)
with open(f"{run_dir}/seed.json") as f:
    seed = json.load(f)

result = {
    "workers": nworkers,
    "deliveries": count,
    "wallSeconds": round(wall, 3),
    "throughputPerSecond": round(throughput, 2),
    "latency": latency,
    "memory": {
        "maxAggregateRssKiB": rss_max,
        "meanAggregateRssKiB": rss_mean,
        "maxAggregateRssMiB": round(rss_max / 1024, 1),
        "meanAggregateRssMiB": round(rss_mean / 1024, 1),
        "samples": samples,
    },
    "database": dbdelta,
    "seedWallSeconds": seed.get("seedWallSeconds", 0),
}
print(json.dumps(result, indent=2))
PYEOF

    log "=== $nworkers worker(s): $(python3 -c "import json; r=json.load(open('$run_dir/result.json')); print(f'{r[\"throughputPerSecond\"]} del/s, wall {r[\"wallSeconds\"]}s, p50 {r[\"latency\"][\"p50Seconds\"]}s, p95 {r[\"latency\"][\"p95Seconds\"]}s, max RSS {r[\"memory\"][\"maxAggregateRssMiB\"]} MiB')")"

    # Drop the per-run database.
    sql "$BASE_DSN" "DROP DATABASE IF EXISTS $dbname" >/dev/null 2>&1 || true
}

# ---------------------------------------------------------------------------
# Main: run all iterations, then emit combined JSON + summary table.
# ---------------------------------------------------------------------------

log "benchmark output directory: $OUTPUT_DIR"
log "deliveries per run: $COUNT, worker counts: $WORKERS"

RESULTS_JSON="$OUTPUT_DIR/results.json"
echo "[" > "$RESULTS_JSON"
first=1
for n in $WORKERS; do
    run_iteration "$n"
    if [[ "$first" == "0" ]]; then
        echo "," >> "$RESULTS_JSON"
    fi
    first=0
    cat "$OUTPUT_DIR/workers-$n/result.json" >> "$RESULTS_JSON"
done
echo "" >> "$RESULTS_JSON"
echo "]" >> "$RESULTS_JSON"

# Add environment metadata.
python3 - "$RESULTS_JSON" "$OUTPUT_DIR" "$COUNT" "$WORKERS" <<'PYEOF'
import json, sys, platform, subprocess

path, out_dir, count, workers = sys.argv[1], sys.argv[2], int(sys.argv[3]), sys.argv[4]
with open(path) as f:
    results = json.load(f)

def get_version(cmd):
    try:
        return subprocess.check_output(cmd, shell=True, text=True,
                                       stderr=subprocess.DEVNULL).strip().split("\n")[0]
    except Exception:
        return "unknown"

meta = {
    "benchmark": "diffotter-scale-bench",
    "version": 1,
    "deliveriesPerRun": count,
    "workerCounts": [int(w) for w in workers.split()],
    "environment": {
        "hostname": platform.node(),
        "platform": platform.platform(),
        "python": platform.python_version(),
        "go": get_version("go version"),
        "postgres": get_version("psql --version"),
        "kernel": platform.release(),
        "cpuCount": __import__("os").cpu_count(),
    },
    "method": {
        "deliveryType": "synthetic GitHub pull_request.opened webhook payloads",
        "mode": "shadow (no forge API client, no model provider); each delivery creates an incomplete snapshot and a pending run",
        "queue": "Postgres deliveries table, ClaimDeliveries with FOR UPDATE SKIP LOCKED, one delivery per claim",
        "workerCommand": "diffotter worker --dsn <dsn> --watch --poll-interval 50ms",
        "latencyDefinition": "seconds from delivery created_at to first observed terminal (done/dead) state, polled at 25ms interval",
        "memoryDefinition": "aggregate VmRSS of all worker processes, sampled every 100ms",
        "databaseStats": "pg_stat_database cumulative counter deltas, pg_stat_activity connection count, pg_locks count",
        "warmup": "none; each run uses a fresh database with migrations applied during seed",
        "cleanup": "per-run database dropped after each iteration; disposable Postgres stopped at exit",
    },
    "results": results,
}
with open(path, "w") as f:
    json.dump(meta, f, indent=2)
PYEOF

# Print summary table.
echo ""
echo "=== R20-05 Scale Benchmark Results ==="
echo ""
printf "%-8s %-10s %-12s %-10s %-10s %-10s %-12s %-10s\n" \
    "Workers" "Del/s" "Wall (s)" "p50 (s)" "p95 (s)" "p99 (s)" "Max RSS" "Deadlocks"
printf "%-8s %-10s %-12s %-10s %-10s %-10s %-12s %-10s\n" \
    "-------" "-----" "--------" "-------" "-------" "-------" "--------" "---------"
python3 - "$RESULTS_JSON" <<'PYEOF'
import json, sys
with open(sys.argv[1]) as f:
    meta = json.load(f)
for r in meta["results"]:
    print("%-8d %-10.2f %-12.3f %-10.4f %-10.4f %-10.4f %-12s %-10d" % (
        r["workers"],
        r["throughputPerSecond"],
        r["wallSeconds"],
        r["latency"]["p50Seconds"],
        r["latency"]["p95Seconds"],
        r["latency"]["p99Seconds"],
        f'{r["memory"]["maxAggregateRssMiB"]} MiB',
        r["database"]["deadlocksDelta"],
    ))
PYEOF
echo ""
echo "Full JSON: $RESULTS_JSON"

if [[ "$KEEP" == "1" ]]; then
    echo "Evidence directory kept: $OUTPUT_DIR"
fi
