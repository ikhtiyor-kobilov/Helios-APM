# The SIRIUS API

Everything the console does, it does through these endpoints. They are REST and
JSON, they are stable within a release, and they are meant to be usable from a
shell during an incident — which is why every one of them answers a `curl` with
no headers beyond `Accept`.

Durations are nanoseconds and carry an `_ns` suffix. Timestamps are RFC 3339 in
UTC. Nothing is converted on the way out: the API sends what it stored.

The machine-readable contract — every path, method, path parameter and
permission — is [`openapi.json`](openapi.json), generated from the route table
and checked against it by `TestOpenAPI_DescribesExactlyTheRegisteredRoutes`.
This file is where the bodies and the reasons are.

The API listens on `:8080` (`SIRIUS_API_HOST_PORT`). The same handler is mounted
under `/api/` on the console listener (`:8081`), so the console calls its own
origin and needs no CORS entry per address it is published on.

## The shape of every request

| Parameter | Applies to | Meaning |
|---|---|---|
| `from`, `to` | every read endpoint | RFC 3339 or a Unix timestamp in seconds. Defaults to the last 15 minutes. |
| `env` | every read endpoint | `deployment.environment.name`. Absent means every environment. |

The window may not exceed seven days — the span TTL — because a wider range
cannot return more data but can make ClickHouse read every partition to prove
it. `from` must be before `to`.

There is no `range` parameter. The console's `?range=1h` lives in the page
address and is turned into `from` and `to` before the API is called; sent to
the API it is ignored like any unknown parameter, and the answer covers the
default 15 minutes.

## The shape of every failure

```json
{ "error": { "code": "bad_request", "message": "step must be positive", "request_id": "3bc93e6da3c45460c9f432e2" } }
```

Every response carries `X-Request-ID`, and every error repeats it as
`request_id`; the access log and the error log line carry the same id. A
caller's own `X-Request-ID` is kept when it is a plain token of at most 64
characters (letters, digits, `-`, `_`, `.`), and replaced otherwise.

| Code | Status | When |
|---|---|---|
| `bad_request` | 400 | A parameter is missing, malformed, or past a limit. The message names the parameter. |
| `unauthenticated` | 401 | No credential, or one that no longer resolves. The response carries `WWW-Authenticate`. |
| `forbidden` | 403 | A valid principal without the permission. The message names the permission. |
| `csrf_token_mismatch` | 403 | A cookie-authenticated write without a matching `X-Sirius-CSRF` header. |
| `rate_limited` | 429 | Too many login attempts from one address. |
| `not_found` | 404 | The trace aged out, or the service emitted no spans in the window. |
| `method_not_allowed` | 405 | Right path, wrong verb. |
| `query_budget` | 422 | The question reads more rows than one request may (`SIRIUS_CLICKHOUSE_MAX_ROWS_TO_READ`, two billion by default). Narrow the window, the service or the filters. |
| `query_timeout` | 503 | ClickHouse stopped the read at `CH_MAX_EXECUTION_TIME`. Depends on load: the same question may pass a minute later. |
| `unavailable` | 503 | The endpoint needs a component this deployment does not have — the change log without PostgreSQL, RCA without an analyzer. |
| `internal` | 500 | Anything else. The detail is in the process log, not the response: a store error carries connection strings and table names. |

A 503 is deliberately not an empty success. "Nothing was deployed" and "nobody
told us what was deployed" are different claims, and the console shows them
differently.

## Authentication

Every endpoint but `/api/v1/health` needs a credential.

```bash
# a session, as the console holds one
curl -c jar -X POST localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"you@example.com","password":"…"}'
curl -b jar localhost:8080/api/v1/services

# an API key, as a machine holds one
curl -H 'Authorization: Bearer srsk_…' localhost:8080/api/v1/services
```

A write authenticated by cookie must echo the `sirius_csrf` cookie in an
`X-Sirius-CSRF` header. A write authenticated by key does not: a header
credential is never sent ambiently by a browser, so there is nothing to forge.

Each route names one permission. The four roles are cumulative — `viewer`,
`editor`, `admin`, `owner` — and `GET /api/v1/auth/me` returns exactly what the
calling principal holds, which is what the console renders its navigation from.

A user whose `scope_mode` is `teams` sees only their teams' services. Lists are
filtered; a named service outside the scope answers 404, because saying it
exists but is not theirs still says it exists. Admins and owners are never
scoped.

What would name another service is left out of the answer rather than refused:
a trace whose root is elsewhere has an empty `root_service` and
`root_operation`, an error has no `transaction`, root cause analyses drop the
candidates outside the scope and say how many in `notes`, `GET /admin/teams`
lists the caller's own teams, and everything under `/incidents/{id}` that comes
from the investigation is computed again within the scope. The first such
request for an incident therefore takes as long as an investigation does.

## Endpoints

### `GET /api/v1/health` and `GET /api/v1/ready`

Both public. `/health` is liveness — the process is up — and always `200`
while it is; it also reports the stored pillars and the collector's
`sampling` setting (`{"enabled": true, "probability": 0.1}`), which the
console uses to say that trace lists and request grades are a sample.

`/ready` is readiness, dependency by dependency, each under a two-second
timeout, and `503` while one is down:

```json
{ "status": "unavailable", "version": "…",
  "checks": [ { "name": "clickhouse", "ok": false, "latency_ms": 2000, "error": "did not answer" },
              { "name": "postgres", "ok": true, "latency_ms": 0.8 } ] }
```

Point a load balancer and an outside monitor at `/ready`; keep the container
healthcheck on `/health`, or a ClickHouse restart becomes an API restart loop.

### `GET /api/v1/system`

`settings:read`. SIRIUS's own health, each section read on its own so one
failing costs only that section (`storage_error`, `control_plane_error` and
`notifications_error` replace a section that could not be read):

- `ready` — the `/ready` checks;
- `workers` — the alert evaluator, investigation worker and deploy verdict:
  `leader` (this replica held the lock on its last tick),
  `runs`, `failures`, `last_success`, `last_duration_ms`, `last_error`;
- `api` — per registered route since this replica started: `count`, `errors`
  (5xx), `client_errors`, `mean_ms`, `max_ms`; `active_streams`;
- `storage` — ClickHouse disks, active parts, merges, mutations, table sizes,
  and the collector's last `sirius.pipeline.*` report per stream (only with
  `SIRIUS_SELF_METRICS_ENABLED=true`);
- `control_plane` — PostgreSQL pool use, waits for a connection, the oldest
  open transaction and requests waiting on a lock;
- `notifications` — failed deliveries among the last 200.

### `POST /api/v1/auth/login`

`{"email": "…", "password": "…"}`. Sets `sirius_session` (HttpOnly) and
`sirius_csrf` (readable), and returns the principal. Rate limited per client
address; an unknown address and a wrong password give byte-identical answers.

### `POST /api/v1/auth/logout`

Public and idempotent: a browser holding a dead cookie is exactly the one that
needs to log out. Clears both cookies. `204`.

### `GET /api/v1/auth/me`

```json
{
  "user": { "id": 1, "email": "you@example.com", "display_name": "You",
            "role": "admin", "kind": "user" },
  "permissions": ["alerts:read", "apikeys:read", "…"],
  "scope": { "mode": "all", "services": [] },
  "auth_enabled": true,
  "first_password": false
}
```

`first_password` is true while the account still signs in with the password
`SIRIUS_BOOTSTRAP_PASSWORD` created it with; the console asks for it to be
changed.

### `POST /api/v1/auth/password`

`{"current_password": "…", "new_password": "…"}`. Ends every other session of
that account and keeps the current one. `204`.

### `GET|POST /api/v1/auth/whats-new`

The newest "What's new" entry this person has seen: `GET` answers `{"seen": 7}`,
or `{"seen": null}` for an account that has never opened the console. `POST`
takes `{"seen": 7}` and answers `204`; the mark only moves forward, so a tab on
an older release cannot move it back. Needs no permission beyond being signed
in, because the mark is the caller's own; an API key answers `403`. The entries
themselves ship in the console (`web/console/src/whatsnew/entries.ts`).

### `GET|DELETE /api/v1/auth/sessions`, `DELETE /api/v1/auth/sessions/{id}`

The caller's own live sessions, one marked `current`. Another user's id answers
404 rather than 403, so ids cannot be enumerated. `DELETE` without an id ends
every one but the current. An API key has no sessions and answers 403, its
creator's included.

### `GET|POST /api/v1/admin/users`, `PATCH|DELETE /api/v1/admin/users/{id}`

`users:read` and `users:write`. An actor may not create, edit or delete an
account that outranks theirs, and may not change their own role, deactivate
themselves, or delete themselves. Deactivating or deleting an account ends its
sessions.

### `GET /api/v1/admin/security`, `POST /api/v1/admin/security/sign-out-idle`

`users:read` to read, `users:write` to act. `GET` answers the admin home's
security card: `without_2fa` lists the active owners and administrators who
sign in with a password alone, and `sessions` counts the valid sessions and
how many of them nobody has used for seven days. `POST …/sign-out-idle` ends
those idle sessions on every account except the caller's own and answers
`{"signed_out": n}`.

### `GET|POST /api/v1/admin/api-keys`, `DELETE /api/v1/admin/api-keys/{id}`

`apikeys:read` and `apikeys:write`. `POST` takes
`{"name": "collector", "scopes": ["ingest"], "expires_at": null}` and answers
with the key **and** its plaintext under `key_shown_once` — the only response
that ever carries it. Scopes are `ingest`, `read`, `write`, `admin`; a key
never grants more than the role of whoever issued it, and none grants
ownership transfer.

`POST` also takes `quota_rps` and `quota_bytes_per_minute`, the per-key ingest
limits. Both default to `0`, which is unlimited — the state of every key issued
before phase 18, because an upgrade must not start refusing traffic that was
flowing yesterday. A key over its limit is answered `429` with a `Retry-After`
by the collector, and the refusal is counted as the `quota_rejected` ingest
outcome so the setup panel can name the key rather than showing a service that
mysteriously stopped.

### `GET|POST /api/v1/admin/invitations`, `DELETE /api/v1/admin/invitations/{id}`

`users:read` and `users:write`. `POST` takes `{"email": "…", "role": "editor",
"ttl_hours": 0}` — zero means the default week — and answers with the
invitation and the link under `link_shown_once`, which is the only response
that carries the token. An actor may not invite a role above their own, and may
not invite an address that already has an account.

### `GET /api/v1/invitations/{token}` — public

What the link is for: the address it was sent to, the role it grants, and when
it lapses. Every failure — unknown, expired, already spent — is the same 404,
so the endpoint cannot be used to confirm a guessed token.

### `POST /api/v1/invitations/{token}/accept` — public

`{"display_name": "…", "password": "…"}`. Creates the account at the role the
invitation carries — never one named in the payload — and spends the token. It
mints no session: the new account signs in through `/auth/login` like every
other, so there is one path that creates sessions. A rejected password is a
400, because it is fixable; everything else is the same 404 as above.

### `GET|POST /api/v1/admin/teams`, `PATCH|DELETE /api/v1/admin/teams/{id}`

`teams:read` and `teams:write`. A team grants visibility, never permissions.
The slug is derived from the name once, at creation, and is not rewritten by a
rename, because it is what links and alert templates refer to.

### `PUT /api/v1/admin/teams/{id}/members`, `PUT /api/v1/admin/teams/{id}/services`

`teams:write`. Both take the whole set — `{"user_ids": [1,2]}` and
`{"services": [{"name": "checkout", "environment": "production"}]}` — and
replace it. The API takes a set rather than a diff so two editors cannot each
apply a valid change and land on a membership neither of them chose. An account
whose `scope_mode` is `teams` sees the union of its teams' services.

### `GET|PUT /api/v1/admin/settings`

`settings:read` and `settings:write`. The instance name, the OTLP endpoints
quick setup hands out, the default environment, the language channel
messages are written in, and retention. `GET` answers with the document under
`settings`; `PUT` takes the document itself, without that wrapper:

```json
{
  "settings": {
    "instance_name": "SIRIUS",
    "otlp_http_endpoint": "https://sirius.example.com:4318",
    "otlp_grpc_endpoint": "sirius.example.com:4317",
    "default_environment": "production",
    "notification_language": "en",
    "retention": { "raw_days": 7, "rollup_days": 30 }
  }
}
```

