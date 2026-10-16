#!/usr/bin/env bash
# Take a backup, prove it restores, and keep the newest few.
#
# This is `make backup` followed by `make backup-verify` on what it just
# wrote, for a host with no make and for a scheduler: a backup nobody has
# restored is a hope, and one that is verified the moment it is taken is the
# cheapest place to find out it is not.
#
# Usage: scripts/backup-rotate.sh [output-dir]
#   output-dir defaults to HELIOS_BACKUP_DIR from .env.
#   HELIOS_BACKUP_KEEP (default 7) is how many verified backups are kept.
#
# Only directories named like a backup stamp (20260927T081810Z) are ever
# removed, and only after the new one has verified.
set -euo pipefail

cd "$(dirname "$0")/.."

env_value() {
  # The value of one key from .env, without sourcing it: .env is written for
  # compose, not for a shell.
  grep -E "^$1=" .env | tail -n1 | cut -d= -f2- | tr -d '\r'
}

OUT="${1:-$(env_value HELIOS_BACKUP_DIR)}"
KEEP="${HELIOS_BACKUP_KEEP:-7}"

# Whatever the caller already set wins: backup-cluster.sh sets every one of
# these from the cluster's service specs, and .env holds the compose values.
export COMPOSE="${COMPOSE:-docker compose --env-file .env -f docker-compose.yml}"
export POSTGRES_DB="${POSTGRES_DB:-$(env_value POSTGRES_DB)}"
export POSTGRES_USER="${POSTGRES_USER:-$(env_value POSTGRES_USER)}"
export CLICKHOUSE_DB="${CLICKHOUSE_DB:-$(env_value CLICKHOUSE_DB)}"
export CLICKHOUSE_USER="${CLICKHOUSE_USER:-$(env_value CLICKHOUSE_USER)}"
export CLICKHOUSE_PASSWORD="${CLICKHOUSE_PASSWORD:-$(env_value CLICKHOUSE_PASSWORD)}"

scripts/backup.sh "$OUT"

latest="$(ls -1d "$OUT"/[0-9]*T[0-9]*Z 2>/dev/null | sort | tail -n1)"
[ -n "$latest" ] || { echo "no backup found in $OUT after taking one" >&2; exit 1; }

scripts/backup-verify.sh "$latest"

# Newest first; everything past KEEP goes.
ls -1d "$OUT"/[0-9]*T[0-9]*Z 2>/dev/null | sort -r | tail -n +"$((KEEP + 1))" | while read -r old; do
  echo "removing old backup $old"
  rm -rf -- "$old"
done

echo "backup verified and rotated: $latest (keeping $KEEP)"
