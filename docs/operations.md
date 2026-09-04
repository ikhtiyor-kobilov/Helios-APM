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

## Alerting

The evaluator runs inside `helios serve` — one goroutine on a 30-second ticker,
not a second binary. It holds a PostgreSQL advisory lock, so running two API
replicas is safe: exactly one of them evaluates, the other logs that the lock is
held and carries on serving. Which one has it does not matter, and losing it is
a log line rather than an error.

Nothing about alerting is configured in `.env`. Rules, channels and silences
live in PostgreSQL and are edited in the console, because a bot token in an
environment file ends up in every `docker compose config`, every backup and
every screen share.

### Setting up Telegram

1. Talk to [@BotFather](https://t.me/BotFather), `/newbot`, and keep the token.
2. Add the bot to the group that should receive alerts, and — if it is a group
   rather than a direct chat — make it an administrator, or Telegram will not
   deliver its messages.
3. Get the chat ID: send one message in the group, then
   `curl 'https://api.telegram.org/bot<TOKEN>/getUpdates'` and read
   `result[].message.chat.id`. A group ID is negative (`-1001234567890`).
4. Administration → Channels → add a `telegram` channel with the token and the
   chat ID, then press **Send test**. The failure message is the point of that
   button: `chat not found` means step 2 was skipped, `Unauthorized` means the
   token is wrong.
5. Administration → Settings → `console_url`: the address the **Open** button in
   a message points at. With it empty the button is not shown, which is better
   than a link that does not work.

HELIOS long-polls `getUpdates` rather than registering a webhook, so it needs no
inbound port, no public DNS name and no TLS certificate. One poller runs per
enabled Telegram channel, reconciled on a timer, so a bot configured from the
console starts answering without a restart.

A tap on **Acknowledge** or **Silence 1h** is recorded as the Telegram user who
made it — recorded as `telegram:<username>` — not as a HELIOS account, unless an operator has
linked the two. Putting an unproven name in the audit log would be worse than a
vague one.

### Writing a rule

Administration → Alert rules. A rule needs a service, a condition, a `for`
window and at least one channel; a rule with no channel fires into nothing and
the form says so.

- **Threshold** — the rule everybody writes first. `latency_p99 > 1000` on
  `checkout`, `for` 300 seconds.
- **Baseline deviation** — fires when the metric leaves the band the
  Holt-Winters model predicts, which catches "slower than this service normally
  is at 3pm on a Tuesday". Needs a few days of history to be worth anything.
- **Heartbeat** — fires when a service that was reporting stops. This is the
  failure a threshold cannot see: no data means no metric to breach.

`slo_burn` is in the schema and refused by the evaluator until phase 13.

**Preview** on a rule row replays the last day of the same series the evaluator
reads and says how many separate episodes the rule would have fired on, with
the worst value in each. Use it before saving a rule that pages: a rule that
would have fired eleven times yesterday will fire eleven times tomorrow. A
baseline preview is marked `≈` — it approximates the seasonal model with the
day's own mean and standard deviation, which answers "roughly how noisy is
this" and nothing finer.

A threshold is typed in the unit the metric is measured in — milliseconds for a
latency, a percentage for an error rate — and stored in the nanoseconds and
fractions the evaluator compares against.

Start with `for` at five minutes and severity at `warning`. A rule that pages
on one bad scrape is a rule somebody will silence permanently within a week,
which is worse than not having written it.

### Silences and maintenance windows

Every silence carries a matcher, a reason, an author and an expiry. The author
comes from the credential and the reason is required — a silence nobody can
explain next week is how an outage goes unnoticed for a quarter, and nothing is
silenced forever by accident.

From the Alerts page, **Silence** on a row defaults to silencing that *rule*,
not the whole service: silencing the service during one bad deploy also
silences every other rule watching it.

For the batch job that always spikes latency at 02:00, create a silence with
`recurrence: "weekly"`, the weekdays and a daily window (`POST /api/v1/silences`
— see `docs/api.md`). A recurring silence is the honest form of "this is normal
at this hour"; disabling the rule outright loses it for the other 23.

### When a notification does not arrive

Administration → Channels lists the recent deliveries, one row per attempt with
the status and the last error. Work down this list:

1. Is the alert firing, or still `pending`? Only the firing transition
   notifies, and a rule with a five-minute `for` window is silent for five
   minutes by design.
2. Is it silenced? The Alerts page names the silence and its author on the row.
3. Did the delivery fail? The receipt carries the channel's own error.
4. Did the rule have a channel at all? Administration → Alert rules shows the
   channels per rule, and `—` means nobody was ever going to hear about it.
5. Is PostgreSQL up? Alerting is entirely control-plane; without it the
   endpoints answer 503 and the evaluator does not run.

Escalation delivers a second time to the escalation channels when nobody
acknowledges within `escalate_after_seconds`. It stops on acknowledgement or
resolution, never on repetition.

## SLOs and error budgets

An SLO is stored in PostgreSQL and judged in ClickHouse: the promise is
control-plane data, and the counts that decide it are telemetry.

### Writing one

**SLOs → New objective.** Four decisions:

- **Availability or latency.** Availability counts anything that did not fail.
  Latency additionally requires the request to finish inside a threshold, and
  an error is never counted as fast.
- **The threshold**, for a latency objective. It is a dropdown, not a number
  field: the counts behind it are pre-aggregated per minute against a fixed
  ladder (5ms to 10s), because raw spans live seven days and an SLO window is
  thirty. Interpolating between rungs would put an estimate inside a number
  people freeze releases on.
- **The objective.** 99.9% over 30 days is 43 minutes of failure. Start lower
  than feels right: an objective nobody can meet is one nobody defends, and
  moving it up later is easier than explaining a permanently red dashboard.
- **The window.** Thirty days by default. A shorter window reacts faster and
  forgives faster; a longer one is a stronger promise and a slower signal.

The first budget appears within a minute. Objectives created on an instance
that has been running a while show history immediately: migration 005 backfills
from the spans still on disk, which is up to seven days.

### Reading the page

Objectives are ranked by **budget remaining**, not by name, because during an
incident the only question is which promise is closest to broken. Each row
carries the SLI over the window, the burn rate over the last hour and — when
that rate is one the window cannot absorb — when the budget runs out at it.
That last number is a projection of the current rate, not a forecast: it holds
exactly as long as the rate does.

Opening a row draws the burndown: the budget consumed across the window, with a
line where it is exhausted. Flat, a step, then flat again is an incident that
was survived. A steady climb is a service that is quietly missing its promise
every day, which no threshold alert will ever tell you about.

A budget below zero is shown as below zero. The bar empties, and the numbers say
how far past.

### Alerting on a budget

Create a rule under Administration → Alert rules with kind **SLO burn**, point
it at an objective, and give it channels. It has no `for` window and no metric:
the four fixed pairs carry their own windows.

| severity | long | short | factor | catches |
|---|---|---|---|---|
| critical | 1h | 5m | 14.4 | a hard outage, within minutes |
| critical | 6h | 30m | 6 | a heavy but not total failure |
| warning | 1d | 2h | 3 | a slow bleed worth a ticket |
| warning | 3d | 6h | 1 | a chronic drift that will still miss the target |

Both windows of a pair must exceed the factor. The long one says the burn is
real; the short one says it is still happening, which is what stops an alert
sitting on the screen for an hour after recovery.

The rule's own severity is what fires and what silences match on — the pair that
tripped is named in the message instead. A severity that changed from tick to
tick would slip past a silence somebody set during the incident.

### When an SLO shows no data

1. Is anything reaching the service under that name and environment? SLIs are
   counted from **server** spans: an SLO is a promise about what a service
   serves, not about what it calls.
2. Is the operation filter right? An objective naming an operation counts only
   that span name, exactly as written.
3. Was the objective created before the instance started receiving? The rollup
   only has what arrived, plus whatever the migration backfilled from spans on
   disk.

`slo_events_1m` keeps 45 days — a 30-day window plus enough to look at the one
that closed last week. Raising `window_days` past 45 will read as a shorter
window than it promises until that TTL is raised with it.

## Logs and metrics

Three pillars, three pipelines. Each signal gets its own ring buffer, its own
write-ahead log and its own batcher, because one shared buffer would make them
compete for the same slots and the loser would be whichever signal happens to
be quiet: a service logging a megabyte a second would push out the spans an
incident is being diagnosed from.

```
HELIOS_LOGS_ENABLED=true       # serves /v1/logs on the collector, /api/v1/logs on the API
HELIOS_METRICS_ENABLED=true    # serves /v1/metrics and /api/v1/metrics/*
```

Turning one off does not make its endpoint answer politely — it unregisters it.
An exporter aimed at a disabled pillar gets a 404 rather than a 200 for
telemetry nothing stored.

`HELIOS_RING_BUFFER_SIZE`, `HELIOS_BATCH_MAX_SPANS`, `HELIOS_BATCH_MAX_DELAY`
and `HELIOS_WAL_MAX_BYTES` apply to each stream. The WAL limit is therefore a
limit per stream and not a total, deliberately: an operator sizing the WAL is
answering "how long may a ClickHouse outage last", and that answer does not get
shorter because a second signal was enabled.

Spans keep the configured WAL directory itself; logs and metrics get `logs/`
and `metrics/` subdirectories of it. An upgrade must find the span segments the
previous version left at the root, and relocating them would lose whatever the
collector was holding when it stopped.

### Sending logs

Any OTLP log exporter works. From an application already exporting traces, the
same endpoint with `/v1/logs` and the same API key is all that changes; a
logger that attaches the trace context is what makes the correlation panel on
the trace page useful, and a logger that does not is why that panel is
sometimes empty.

Patterns are computed at ingest, not at query time. Digit runs are replaced
only where they stand alone, so `v2`, `h2` and `utf8` stay part of the message,
and only the first line of a body is templated — a stack trace's frames repeat
the same shape, and keeping them would make every line number its own pattern.

### Infrastructure metrics through the Collector

Host, container, database and web-server metrics need no application change:
run an OpenTelemetry Collector beside them and point its OTLP exporter at
HELIOS.

```yaml
receivers:
  hostmetrics:
    collection_interval: 30s
    scrapers: { cpu: {}, memory: {}, disk: {}, filesystem: {}, network: {}, load: {} }
  postgresql:
    endpoint: postgres:5432
    username: helios
    password: ${env:POSTGRES_PASSWORD}
    tls: { insecure: true }

processors:
  resourcedetection: { detectors: [env, system] }
  # Without a service.name the points arrive unattributed, and scoping cannot
  # decide who may see them.
  resource:
    attributes:
      - { key: service.name, value: infra, action: upsert }
  batch: { timeout: 10s }

exporters:
  otlphttp:
    endpoint: http://helios-collector:4318
    headers: { "X-Helios-Key": "${env:HELIOS_INGEST_KEY}" }

service:
  pipelines:
    metrics:
      receivers: [hostmetrics, postgresql]
      processors: [resourcedetection, resource, batch]
      exporters: [otlphttp]
```

Two OTLP metric types are refused rather than stored: summary, whose
pre-computed quantiles cannot be re-aggregated, and exponential histogram,
which needs its own bucket layout. The refusal is counted per data point and
returned as OTLP partial success, so the sender learns the size of the loss.
Storing a summary's quantiles as a gauge would chart something that looks right
and is wrong.

### Retention

Logs follow the **raw** retention setting, alongside spans — seven days by
default. The pattern rollup and the metric points follow the **rollup**
setting, thirty days by default. Metric points are raw rows but belong to the
rollup budget on purpose: a point is already an aggregate, a month of them
costs a fraction of a week of spans, and "was it always like this" is the
question they exist to answer, which a seven-day window cannot.

The metric series catalogue drops a series 30 days after it last reported, so
the picker does not accumulate the names of things that no longer exist.

### When logs or metrics show nothing

1. Is the pillar on? `HELIOS_LOGS_ENABLED` / `HELIOS_METRICS_ENABLED`, and the
   collector logs one line per stream at startup.
2. Is the exporter pointed at the right path? `/v1/logs` and `/v1/metrics` are
   separate endpoints from `/v1/traces`; a 404 in the exporter's own logs is
   the answer.
3. `docker logs helios-collector | grep 'pipeline stats'` reports each stream
   separately — `kind=logs` accepted, spilled, dropped. Accepted rising with
   nothing on screen is a query problem; accepted flat is an ingest problem.
4. For metrics specifically: is the point type one HELIOS stores? A summary is
   refused, and the export response says how many points were dropped.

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
- A notification channel's secrets — a bot token, an SMTP password, a webhook
  secret — are never returned by any endpoint and are redacted in every log
  line. Any config key containing `token`, `password`, `secret` or `key` is
  treated as one, so a new channel kind fails closed rather than leaking.