`notification_language` (`en`, `uz`, `ru`; anything else is a 400) is what
alerts and channel tests say on Telegram, Slack and email: headline, labels,
the alert's summary and its likely cause. Names — services, operations, rules —
are never translated. Webhooks and on-call services get the same text. The
words come from the console's catalogues, copied into the binary by
`make server-catalog`.

`PUT` replaces the document. A changed retention is pushed into the ClickHouse
table TTLs before the response returns, and the response names the tables it
rewrote under `applied_to`; storage refusing the change is a 502, because an
operator must not believe a retention that is not in force. Existing data goes
at the next background merge, not instantly.

### `GET /api/v1/registry` — `services:read`, `PUT /api/v1/registry/{name}` — `services:write`

The service registry: what telemetry discovered, paired with what a person
knows — display name, owning team, tier 0–5, repository and runbook. `?env`
filters the list, and both are scoped like every other read, so a service
outside the caller's scope is a 404 rather than a 403.

The discovered half is written by the collector, from the same buffer that
counts ingest outcomes: a service appears within a flush of its first span, log
record or metric point, keyed by the name and the environment its resource
declared — a resource that declares no `deployment.environment` lands in
`production`, which is what a reference without one has always meant here. Only
`first_seen_at`, `last_seen_at` and `namespace` are written by discovery, so an
operator's description of a service survives every later sighting.

`namespace` is the resource's `service.namespace`, the last non-empty one
reported — host metrics and logs often carry none while the traces do.
`application` is an operator's override of it, set with `PUT`; an empty string
clears the override and the service follows its namespace again. An application
name is at most 64 characters, with no slashes and no surrounding spaces.

`?include_retired=1` adds the services somebody has taken out of the console.
Without it they are left out, which is what every screen but the registry
itself wants.

### `GET /api/v1/applications` — `telemetry:read`

Services grouped into applications: by `application` where an operator set
one, by `service.namespace` otherwise. Retired services are left out, and
services in no application are listed under `unassigned` rather than hidden.

```json
{
  "applications": [
    {
      "name": "shop",
      "services": ["cart", "checkout"],
      "calls": 1000, "errors": 150, "error_rate": 0.15, "calls_per_sec": 0.28,
      "transactions": { "critical": 1, "warning": 0, "normal": 3, "unknown": 0 },
      "status": { "level": "critical", "reasons": [ … ] }
    }
  ],
  "unassigned": ["cron"]
}
```

The load and failures are summed over the services' own server and consumer
spans: the requests they served and the messages they consumed. There is
no application latency: a percentile averaged across a cache and a report
describes neither, and the transactions carry real ones. The verdict is the
worse of the application's worst business transaction — a transaction belongs
to the application of its entry service — and its own summed error rate graded
by the transaction error rule, so an application whose traffic is not traced
end to end is still judged. Worst first, then busiest.

### `GET /api/v1/applications/{name}` — `telemetry:read`

One application, with `tiers` (its services' rollups), `business_transactions`
(worst first) and its part of the service map as `nodes` and `edges`: every
edge with one of its services at either end. A node that is not one of its
`services` is a neighbour — a database, or another application's service.

Both reads are scoped: a service the caller may not see is not counted in, or
named by, any application.

### `GET /api/v1/databases` — `telemetry:read`

The databases the estate calls — the `db` backends, with `pool_utilisation`
where the database sends its own metrics under the backend's name — and the
fifty costliest statement shapes made to them, each against the window before
(`baseline`, as long as the window).

Each statement carries `calls_per_request` (calls over the distinct traces
that made them — forty means a loop) and, when it moved, `verdicts`:
`slower`, `amplified` (more calls per request: the N+1 signature), `failing`,
`new`. The verdicts are `causal.GradeStatements`, the investigation's own, so
a statement this view calls amplified is the one an incident's root cause
names. A statement that did not move is listed without verdicts rather than
left out. Statements are read from spans and need `db.statement` on the client
span.

### `POST /api/v1/ingest/profiles` — `ingest:write`

One pprof file, compressed or not, as the body. The query says whose it is:
`service` (required), `type` (required: `cpu`, `heap`, `allocs`,
`goroutine`, `block`, `mutex`, `wall` — pprof records what was measured, not
why it was collected), `env` and `version`. Up to 32 MiB. Every sample is
stored once per sample type with its whole stack, root first; a frame is the
function and its `file:line` when the profile has them, and an inlined call is
a frame of its own. The answer is `202` with the number of rows written.

```bash
curl -XPOST "localhost:8080/api/v1/ingest/profiles?service=checkout&env=production&type=cpu&version=v2.4.1"   -H "Authorization: Bearer <key>" --data-binary @cpu.pprof
```

### `GET /api/v1/services/{name}/profiles` — `telemetry:read`

What one service's profiles of one kind add up to in the window: `kinds` (every
profile and sample type it sent, with sample and profile counts), the kind
read (`type` and `sample_type`, or CPU time, memory in use, memory allocated,
time waited, in that order, when not given), `total`, `functions` (`self`
where the function was the leaf, `total` where it was anywhere on the stack,
counted once per sample however deep it recurses) and `lines` (the leaf frames
by function and `file:line`). `limit` caps both lists (default 50, at most
500).

### `POST /v1/opamp` (collector) — `ingest:write`

OpAMP over HTTP, on the collector beside the OTLP paths and behind the same key
check: an agent (an OpenTelemetry Collector with its `opamp` extension) POSTs
`AgentToServer` as protobuf, gzip or not, up to 4 MiB, and gets `ServerToAgent`
back. SIRIUS keeps the latest description, capabilities, health (with every
component) and effective configuration of each `instance_uid`. The
configuration is read as YAML: everything under a key that names a secret
(password, token, key, credentials, DSN, private key, nested or block) is
replaced by `[REDACTED]`, and so are bearer tokens, SIRIUS keys, a URL's
password and `password=` pairs anywhere; a `${env:…}` reference is kept. A file
that is not a YAML mapping is not stored at all. At most 1000 agents are kept:
a new `instance_uid` past that gets `429`, known agents keep reporting. It answers
with `AcceptsStatus | AcceptsEffectiveConfig | OffersRemoteConfig` and offers no
packages. An agent that declared `AcceptsRemoteConfig` (one under the OpAMP
supervisor, `deploy/agent`) and has a remote configuration set is sent it, as
YAML under the name `sirius` with its SHA-256 as `config_hash`, on every reply
until its `RemoteConfigStatus` names that hash; applying, applied or failed, it
is then not sent again until the configuration changes. A full report with no
`RemoteConfigStatus` (a supervisor that lost its storage) is sent it again.
An agent without the capability is never sent anything. A delta from an agent it has no description of, or
after a gap in `sequence_num`, is answered with `ReportFullState`. `503` when
the control plane is down, so the agent sends the message again.

### `GET /api/v1/agents` — `settings:read`

Every agent, the most recently heard from first, without its configuration:
`instance_uid`, `identifying` and `non_identifying` attributes, `capabilities`
(names), `healthy` (absent until reported), `health_status`, `last_error`,
`started_at`, `components`, `first_seen_at`, `last_seen_at`, `disconnected_at`
(only when the agent said goodbye; over HTTP it does not), and the server's `now`.

### `GET /api/v1/agents/{uid}` — `settings:read`

One agent, with `effective_config` (secrets replaced) and `config_reported_at`,
`remote_config` when one is set (`settings`, the YAML `body`, `hash`,
`updated_by`, `updated_at`), and the agent's own word on it:
`remote_config_hash` (the hash it last worked on), `remote_config_status`
(`applying`, `applied` or `failed`) and `remote_config_error` as the agent wrote it.

### `PUT /api/v1/agents/{uid}/config` — `settings:write`

Sets what SIRIUS sends the agent on top of its own files. The body is the whole
set; a field left out keeps the agent file's value:

```json
{ "container_interval": "30s", "host_interval": "1m", "log_level": "info" }
```

Intervals are one of `10s`, `15s`, `30s`, `1m`, `2m`, `5m`; `log_level` one of
`debug`, `info`, `warn`, `error`; anything else, or an unknown field, is `400`.
`409` when the agent does not accept remote configuration (no supervisor), or
when an interval names a receiver its configuration does not run
(`docker_stats`, `hostmetrics`): the collector would refuse a receiver with
nothing but an interval and the host would stop reporting. `404` for an agent
that never reported. Answers the agent as `GET` does. `{}` clears every
setting; the agent is still sent an empty map, because a supervisor sent an
empty configuration stops its collector. The agent picks it up on its next
report (every 30 s).

### `GET /api/v1/resources` — `telemetry:read`

For every service in the window: how much of its machine it holds, why, and what
to change. Registered only when the metric pillar is on. `from`, `to`
and `env` as for `/metrics/red`. The judgement is computed on read and not stored,
and the services come back most urgent first, then largest.

```json
{
  "range": { "from": "…", "to": "…" },
  "services": [
    { "service": "gateway", "language": "nodejs", "depth": "runtime", "replicas": 1,
      "memory_bytes": 266338304, "memory_limit_bytes": 268435456, "cpu_cores": 0.02,
      "containers": [ { "id": "…", "name": "bugshop-gateway-1", "memory_peak_bytes": 266338304 } ],
      "processes": [ { "instance": "…", "resources": { "heap_used_bytes": 30408704 } } ],
      "findings": [
        { "code": "container_near_limit", "severity": "critical", "subject": "bugshop-gateway-1",
          "summary": "…", "summary_phrase": { "key": "…", "args": {} },
          "fix": "…", "fix_phrase": { "key": "…", "args": {} } }
      ] }
  ]
}
```

`depth` is how far in the telemetry reaches: `runtime` when a process reports its
heap, so a cause can be named, and `container` when only the outside is visible.
`memory_bytes` adds the replicas' peaks, and `memory_limit_bytes` is left out
unless every replica has a limit. A finding appears once per code: `subject` is
the worst case, `others` counts the replicas with the same finding, and
`saving_bytes` adds up what the fix would hand back.

A heap's or a container's floor is the lowest memory per bucket. The leak verdict
on it, the one `/services/{name}/memory` uses, needs at least 8 buckets over
30 minutes, and a rise of at least 10% that fits a line (R² 0.6) and never came
back. Below that minimum `memory_leak`, `memory_climbing`, `heap_oversized` and
`container_oversized` stay silent.

| Code | Severity | When |
|---|---|---|
| `memory_leak` | warning; critical if the limit is reached within 7 days | the heap floor gets the leak verdict |
| `heap_tight` | warning; critical at 90% or 10% of time in GC | the floor of the window's last third is at least 75% of the heap limit |
| `heap_oversized` | info | the floor is stable, at most 25% of the limit, GC under 10%, and a limit of three times the floor gives back at least 256 MiB |
| `gc_pressure` | warning | at least 10% of time in GC, and the heap is not tight |
| `native_gap` | warning | one container with one process, and the container's peak exceeds heap plus non-heap by at least 128 MiB and at least half of them |
| `container_near_limit` | warning at 85%; critical at 95% | the container's peak against its limit |
| `container_oversized` | info | peak at most 25% of the limit, enough floors to judge, and a limit of twice the peak gives back at least 256 MiB |
| `no_memory_limit` | info | Docker reports the host's memory as the limit |
| `memory_climbing` | warning | the container floor gets the leak verdict and no heap metric confirms it |
| `cpu_saturated` | critical | mean CPU at least 85% of the container's limit, or of what the process may use |
| `cpu_throttled` | warning | at least 25% of scheduling periods stopped at the CPU quota |
| `runtime_blind` | info | the language is known and no heap metric arrives |

The thresholds have not yet been checked against real services for false
findings. Memory cannot be split exactly per API, because the heap is shared, and
which function holds it takes a profile: a fix that needs one says so.

### `GET /api/v1/infrastructure` — `telemetry:read`

The hosts and containers under the services, read from the Collector's
`hostmetrics` and `docker_stats` receivers (the agent in `deploy/agent`).
Registered only when the metric pillar is on. `from`, `to`, `env` and
`step` as for `/metrics/red`.

```json
{
  "step_seconds": 60,
  "hosts": [
    { "name": "node-01", "cpu": 0.92, "memory": 0.41, "disk": 0.6,
      "saturated": true, "last_seen": "…", "services": ["webshop"],
      "series": [ { "timestamp": "…", "cpu": 0.5, "memory": 0.4 } ] }
  ],
  "containers": [
    { "service": "webshop", "name": "webshop_app.1", "image": "webshop:latest",
      "host": "node-01", "cpu": 0.95, "memory": 0.3, "cpu_throttled": 0.4,
      "saturated": true, "last_seen": "…" }
  ]
}
```

