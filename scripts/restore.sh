#!/usr/bin/env bash
# Restore a backup taken by scripts/backup.sh into a running stack.
#
# It refuses a non-empty database unless --force is given. That is the whole
# safety story: a restore is the one operation that destroys data on purpose,
# and the difference between "the disaster" and "the recovery" is whether the
# operator meant it.
#
# Usage: scripts/restore.sh <backup-dir> [--force]
set -euo pipefail

SRC="${1:?backup directory, e.g. /var/backups/helios/20260908T101500Z}"
FORCE="${2:-}"
COMPOSE="${COMPOSE:-docker compose}"

: "${POSTGRES_DB:?POSTGRES_DB is required}"
: "${POSTGRES_USER:?POSTGRES_USER is required}"
: "${CLICKHOUSE_DB:?CLICKHOUSE_DB is required}"
: "${CLICKHOUSE_USER:?CLICKHOUSE_USER is required}"
: "${CLICKHOUSE_PASSWORD:?CLICKHOUSE_PASSWORD is required}"

[ -f "$SRC/postgres.dump" ]   || { echo "missing $SRC/postgres.dump" >&2; exit 1; }
[ -f "$SRC/clickhouse.zip" ]  || { echo "missing $SRC/clickhouse.zip" >&2; exit 1; }

echo "==> restoring from $SRC"
[ -f "$SRC/manifest.txt" ] && cat "$SRC/manifest.txt"

ch() {
  $COMPOSE exec -T clickhouse clickhouse-client \
    --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" "$@"
}

# "Empty" is judged by the control plane's users table and by ClickHouse holding
# the database at all. A stack that has never been bootstrapped has neither, and
# that is the only state a restore is unambiguously safe in.
users=$($COMPOSE exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" \
  -tAc "SELECT count(*) FROM users" 2>/dev/null || echo 0)
tables=$(ch --query "SELECT count(*) FROM system.tables WHERE database = '${CLICKHOUSE_DB}'" 2>/dev/null || echo 0)

if { [ "${users:-0}" -gt 0 ] || [ "${tables:-0}" -gt 0 ]; } && [ "$FORCE" != "--force" ]; then
  cat >&2 <<MSG
refusing to restore over an instance that already has data
  postgres users:     $users
  clickhouse tables:  $tables

Restore into an empty stack (make reset, then make up), or pass --force to
overwrite what is there. --force is not reversible.
MSG
  exit 1
fi

STAMP="restore-$(date -u +%Y%m%dT%H%M%SZ)"

echo "==> ClickHouse"
# The database is dropped first: RESTORE will not merge into existing tables,
# and a partial restore beside live tables is the state nobody can reason about.
ch --query "DROP DATABASE IF EXISTS ${CLICKHOUSE_DB}"
$COMPOSE cp "$SRC/clickhouse.zip" "clickhouse:/backups/${STAMP}.zip"
ch --query "RESTORE DATABASE ${CLICKHOUSE_DB} FROM File('/backups/${STAMP}.zip')"
$COMPOSE exec -T clickhouse rm -f "/backups/${STAMP}.zip"

echo "==> PostgreSQL"
# --clean --if-exists rather than a dropped database: the role, the extensions
# and the connection the restore itself is using all live outside the dump.
$COMPOSE exec -T postgres pg_restore -U "$POSTGRES_USER" -d "$POSTGRES_DB" \
  --clean --if-exists --no-owner < "$SRC/postgres.dump"

echo
echo "restore complete."
echo "Restart the API and collector so they reconnect: make down && make up"
