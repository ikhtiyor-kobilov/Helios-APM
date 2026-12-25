#!/usr/bin/env bash
# Dump PostgreSQL and ClickHouse to a directory outside the project tree.
#
# It writes outside the tree because the one deletion that has actually happened
# here was `rm -rf /opt`: a backup living beside the thing it backs up is a copy,
# not a backup. The Docker volumes survived that only because Docker keeps them
# elsewhere, and surviving by luck is not a recovery plan.
#
# Both halves are logical dumps rather than a volume snapshot. A snapshot of a
# running ClickHouse is a set of parts mid-merge, and restoring one produces a
# database that starts and then disagrees with itself.
#
# Usage: scripts/backup.sh <output-dir>
#   Every credential comes from the environment the Makefile exports from .env.
set -euo pipefail

OUT="${1:?output directory, e.g. /var/backups/sirius}"
COMPOSE="${COMPOSE:-docker compose}"

STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
DEST="$OUT/$STAMP"

: "${POSTGRES_DB:?POSTGRES_DB is required}"
: "${POSTGRES_USER:?POSTGRES_USER is required}"
: "${CLICKHOUSE_DB:?CLICKHOUSE_DB is required}"
: "${CLICKHOUSE_USER:?CLICKHOUSE_USER is required}"
: "${CLICKHOUSE_PASSWORD:?CLICKHOUSE_PASSWORD is required}"

mkdir -p "$DEST"
# The dumps carry every credential in the control plane, hashed but present.
chmod 700 "$DEST"

# A backup directory that exists but is half written is worse than no backup at
# all, because it looks like one. Anything short of a complete run is removed.
trap 'rc=$?; if [ $rc -ne 0 ]; then echo "backup failed; removing incomplete $DEST" >&2; rm -rf "$DEST"; fi' EXIT

ch() {
  $COMPOSE exec -T clickhouse clickhouse-client \
    --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" "$@"
}
pg() {
  $COMPOSE exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" "$@"
}

# shellcheck source=lib/ch-rows.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib/ch-rows.sh"

# The schema versions are read BEFORE the dumps rather than after. If a
# migration lands mid-backup the manifest then names the older schema, which is
# the safe direction to be wrong in: restore refuses a backup that claims to be
# newer than the code, and applying a pending migration forward is routine.
PG_VERSION=$(pg -tAc "SELECT coalesce(max(version)::text, 'none') FROM schema_migrations" 2>/dev/null || echo unknown)
CH_VERSION=$(ch --query "SELECT coalesce(toString(max(version)), 'none') FROM ${CLICKHOUSE_DB}.schema_migrations" 2>/dev/null || echo unknown)

# Row counts are taken twice, once on each side of each dump, and both numbers
# are recorded. Neither alone is checkable: telemetry arrives while the backup
# runs, so a count taken before the dump is a floor and one taken after is a
# ceiling, and the only honest statement about what the archive holds is that
# it lies between them. scripts/backup-verify.sh checks exactly that.
#
# A single count compared against the live table later is what the first
# version of the verifier did, and it reported a false failure on the first
# table SIRIUS writes to itself.
count_tables() {
  local side="$1"
  if [ "$side" = ch ]; then
    # scripts/lib/ch-rows.sh, not total_rows: the collapsing engines have to be
    # counted the same way here and in the verifier, or the brackets recorded
    # below describe a different quantity than the one checked against them.
    ch_row_counts "$CLICKHOUSE_DB" "ch/"
  else
    pg -tAc "SELECT format('pg/%s%s%s', tablename, chr(9), (xpath('/row/c/text()', query_to_xml(format('SELECT count(*) AS c FROM %I.%I', schemaname, tablename), false, true, '')))[1]::text) FROM pg_tables WHERE schemaname = 'public' ORDER BY tablename"
  fi
}

echo "==> counting rows before the dump"
{ count_tables ch; count_tables pg; } | tr -d '\r' | sed '/^$/d' > "$DEST/rows.before.tsv"

echo "==> PostgreSQL → $DEST/postgres.dump"
# -Fc rather than plain SQL: it restores selectively, it compresses, and
# pg_restore refuses a dump it cannot read rather than half-applying it.
$COMPOSE exec -T postgres pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc > "$DEST/postgres.dump"

echo "==> ClickHouse → $DEST/clickhouse.zip"
# BACKUP is atomic per table and consistent across the set, which a
# table-by-table SELECT ... INTO OUTFILE is not: the rows would come from
# different moments and a trace would be half stored.
#
# It runs inside the container and writes to /backups, a bind mount the compose
# file gives ClickHouse for exactly this; the file is then copied out, because a
# backup that only exists inside the container it protects is not one.
# The profile caps a query at 30 s, which is for the console's reads: a dump of a
# grown database takes longer, and was cut off half way.
ch --max_execution_time 0 --query "BACKUP DATABASE ${CLICKHOUSE_DB} TO File('/backups/${STAMP}.zip')"
$COMPOSE cp "clickhouse:/backups/${STAMP}.zip" "$DEST/clickhouse.zip"
$COMPOSE exec -T clickhouse rm -f "/backups/${STAMP}.zip"

echo "==> counting rows after the dump"
{ count_tables ch; count_tables pg; } | tr -d '\r' | sed '/^$/d' > "$DEST/rows.after.tsv"

# The manifest is what makes the restore checkable rather than hopeful: a dump
# restored into a binary that expects a later schema is the failure mode a
# backup is supposed to prevent, and a dump truncated by a full disk is the one
# nobody notices until the restore. The versions answer the first, the digests
# answer the second.
cat > "$DEST/manifest.txt" <<MANIFEST
sirius backup
taken_at:              $STAMP
postgres_database:     $POSTGRES_DB
clickhouse_database:   $CLICKHOUSE_DB
postgres_migrations:   $PG_VERSION
clickhouse_migrations: $CH_VERSION
row_count_rule:        final-on-collapsing
postgres_sha256:       $(sha256sum "$DEST/postgres.dump" | cut -d' ' -f1)
clickhouse_sha256:     $(sha256sum "$DEST/clickhouse.zip" | cut -d' ' -f1)
postgres_bytes:        $(stat -c %s "$DEST/postgres.dump")
clickhouse_bytes:      $(stat -c %s "$DEST/clickhouse.zip")
tables:                $(wc -l < "$DEST/rows.after.tsv")
MANIFEST

echo
echo "backup complete: $DEST"
cat "$DEST/manifest.txt"