Every utilisation is a fraction, and the numbers are the investigation's own:
a host's CPU is the complement of idle read from the window's upper quartile,
its disk the fullest writable mount; a container's CPU is against its own limit
(or the cores it can see), and `cpu_throttled` is the share of CFS periods spent
at the quota. `saturated` is the root-cause engine's test — any resource past
85%, or a quarter of periods throttled — so this page and the root-cause panel
never disagree. A zero means nothing reported that resource.

A host is listed only when it sent system metrics of its own; `services` are
the services that reported from it. Rows are scoped on the service that
reported them, so a caller scoped to their own services sees their containers,
not the hosts, which report under the agent's own service name.

### `DELETE /api/v1/registry/{name}` — `services:write`

Retires a service: hides it from the registry, from `GET /api/v1/services` and
so from the overview, and deletes nothing. `?env` picks the environment, and a
name the registry has never seen is a 404 rather than a row created in order to
be removed. The response is the entry, now carrying `retired_at`.

Discovery does not undo it. A retired service that is still sending stays
retired and its `last_seen_at` keeps moving, so the console can say "retired,
and still sending" instead of quietly disagreeing with itself.

### `POST /api/v1/registry/{name}/restore` — `services:write`

Clears `retired_at`. The row comes back exactly as it was; retirement holds no
state of its own beyond the timestamp.

### `POST /api/v1/registry/{name}/purge` — `services:purge`

`{"environment": "production", "confirm": "checkout"}`

Deletes every span, trace index row, log line, log pattern, metric point,
metric series, profile, service operation rollup, edge and SLO event the
service produced, and then the registry row itself along with the team scoping
that pointed at it.

Three interlocks, and each is a different status:

- `services:purge` is held by admin and owner alone. It is on no API key scope
  at all — deleting a service's history is not a decision a key left in a CI
  job should make.
- The service must already be retired: a purge before one is a **409**. Nothing
  is deleted by the same click that decided to delete it.
- `confirm` must repeat the service name exactly, or **400**.

The deletes are ClickHouse mutations and run in the background, so the response
names the tables a delete was *issued* against, under `purged`, with
`"pending": true`. Rows go when the merges say they do.

Two things survive on purpose: a trace the service shared with another service
keeps its index row, since deleting by "this trace touched checkout" would take
the other service's trace with it; and the rules and past incidents a
*person* wrote about the service are records of decisions and of things that
happened, and are removed from their own screens.

What SIRIUS wrote for the service itself goes with it. The objective and rules
discovery provisioned on first sight (`origin: "automatic"`) are deleted, and
the response counts them as `removed_rules` and `removed_objectives` — a rule
watching a name that can never report again is the registry disagreeing with
itself, and nobody asked for that rule in the first place.

### `GET /api/v1/setup/targets` — `services:read`

Every way to connect a service: Go, Node.js, Python, Java, .NET, PHP, Ruby,
Rust, and the zero-code paths — OpenTelemetry Collector, Docker Compose,
Kubernetes DaemonSet, Helm. Platforms sort first.

### `POST /api/v1/setup/snippet` — `services:read`

`{"target": "python", "service": "checkout", "environment": "production",
"api_key": "…"}` renders that target's instructions with this instance's
endpoint substituted. It is a POST rather than a GET because the key is in the
payload, and a key in a query string is a key in an access log.

### `POST /api/v1/setup/keys` — `apikeys:write`

`{"service": "checkout", "target": "go"}` mints an **ingest-scoped** key for one
service — whatever the actor holds — pre-registers the service, and returns the
plaintext once together with the rendered instructions carrying it.

### `GET /api/v1/setup/status` — `services:read`

`?service=`, `?env=`, `?key_prefix=`. The wizard's live panel. It answers with a
state and the evidence behind it:

| state | means |
|---|---|
| `connected` | spans are stored, or accepted and still being written |
| `key_rejected` | requests arrived and the credential was refused |
| `payload_rejected` | the credential was fine and the body was unreadable |
| `wrong_service` | telemetry is arriving on this key under another name |
| `waiting` | nothing has reached SIRIUS at all |

### `GET /api/v1/admin/audit`

`audit:read`. `?limit`, `?actor`, `?from`, `?to`. One row per mutating request,
plus the security events — logins, failures, lockouts.

### `GET /api/v1/health` — public

Liveness plus the build version. Takes no parameters and touches no store, so
it stays useful when ClickHouse is the thing that is broken.

```json
{ "status": "ok", "version": "v0.9.0" }
```

### `GET /api/v1/services` — `telemetry:read`

The service registry with a RED rollup each: calls, errors, error rate, calls
per second and p50/p95/p99 over the window.

```bash
curl 'localhost:8080/api/v1/services?from=2026-09-02T09:00:00Z&to=2026-09-02T10:00:00Z'
```

### `GET /api/v1/services/{name}` — `telemetry:read`

One service: the same rollup, plus its operations, its upstreams and its
downstreams. A service with no spans in the window is a 404, not an empty
object — an idle service and a misspelled one should not look the same.

### `GET /api/v1/topology` — `telemetry:read`

Nodes and edges of the service map, each carrying its own RED numbers. Nodes
are `service` or `infrastructure`; the second kind is inferred from client
spans, because PostgreSQL and Redis emit none of their own.

Every edge also carries `timeout_rate`, kept separate from the error rate: a
refused connection is the callee's problem, and a timeout is a disagreement
between its latency and the caller's budget. Edges written before the column
existed read as zero, so a window spanning the upgrade understates rather than
invents.

Every node and edge also carries `previous`: the same RED rollup over the
window of equal width immediately before this one, which is what the console
compares against to say a service got worse. It is **absent**, not zero, when
nothing was reported then — a service that did not exist an hour ago has no
error rate to be compared against, and a zero there would read as one that was
perfectly healthy. Nodes carry `versions` alongside `environments`, so a
partial rollout is visible on the map rather than only on the service page.

The answer is scoped: a caller restricted to a set of services gets those
services, the edges between them, and the infrastructure they call. An edge
whose far end is a service outside the scope is dropped, because naming it
would say it exists.

### `GET /api/v1/services/{name}/memory` — `telemetry:read`

Whether each of a service's processes is leaking memory.

```json
{
  "service": "orders",
  "step_seconds": 360,
  "instances": [
    {
      "instance": "orders-7d9f", "metric": "jvm.memory.used", "limit_bytes": 536870912,
      "floors": [{ "timestamp": "…", "bytes": 209715200 }],
      "verdict": "leak", "slope_bytes_per_hour": 50331648, "growth": 0.62, "fit": 0.97
    }
  ]
}
```

A heap that grows is not a leak — it grows with every request and falls at
every collection. A leak raises the *floor*, the lowest the heap gets between
collections. So each instance's heap (its runtime's own: the JVM heap pools,
V8's heap, Go's, .NET's working set, or the process's footprint as a last
resort — the first it reports) is cut into about forty buckets, the lowest
reading of each is kept, and a least-squares line is fitted through them.

| `verdict` | Means |
|---|---|
| `leak` | the floor rose by a tenth or more, the line fits (R² ≥ 0.6), and the last third of the window never came down to the first |
| `growing` | it rose, but not steadily enough — a cache warming up |
| `stable` | it rose less than 5%, or fell |
| `insufficient` | fewer than eight buckets, or less than half an hour |

There is no date the line "would" reach `limit_bytes`: that is a forecast, and
the console shows the newest floor's share of the limit instead. The verdict is
computed per request from the floors; a wider window asks a different
question. Scope is the service's, as for `/instances`.

### `GET /api/v1/services/{name}/instances` — `telemetry:read`

The processes behind one service: one pod, one container, one machine.

```json
{
  "service": "checkout",
  "instances": [
    {
      "id": "checkout-7d9f", "version": "v2.5.0",
      "calls": 900, "errors": 90, "error_rate": 0.1,
      "latency": { "p50_ns": 20000000, "p95_ns": 900000000, "p99_ns": 2000000000 },
      "last_seen": "2026-09-16T03:59:00Z",
      "previous": { "calls": 880, "errors": 0, "error_rate": 0 }
    }
  ]
}
```

Every other rollup here is keyed by service, and a service is a pool. A pool
average is exactly what hides the failure that wastes the most time: nineteen
instances answer, the twentieth times out, the service sits at 95% and no
endpoint is to blame.

Ranked by failures and then by traffic, because the list is opened to find the
one that is wrong. `version` is the build the instance last reported, which is
how a half-applied deploy shows up: two versions in one list, and the failing
half is usually all of one of them.

An instance appears once its spans carry `service.instance.id`. Scope is the
service's — an instance list is reached through a service, and the instances of
a service the caller may not see are not a separate thing to be allowed.

### `GET /api/v1/errors/source` — `telemetry:read`

The lines around one line of one service's code, from the repository
`SIRIUS_SOURCE_MAP` names: `service`, `file`, `line`, and `version`, the
failure's `service_version`. `ref` is the branch or tag that was read and
`release` whether it was chosen by `version`; `false` means the code was not
checked to be what ran. `available: false` carries a `reason`:
`not_configured`, `not_found`, `refused`, `unreadable`, or `no_version`.

### `GET /api/v1/errors` — `telemetry:read`

A window's failures, grouped into the kinds of failure they are. An error rate
says a service is failing; this says what the failure is, which is the next
question every time.

| Parameter | Meaning |
|---|---|
| `service` | One service. Omitted, it is every service the caller may see. |
| `from`, `to`, `env` | As everywhere else. |
| `limit` | Rows, at most 100. |

```json
{
  "errors": [
    {
      "service": "checkout", "operation": "POST /checkout",
      "type": "TimeoutError", "message": "orders-db timed out after ?ms",
      "occurrences": 412,
      "first_seen": "2026-09-16T03:00:00Z",
      "last_seen": "2026-09-16T03:59:00Z",
      "sample_trace": "9f2b…"
    }
  ]
}
```

A row is a kind of failure, identified by the exception type and the shape of
its message: `order 8412 not found` and `order 8413 not found` are one failure
that happened twice, and a list that does not collapse them is a list of unique
strings.

The exception comes from the first `exception` event on the span — a retry loop
records several, and the first is what happened while the rest are what was
done about it. A span that failed with no exception event at all is still
listed, grouped by its status message: a returned error or a 500 with nothing
thrown is a failure, and usually the harder one to find.

`sample_trace` is the most recent trace the failure occurred in, so a row is one
click from the thing itself. It is all zeroes when no trace was kept.

Read from spans rather than from a rollup, because no rollup can keep an
exception type — there is no bounded set of them. The list therefore reaches
back as far as spans are kept, which is the same limit the trace list has.

### `GET|POST /api/v1/dashboards`, `GET|PUT|DELETE /api/v1/dashboards/{id}`

Any signed-in person (not an API key). A dashboard is
`{"name": "checkout", "shared": false, "panels": [...]}`; a panel is
`{"kind": "red", "service": "orders", "signal": "rate|errors|latency"}` (no
service: every visible service summed) or
`{"kind": "metric", "metric": "process.cpu.utilization", "service": "orders", "agg": "avg|sum|min|max|quantile"}`,
with an optional `title` and `wide`. At most 24 panels and 50 dashboards a
person. A panel names what to draw, never the data: the console reads each
through `/metrics/red` and `/metrics/query`, so a dashboard grants nothing.

The list is the caller's own and everybody's shared ones. Somebody else's
private dashboard answers 404. Somebody scoped to some services reads a shared
dashboard without the panels that name the others. Only the owner changes one; the owner or an
administrator deletes it. The owner is the session's, never the body's.

### `GET|POST /api/v1/error-rules` — `services:read` / `services:write`, `DELETE /api/v1/error-rules/{id}` — `services:write`

Error detection: the failures that are not errors. The SDK sets a span's status
by convention — an HTTP client marks every 404 it receives as an error — and a
rule says once that a status, a status class or an exception type is expected.

```json
{ "service": "", "kind": "http_status", "match": "404", "note": "lookups that find no one" }
```

