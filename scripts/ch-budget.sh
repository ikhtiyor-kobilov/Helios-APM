#!/usr/bin/env bash
# Measure what ClickHouse is actually costing, so a tuning change can be argued
# with instead of believed.
#
# The pool sizes, merge concurrency and query-log TTL in .env were chosen by
# hand during phase 9 and their reasoning is written down beside them — but no
# number in it was ever measured on this host, so nobody could say whether the
# next change made things better. This is the instrument: run it, change one
# knob, run it again, and the difference is the argument.
#
# It samples rather than snapshots. A single reading of system.events is a
# lifetime total and says nothing about now; two readings a window apart say
# what the window cost.
#
# Usage: scripts/ch-budget.sh [seconds]   (default 60)
set -euo pipefail

WINDOW="${1:-60}"
[ -n "$WINDOW" ] || WINDOW=60
COMPOSE="${COMPOSE:-docker compose}"

: "${CLICKHOUSE_DB:?CLICKHOUSE_DB is required}"
: "${CLICKHOUSE_USER:?CLICKHOUSE_USER is required}"
: "${CLICKHOUSE_PASSWORD:?CLICKHOUSE_PASSWORD is required}"
CONTAINER="${CLICKHOUSE_CONTAINER_NAME:-helios-clickhouse}"

ch() {
  $COMPOSE exec -T clickhouse clickhouse-client \
    --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" --query "$1"
}

# One row per event, as `name<TAB>value`, so the two samples can be differenced
# without parsing a table.
events() {
  ch "SELECT event, value FROM system.events
      WHERE event IN ('Query','SelectQuery','InsertQuery','MergedRows','MergedUncompressedBytes',
                      'Merge','FailedQuery','OSCPUVirtualTimeMicroseconds','OSCPUWaitMicroseconds')
      FORMAT TabSeparated"
}

# docker stats reads the cgroup, which is the same number the CPU limit is
# enforced against — a `top` inside the container would report the host's cores
# and make a capped server look idle.
cpu_now() {
  docker stats --no-stream --format '{{.CPUPerc}} {{.MemUsage}}' "$CONTAINER" 2>/dev/null || echo "n/a n/a"
}

echo "sampling $CONTAINER for ${WINDOW}s"
echo

before_file=$(mktemp); after_file=$(mktemp)
trap 'rm -f "$before_file" "$after_file"' EXIT

events > "$before_file"
cpu_before=$(cpu_now)
sleep "$WINDOW"
events > "$after_file"
cpu_after=$(cpu_now)

printf '%-34s %14s\n' "container" "value"
printf '%-34s %14s\n' "cpu / memory at start" "$cpu_before"
printf '%-34s %14s\n' "cpu / memory at end" "$cpu_after"
echo

printf '%-34s %14s %14s\n' "event" "per window" "per second"
# join on the event name; the values are monotonic counters, so the difference
# is what the window actually did.
join -t $'\t' "$before_file" "$after_file" | while IFS=$'\t' read -r name before after; do
  delta=$(( after - before ))
  printf '%-34s %14s %14s\n' "$name" "$delta" "$(( delta / WINDOW ))"
done
echo

echo "merges in flight, largest first"
ch "SELECT table, round(elapsed, 1) AS elapsed_s, round(progress, 3) AS progress,
           formatReadableSize(total_size_bytes_compressed) AS size, num_parts
    FROM system.merges ORDER BY total_size_bytes_compressed DESC FORMAT PrettyCompact"
echo

echo "parts per table — a rising count with idle merges means the pool is too small"
ch "SELECT table, count() AS parts, formatReadableSize(sum(bytes_on_disk)) AS on_disk
    FROM system.parts WHERE database = '${CLICKHOUSE_DB}' AND active
    GROUP BY table ORDER BY parts DESC FORMAT PrettyCompact"
echo

echo "background pools — pending near the size means work is queueing"
ch "SELECT metric, value FROM system.metrics
    WHERE metric IN ('BackgroundMergesAndMutationsPoolTask','BackgroundSchedulePoolTask',
                     'BackgroundCommonPoolTask','Merge','PartMutation','Query')
    FORMAT PrettyCompact"
echo
echo "Record this before and after a change to .env's CH_* knobs; the diff is"
echo "the evidence, and docs/operations.md says what each row means."
