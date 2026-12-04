#!/usr/bin/env bash
# Deploy HELIOS to a Docker Swarm.
#
#   HELIOS_IMAGE=registry.example.com/ikhtiyor/heliosapm:abc1234 \
#   HELIOS_CONSOLE_IMAGE=registry.example.com/ikhtiyor/heliosapm/console:abc1234 \
#   deploy/swarm/deploy.sh
#
# Run by the GitLab `deploy:api` job on the deploy runner of HELIOS_DATA_NODE; by hand
# on that node, or anywhere with DOCKER_HOST=ssh://ikhtiyor@192.0.2.108. In order:
#
#   1. build the environment: CI/CD variables, production.env, .env
#   2. refuse development passwords
#   3. create the overlay network if it is missing
#   4. deploy the storage stack and wait for it
#   5. run `helios migrate` with the new image, on that network
#   6. deploy the application stack and wait for it to converge
#   7. deploy the host agent stack, when HELIOS_AGENT_ENABLED is true
#
# The migration runs before the new binaries start and after storage is up,
# which is the order docker-compose.yml expresses with depends_on and a swarm
# stack cannot. If it fails, nothing the users reach has changed yet.

set -euo pipefail

cd "$(dirname "$0")/../.."

: "${HELIOS_IMAGE:?set HELIOS_IMAGE to the full image reference to deploy}"
: "${HELIOS_CONSOLE_IMAGE:?set HELIOS_CONSOLE_IMAGE to the console image reference to deploy}"

# --- 1. environment ------------------------------------------------------------