| Field | Meaning |
|---|---|
| `service` | One service's spans. Empty is every service; a caller scoped to some services must name one of theirs. |
| `kind` | `http_status` or `exception`. |
| `match` | For `http_status`, a code from 200 to 599 or a class (`4xx`, `5xx`). For `exception`, the `exception.type` of the span's exception events, `*` for any run of characters; every exception the span recorded must match. |
| `message` | Optional, `exception` only: text the exception's message must contain, read from its root cause (the last `Caused by: Type: message` line of its stack) when there is one, as a classic APM's message condition. Empty is any message; a type with two messages is two rules. |
| `note` | Why, for whoever reads the list next. |

The collector applies the rules as spans arrive, before the tail sampler and
the pipeline: a matching span is stored with status `unset` and the span
attribute `sirius.error.rule` set to the rule's id, so every rollup, the
service graph, the sampler and the request grading agree. It reads the rules
every 30 seconds and keeps the last ones it read while the control plane is
unreachable. A rule works forward only — spans already stored keep their
status. Saving the same rule twice returns the first; at most 200 rules.

Before the rules run, the collector counts a server span that answered a status
in `SIRIUS_ERROR_HTTP_STATUS` (default `400-505`, a classic APM's default; `off`
for OpenTelemetry's statuses alone) as an error when the SDK left its status
unset, and marks it `sirius.error.detected=http_status`. A span the application
set OK is left alone. A status that is expected is taken back out with a rule
(`404`, `4xx`), the way a classic APM disables a code.

A failure a rule took out is still listed in `GET /api/v1/errors/exceptions`,
counted in its row's `ignored`, as a classic APM keeps an ignored exception in its
Exceptions view.

### `GET /api/v1/databases/{name}/activity` — `telemetry:read`

A database's own account of itself: what its active sessions waited on and its
costliest statements with their plans, from the OpenTelemetry Collector
PostgreSQL receiver's `db.server.query_sample` and `db.server.top_query` events
(stored as log records under the database's `service.name`; see
`docs/ulanish/postgresql.md`).

```json
{
  "collected": true,
  "samples": 10,
  "wait_states": [
    { "type": "Lock", "event": "transactionid", "samples": 6, "share": 0.6 },
    { "type": "CPU", "event": "", "samples": 4, "share": 0.4 }
  ],
  "queries": [
    {
      "query_id": "773906989925393725",
      "query": "UPDATE orders SET state = ? WHERE id = ?",
      "calls": 4, "total_ms": 75.97, "mean_ms": 18.99, "rows": 4,
      "blocks_read": 0, "blocks_hit": 38,
      "plan": "[{\"Plan\":{\"Node Type\":\"ModifyTable\", …}}]",
      "wait": { "type": "Lock", "event": "transactionid", "samples": 4 },
      "last_seen": "…"
    }
  ]
}
```

Wait states count the window's **active** samples (an idle session waits on
its client by definition); an active session waiting on nothing is `CPU`. The
receiver's own reads of `pg_stat_*` are left out. Statement counters are
pg_stat_statements totals since its last reset, not the window's — the receiver
reports them that way, and one statement can have several alternating entries,
so each statement's largest report is taken. `plan` is the latest the receiver
could take. `collected: false` means no such event arrived. A scoped reader
gets this only for a database filed under their services (a 404 otherwise):
other teams' statements are in it.

### `GET /api/v1/backends` — `telemetry:read`

What the estate calls but does not run: databases, caches, brokers, third-party
APIs. Measured entirely from the calls made to them, because they report no
telemetry of their own — which is why "the database is slow" is said in every
incident and nobody can put a number on it.

```json
{
  "backends": [
    {
      "name": "orders-db", "technology": "postgresql", "connection_type": "db",
      "calls": 40000, "errors": 12, "error_rate": 0.0003,
      "latency": { "p50_ns": 2000000, "p95_ns": 40000000, "p99_ns": 120000000 },
      "callers": ["checkout", "orders"],
      "total_ns": 900000000000,
      "previous": { "calls": 38000, "errors": 4, "error_rate": 0.0001 }
    }
  ]
}
```

Ranked by `total_ns`, the time the estate spent waiting. That is the only
number that ranks backends against each other: a 2ms cache read taken a million
times costs more than a 4s report taken twice, and a page ranked by the tail
puts the report first.

A server that reports for itself is a service and is not listed here — it has a
page of its own. `technology` and the node's name both come from the same
resolution the service map uses: `peer.service` first, then `db.system`. Without
`peer.service` every PostgreSQL in the estate arrives as one node called
`postgresql`.

Scope is applied to the **caller**, not to the backend: a database has no team,
and what a scoped caller may see of it is the traffic their own services send
it.

### `GET /api/v1/backends/{name}` — `telemetry:read`

One backend: who calls it, and what they ask it to do. 404 when nothing called
it in the window, rather than an empty panel that looks like a broken one.

```json
{
  "name": "orders-db", "technology": "postgresql",
  "calls": 40000, "total_ns": 900000000000,
  "caller_detail": [
    { "service": "checkout", "calls": 30000, "errors": 0, "total_ns": 700000000000 }
  ],
  "statements_from": "2026-09-09T00:00:00Z",
  "statements": [
    {
      "statement": "SELECT * FROM orders WHERE id = ?",
      "operation": "SELECT", "database": "orders",
      "calls": 20000, "errors": 3,
      "total_ns": 400000000000, "avg_ns": 20000000,
      "p95_ns": 60000000, "max_ns": 900000000
    }
  ]
}
```

`statement` is the call with its literals replaced: `WHERE id = 8412` and
`WHERE id = 8413` are one statement taken twice, and a list that does not
collapse them is a thousand rows each taken once with no total worth ranking.
The collapsing is deliberately crude — it is not a SQL parser. Where there is no
statement, as for a Redis GET or a Kafka publish, the operation is used instead.

`statements_from` is the oldest span the statements were computed from. The
numbers above them come from a rollup that keeps weeks; statements come from
spans, which are kept for days, and a thirty-day window showing a week of
statements is honest only if it says so.

### `GET /api/v1/transactions` — `telemetry:read`

What the system was asked to do, measured end to end. One row per entry point:
the root operation of a trace, not an endpoint of a service.

| Parameter | Meaning |
|---|---|
| `from`, `to` | The window, as everywhere else. |
| `env` | One deployment environment. |
| `service` | Only the transactions this service is the entry point for. |
| `name` | With `service`, one transaction — what its own page asks for. |
| `limit` | Rows, at most 200. |

```json
{
  "transactions": [
    {
      "service": "checkout",
      "name": "POST /checkout/{id}",
      "calls": 10000, "errors": 30, "error_rate": 0.003,
      "calls_per_sec": 2.8,
      "latency": { "p50_ns": 120000000, "p95_ns": 900000000, "p99_ns": 2100000000 },
      "services": ["cart", "checkout", "payment"],
      "spans_per_call": 12.4,
      "previous": { "calls": 9800, "errors": 12, "error_rate": 0.0012 },
      "health": {
        "normal": 9400, "slow": 400, "very_slow": 120, "stalled": 50, "failed": 30,
        "baseline_ns": 120000000,
        "slow_ns": 400000000, "very_slow_ns": 750000000, "stalled_ns": 1500000000
      },
      "status": {
        "level": "warning",
        "reasons": [{ "code": "slow_calls", "level": "warning", "value": 0.12, "threshold": 0.1 }]
      }
    }
  ]
}
```

`name` is normalized: `GET /orders/8412` and `GET /orders/8413` are one
transaction called `GET /orders/{id}`. Only whole path segments are replaced, so
`/v2/orders` keeps its `v2`. Traces keep the raw name — the aggregate is about
the endpoint, the trace is about the request.

`services` and `spans_per_call` come from the trace index, which keeps seven
days; the measurements come from a rollup that keeps forty-five. Past the trace
retention both are **absent** and the numbers are not, which is deliberate: a
transaction with no path left is not a transaction that touched nothing.

`health` grades the window's calls against what this transaction itself
normally costs — the median over the week before the window. Three times that
is slow, five very slow, ten stalled; a failed call is counted as failed and
nowhere else, however fast it was. The five counts add up to `calls`. The
thresholds are reported because "slow" means nothing without them, and they are
snapped up to the rungs the counts are kept against. `estimated: true` means
the transaction had no history and was graded against the window being looked
at, which can say how many calls were slow but not that it has got slower.

`status` is the verdict: `critical`, `warning`, `normal`, or `unknown` when the
window holds fewer than ten calls. It is reached by rules rather than a score,
and every rule that fired is listed with the number it read and the threshold it
held it against, so a red row can say why it is red. Shares are fractions of
the window's calls; regressions are ratios against the window before.

| `code` | Warning | Critical |
|---|---|---|
| `errors` — calls that failed | 2% | 10% |
| `stalled_calls` — calls past five times normal | 2% | 5% |
| `slow_calls` — calls past three times normal; not reported beside `stalled_calls` | 10% | 25% |
| `latency_regression` — p95 against the window before, when it had ten calls | 2× | 4× |
| `error_regression` — error rate against the window before, above 1% | 3× | — |
| `low_traffic` — fewer than ten calls, which makes the level `unknown` | | |

### `GET /api/v1/requests/summary` — `telemetry:read`

A window's requests — server and consumer spans — counted one by one. Every
request is in exactly one grade (`normal`, `slow`, `very_slow`, `stalled`,
`errors`); `http_4xx`, `http_5xx` and `suspicious` (answered without an error
but recorded an exception) overlap them. Slow, very slow and stalled are 3×,
5× and 10× the operation's median over the week before the window, or an
operator's static thresholds for the transaction.

| Parameter | Meaning |
|---|---|
| `services` | Comma-separated services; each must be in the caller's scope. Empty is every service. |
| `operation` | One operation (span name) of those services. |
| `entry` | `1` counts trace roots only, so a request is counted once however many tiers it crossed. |
| `from`, `to`, `env`, `step` | As for `/metrics/red`. Without `step` there is no `series`. |
| `compare` | Seconds back to the comparison window (`86400` = the same time yesterday); `0` turns it off. Absent is the window before. Its totals come back as `previous`, its buckets as `previous_series`. |

```json
{
  "range": { "from": "…", "to": "…" }, "step": "5m0s",
  "totals": { "calls": 1475, "normal": 1228, "slow": 20, "very_slow": 1, "stalled": 0,
              "errors": 9, "http_4xx": 3, "http_5xx": 4, "suspicious": 2,
              "duration_sum_ns": 57426633309, "p50_ns": 32921699, "p95_ns": 82639669, "p99_ns": 116570122 },
  "previous": { "calls": 1400, "…": "…" },
  "series": [ { "ts": "2026-10-13T18:00:00Z", "calls": 120, "…": "…" } ],
  "problems": [ { "category": "5xx", "service": "payments", "operation": "POST /charge",
                  "http_status": 503, "message": "upstream timeout", "count": 59,
                  "last_seen": "…", "sample_trace_id": "…" } ]
}
```

### `GET /api/v1/requests` — `telemetry:read`

The requests of one `category` (`normal`, `slow`, `very_slow`, `stalled`,
`error`, `4xx`, `5xx`, `suspicious`), the slow grades longest first and the rest
newest first. Takes the same parameters as the summary plus `limit` (default
50). A chart's bucket is asked for by passing it as `from`/`to`.

### `GET /api/v1/transactions/series` — `telemetry:read`

One transaction over time. Each bucket carries its RED numbers and its calls
graded into the same five states as `health`, all against **one** baseline for
the whole window — so a stripe of slow calls that starts at 14:20 is a change at
14:20, not a re-grading.

| Parameter | Meaning |
|---|---|
| `service`, `name` | Both required, as for the detail. |
| `from`, `to`, `env`, `step` | As for `/metrics/red`. |

```json
{
  "service": "checkout", "name": "POST /checkout/{id}", "step_seconds": 300,
  "health": { "baseline_ns": 120000000, "slow_ns": 400000000, "…": "…" },
  "points": [
    {
      "timestamp": "2026-10-11T10:00:00Z",
      "calls": 500, "errors": 2, "error_rate": 0.004, "calls_per_sec": 1.67,
      "latency": { "p50_ns": 110000000, "p95_ns": 380000000, "p99_ns": 900000000 },
      "normal": 470, "slow": 20, "very_slow": 5, "stalled": 3, "failed": 2
    }
  ]
}
```

`health` is the window as a whole and is where the chart draws its reference
lines from. It is read from the forty-five-day rollup, so it reaches as far back
as the list does.

### `GET /api/v1/transactions/detail` — `telemetry:read`

