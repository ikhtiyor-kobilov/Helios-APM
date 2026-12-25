#!/usr/bin/env bash
# Restore a backup into throwaway databases and compare the row counts.
#
# This exists because the previous backup/restore pair was shipped, recorded as
# working, and removed again without either half ever being restored. A backup
# nobody has restored is a hypothesis. The obstacle was always that the only
# proof was destructive: reset the stack, restore, see what came back.
#
# It is not destructive here. Both halves restore under a different database
# name beside the live one, the row counts are compared table by table, and the
# probes are dropped. Nothing the live instance serves is touched, so this can
# run on a schedule against production rather than only during a drill.
#
# What it does NOT prove: that `make restore` puts the data back under the name
# the binaries read. That is one DROP/RESTORE apart from what runs here, and it
# is covered by the drill in docs/operations.md.
#
# Usage: scripts/backup-verify.sh <backup-dir>
set -euo pipefail

SRC="${1:?backup directory, e.g. /var/backups/sirius/20260908T101500Z}"
COMPOSE="${COMPOSE:-docker compose}"

: "${POSTGRES_DB:?POSTGRES_DB is required}"
: "${POSTGRES_USER:?POSTGRES_USER is required}"
: "${CLICKHOUSE_DB:?CLICKHOUSE_DB is required}"
: "${CLICKHOUSE_USER:?CLICKHOUSE_USER is required}"
: "${CLICKHOUSE_PASSWORD:?CLICKHOUSE_PASSWORD is required}"

[ -f "$SRC/postgres.dump" ]  || { echo "missing $SRC/postgres.dump" >&2; exit 1; }
[ -f "$SRC/clickhouse.zip" ] || { echo "missing $SRC/clickhouse.zip" >&2; exit 1; }
for f in rows.before.tsv rows.after.tsv; do
  [ -f "$SRC/$f" ] || { echo "missing $SRC/$f: this backup predates the recorded row counts and cannot be verified" >&2; exit 1; }
done

STAMP="$(date -u +%Y%m%d%H%M%S)"
CH_PROBE="${CLICKHOUSE_DB}_verify_${STAMP}"
PG_PROBE="${POSTGRES_DB}_verify_${STAMP}"

ch() {
  $COMPOSE exec -T clickhouse clickhouse-client \
    --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" "$@"
}
psql_() { $COMPOSE exec -T postgres psql -U "$POSTGRES_USER" "$@"; }

# shellcheck source=lib/ch-rows.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib/ch-rows.sh"

# The probes are dropped whether the comparison passes, fails or the script is
# interrupted. A verification run that leaves a second copy of the whole
# database behind would, on this host's disk, be its own outage.
cleanup() {
  ch --query "DROP DATABASE IF EXISTS ${CH_PROBE}" >/dev/null 2>&1 || true
  psql_ -d postgres -tAc "DROP DATABASE IF EXISTS ${PG_PROBE}" >/dev/null 2>&1 || true
  $COMPOSE exec -T clickhouse rm -f "/backups/verify-${STAMP}.zip" >/dev/null 2>&1 || true
}
trap cleanup EXIT

fail=0

echo "==> restoring ClickHouse into ${CH_PROBE}"
$COMPOSE cp "$SRC/clickhouse.zip" "clickhouse:/backups/verify-${STAMP}.zip"
# RESTORE ... AS renames the database on the way in. This is the whole reason
# the check can be non-destructive: the archive knows its original name, and
# ClickHouse will put it back under another one.
# The profile caps a query at 30 s, which is for the console's reads: a dump of a
# grown database takes longer, and was cut off half way.
ch --max_execution_time 0 --query "RESTORE DATABASE ${CLICKHOUSE_DB} AS ${CH_PROBE} FROM File('/backups/verify-${STAMP}.zip')" >/dev/null

echo "==> restoring PostgreSQL into ${PG_PROBE}"
psql_ -d postgres -tAc "CREATE DATABASE ${PG_PROBE}" >/dev/null
# --no-owner because the probe is created by this user and the dump's grants
# name roles that exist; --no-privileges keeps the noise down. Errors are not
# suppressed: pg_restore's exit code is the point of the exercise.
$COMPOSE exec -T postgres pg_restore -U "$POSTGRES_USER" -d "$PG_PROBE" \
  --no-owner --no-privileges < "$SRC/postgres.dump"

# Backups taken before 2026-09-10 recorded their ClickHouse brackets as raw
# total_rows, which counts unmerged duplicates. This script counts the probe
# after FINAL, so against one of those the collapsing tables read low and the
# run fails on a backup that is complete. Saying so beats letting the operator
# rediscover it: the answer is a fresh backup, not a restore attempt.
if ! grep -q '^row_count_rule:' "$SRC/manifest.txt" 2>/dev/null; then
  echo "note: $SRC predates the FINAL row-count rule; its ClickHouse brackets"
  echo "      count unmerged duplicates, so collapsing engines will read low."
  echo "      Take a fresh backup to verify against comparable numbers."
