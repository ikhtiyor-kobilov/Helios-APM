# Running HELIOS

This is the operator's document: how the stack is put together, what to turn
when it is unhappy, and how to find out why rather than guessing.

## The shape of a deployment

```
OTLP (4317 grpc, 4318 http) -> helios-collector -> ClickHouse
                                     |                  ^
                                     +-- WAL (disk)     |
                                                        |
browser -> helios (:8081 console, :8080 API) -----------+
                 |
                 +-> PostgreSQL   change log, control plane
```

Two binaries and two stores the code actually reads. Redis is started by the
stack and reserved for the query cache, but nothing in the read path uses it
yet: it is 48 MB of headroom, not a dependency.

The split between the planes is the point: query load must never throttle
ingest, so the collector owns the hot path and holds no query state, while the
read binary holds nothing that cannot be rebuilt and can be restarted at any
moment without losing a span.

`make up` starts all of it. The image is one build for both binaries and the
console; the migration runs as a one-shot container that the API waits for, so
the API never serves against a stale schema.

## Configuration

`.env` is the only source. The Makefile, both compose files and every container
read from it, and nothing is duplicated in a second place — if a knob is needed,
it goes into `.env.example` first, with the reasoning beside it.

The values that matter most on a small host:

| Knob | Why it matters |
|---|---|
| `HELIOS_BATCH_MAX_SPANS`, `HELIOS_BATCH_MAX_DELAY` | Together they decide how large a ClickHouse part is. At low span rates the delay is what fires, so it — not the span count — sets the part size. |
| `HELIOS_SERVICE_GRAPH_WINDOW`, and the collector's sweep interval | How long an unmatched span waits for the other half of its call, and how often the matcher writes what it gave up on. |
| `CLICKHOUSE_CPU_LIMIT` and the other `*_CPU_LIMIT`s | ClickHouse sizes its background pools from the cgroup when one exists and from the host's core count when it does not. |
| `*_HEALTHCHECK_INTERVAL` | Each check is a `docker exec`: a new process and a new namespace. Fourteen containers on a five-second rhythm is a permanent background load. |
| `HELIOS_API_CORS_ORIGINS` | `*` echoes every `Origin`. Convenient on a host whose address changes; set real origins when there is a stable name. |
| `HELIOS_PPROF_ADDR` | Empty turns profiling off, which is the default. See below. |

### What one wrong number does

The default of `HELIOS_BATCH_MAX_DELAY=1s` was, on a demo-sized workload,
roughly 53 spans per batch. ClickHouse received over 200 tiny parts a minute
and re-merged the same rows thousands of times to compact them — most of a core
spent on write amplification, on a host with four. Ten seconds took that down by
an order of magnitude and cost ten seconds of freshness in the console.

The lesson generalises: on this architecture the expensive mistakes are the ones
that produce many small writes, not the ones that produce large ones.

## Sizing

| Component | RAM |
|---|---|
| ClickHouse | ~1.2 GB |
| PostgreSQL | 160 MB |
| Redis | 48 MB |
| `helios` | 120 MB |
| `helios-collector` | 220 MB |
| Demo services and load generator | 280 MB |

About 2 GB for everything including the demo. Without the demo, half that. If
the box is under pressure, the demo service count is the first thing to reduce —
it exists to have something to look at, not to be load-bearing.

Disk is dominated by ClickHouse. Spans carry a seven-day TTL, and the rollups
are materialised views over them, so the steady-state size is a function of the
span rate and nothing else.

## Profiling

Both binaries can serve `net/http/pprof`, and neither does by default.

```bash
# in .env
HELIOS_PPROF_ADDR=127.0.0.1:6060

go tool pprof http://127.0.0.1:6060/debug/pprof/profile?seconds=30   # CPU
go tool pprof http://127.0.0.1:6060/debug/pprof/heap                 # heap
curl 'http://127.0.0.1:6060/debug/pprof/goroutine?debug=1' | head -50
```

It is a separate listener, never a route on the API. `/debug/pprof` hands out a
heap dump and the process command line, and a CPU profile holds its response
open for the length of the sample. The configuration is rejected at boot if the
address collides with the API, the console or either OTLP listener, because that
particular mistake would otherwise show up as one listener quietly failing to
bind.