One transaction taken apart: where its time goes, and which of its traces are
worth opening. `service` and `name` are both required — two services can each
have a `GET /health`, and they are two transactions.

| Parameter | Meaning |
|---|---|
| `service`, `name` | The entry point and the transaction's (normalized) name. |
| `from`, `to`, `env` | As everywhere else. |
| `sample` | How many traces the breakdown reads. Default 200, at most 2000. |

The sample is the newest traces in the window, not a spread across it.
`sample_from` and `sample_to` are when the oldest and newest of them started
(absent when nothing was sampled): on a busy transaction they cover minutes of a
day-long window, and the breakdown describes those minutes.

```json
{
  "service": "checkout",
  "name": "POST /checkout",
  "sampled": 200,
  "sample_from": "2026-11-26T14:25:07Z",
  "sample_to": "2026-11-26T14:34:39Z",
  "hotspots": [
    {
      "service": "orders-db", "operation": "SELECT orders", "kind": "client",
      "backend": "orders-db",
      "calls": 8000, "per_transaction": 40, "errors": 0,
      "self_ns": 420000000000, "avg_ns": 2100000000, "share": 0.62
    }
  ],
  "snapshots": [
    {
      "trace_id": "9f2b…", "start": "2026-09-16T04:00:00Z",
      "duration_ns": 9000000000, "span_count": 40, "error_count": 1,
      "services": ["checkout", "payment"], "reason": "failed"
    }
  ],
  "flow": [
    { "from": "checkout", "to": "payment", "calls": 200, "per_transaction": 1,
      "errors": 3, "avg_ns": 600000000 },
    { "from": "payment", "to": "orders-db", "backend": true, "calls": 8000,
      "per_transaction": 40, "errors": 0, "avg_ns": 3000000 }
  ],
  "errors": [
    { "service": "payment", "operation": "POST /charge", "type": "TimeoutError",
      "message": "deadline exceeded after <num>ms", "occurrences": 3,
      "first_seen": "…", "last_seen": "…", "sample_trace": "9f2b…" }
  ]
}
```

The time is **exclusive**: a span's own duration minus what its children took.
Inclusive time ranks the entry point first every time — a checkout's root span
is by definition as slow as the checkout — and a list topped by it answers
nothing. Concurrent children can sum past their parent, so the subtraction is
clamped at zero rather than allowed to wrap.

`share` is of the time the breakdown accounts for, not of the wall clock: a
transaction that waits on two services at once takes less time than the sum of
its parts, and a share of wall clock would add up to more than one.

`per_transaction` is what finds a loop. Forty database calls per checkout is a
bug whatever the total is, and the total only says the database is busy.

`sampled` is how many traces were read. Both halves are computed over a sample
of the transaction's most recent traces, because the alternative is reading
every span of every checkout in the window. A window past the seven-day trace
retention answers with `sampled: 0` and no breakdown, while the transaction's
measurements still go back forty-five days.

`flow` is the transaction's own map, from the same sample. A hop between
services is a span whose parent belongs to another service, measured by the
callee. A hop to a backend is a client or producer span against a database or a
broker, named exactly as `/backends` names it. An HTTP call to an API that
reports no spans is not drawn: without the callee's span it cannot be told
apart from a call to a service whose spans were dropped.

`errors` are every failed span inside the sampled traces, grouped as
`/errors` groups them — including failures the entry point recovered from,
which the transaction's own `error_rate` does not count.

Scope applies to the breakdown as well as to the entry point: a hotspot in a
service the caller may not see is dropped, and a snapshot loses the names of
the services it crossed. A hop is kept only when both ends are visible — a
backend is seen through its caller — and an error class only when its service
is. The trace ids stay — the trace endpoint applies its own check.

### `GET /api/v1/traces` — `telemetry:read`

The trace list.

| Parameter | Meaning |
|---|---|
| `service`, `operation` | Filter to traces that touched them. |
| `status` | `error` or `ok`. |
| `min_duration_ns` | Slowest-first triage. |
| `order` | `duration`: the window's slowest traces fill the limit, slowest first. Omitted or `recent`: the newest. Anything else is a 400. On a busy hour the newest hundred are the last few minutes, so sorting them by duration is not the window's slowest. |
| `attr` | `key=value`, repeatable: traces with a span carrying every one of these span attribute values. |
| `limit` | Rows, at most 1000. Past that the API answers 400 rather than reading far more of ClickHouse than the answer justifies. |

```bash
curl 'localhost:8080/api/v1/traces?service=checkout&status=error&limit=10'
```

### `GET /api/v1/traces/{id}` — `telemetry:read`

One trace with every stored span: parents, children, attributes, events and
links. A trace that has aged out of the TTL is a 404.

A span's `links` are the spans in other traces it continues — the message a
consumer processed. `linked_from` is the other direction: up to 50 spans in
other traces, started between this trace's start and an hour after its end,
that link to one of its spans (`target_span_id`). The search is a scan; when it
fails the trace is still returned, with `linked_from` empty and
`linked_from_unavailable: true`, so an empty list is never a guess. A scoped
caller sees only linking spans of services in their scope.

A failed span carries `failure`, read with the expressions `GET /api/v1/errors`
groups by: `type` (exception type, or the instrumentation's `error.type`),
`location`, `file`, `line` and `in_library` (where the code failed, as the
errors page names it; empty without a stack or code attributes), and `problem`
(`operation`, `type`, `message`), the key of the errors row this failure is
counted in. A span that did not fail has no `failure`.

```json
"failure": {
  "type": "redis.exceptions.ResponseError",
  "location": "app.py:48 · product",
  "file": "/app/app.py",
  "line": 48,
  "problem": {"operation": "GET /product/{id}", "type": "redis.exceptions.ResponseError",
              "message": "WRONGTYPE Operation against a key holding the wrong kind of value"}
}
```

### `GET /api/v1/traces/{id}/callgraph` — `telemetry:read`

The trace as a call tree, a classic APM's transaction snapshot: every call with
its total and its **self** time, sibling calls of the same service, name and
kind folded into one row with a `count` (the N+1 shows as `SELECT orders ×48`),
and the path to the heaviest work marked `hot_path`.

A folded row's `self_ns` adds its calls' own time; `wall_ns` is the trace time
that own time covered, overlap counted once, and `share` is `wall_ns` over the
trace. Seven calls that ran at once for 10 ms of a 40 ms trace are `self_ns`
70 ms, `wall_ns` 10 ms, `share` 0.25 — never more than the whole trace.

```json
{
  "duration_ns": 1800000000, "spans": 312, "nodes": 41, "folded": 0, "inferred": true,
  "roots": [
    { "span_id": "a1…", "name": "GET /orders", "service": "orders", "kind": "server",
      "start_ns": 0, "total_ns": 1800000000, "self_ns": 90000000, "share": 0.05,
      "count": 1, "hot_path": true,
      "children": [
        { "span_id": "b2…", "name": "OrderService#load", "service": "orders",
          "kind": "internal", "inferred": true, "code": "com.example.OrderService.load (OrderService.java:42)",
          "start_ns": 2000000, "total_ns": 1500000000, "self_ns": 1100000000,
          "share": 0.61, "count": 1, "hot_path": true, "children": [] }
      ] }
  ],
  "heaviest": [ { "span_id": "b2…", "name": "OrderService#load", "service": "orders",
                  "kind": "internal", "inferred": true, "count": 1,
                  "self_ns": 1100000000, "share": 0.61 } ],
  "unexplained": [ { "service": "orders", "span_id": "a1…", "self_ns": 90000000, "share": 0.05 } ]
}
```

- Self time is the duration less the **union** of the children, each cut to
  the parent: parallel children are not subtracted twice, and an async child
  that outlived its parent is charged only for what the parent waited through.
  `share` is self time over the trace's duration.
- `inferred` marks a span a profiler made (`is_inferred=true`, Java's
  inferred spans): its timing is a sample, not a measurement. An inferred span
  adopts the spans it links to — the only way SIRIUS stores "this was my child".
- `detached` marks a span whose parent is not in the trace (sampled away, not
  yet arrived); it is a root of its own.
- `unexplained` is, per service, the self time of its server and consumer
  spans: time between receiving a request and answering it that no child span
  covers — the business code, as far as the instrumentation can see.
- Past 2000 rows the smallest branches fold: a row with `other: N` stands for
  N nodes and carries all the time inside them; `folded` counts them.

Scoped like the trace: spans of services the caller may not see are removed
before the tree is built. It is computed on request and not stored.

### `GET /api/v1/transactions/methods` — `telemetry:read`

The code that is slow across a transaction's slowest traces. Same parameters
as `/transactions/detail`, with `k` (default 20, at most 50) instead of
`sample`. Each of the `k` slowest traces is built into a call tree, and its
inferred and internal rows — code, not calls to something else — are gathered
by name:

```json
{
  "service": "orders", "name": "GET /orders", "sampled": 20, "skipped": 0, "inferred": true,
  "methods": [
    { "service": "orders", "name": "OrderService#load", "kind": "internal", "inferred": true,
      "code": "com.example.OrderService.load (OrderService.java:42)",
      "traces": 18, "trace_share": 0.9, "avg_self_ns": 1100000000, "self_share": 0.58,
      "worst_trace_id": "9f2b…", "worst_span_id": "b2…" }
  ]
}
```

`trace_share` is the share of the sample the method was in, `self_share` its
self time over the sample's total duration, and `worst_trace_id` the trace
where it had the most time of its own. A trace of more than 2000 spans is not
read and counts in `skipped`. With `inferred: false` a Java service shows only
what its instrumentation made spans of: see `docs/ulanish/java.md`.

### `GET /api/v1/metrics/red` — `telemetry:read`

A rate/error/duration time series.

| Parameter | Meaning |
|---|---|
| `service` | Required. |
| `operation`, `kind` | Narrow it to one operation or one span kind. |
| `step` | Bucket width: a bare number is seconds, anything else is a Go duration (`30s`, `5m`). Defaults to `1m`. |

The window divided by the step may not exceed 5000 buckets. A week at
one-second resolution is 604 800 points: nothing can draw it, nobody can read
it, and ClickHouse would group every span in retention to produce it. The API
says so and names the knob rather than silently coarsening the series, because
a chart that quietly changed its resolution is a wrong chart.

A bucket in which the service handled no calls carries no error rate and no
latency. It is absent, not zero.

### `GET /api/v1/service-trends` — `telemetry:read`

Every service's window in buckets, in one response: the shape behind each row
of the service list, which the list's totals cannot show.

| Parameter | Meaning |
|---|---|
| `from`, `to`, `env` | As for `/services`. |
| `buckets` | How many buckets to cut the window into, 2–120. Defaults to 30. |

```json
{
  "range": { "from": "…", "to": "…" },
  "step_seconds": 60,
  "trends": [
    { "service": "checkout", "points": [{ "timestamp": "…", "calls": 412, "errors": 3, "p95_ns": 81000000 }] }
  ]
}
```

The step is the window over `buckets`, rounded up to a whole minute — the
rollup's grain — so there may be fewer buckets than asked for, never more.
Calls count what `/services` counts (server and consumer spans), so a row's
buckets add up to the number beside it. Counts, not rates: buckets can be
summed. A bucket in which a service reported nothing is absent, not zero.
Retired services and services outside the caller's scope are left out, as
they are from the list.

### `GET /api/v1/edges/red` — `telemetry:read`

The same series for one line on the map: the calls `client` made to `server`.
Without `client` it is every call into `server`, summed — a database's own
series, since a database never reports one.

| Parameter | Meaning |
|---|---|
| `server` | Required. The callee, as the topology names it. |
| `client` | The caller. Omitted: every caller (for a scoped caller, every caller they may see). |
| `connection_type` | Narrow it to one kind of call (`http`, `grpc`, `db`, `messaging`). |
| `from`, `to`, `env`, `step` | As for `/metrics/red`. |

A scoped caller must be allowed to see `client` when one is named, and `server` must be a
service they may see or not a service at all (a database, a broker). Anything
else is a 404: an edge into a hidden service would say the service exists.

### `GET /api/v1/topology/nodes` — `telemetry:read`

Every service's instances — its nodes, on the flow map — by state over the
window: the health ring drawn around each tier. Each instance is graded on its
own error rate with the same boundaries the console grades a service with
(1%, 5%, 20%); an instance that reported but answered nothing is `idle`.

| Parameter | Meaning |
|---|---|
| `from`, `to`, `env` | As for `/topology`. |

```json
{
  "range": { "from": "…", "to": "…" },
  "services": {
    "checkout": { "total": 3, "ok": 2, "warn": 0, "error": 0, "critical": 1, "idle": 0 }
  }
}
```

One read of `instances_1m` for the whole estate, so a thousand-tier map is one
query per refresh. Scoped like the topology: a scoped caller gets only the
services they may see. A service whose spans carry no `service.instance.id`
has no nodes to count and is absent; the map then draws its ring as one arc in
the tier's own health.

### `POST /api/v1/rca` — `rca:run`

Why one metric moved. Takes a JSON body or a query string, so it can be asked
from a script without writing one.

| Field | Meaning |
|---|---|
| `service` | Required: the symptom. |
| `operation` | Narrow the symptom to one operation. |
| `metric` | `latency_p99` (default), `latency_p50`, `error_rate` or `rate`. |
| `max_hops` | How far downstream to walk. Default 3. |
| `max_causes` | How many candidates to return. |
| `step_seconds` | Bucket width for the correlation. |

```bash
curl -XPOST localhost:8080/api/v1/rca \
  -H 'Content-Type: application/json' \
  -d '{"service":"checkout","metric":"latency_p99","from":1756814400,"to":1756818000}'
```

The response carries the symptom, the detected change point, the weights, and
one entry per candidate with the four terms behind its score: correlation
(0.30), contribution (0.35), lead time (0.20) and change proximity (0.15). They
add up to the score exactly. `notes` says what was missing — no change log, no
downstream, nothing to explain — because a thin answer and a confident one must
not look alike.

A candidate can be a call rather than a service: the edge to PostgreSQL is the
only evidence it exists, and the only way it can be named as a cause.

### `GET /api/v1/changes` — `changes:read`

The deploy and config timeline.

| Parameter | Meaning |
|---|---|
| `service` | One service. |
| `kind` | Comma-separated: `deploy`, `rollback`, `config`, `feature_flag`, `scale`, `infrastructure`, `manual`. |
| `limit` | At most 1000. |

A deploy carries a `verdict` once the deploy watcher has judged it
(`SIRIUS_DEPLOY_VERDICT_DELAY`, 15m, after it happened):

```json
"verdict": {
  "change_id": 12, "service": "checkout", "environment": "production",
  "verdict": "regressed", "method": "version", "base": "v2.4.0", "target": "v2.4.1",
  "operations": [
    { "name": "POST /pay", "verdict": "regressed",
      "base": { "calls": 1000, "...": "…" }, "target": { "calls": 980, "...": "…" },
      "reasons": ["p95 900ms, was 200ms"] }
  ],
  "judged_at": "2026-10-16T12:15:00Z"
}
```

`method` is `version` (the new build against the one it replaced, by
`service.version`) or `time` (the minutes after the deploy against the half
hour before, with `base` `before` and `target` `after`, for a service that sends
no version). `operations` keeps the ten worst. Other kinds of change, and a
deploy not yet judged, have no `verdict`.

### `POST /api/v1/ingest/changes` — `ingest:write`

What a pipeline just did. This is the endpoint that makes RCA's change term
mean anything.

```bash
curl -XPOST localhost:8080/api/v1/ingest/changes \
  -H 'Content-Type: application/json' \
  -d '{
        "service": "payment",
        "kind": "deploy",
        "env": "production",
        "version": "v2.4.1",
        "previous_version": "v2.4.0",
        "title": "Ship the tiered pricing table",
        "author": "release-bot",
        "source": "github-actions",
        "commit_sha": "a1b2c3d4",
        "links": {"pull request": "https://github.com/acme/payment/pull/412"}
      }'
```

`service` is required. `kind` defaults to `deploy` and `occurred_at` to now. An
unknown field is rejected rather than dropped: a deploy job runs unattended, and
a misspelled `commit_sha` should fail on the first run instead of going missing
for a year. The response is the stored event, including its id.

A deploy nobody posts is recorded anyway when the spans show it
(`internal/versionwatch`): every two minutes Sirius reads the last two hours
of server and consumer rollups for a `service.version` that the service did not
send in the hour before its first minute, while another build did. It is
written as `kind: deploy`, `source: telemetry`, at the build's first span,
with `previous_version` the build that served most in that hour and
`metadata.first_trace_id` the trace of that span. A deploy of the same build
already in the log within an hour of it (a pipeline's, or an earlier tick's)
is not written again. A service whose spans carry no
`deployment.environment` is skipped, because the log would file it under
production; one that was silent for the hour before has nothing to compare
and is skipped too.

Both change endpoints need the control-plane database. Without PostgreSQL they
answer 503.

### `GET /api/v1/alerts` — `alerts:read`

Every alert that is firing or pending, plus the ones that resolved recently.
`?include=all` adds the resolved ones. One row per fingerprint — the hash of
rule, service, environment and operation — so a condition re-evaluated every 30
seconds is one row that changes, not a new row per evaluation.

```json
{
  "alerts": [
    {
      "fingerprint": "9f2c…",
      "rule_id": 7,
      "rule": "checkout p99",
      "severity": "critical",
      "service": "checkout",
      "environment": "production",
      "phase": "firing",
      "summary": "p99 latency is 2.4s, above 1s for 6 minutes",
      "value": 2400000000,
      "since": "2026-09-03T09:00:00Z",
      "firing_since": "2026-09-03T09:05:00Z",
      "acknowledged_by": "sre@example.com",
      "silenced": "sre@example.com",
      "silenced_reason": "rolling back the deploy"
    }
  ]
}
```

`silenced` is present when something is firing and nobody was told. It is the
answer to "why did nobody get a message", which is otherwise a question with no
evidence behind it.

`summary_phrase` is `summary` as a catalogue key and its values —
`{"key": "alert.threshold", "args": {"metric": "@alert.metric.error_rate",
"value": "7.2%", "side": "@alert.side.above", "threshold": "5%"}}` — which the
console says in the reader's language. Values arrive formatted in their unit;
`@`-prefixed ones are catalogue terms. An objective's burn (`alert.burn`,
`alert.burn.exhausted`) sends its numbers raw instead, named by the phrase
convention: `long_x`, `lookback_ns`, `left_ratio`. Absent for an alert stored
before it existed; the console then shows `summary`, which is also what every
channel sends.

