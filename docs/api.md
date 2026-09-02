# The HELIOS API

Everything the console does, it does through these endpoints. They are REST and
JSON, they are stable within a release, and they are meant to be usable from a
shell during an incident — which is why every one of them answers a `curl` with
no headers beyond `Accept`.

Durations are nanoseconds and carry an `_ns` suffix. Timestamps are RFC 3339 in
UTC. Nothing is converted on the way out: the API sends what it stored.

The API listens on `:8080` (`HELIOS_API_HOST_PORT`). The same handler is mounted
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

## The shape of every failure

```json
{ "error": { "code": "bad_request", "message": "step must be positive" } }
```

| Code | Status | When |
|---|---|---|
| `bad_request` | 400 | A parameter is missing, malformed, or past a limit. The message names the parameter. |
| `not_found` | 404 | The trace aged out, or the service emitted no spans in the window. |
| `method_not_allowed` | 405 | Right path, wrong verb. |
| `unavailable` | 503 | The endpoint needs a component this deployment does not have — the change log without PostgreSQL, RCA without an analyzer. |
| `internal` | 500 | Anything else. The detail is in the process log, not the response: a store error carries connection strings and table names. |

A 503 is deliberately not an empty success. "Nothing was deployed" and "nobody
told us what was deployed" are different claims, and the console shows them
differently.

## Endpoints

### `GET /api/v1/health`

Liveness plus the build version. Takes no parameters and touches no store, so
it stays useful when ClickHouse is the thing that is broken.

```json
{ "status": "ok", "version": "v0.9.0" }
```

### `GET /api/v1/services`

The service registry with a RED rollup each: calls, errors, error rate, calls
per second and p50/p95/p99 over the window.

```bash
curl 'localhost:8080/api/v1/services?from=2026-09-02T09:00:00Z&to=2026-09-02T10:00:00Z'
```

### `GET /api/v1/services/{name}`

One service: the same rollup, plus its operations, its upstreams and its
downstreams. A service with no spans in the window is a 404, not an empty
object — an idle service and a misspelled one should not look the same.

### `GET /api/v1/topology`

Nodes and edges of the service map, each carrying its own RED numbers. Nodes
are `service` or `infrastructure`; the second kind is inferred from client
spans, because PostgreSQL and Redis emit none of their own.

### `GET /api/v1/traces`

The trace list.

| Parameter | Meaning |
|---|---|
| `service`, `operation` | Filter to traces that touched them. |
| `status` | `error` or `ok`. |
| `min_duration_ns` | Slowest-first triage. |
| `limit` | Rows, at most 1000. Past that the API answers 400 rather than reading far more of ClickHouse than the answer justifies. |

```bash
curl 'localhost:8080/api/v1/traces?service=checkout&status=error&limit=10'
```

### `GET /api/v1/traces/{id}`

One trace with every stored span: parents, children, attributes, events and
links. A trace that has aged out of the TTL is a 404.

### `GET /api/v1/metrics/red`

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

### `POST /api/v1/rca`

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

### `GET /api/v1/changes`

The deploy and config timeline.

| Parameter | Meaning |
|---|---|
| `service` | One service. |
| `kind` | Comma-separated: `deploy`, `rollback`, `config`, `feature_flag`, `scale`, `infrastructure`, `manual`. |
| `limit` | At most 1000. |

### `POST /api/v1/ingest/changes`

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

Both change endpoints need the control-plane database. Without PostgreSQL they
answer 503.

### `GET /api/v1/stream`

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

CORS is an allow-list (`HELIOS_API_CORS_ORIGINS`). The shipped default is `*`,
which echoes whatever `Origin` arrives — the stack is published on a different
address on every host it runs on, and an allow-list edited per address is a
support burden nobody was going to accept. Set it to real origins for a
deployment that has a stable name.