Inside Docker the port is not published unless somebody publishes it, so
profiling a container is a deliberate act rather than an accident.

### Benchmarks

```bash
make bench                                   # everything
go test ./internal/otlp -run '^$' -bench Decode -benchmem
```

They are a comparison against the same code on the same machine, not a
throughput claim. Stop the demo stack first: on a loaded host the profile is
dominated by scheduler and GC time, and the numbers say more about the
neighbours than about the change under test.

The decode path and the service-graph matcher are the two that run per span; a
regression in either is a regression in the maximum ingest rate of the whole
system. The analysis benchmarks (`internal/intelligence`) run per question
instead, where the bar is a page load rather than a span rate — the Holt-Winters
fit is a grid search and costs on the order of 100 ms for a day of one-minute
buckets, which is why nothing re-fits on a poll.

## When something is wrong

| Symptom | First thing to check |
|---|---|
| Console shows no services | `make demo-traffic`. If spans are arriving, the window is the problem, not the data. |
| Spans arrive but the graph is empty | The graph needs client *and* server spans, matched within `HELIOS_SERVICE_GRAPH_WINDOW`. One uninstrumented side gives an inferred edge at best. |
| `/api/v1/rca` answers 503 | No analyzer: ClickHouse is unreachable. Check the API log at boot. |
| `/api/v1/changes` answers 503 | No control plane. PostgreSQL is down, and RCA is scoring without the deploy term — its `notes` will say so. |
| High host load, low span rate | Part churn. Look at `system.parts` in ClickHouse and at the batching knobs above. |
| The console stops updating | The live stream dropped. The header stops saying **live**, and the console falls back to polling on its own. |
| A container restarts in a loop | Memory limit. Every service has one in `.env`, and the small ones are deliberately tight. |

Useful one-liners:

```bash
make api-smoke        # every read endpoint with its status code
make demo-traffic     # what arrived in the last five minutes
make demo-graph       # the service graph as the collector inferred it
docker compose logs -f helios-api helios-collector
```

## Upgrades

The migration container runs `migrate` against both schemas before the API and
the collector start, and the API waits for it. A rolling upgrade is therefore:
build the image, `make up`, and let the one-shot migration gate the rest. There
is no separate migration step to forget.

Downgrades are not automatic. A migration that adds a column is safe to leave in
place; one that changes a sort key is not, and the schema is deliberately
single-tenant so that this stays true.

## Identity

Every endpoint but `/api/v1/health` needs a credential. There are two: a session
cookie, minted by `POST /api/v1/auth/login` and held by the console, and an API
key sent as `Authorization: Bearer hlsk_…`.

### First login

There is no default account and no default password. An instance nobody
bootstrapped serves the login screen and refuses every credential, and says so
in its startup log.

```bash
# set both in .env first
# HELIOS_BOOTSTRAP_EMAIL=you@example.com
# HELIOS_BOOTSTRAP_PASSWORD=<at least twelve characters>
make bootstrap
```

The same variables are read at start-up: if the `users` table is empty when the
API boots, the owner is created then, so a fresh `make up` needs no second step.
It never overwrites an account that already exists — an environment file that
leaked would otherwise be a takeover.

### A lost owner password

```bash
make reset-password    # rewrites HELIOS_BOOTSTRAP_EMAIL's password
```

Every session of that account ends. This is the only path that rewrites a
password without knowing the old one, and it is deliberately not reachable over
HTTP.

### Roles

| Role | Holds |
|---|---|
| `viewer` | reads: telemetry, changes, SLOs, alerts, incidents; may run RCA |
| `editor` | viewer, plus writing changes, services, SLOs, alerts and incidents, and posting telemetry |
| `admin` | editor, plus users, API keys, teams, channels, settings and the audit log |
| `owner` | admin, plus ownership transfer |

Roles are fixed. An admin cannot create or edit an owner, and nobody can change
their own role, deactivate themselves, or delete their own account: recovering
from that needs a database client.

### Teams and invitations

A second account arrives by invitation, not by a password read out over chat:
`POST /api/v1/admin/invitations`, or the Invitations tab, produces a link that
works once and lapses in a week. The link is shown in exactly one response, so
the console keeps it on screen until it is dismissed.