### `POST /api/v1/alerts/{fingerprint}/ack` — `alerts:ack`

Acknowledges one alert. Escalation stops; the alert keeps firing, because an
acknowledgement is a statement that somebody is looking, not that the problem
went away. Answers `{"acknowledged_by": "…"}`.

### `GET /api/v1/alerts/{fingerprint}/cause` — `alerts:read`

The RCA answer frozen at the moment the alert fired — the same shape `/rca`
returns. It is a snapshot rather than a fresh analysis: by the time somebody
opens it the telemetry has moved on, and what fired the alert is the question.
An alert that fired with nothing to analyse — no change log, no downstream —
answers `{}` rather than 404: the alert exists, its cause was simply not
recorded.

### `GET|POST /api/v1/alert-rules`, `PUT|DELETE /api/v1/alert-rules/{id}`

`alerts:read` to list, `alerts:write` to change. A rule is:

```json
{
  "name": "checkout p99",
  "kind": "threshold",
  "service": "checkout",
  "environment": "production",
  "operation": "",
  "severity": "critical",
  "enabled": true,
  "for_seconds": 300,
  "escalate_after_seconds": 900,
  "definition": { "metric": "latency_p99", "comparator": ">", "threshold": 1000 },
  "channel_ids": [5],
  "escalation_channel_ids": [6],
  "origin": "manual"
}
```

`origin` is read-only and is `automatic` for a rule SIRIUS provisioned when it
first saw the service — see *What a new service is given* in the operations
guide. It is not accepted on write and changes nothing about evaluation; a
POST without it, which is every POST, stores `manual`.

| `kind` | `definition` | fires when |
|---|---|---|
| `threshold` | `metric`, `comparator` (`>` or `<`), `threshold` | the metric crosses the bound |
| `baseline_deviation` | `metric`, `sigma` | the metric leaves the band the baseline predicts |
| `heartbeat` | `stale_after_seconds` | a service that was reporting stops |
| `health` | `scope`, `critical` and/or `warning`, optionally `application`, `min_calls` | see below |
| `log_match` | at least one of `search`, `level`, `attributes`; `threshold`, optionally `comparator` | more (or, with `<`, fewer) matching log lines than `threshold` over the last five minutes |
| `synthetic` | `check_id`, `threshold` (0..1; 0 means every run must pass) | the share of the check's runs that passed over the last five minutes is below `threshold` |

`metric` is one of `latency_p99`, `latency_p50`, `error_rate`, `rate`.
`for_seconds` is the window the condition has to hold for: one scrape over a
bound is a spike, five minutes over it is a problem.

**Health rules** are written the way an operator describes health: critical
and warning criteria, each a list of up to eight conditions joined by `all` or
`any`, applied to everything in a scope at once.

```json
{
  "name": "shop transactions", "kind": "health", "service": "", "operation": "",
  "definition": {
    "scope": "transaction", "application": "shop", "min_calls": 10,
    "critical": { "match": "any", "conditions": [
      { "metric": "error_rate", "comparator": ">", "threshold": 0.1 },
      { "metric": "stalled_share", "comparator": ">", "threshold": 0.05 } ] },
    "warning": { "match": "all", "conditions": [
      { "metric": "latency_p95", "comparator": ">", "threshold": 3, "relative": true } ] }
  },
  "channel_ids": [1]
}
```

- `scope` is `service` (tiers) or `transaction` (business transactions). The
  rule's `service` narrows it to one tier, or to the transactions entering
  through one; `operation` to one transaction; `definition.application` to the
  tiers or transactions of one application. Empty means all of them, up to the
  busiest 200.
- Condition metrics are `error_rate`, `latency_p50`, `latency_p95`,
  `latency_p99`, `rate`, and — for transactions only — `slow_share` and
  `stalled_share`, the shares of calls past three and five times the
  transaction's own baseline.
- With `relative: true` the threshold is a multiple of the same metric over the
  hour before the evaluation window. A condition nothing measured — a latency
  with no calls, a relative one with no hour before — cannot confirm an `all`
  and does not count towards an `any`. A rate is always measured: zero calls is
  a rate of zero, which is what a "traffic below" condition is written for.
- `min_calls` is the traffic below which a subject is not judged at all.

Each subject becomes up to two alerts, one per level, each with a fixed
severity — the rule's own `severity` is not used. The warning is quiet while
the critical holds, so a warning that gets worse reads as the warning resolving
and the critical firing. A subject that leaves the scope while firing — a
transaction nobody calls any more — is resolved. A subject that never fired
stores no state. A caller scoped to some services must name one of theirs: a
rule over every service would alert, by name, on services they were never
given.

### `GET|POST /api/v1/silences`, `DELETE /api/v1/silences/{id}`

`alerts:read` to list, `alerts:write` to change. The simple case is
`{"reason": "rolling back", "rule_id": 7, "minutes": 60}` — silence this, for a
while, starting now. `service`, `environment`, `operation` and `severity` are
the other matchers; an empty matcher matches everything, which the console
prints in words rather than leaving as a blank cell.

A maintenance window is the same object with `recurrence: "weekly"`,
`weekdays` (0 = Sunday), `daily_start` and `daily_end` — for the batch job that
always spikes latency at 02:00 and should not page anyone for it.
`time_zone` (an IANA name such as `Asia/Tashkent`) says which zone those
times are in; empty is the API process's own zone, which in a container is
usually UTC.

`maintenance: true` makes the silence a planned outage: while it is in force
the rules it covers are not evaluated at all, so no incident opens (a plain
silence still opens one and only keeps quiet). A rule already firing when the
window starts carries on, and one still breaching when it ends fires then.

A caller scoped to some services silences and lifts only those: a silence needs
a `service` of theirs, or a `rule_id` whose rule watches one. They are not
listed the silences of other services. One over every service is listed, since
it keeps their alerts quiet too, but lifting it answers 403.

The author is taken from the credential, never from the payload, and the reason
is required: a silence nobody can explain next week is how an outage goes
unnoticed for a quarter.

### `GET|POST /api/v1/channels`, `PUT|DELETE /api/v1/channels/{id}`

`channels:read` to list, `channels:write` to change. `{"name": "oncall chat",
"kind": "telegram", "config": {…}, "enabled": true}`, where `kind` is
`telegram`, `webhook`, `slack`, `email`, `pagerduty` or `opsgenie`.

