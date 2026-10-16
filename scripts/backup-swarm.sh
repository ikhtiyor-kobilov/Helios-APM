#!/usr/bin/env bash
# Take, verify and rotate a backup of HELIOS on a Docker Swarm.
#
# Run on the node ClickHouse is pinned to (swarm-1), from a checkout of this
# repository, by hand or from cron:
#
#   17 3 * * *  cd /opt/helios && scripts/backup-swarm.sh /var/backups/helios >>/var/log/helios-backup.log 2>&1
#
# It is backup-rotate.sh with the stores reached the swarm way
# (scripts/swarm-compose). The credentials are read from the running services'
# own specs — where the deploy job put them from the CI/CD variables — so
# nothing secret is written to this node's disk, a crontab or a command line.
# That needs a manager node, which swarm-1 is.
set -euo pipefail

cd "$(dirname "$0")/.."

OUT="${1:?output directory, e.g. /var/backups/helios}"
export HELIOS_STACK="${HELIOS_STACK:-helios}"
export HELIOS_SWARM_NETWORK="${HELIOS_SWARM_NETWORK:-helios-backend}"

# service_env <service> <NAME>: one variable from a service's spec.
service_env() {
  docker service inspect --format '{{range .Spec.TaskTemplate.ContainerSpec.Env}}{{println .}}{{end}}' "$1" |
    sed -n "s/^$2=//p" | head -n1
}

ch_service="${HELIOS_STACK}-data_clickhouse"
pg_service="${HELIOS_STACK}-data_postgres"

export CLICKHOUSE_DB="$(service_env "$ch_service" CLICKHOUSE_DB)"
export CLICKHOUSE_USER="$(service_env "$ch_service" CLICKHOUSE_USER)"
export CLICKHOUSE_PASSWORD="$(service_env "$ch_service" CLICKHOUSE_PASSWORD)"
export POSTGRES_DB="$(service_env "$pg_service" POSTGRES_DB)"
export POSTGRES_USER="$(service_env "$pg_service" POSTGRES_USER)"
export POSTGRES_PASSWORD="$(service_env "$pg_service" POSTGRES_PASSWORD)"
# The server's own image, so the client's pg_dump is the server's version.
POSTGRES_IMAGE="$(docker service inspect --format '{{.Spec.TaskTemplate.ContainerSpec.Image}}' "$pg_service")"
export POSTGRES_IMAGE="${POSTGRES_IMAGE%@*}"

for name in CLICKHOUSE_DB CLICKHOUSE_USER CLICKHOUSE_PASSWORD POSTGRES_DB POSTGRES_USER POSTGRES_PASSWORD; do
  [ -n "${!name}" ] || { echo "backup-swarm: $name is not in the ${HELIOS_STACK}-data services' spec" >&2; exit 1; }
done

# The backups volume in deploy/swarm/data.yml is a named volume over a path
# the image does not have, so Docker creates it root-owned, and the server —
# which runs as the clickhouse user — cannot write its archive there: BACKUP
# fails with "Permission denied" on the .lock file. Handing the directory to
# that user is idempotent, so it is done on every run rather than remembered.
ch_container=$(docker ps -q --filter "label=com.docker.swarm.service.name=${ch_service}" | head -n1)
if [ -z "$ch_container" ]; then
  echo "backup-swarm: no ${ch_service} task runs on this node; run this on the ClickHouse node" >&2
  exit 1
fi
docker exec -u 0 "$ch_container" chown clickhouse:clickhouse /backups

export COMPOSE="$PWD/scripts/swarm-compose"
exec scripts/backup-rotate.sh "$OUT"
