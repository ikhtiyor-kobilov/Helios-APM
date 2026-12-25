#!/usr/bin/env bash
# Restore a backup taken by scripts/backup.sh into a running stack.
#
# It refuses in three cases, and each one is a way a restore turns a recoverable
# outage into an unrecoverable one:
#
#   * the archives do not match the digests in the manifest — a truncated dump
#     restores "successfully" and silently drops whatever came after the cut;
#   * the backup's schema is newer than the code that would run on top of it —
#     the binary then queries columns the restored tables do not have;
#   * the instance already holds data — --force is the operator saying they
#     meant to overwrite it, and the difference between "the disaster" and "the
#     recovery" is whether anyone meant it.
#
# Usage: scripts/restore.sh <backup-dir> [--force]
set -euo pipefail

SRC="${1:?backup directory, e.g. /var/backups/sirius/20260908T101500Z}"
FORCE="${2:-}"
COMPOSE="${COMPOSE:-docker compose}"

: "${POSTGRES_DB:?POSTGRES_DB is required}"
: "${POSTGRES_USER:?POSTGRES_USER is required}"
: "${CLICKHOUSE_DB:?CLICKHOUSE_DB is required}"
: "${CLICKHOUSE_USER:?CLICKHOUSE_USER is required}"
: "${CLICKHOUSE_PASSWORD:?CLICKHOUSE_PASSWORD is required}"

[ -f "$SRC/postgres.dump" ]  || { echo "missing $SRC/postgres.dump" >&2; exit 1; }
[ -f "$SRC/clickhouse.zip" ] || { echo "missing $SRC/clickhouse.zip" >&2; exit 1; }
[ -f "$SRC/manifest.txt" ]   || { echo "missing $SRC/manifest.txt: refusing an unidentifiable backup" >&2; exit 1; }

echo "==> restoring from $SRC"
cat "$SRC/manifest.txt"
echo

field() { sed -n "s/^$1: *//p" "$SRC/manifest.txt"; }

# ---------------------------------------------------------------- integrity --
# Older manifests carry no digests. A missing digest is not treated as a pass:
# it is reported, so that "verified" always means something was checked.
for half in postgres:postgres.dump clickhouse:clickhouse.zip; do
  name="${half%%:*}"; file="${half##*:}"
  want=$(field "${name}_sha256")
  if [ -z "$want" ]; then
    echo "!! $file: manifest carries no digest, integrity unverified" >&2
    continue
  fi
  got=$(sha256sum "$SRC/$file" | cut -d' ' -f1)
  if [ "$want" != "$got" ]; then
    cat >&2 <<MSG
$file does not match the manifest
  expected: $want
  actual:   $got

The archive was truncated or altered after it was taken. Restoring it would
apply whatever survived and report success. Refusing.
MSG
    exit 1
  fi
  echo "ok  $file matches its digest"
done

# ------------------------------------------------------------ schema window --
# CODE_*_MIGRATIONS is the highest migration this checkout ships, passed in by
# the Makefile. A backup at or below it restores and then migrates forward,
# which is the ordinary upgrade path. A backup above it cannot: the tables would
# carry columns the running binary has never heard of, and the failure surfaces
# as query errors long after the restore reported success.
check_window() {
  local name="$1" have="$2" code="$3"
  [ -n "$code" ] || return 0
  case "$have" in ''|none|unknown) echo "!! $name: manifest records '$have', schema unverified" >&2; return 0 ;; esac
  if [ "$have" -gt "$code" ]; then
    cat >&2 <<MSG
$name schema in the backup is newer than this checkout
  backup: $have
  code:   $code

This code cannot serve that schema. Check out the revision the backup was taken
from and restore there. Refusing.
MSG
    exit 1
  fi
  if [ "$have" -lt "$code" ]; then
    echo "ok  $name at $have, code at $code — run 'make migrate' after the restore"
  else
    echo "ok  $name at $have, level with the code"
  fi
}
check_window postgres   "$(field postgres_migrations)"   "${CODE_POSTGRES_MIGRATIONS:-}"
check_window clickhouse "$(field clickhouse_migrations)" "${CODE_CLICKHOUSE_MIGRATIONS:-}"
echo

ch() {
  $COMPOSE exec -T clickhouse clickhouse-client \
    --user "$CLICKHOUSE_USER" --password "$CLICKHOUSE_PASSWORD" "$@"
}

# ------------------------------------------------------------- empty check --
# "Empty" is what `make reset && make up` leaves: the migrations have created
# every table and the bootstrap has created the one owner, and nothing has
# arrived yet. So it is judged by what a live instance has and a fresh one does
# not — more than the bootstrap owner in PostgreSQL, or any span, log or metric
# row in ClickHouse — rather than by tables existing. Counting tables made the
# documented drill (reset, up, restore) refuse every time without --force,
# which trained the --force habit the check exists to prevent.
users=$($COMPOSE exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" \
  -tAc "SELECT count(*) FROM users" 2>/dev/null || echo 0)
rows=$(ch --query "SELECT sum(total_rows) FROM system.tables WHERE database = '${CLICKHOUSE_DB}' AND name IN ('spans', 'logs', 'metrics')" 2>/dev/null || echo 0)
users=$(echo "$users" | tr -dc '0-9'); rows=$(echo "$rows" | tr -dc '0-9')

if { [ "${users:-0}" -gt 1 ] || [ "${rows:-0}" -gt 0 ]; } && [ "$FORCE" != "--force" ]; then
  cat >&2 <<MSG
refusing to restore over an instance that already has data
  postgres users:      $users (a fresh stack has its one bootstrap owner)
  clickhouse rows:     $rows (spans, logs and metrics)

Restore into an empty stack (make reset, then make up), or pass FORCE=--force to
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
# The profile caps a query at 30 s, which is for the console's reads: a dump of a
# grown database takes longer, and was cut off half way.
ch --max_execution_time 0 --query "RESTORE DATABASE ${CLICKHOUSE_DB} FROM File('/backups/${STAMP}.zip')"
$COMPOSE exec -T clickhouse rm -f "/backups/${STAMP}.zip"

echo "==> PostgreSQL"
# --clean --if-exists rather than a dropped database: the role, the extensions
# and the connection the restore itself is using all live outside the dump.
$COMPOSE exec -T postgres pg_restore -U "$POSTGRES_USER" -d "$POSTGRES_DB" \
  --clean --if-exists --no-owner < "$SRC/postgres.dump"

echo
echo "restore complete."
echo "Restart the API and collector so they reconnect: make down && make up"