| kind | config |
|---|---|
| `telegram` | `bot_token`, `chat_id` |
| `webhook` | `url`, `secret` |
| `slack` | `webhook_secret_url` |
| `email` | `host`, `port`, `from`, `to`, `username`, `password` |
| `pagerduty` | `routing_key` (an Events API v2 integration key) |
| `opsgenie` | `api_key`, optionally `region` (`eu` for the EU instance) |

The two on-call kinds keep an incident of their own: a firing alert opens one
keyed on the alert group, and its resolution closes that same incident instead
of sending a second message. A test from the button below opens a real
incident there, which has to be resolved by hand.

**A secret is never returned.** Any config key containing `token`, `password`,
`secret` or `key` comes back as `•••••` when one is set, and sending that
marker back keeps what is stored — so renaming a channel cannot silently wipe
its bot token. The list is deny-by-name rather than allow-by-name, so a new
channel kind that adds a secret fails closed. A webhook's `url` often carries a
token in its path, so it comes back as `https://host/•••••`, and sending that
back keeps the stored address.

A channel is checked when it is saved: a missing setting of its kind, or a
`url` that is not `http` or `https`, is a 400 naming it. An email channel moved
to another `host` needs its password typed again, so that nobody who may edit a
channel can have the stored one sent to a server of their own.

### `/api/v1/synthetic-checks` — `alerts:read` / `alerts:write`

URLs SIRIUS asks on a schedule, so a service nobody is calling is still known
to be up. `GET` lists every check with `last_24h` (runs, failures, average
time and the latest result); `POST` creates, `PUT /{id}` replaces,
`DELETE /{id}` removes, `GET /{id}/results` lists recent runs newest first and
`POST /{id}/run` runs one now and records it like a scheduled run.

```json
{ "name": "shop health", "url": "https://shop.example/health", "method": "GET",
  "expect_status": 0, "contains": "\"ok\"", "interval_seconds": 60,
  "timeout_ms": 5000, "enabled": true, "service": "checkout", "environment": "production" }
```

- `method` is `GET` or `HEAD`: a check that wrote would write every minute.
- `expect_status` 0 accepts any 2xx or 3xx; `contains` must appear in the
  first megabyte of the body.
- `interval_seconds` is 30–3600 (default 60); `timeout_ms` 100–30000 (default
  5000).
- The prober refuses link-local addresses (the cloud metadata endpoint), checked
  on the address actually dialled.
- `cert_expires_at`, on a result and on `last_24h`, is when the server's own
  certificate stops being valid. Absent over plain http.
- One replica probes, under an advisory lock; results are kept for seven days.
- A check with no `service` is everybody's to read and run; changing or deleting
  it needs access to every service. A caller scoped to some services gives a
  `synthetic` rule one of theirs and a check they can see.

### `/api/v1/alert-policies` — `alerts:read` / `alerts:write`

`GET` lists, `POST` creates, `PUT /{id}` replaces and `DELETE /{id}` removes a
routing policy:

```json
{ "name": "critical pages", "enabled": true,
  "severities": ["critical"], "services": ["checkout", "pay*"],
  "environments": ["production"], "kinds": ["threshold", "log_match"],
  "channel_ids": [3] }
```

Every list is a filter and an empty one matches anything; `services` are glob
patterns. A firing alert and its resolution go to the channels of every
enabled policy it matches *in addition to* its rule's own — a policy never
takes a channel away, so adding one cannot silence anything. Escalation stays
the rule's. Once an enabled policy exists, a rule may be saved with no
channels of its own. Writing a policy needs access to every service, because
it routes all of them.

### `POST /api/v1/channels/{id}/test` — `channels:write`

Sends a real message through the channel, now, and answers `{"sent": true}` or
the delivery error. A channel that has never been tested is a channel that
fails during the first outage.

### `GET /api/v1/notifications` — `channels:read`

Delivery receipts: one row per attempt, with the channel, the notification, the
status (`sent` or `failed`), the attempt count and the last error. A
notification that failed silently is indistinguishable from one nobody read.

All of these need the control-plane database. Without PostgreSQL they answer
503.

## Incidents

An alert is a moment; an incident is the story of that moment. The evaluator
opens one when an alert starts firing and resolves it when the alert recovers,
so most incidents arrive without anybody typing. Declaring one by hand is for
the outage nobody has written a rule for yet.

Scoping is the rule alerts use, with one deliberate exception: an incident that
names no service is visible under every scope. An outage nobody attributed is
not an outage nobody may see. An incident whose service is out of scope is a
404 rather than a 403, because saying "this exists but is not yours" says which
services exist.

### `GET /api/v1/incidents` — `incidents:read`

| Parameter | Meaning |
|---|---|
| `status` | repeated, or comma-separated. `unresolved` is the three statuses a triage list wants — open, acknowledged, mitigated |
| `service` | one service |
| `limit` | default 200, ceiling 200 |

Each row carries `duration_seconds`, computed by the API so an ongoing
incident's length does not depend on the reader's clock, and `has_snapshot`,
which says whether the frozen analysis exists. The snapshot itself is only sent
for a single incident: fifty of them is megabytes nobody reads.

An incident the evaluator opened carries `summary_phrase` next to `summary`:
the same sentence as a catalogue key and its values, so the console can say it
in the reader's language. A declared incident has none; its summary is what its
author wrote and is shown as written.

### `POST /api/v1/incidents` — `incidents:write`

```json
{"title":"checkout is timing out","severity":"critical","service":"checkout",
 "environment":"production","summary":"p99 is 1.4s","started_at":"2026-09-06T14:00:00Z"}
```

`started_at` is optional: an incident declared twenty minutes in should be able
to say when it actually started. The first timeline row records the person who
declared it, not the system.

### `GET /api/v1/incidents/{id}` — `incidents:read`

The incident, plus `rca_snapshot` — the analysis exactly as it stood when the
incident opened. It is frozen because the spans it was computed from age out in
days and a postmortem is read for years.

### `PATCH /api/v1/incidents/{id}` — `incidents:write`

A patch: only the fields sent are changed, so two people editing different
halves of the page do not overwrite each other.

```json
{"status":"mitigated","assignee":"ikhtiyor","root_cause":"the connection pool was sized for one replica"}
```

The lifecycle is `open → acknowledged → mitigated → resolved`. A forward move
may skip a status — nobody acknowledges a five-minute blip before it is over —
and each stamps its own timestamp. A **resolved incident may be reopened**, and
reopening clears `resolved_at`, so the duration of the first half is never
reported as the duration of the whole. Every other backwards move is a 400.

### `GET /api/v1/incidents/{id}/timeline` — `incidents:read`

The chronology, oldest first: `detected`, `status`, `assigned`, `comment`,
`alert` (the same alert firing again inside an open incident) and `note`. The
actor is a display name copied at write time, not a user reference: the
timeline must still say who did what after somebody leaves.

### `GET /api/v1/incidents/{id}/recovery` — `incidents:read`

Whether the fix worked. The hour before the incident (ending ten minutes before
its start) is compared with up to thirty minutes after its fix, operation by
operation, by the rule a deploy is judged by. `state` is `recovered`,
`not_recovered`, `insufficient` (too few requests on one side, which is not good
news), `waiting` with `ready_at` (the first five minutes after the fix), `open`,
or `unscoped` for an incident that names no service. `operations` holds up to
ten, the ones still worse first, each with `base` and `target`. It is computed
on read and not stored, so it stops answering when the telemetry ages out.

### `POST /api/v1/incidents/{id}/comments` — `incidents:write`

```json
{"text":"rolled back to v41"}
```

### `GET /api/v1/incidents/{id}/postmortem` — `incidents:read`

Markdown, as a download. It carries the header facts, the impact, the root
cause, the frozen analysis with its ranked candidates, the timeline and the
lessons — and marks the sections nobody has written yet, because a blank
heading reads as "there was no root cause". `?format=json` returns
`{"markdown": "…"}` for the console, which renders it in place.

## Annotations

A marker on the time axis: a deploy nobody logged, a config change made by
hand, a load test, the moment an incident started. Read with `telemetry:read`
because every chart draws them; written with `changes:write`, because writing
one is the same act as posting a change event.

### `GET /api/v1/annotations` — `telemetry:read`

Takes `from`, `to`, `env`, `service` and `incident_id`. A marker whose window
started before `from` and is still running is returned: that is exactly the
context the chart is missing.

### `POST /api/v1/annotations` — `changes:write`

```json
{"service":"checkout","kind":"deploy","text":"rolled back to v41",
 "occurred_at":"2026-09-06T14:07:00Z","ends_at":null,"incident_id":7}
```

`ends_at` makes the marker a window, which the console draws as a band rather
than a line. `DELETE /api/v1/annotations/{id}` removes one.

## Logs

Logs are read with `telemetry:read` rather than with a permission of their own:
a log line and a span from the same process are the same secret, and a role
that could read one but not the other would be a role nobody could explain.
Service scoping applies exactly as it does to traces.

Every log route is absent — 404, not an empty result — when the instance runs
with `SIRIUS_LOGS_ENABLED=false`. An API that answered "no logs found" for a
pillar nothing stores would read as "your service is quiet".

### `GET /api/v1/logs` — `telemetry:read`

The stream, newest first.

| Parameter | Meaning |
|---|---|
| `from`, `to`, `env` | The window, as everywhere else. |
| `service` | One service. Out of scope is a 404. |
| `level` | `trace`, `debug`, `info`, `warn`, `error` or `fatal`, meaning *this band and above*. An emitter that sends warn3 still matches `warn`. |
| `q` | A case-insensitive substring of the message. A token bloom filter prunes granules first, so this is a scan of what survives rather than of the window. |
| `query` | A typed search, as the console's search box sends it: `service:checkout level:error @http.status:500 "connection refused" -healthcheck`. Words and quoted phrases must all be in the message (case-insensitive) and `-word` / `-"phrase"` must not; `service:`, `env:`, `level:`, `trace:`, `span:` are the parameters above and `@key:value` / `-@key:value` an exact attribute match or exclusion. A word whose colon names no field (`error:timeout`) is text. Every part narrows (no OR), at most 24 parts. A field given both here and as a parameter must agree, or it is a 400; so is an unclosed quote or an unknown level. |
| `trace_id`, `span_id` | The correlation: the lines emitted inside one trace, or one span. |
| `pattern` | A pattern hash, as a decimal string. This is what the pattern list drills into. |
| `attr` | Repeatable `key=value`, matched exactly against the log attributes. |
| `before` | A timestamp cursor for paging backwards. Not an offset: an offset over a table still being written to skips or repeats lines. |
| `limit` | At most 1000, defaulting to 200. Past that the API answers 400. |

`pattern_hash` is a string in JSON. It is a 64-bit value, and a JavaScript
number loses the low bits above 2^53, which would make two patterns look like
one.

### `GET /api/v1/logs/volume` — `telemetry:read`

The histogram above the stream, taking the same parameters plus `step`. Counts
are split into total, warnings and errors rather than totalled: the shape of an
error spike against a flat info line is the reason the histogram is there.

It runs against the same predicates as the stream and not against a rollup. A
histogram counting something other than what the list shows would be worse than
no histogram.

### `GET /api/v1/logs/patterns` — `telemetry:read`

The shapes a window's lines take, busiest first. Takes `from`, `to`, `env`,
`service` and `limit` (up to 200).

Each row carries the template, one real line of that shape, the count, how many
of them were errors, and when the shape was first and last seen. With
`new=true` only shapes not written once in the 24 hours before `from` are
returned — the same definition an investigation uses when it puts a "new log
line" on the incident timeline and beside the candidate that wrote it. The template is computed
at ingest, so this reads a per-minute rollup rather than every body in the
window — which is the whole reason patterns are affordable. The rollup keeps 30
days, three weeks longer than the raw lines.

### `GET /api/v1/logs/tail` — `telemetry:read`

Live tail, as server-sent events. Takes the same filter as `/logs`.

| Event | Payload |
|---|---|
| `hello` | The server's clock and the poll interval. |
| `logs` | `{ "lines": [...], "truncated": bool }`, oldest first. |

`truncated` is set when a frame hit its 200-line cap, because a tail that
silently drops lines during a burst is a tail that lies about the burst. The
cursor is a timestamp and only moves forward, so a line is never sent twice.