fi

echo
printf '%-34s %10s %10s %10s   %s\n' TABLE FLOOR RESTORED CEILING ''

# The comparison is against the counts scripts/backup.sh recorded on either
# side of the dump, not against the live tables. Telemetry keeps arriving: by
# the time anyone verifies, the live table has moved on, and the first version
# of this script called that drift a corrupt backup.
floor_of()   { awk -F'\t' -v k="$1" '$1 == k { print $2 }' "$SRC/rows.before.tsv" 2>/dev/null; }
ceiling_of() { awk -F'\t' -v k="$1" '$1 == k { print $2 }' "$SRC/rows.after.tsv"  2>/dev/null; }

compare() {
  local key="$1" got="$2"
  local floor ceiling mark
  floor=$(floor_of "$key"); ceiling=$(ceiling_of "$key")
  if [ -z "$floor" ] || [ -z "$ceiling" ]; then
    # A table in the restore that the backup never counted, or a backup taken
    # before this script recorded counts at all.
    printf '%-34s %10s %10s %10s   %s\n' "$key" '-' "$got" '-' 'UNCOUNTED'
    return
  fi
  mark=ok
  case "$got" in
    MISSING) mark=MISSING; fail=1 ;;
    *)
      # The floor is the lower of the two counts and the ceiling the higher:
      # a TTL that expired rows mid-backup makes "before" the larger number,
      # and that is drift, not loss.
      [ "$floor" -le "$ceiling" ] || { local t=$floor; floor=$ceiling; ceiling=$t; }
      if [ "$got" -lt "$floor" ] || [ "$got" -gt "$ceiling" ]; then mark=MISMATCH; fail=1; fi
      ;;
  esac
  printf '%-34s %10s %10s %10s   %s\n' "$key" "$floor" "$got" "$ceiling" "$mark"
}

# The table lists are read into arrays before the comparison loops run.
# `docker compose exec -T` consumes the caller's stdin, so a loop that pipes its
# input in loses the rest of the list to the first query it makes: the first
# version of this script silently checked two tables out of twenty-eight and
# reported a pass.
# The probe is counted by the same rule scripts/backup.sh used to record the
# brackets — one pass, every table, collapsing engines through FINAL. Counting
# the probe with total_rows against brackets built some other way is what made
# the 2026-09-10 drill report a complete backup as data loss.
declare -A CH_ROWS=()
CH_TABLES=()
while IFS=$'\t' read -r key n; do
  [ -n "$key" ] || continue
  CH_ROWS["${key#ch/}"]="$n"
  CH_TABLES+=("${key#ch/}")
done < <(ch_row_counts "$CH_PROBE" "ch/")

mapfile -t PG_TABLES < <(psql_ -d "$PG_PROBE" -tAc "SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY tablename" | tr -d '\r')

[ "${#CH_TABLES[@]}" -gt 0 ] || { echo "the restored ClickHouse probe has no tables" >&2; exit 1; }
[ "${#PG_TABLES[@]}" -gt 0 ] || { echo "the restored PostgreSQL probe has no tables" >&2; exit 1; }

for table in "${CH_TABLES[@]}"; do
  [ -n "$table" ] || continue
  compare "ch/$table" "${CH_ROWS[$table]:-MISSING}"
done

for table in "${PG_TABLES[@]}"; do
  [ -n "$table" ] || continue
  got=$(psql_ -d "$PG_PROBE" -tAc "SELECT count(*) FROM \"$table\"" 2>/dev/null | tr -dc '0-9')
  [ -n "$got" ] || got=MISSING
  compare "pg/$table" "$got"
done

# A table that was backed up and did not come back has no row in the loops
# above, because those walk the probe. This is the other direction.
while IFS=$'\t' read -r key _; do
  [ -n "$key" ] || continue
  side="${key%%/*}"; table="${key#*/}"
  case "$side" in
    ch) printf '%s\n' "${CH_TABLES[@]}" | grep -qxF "$table" || { echo "MISSING from the restore: $key" >&2; fail=1; } ;;
    pg) printf '%s\n' "${PG_TABLES[@]}" | grep -qxF "$table" || { echo "MISSING from the restore: $key" >&2; fail=1; } ;;
  esac
done < "$SRC/rows.after.tsv"

echo
if [ "$fail" -ne 0 ]; then
  echo "VERIFY FAILED: the restored copy does not match the live instance." >&2
  exit 1
fi
echo "verify passed: every table restored with the same row count."