Teams are pure visibility groupings — they grant no permissions. Create one,
put people in it, and give it services; an account whose `scope_mode` is
`teams` then sees the union of its teams' services. The membership and service
lists are replaced wholesale rather than edited entry by entry, so two people
editing one team cannot merge into a state neither of them chose.

### Service scoping

A user whose `scope_mode` is `teams` sees only the services their teams are
bound to — service lists, the map, traces and RED series are all filtered in
the query rather than in the process. A named service outside the scope answers
404 rather than 403, because saying it exists but is not theirs still says it
exists. Admins and owners are never scoped: an operator who cannot see a
service cannot debug it.

### API keys

Issued from `POST /api/v1/admin/api-keys`, with scopes `ingest`, `read`,
`write` and `admin`. A key never grants more than the role of whoever created
it, and no key can transfer ownership. The plaintext is shown once, in the
response that creates it; afterwards only the eight-character prefix is
visible, which is enough to identify and revoke it.

`HELIOS_INGEST_REQUIRE_KEY` is off by default so that upgrading does not
silently stop a running collector. Turn it on once every sender has a key from
quick setup. Two things follow from switching it on: the collector needs
PostgreSQL to verify keys and refuses to start without it, and enforcement
covers OTLP over **HTTP** only — the gRPC receiver has no per-RPC credential
check yet, so a network that can reach port 4317 can still write spans.

Whether a key is required or not, a credential that *is* presented is always
checked. Accepting a wrong key silently is what makes "no data" unexplainable,
which is the thing quick setup exists to fix.

### Onboarding a service

Quick setup (`/setup` in the console) names a service, mints an ingest-scoped
key for it, renders the snippet for one of twelve targets with this instance's
endpoint already in it, and then watches. The panel distinguishes four
outcomes, from what the collector actually recorded rather than from a timeout:
the key is being refused, the payload cannot be read, telemetry is arriving
under a different service name, or nothing has reached HELIOS at all.

The endpoints it hands out are settings, not the listen address: set
`otlp_http_endpoint` and `otlp_grpc_endpoint` under Administration → Settings
to whatever a service on another host actually reaches this instance by.

### Retention

Administration → Settings carries two numbers: how long raw spans are kept, and
how long the per-minute rollups are. Saving them rewrites the TTL on the
ClickHouse tables immediately — the response names which ones — and the data
itself goes at the next background merge. Raw spans are the bulk of the disk;
the rollups draw every chart and are small enough to keep for months.

### Turning it off

`HELIOS_AUTH_ENABLED=false` serves every route to anyone who can reach it. It
exists for the local development loop and the integration suite, the API logs a
warning on every start while it is set, and it is not a supported production
setting.

## Security posture

- Every endpoint but `/api/v1/health` requires a session or an API key, and
  each route names the permission it needs. See **Identity** above.
- Passwords are Argon2id with the cost parameters stored beside each hash, so
  raising them re-hashes on next login rather than invalidating the table.
  Session tokens and API keys are stored only as SHA-256 digests.
- Cookie-authenticated writes carry a double-submit CSRF token; API keys are
  exempt, since a header credential is never sent ambiently by a browser.
- Failed logins lock an account after five attempts and are rate limited per
  client address, so neither grinding one account nor spraying many works.
- Every mutating request writes an audit row naming the actor, the route, the
  target and the status. The actor is kept as text as well as a foreign key, so
  a deleted user's actions still say who took them.
- `HELIOS_SESSION_COOKIE_SECURE` should be `true` wherever the console is
  reached over TLS. It is off by default because the stack is routinely reached
  over plain HTTP on a LAN address.
- Bodies are capped: 16 MiB for OTLP, 64 KiB for the JSON POSTs, 4 KiB for
  credentials.
- List endpoints cap `limit` at 1000 and series at 5000 buckets, so no single
  URL can ask ClickHouse for the whole retention window.
- Every response carries `nosniff`, `no-referrer` and `DENY`; the console
  document adds a content security policy that allows its own bundle and
  nothing else.
- Profiling is off unless configured, and cannot share a port with a public
  listener.