### `GET /api/v1/logs/coverage` — `telemetry:read`

Why a request has no log line, per service. Takes `from`, `to` and one to 20
`service` parameters, each of which the caller must be allowed to see.

```json
{ "range": { ... }, "coverage": { "billing-api": "untraced", "billing-web": "no_error" } }
```

`none`: the service sent no log line in the window. `untraced`: it sent lines
and none carried a trace id, so none can be tied to a request. `no_error`: its
lines carry trace ids, so a request with none wrote none. Each has a different
fix, which is why the trace page names it rather than listing all three.

## Metrics

Also `telemetry:read`, also scoped by service, and also absent entirely when
`SIRIUS_METRICS_ENABLED=false`.

### `GET /api/v1/metrics/names` — `telemetry:read`

The metrics that have reported, for the picker. Takes `q` (a substring of the
name), `service` and `limit`. Read from the series catalogue rather than from
the points, so offering a list does not mean a `DISTINCT` over a month.

### `GET /api/v1/metrics/series` — `telemetry:read`

The series of one metric: `name`, plus the same `q`, `service` and `limit`.
Each entry carries its attributes, which is the set a chart can be broken down
by, and `last_seen`, so a series nothing has reported for a week can be hidden.

### `GET /api/v1/metrics/query` — `telemetry:read`

One chart.

| Parameter | Meaning |
|---|---|
| `name` | Required. A chart has to be of something. |
| `from`, `to`, `env`, `service` | The window and the narrowing. |
| `step` | Bucket width, same rules and the same 5000-bucket cap as `/metrics/red`. |
| `agg` | `avg`, `sum`, `min`, `max` or `quantile`. An unknown one is a 400 rather than a silent average. |
| `quantile` | The level `agg=quantile` reads, in 0..1. Defaults to 0.99. |
| `group_by` | Comma-separated attribute keys, one line per distinct combination. |
| `attr` | Repeatable `key=value`, matched exactly. |
| `max_series` | How many lines the chart may draw, capped at 100 and defaulting to 20. |

Three things about the answer are worth knowing before reading it:

- **A monotonic cumulative counter comes back as a per-second rate**, whatever
  `agg` asked for, and `aggregation` in the response says `rate`. The stored
  value of such a series is its running total, so charting its average would
  chart how long the process has been up. The first bucket has no predecessor
  and is dropped; so is a negative step, which is a process restart rather than
  a counter running backwards.
- **A histogram is read through its buckets.** `agg=quantile` merges the bucket
  counts across the window and interpolates inside the containing bucket. A
  quantile that falls in the unbounded last bucket is reported as its lower
  bound: claiming a number above the highest boundary would be invention.
- **`truncated` means the chart is showing some of the series, not all.** The
  console says so out loud, because a silently cut chart reads as "this is all
  there is", which is the wrong conclusion to draw during an incident.

Summary and exponential histogram points are never stored. The receiver counts
them and reports the count as OTLP partial success, so a sender learns the real
size of the loss instead of believing an export succeeded.

## Incident engineering

The deterministic RCA layer: what is broken, why it is broken, how far it
reached, and what to do about it. Nothing here is a model, an embedding or a
learned weight — every score is arithmetic with a closed form, and every result
carries the terms that produced it so an operator can disagree with it on
specifics rather than on faith.

Reads over telemetry are `telemetry:read`; anything about an incident is
`incidents:read`, and asking for a fresh analysis is `incidents:write`. Every
route is scoped by service like the rest of the API.

### `GET /api/v1/issues` — `telemetry:read`

Errors grouped by fingerprint, most frequent first. Takes `from`, `to`, `env`,
`service`, `endpoint` and `limit`.

A fingerprint is derived from the exception, the normalised message, the code
location and the endpoint, so the same failure in two versions of a service is
one issue and two different failures in one endpoint are two. Grouping happens
twice: coarsely in SQL to bound the aggregate, then exactly in Go, where
colliding groups are merged.

### `GET /api/v1/issues/{fingerprint}` — `telemetry:read`

One issue in the window, with its affected traces and endpoints. A fingerprint
with no occurrences in the window is a 404, not an empty issue.

### `GET /api/v1/anomalies` — `telemetry:read`

Every series in the window judged against its own baseline, by six detectors.

The severity is not the size of the deviation. A single detector on a single
series stays at low or medium however far it moves; an independent *family* of
signal — latency, errors, saturation, throughput — agreeing about the same
subject is what promotes it to high or critical, and the confirmations are
listed in the response. Two latency detectors cannot vouch for each other.

Each anomaly's `summary` comes with `summary_phrase` for the console, and the
same phrase rides on its timeline event as `message_phrase`.

### `GET /api/v1/predictions` — `telemetry:read`

Series climbing towards a ceiling, with the fit that justifies saying so: the
slope, the r², and when the line reaches the limit. A poor fit is why a
prediction is absent, which is the honest answer for a series that is merely
noisy.

### `GET /api/v1/services/{name}/health` — `telemetry:read`

A 0..100 score with the factors that earned it. A factor nothing could measure
leaves the denominator rather than scoring zero: a service with no change log
must not carry a permanent hole in its score.

### `GET /api/v1/services/{name}/explain` — `telemetry:read`

The same judgement in sentences: what is wrong with this service right now, why
the engine says so, and the evidence behind each clause.

### `GET /api/v1/services/{name}/playbook` — `telemetry:read`

The rules whose conditions match what this service is doing, with their
diagnostic and remediation steps. No commands are generated, and there is no
endpoint that runs anything, deliberately.

### `GET /api/v1/incidents/{id}/investigation` — `incidents:read`

Everything the worker computed about one incident: the ranked candidates and
their score terms, the first bad event, the causal graph, the blast radius, the
computed severity, the normalised timeline, the issues, the anomalies, the
deployments in the window, the matched playbooks and the trace samples that
show the chain.

`statements` lists the database statements that moved against their own
history — the same shape, from the same service to the same database, in the
window and in the baseline before it — costliest first, at most ten. Each
carries its figures on both sides and one or more `verdicts`: `slower` (p95 at
three times its own, with at least 20ms behind the ratio), `amplified` (three
times as many calls per request and at least ten of them: an N+1), `failing`
(5% of calls failed, three times the baseline's share) or `new` (never made in
the baseline, against a database that was). The slower, amplified and slow new
ones are also events on the timeline against the database, which is what lets
a database that got slower without failing be the root cause.

`certainty` says how far the ranking can be trusted, in words:
`conclusive` (the leader scores at least 55 and is more than 5 points ahead),
`ambiguous` (a near tie, or a leader under 55 — two weak causes at once is
the usual shape) or `insufficient` (nothing, or nothing above 35), with a
`reason`. The thresholds are judgments on the 0–100 evidence score, not
probabilities. `engine` is the version of the arithmetic (`phase19.2`);
`TestAccuracy_TopOneTopThreeAndUncertainty` measures top-1 and top-3 over the
recorded failure scenarios (11/11 and 11/11 at this version) and fails on a
confident wrong answer.

An incident nothing has analysed yet is a **404**, and that is not the same as
an empty investigation: "nobody has looked at this" is a state with a button,
"the analysis found nothing" is a conclusion. The other sub-resources below are
views onto this same document, for callers that want one part of it.

### `GET /api/v1/incidents/{id}/root-cause` — `incidents:read`

The candidate, the ranking behind it, the weights that produced the ranking and
the first bad event.

A score is 0..100 of *evidence*, never a probability, and the label beside it is
the API's own word for what that number means. Each term says whether it could
be evaluated at all: a term that could not be judged leaves the denominator
instead of scoring zero.

### `GET /api/v1/incidents/{id}/evidence` — `incidents:read`

What was observed: the evidence behind the candidate, the grouped issues and
the anomalies of the window.

### `GET /api/v1/incidents/{id}/blast-radius` — `incidents:read`

How far it reached — services, endpoints, dependencies, traces, errors,
timeouts and the p95 latency it added — together with the computed severity and
the factors behind it.

### `GET /api/v1/incidents/{id}/playbook` — `incidents:read`

The playbooks matched for this incident rather than for a service in general.

### `GET /api/v1/incidents/{id}/autopsy` — `incidents:read`

The write-up, generated from the analysis: what happened, the root cause, the
first bad event, the timeline, the blast radius, time to detect and recover,
what would have caught it — services with no alert rule, services with no
objective, missing resilience — and the whole thing again as markdown, which is
the artefact that leaves the console.

The coverage half is filled in only when the alert and objective stores are
both present. Without them the report says it did not check, rather than
asserting that nothing exists.

Every sentence the engine wrote comes with its phrase, for the console to say
in the reader's language: `what_happened_phrases` (one per sentence),
`root_cause_phrase`, `first_bad_event_phrase`, and for each list a
`*_phrases` array index for index with it. Beside what a person wrote there is
no phrase. A prevention step's phrase is `null`: it is the playbook's own
text, named by `prevention_playbook`. The markdown stays English.

### `POST /api/v1/incidents/{id}/investigate` — `incidents:write`

Asks for a fresh analysis. Answers **202** with the *previous* investigation as
`current`, if there is one.

It is 202 and not 200 for a reason worth stating: computing an investigation is
a window of spans, six detectors per series and a graph, and doing that on a
request thread is the one thing this phase is not allowed to do. A caller that
rendered `current` as the result of its own request would show a stale analysis
as a fresh one.

## Analysis

The distribution of a window and what separates one part of it from another.
Both routes are `telemetry:read`, scoped like traces, and absent when no
analysis store is configured.

### `GET /api/v1/analysis/heatmap` — `telemetry:read`

Spans bucketed by time and by duration. Takes `from`, `to`, `env`, `service`,
`operation`, `status` (`error` or `ok`), `step` and `exemplars`.

Duration buckets are `floor(log10(duration_ns) * 2)` — two per decade — which is
the resolution at which a bimodal latency distribution is visible without the
grid becoming noise. Each cell carries its count, how many of them failed, and a
sample of the trace IDs behind it, so a hump in the picture is one click from
the traces that made it. `max_count` is computed server-side and the colour
scale is built from it, so the legend and the grid cannot disagree.

### `POST /api/v1/analysis/attributes` — `telemetry:read`

Compares two populations of spans and ranks the attributes that separate them.

It is a POST because the request carries two windows and two duration bands,
which no query string stays readable through. `selection` and `baseline` each
take `from`, `to`, `min_duration_ns`, `max_duration_ns` and `only_errors`; the
usual `service`, `operation`, `env` and window apply to both.

Rows are ranked by `|p_sel − p_base| × p_sel` — how different an attribute is,
weighted by how much of the selection it actually covers, so a value present in
two of a thousand slow spans cannot outrank one present in half of them. A value
never seen in the baseline is smoothed to one hypothetical occurrence rather
than reported with an infinite lift, which is unencodable in JSON anyway.

### `GET /api/v1/stream` — `telemetry:read`

Live updates as server-sent events. One way, so SSE rather than a socket: the
browser reconnects on its own, a proxy understands it, and `curl -N` reads it.

| Event | Payload |
|---|---|
| `hello` | What this server has behind it, including whether a change log is configured. |
| `services` | The five-minute rollup moved. Sent only when it actually changed. |
| `changes` | New change events, exactly as `/changes` returns them. |
| `warning` | Something the stream could not do, without closing the connection. |

A comment is sent every 20 seconds so no proxy closes an idle connection, and
`Last-Event-ID` is honoured, so a reconnect after a short outage still catches
the deploy it missed. The rollup is hashed before it is sent: a wall display
would otherwise receive identical numbers forever with no way to tell a live
system from a frozen one.

```bash
curl -N 'localhost:8080/api/v1/stream?env=production'
```

The `services` frame deliberately carries no rollup for the caller's own window
— its window is a fixed five minutes, and rendering that under a "last 6 hours"
heading would be a lie. It is a notification to re-ask, not an answer.

## Headers

Every response carries `X-Content-Type-Options: nosniff`, `Referrer-Policy:
no-referrer` and `X-Frame-Options: DENY`, including the error responses that
never reach a handler. The console listener adds a content security policy to
the document it serves; the API is JSON and does not need one.

CORS is an allow-list (`SIRIUS_API_CORS_ORIGINS`). The shipped default is `*`,
which echoes whatever `Origin` arrives — the stack is published on a different
address on every host it runs on, and an allow-list edited per address is a
support burden nobody was going to accept. Set it to real origins for a
deployment that has a stable name.
