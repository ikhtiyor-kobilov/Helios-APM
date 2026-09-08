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

OUT="${1:?output directory, e.g. /var/backups/helios}"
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
$COMPOSE exec -T clickhouse clickhouse-client \
  --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" \
  --query "BACKUP DATABASE ${CLICKHOUSE_DB} TO File('/backups/${STAMP}.zip')"
$COMPOSE cp "clickhouse:/backups/${STAMP}.zip" "$DEST/clickhouse.zip"
$COMPOSE exec -T clickhouse rm -f "/backups/${STAMP}.zip"

# The manifest is what makes the restore checkable rather than hopeful: a dump
# restored into a binary that expects a later schema is the failure mode a
# backup is supposed to prevent.
cat > "$DEST/manifest.txt" <<MANIFEST
helios backup
taken_at:          $STAMP
postgres_database: $POSTGRES_DB
clickhouse_database: $CLICKHOUSE_DB
postgres_migrations: $($COMPOSE exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc \
  "SELECT coalesce(max(version)::text, 'none') FROM schema_migrations" 2>/dev/null || echo unknown)
clickhouse_migrations: $($COMPOSE exec -T clickhouse clickhouse-client \
  --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" \
  --query "SELECT coalesce(toString(max(version)), 'none') FROM ${CLICKHOUSE_DB}.schema_migrations" 2>/dev/null || echo unknown)
MANIFEST

echo
echo "backup complete: $DEST"
ls -la "$DEST"