# Reads KEY=VALUE lines the way compose reads .env, closely enough for the
# files in this repository: comments and blank lines skipped, surrounding
# quotes removed, an unquoted ` #` starts a comment. A name already in the
# environment is kept, which is what puts the CI/CD variables on top.
load_env() {
    local file=$1 line key val
    [ -f "$file" ] || return 0
    while IFS= read -r line || [ -n "$line" ]; do
        line=${line%$'\r'}
        [[ $line =~ ^[[:space:]]*(#|$) ]] && continue
        line=${line#export }
        [[ $line == *=* ]] || continue
        key=${line%%=*}
        val=${line#*=}
        [[ $key =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] || continue
        if [[ $val =~ ^\"(.*)\"$ || $val =~ ^\'(.*)\'$ ]]; then
            val=${BASH_REMATCH[1]}
        else
            val=${val%%[[:space:]]#*}
            val=${val%"${val##*[![:space:]]}"}
        fi
        [[ -v $key ]] && continue
        export "$key=$val"
    done <"$file"
}

load_env deploy/swarm/production.env
load_env .env

# deploy:api leaves the console on the image it runs (deploy:console owns it);
# the first deploy, with no console yet, takes HELIOS_CONSOLE_IMAGE.
if [ "${HELIOS_KEEP_CONSOLE:-false}" = true ] &&
    running=$(docker service inspect --format '{{.Spec.TaskTemplate.ContainerSpec.Image}}' "${HELIOS_STACK}_console" 2>/dev/null); then
    export HELIOS_CONSOLE_IMAGE=$running
fi

export HELIOS_API_REPLICAS=${HELIOS_API_REPLICAS:-1}
export HELIOS_CONSOLE_REPLICAS=${HELIOS_CONSOLE_REPLICAS:-1}
# The console network always comes first: every browser request reaches the
# API from a console task, and the login limiter must see past it. Built here
# because a stack file has no conditional interpolation.
: "${HELIOS_CONSOLE_NETWORK_SUBNET:?HELIOS_CONSOLE_NETWORK_SUBNET is not set}"
export HELIOS_API_TRUSTED_PROXIES="${HELIOS_CONSOLE_NETWORK_SUBNET}${HELIOS_API_TRUSTED_PROXIES:+,$HELIOS_API_TRUSTED_PROXIES}"

# Swarm configs are immutable, so their names carry the content hash.
HELIOS_CH_CONFIG_REV=$(cat deploy/clickhouse/config.d/helios.xml \
    deploy/clickhouse/config.d/backups.xml \
    deploy/clickhouse/users.d/helios.xml | sha256sum | cut -c1-12)
export HELIOS_CH_CONFIG_REV
HELIOS_AGENT_CONFIG_REV=$(sha256sum deploy/agent/otel-agent.yaml | cut -c1-12)
export HELIOS_AGENT_CONFIG_REV
export OTEL_AGENT_IMAGE=${OTEL_AGENT_IMAGE:-otel/opentelemetry-collector-contrib:0.120.0}

# --- 2. secrets ----------------------------------------------------------------

for name in CLICKHOUSE_PASSWORD POSTGRES_PASSWORD HELIOS_BOOTSTRAP_PASSWORD; do
    case "${!name:-}" in
        '' | helios_dev | helios-change-me)
            echo "refusing to deploy: $name still has the development value from .env." >&2
            echo "Set it as a masked, protected CI/CD variable in GitLab." >&2
            exit 1
            ;;
    esac
done

# The API creates the owner from this at start and exits if it is refused, so
# a short one is a crash loop on every replica rather than a login problem.
if [ "${#HELIOS_BOOTSTRAP_PASSWORD}" -lt 12 ]; then
    echo "refusing to deploy: HELIOS_BOOTSTRAP_PASSWORD is ${#HELIOS_BOOTSTRAP_PASSWORD} characters; the API needs at least 12." >&2
    exit 1
fi

# The token the nodes pull with outlives this job: --with-registry-auth hands
# it to the swarm, which uses it again whenever it reschedules a task. A
# CI_JOB_TOKEN would be dead by then, so production sets a deploy token in
# DEPLOY_REGISTRY_USER/PASSWORD; the job token is only the fallback.
registry_user=${DEPLOY_REGISTRY_USER:-${CI_REGISTRY_USER:-}}
if [ -n "$registry_user" ] && [ -n "${CI_REGISTRY:-}" ]; then
    if ! printf '%s' "${DEPLOY_REGISTRY_PASSWORD:-${CI_REGISTRY_PASSWORD:-}}" |
        docker login --username "$registry_user" --password-stdin "${CI_REGISTRY:?CI_REGISTRY is not set}"; then
        echo "registry login as '$registry_user' was refused. A deploy token needs the read_registry" >&2
        echo "scope, and DEPLOY_REGISTRY_USER/PASSWORD must be the username and token of the same one." >&2
        exit 1
    fi
fi

data_stack="${HELIOS_STACK}-data"
app_stack="${HELIOS_STACK}"

echo "deploying $HELIOS_IMAGE and $HELIOS_CONSOLE_IMAGE to stack $app_stack on $(docker info --format '{{.Name}}')"

# --detach=false waits until every service has converged, which a service
# that never converges — a first deploy that crash-loops has nothing to roll
# back to — never does: the job, and with it the production resource group,
# would hang until GitLab's job timeout. So the wait is bounded, and on
# timeout the job says why.
converge_timeout=${HELIOS_CONVERGE_TIMEOUT:-900}

stack_deploy() {
    local file=$1 stack=$2 svc
    shift 2
    if timeout "$converge_timeout" docker stack deploy --with-registry-auth --detach=false "$@" -c "$file" "$stack"; then
        return 0
    fi
    echo "stack $stack did not converge within ${converge_timeout}s" >&2
    for svc in $(docker stack services --format '{{.Name}}' "$stack"); do
        echo "--- $svc" >&2
        docker service ps --no-trunc --format '{{.Node}} {{.CurrentState}} {{.Error}}' "$svc" | head -3 >&2
        docker service logs --raw --tail 5 "$svc" >&2 2>&1 || true
    done
    exit 1
}

# --- 3. network ----------------------------------------------------------------

if ! docker network inspect "$HELIOS_SWARM_NETWORK" >/dev/null 2>&1; then
    opts=()
    [ "${HELIOS_SWARM_NETWORK_ENCRYPTED:-false}" = true ] && opts+=(--opt encrypted)
    # Attachable, so the migration container below can join it.
    docker network create --driver overlay --attachable "${opts[@]}" "$HELIOS_SWARM_NETWORK"
fi

# --- 4. storage ----------------------------------------------------------------

stack_deploy deploy/swarm/data.yml "$data_stack"

# --- 5. migrate ----------------------------------------------------------------

# ClickHouse can take minutes to answer on a cold node, and the migration is
# idempotent, so it is simply retried until storage is ready. The values go in
# by name (`-e NAME`), so no password is ever on a command line.
export HELIOS_CLICKHOUSE_ADDR="${CLICKHOUSE_SERVICE_HOST}:${CLICKHOUSE_NATIVE_PORT}"
export HELIOS_CLICKHOUSE_DATABASE="$CLICKHOUSE_DB"
export HELIOS_CLICKHOUSE_USER="$CLICKHOUSE_USER"
export HELIOS_CLICKHOUSE_PASSWORD="$CLICKHOUSE_PASSWORD"
export HELIOS_POSTGRES_HOST="$POSTGRES_SERVICE_HOST"
export HELIOS_POSTGRES_PORT="$POSTGRES_PORT"
export HELIOS_POSTGRES_DATABASE="$POSTGRES_DB"
export HELIOS_POSTGRES_USER="$POSTGRES_USER"
export HELIOS_POSTGRES_PASSWORD="$POSTGRES_PASSWORD"
export HELIOS_POSTGRES_SSLMODE="$POSTGRES_SSLMODE"

migrate() {
    docker run --rm --network "$HELIOS_SWARM_NETWORK" \
        --label io.helios.role=self \
        --memory "$HELIOS_MIGRATE_MEMORY_LIMIT" \
        -e HELIOS_CLICKHOUSE_ADDR -e HELIOS_CLICKHOUSE_DATABASE \
        -e HELIOS_CLICKHOUSE_USER -e HELIOS_CLICKHOUSE_PASSWORD \
        -e HELIOS_CLICKHOUSE_DIAL_TIMEOUT \
        -e HELIOS_POSTGRES_HOST -e HELIOS_POSTGRES_PORT -e HELIOS_POSTGRES_DATABASE \
        -e HELIOS_POSTGRES_USER -e HELIOS_POSTGRES_PASSWORD -e HELIOS_POSTGRES_SSLMODE \
        -e HELIOS_LOG_LEVEL -e HELIOS_LOG_FORMAT \
        "$HELIOS_IMAGE" /usr/local/bin/helios migrate
}

for attempt in $(seq 1 30); do
    if out=$(migrate 2>&1); then
        printf '%s\n' "$out"
        break
    fi
    printf '%s\n' "$out"
    # A refused password is not storage still starting, and no retry fixes it:
    # the stores keep the password they were initialised with, so a changed
    # CI/CD variable has to be matched in the database (or put back).
    if grep -qE 'password authentication failed|Authentication failed|AUTHENTICATION_FAILED' <<<"$out"; then
        echo "a store refused the password: the CI/CD variable no longer matches the one its volume was created with." >&2
        echo "Put the old value back, or set the new one in the store (deploy/swarm/README.md, 'Parolni o'zgartirish')." >&2
        exit 1
    fi
    if [ "$attempt" -eq 30 ]; then
        echo "migration failed after $attempt attempts; the application was not touched" >&2
        exit 1
    fi
    echo "migration attempt $attempt failed, storage may still be starting; retrying in 10s"
    sleep 10
done

# --- 6. application --------------------------------------------------------------

# An update that fails its healthcheck is rolled back by the swarm
# (failure_action: rollback); a first deploy that fails hits the bound above.
stack_deploy deploy/swarm/app.yml "$app_stack" --prune

# A rolled-back update still "converges", onto the old image. Say so.
failed=0
for svc in collector api console; do
    state=$(docker service inspect --format '{{if .UpdateStatus}}{{.UpdateStatus.State}}{{end}}' "${app_stack}_${svc}")
    image=$(docker service inspect --format '{{.Spec.TaskTemplate.ContainerSpec.Image}}' "${app_stack}_${svc}")
    echo "${app_stack}_${svc}: ${state:-created} ${image%@*}"
    case "$state" in
        rollback_*) failed=1 ;;
    esac
done
if [ "$failed" -ne 0 ]; then
    echo "a service was rolled back to its previous image; see docker service ps --no-trunc" >&2
    exit 1
fi

docker stack services "$app_stack"

# --- 7. host agent -----------------------------------------------------------------

# After the application, so the collector it sends to is already there. A
# failure here does not undo the deploy above: HELIOS runs without it, and
# /infrastructure says no host reports.
if [ "${HELIOS_AGENT_ENABLED:-false}" = true ]; then
    stack_deploy deploy/swarm/agent.yml "${HELIOS_STACK}-agent" --prune
    docker stack services "${HELIOS_STACK}-agent"
fi
