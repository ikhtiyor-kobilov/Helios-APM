# Running HELIOS

This is the operator's document: how the stack is put together, what to turn
when it is unhappy, and how to find out why rather than guessing.

## The shape of a deployment

```
OTLP (4317 grpc, 4318 http) -> helios-collector -> ClickHouse
                                     |                  ^
                                     +-- WAL (disk)     |
                                                        |
browser -> helios-console (:8081) -> helios (:8080 API) -+
           nginx: app + /api/ proxy     |
                                        +-> PostgreSQL   change log, control plane
```

Two binaries, the console's nginx, and two stores. There is no cache tier: Redis shipped with the
stack until 2026-09-30 without a line of code reading it, and was removed.

The split between the planes is the point: query load must never throttle
ingest, so the collector owns the hot path and holds no query state, while the
read binary holds nothing that cannot be rebuilt and can be restarted at any
moment without losing a span.

`make up` starts all of it. There are two images: one build for both Go
binaries, and the console's (`web/console/Dockerfile`), so a front-end release
rebuilds and restarts the console alone. The migration runs as a one-shot
container that the API waits for, so the API never serves against a stale
schema.

The console reaches the API over a network of its own,
`HELIOS_CONSOLE_NETWORK_SUBNET`, with nothing else on it. Compose puts that
subnet at the front of `HELIOS_API_TRUSTED_PROXIES`: the console's nginx
appends the client to `X-Forwarded-For`, and the API believes it only from
there. If the subnet collides with a network on the host, `docker compose up`
says so; pick another free range in `.env`.

## Configuration

`.env` is the only source. The Makefile, both compose files and every container
read from it, and nothing is duplicated in a second place — if a knob is needed,
it goes into `.env` first, with the reasoning beside it.

The values that matter most on a small host:

| Knob | Why it matters |
|---|---|
| `HELIOS_BATCH_MAX_SPANS`, `HELIOS_BATCH_MAX_DELAY` | Together they decide how large a ClickHouse part is. At low span rates the delay is what fires, so it — not the span count — sets the part size. |
| `HELIOS_SERVICE_GRAPH_WINDOW`, and the collector's sweep interval | How long an unmatched span waits for the other half of its call, and how often the matcher writes what it gave up on. |
| `CLICKHOUSE_CPU_LIMIT` and the other `*_CPU_LIMIT`s | ClickHouse sizes its background pools from the cgroup when one exists and from the host's core count when it does not. |
| `*_HEALTHCHECK_INTERVAL` | Each check is a `docker exec`: a new process and a new namespace. Six containers on a five-second rhythm is a permanent background load. |
| `HELIOS_API_CORS_ORIGINS` | `*` echoes every `Origin`. Convenient on a host whose address changes; set real origins when there is a stable name. |
| `HELIOS_PPROF_ADDR` | Empty turns profiling off, which is the default. See below. |

### What one wrong number does

The default of `HELIOS_BATCH_MAX_DELAY=1s` was, on a small workload,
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
| `helios` | 120 MB |
| `helios-collector` | 220 MB |

About 1.8 GB for the whole stack, and ClickHouse is two thirds of it. If the box
is under pressure, `CH_MAX_SERVER_MEMORY_USAGE` and the span TTL are the two
knobs that move the number; the other five containers are already tight.

Disk is dominated by ClickHouse. Spans carry a seven-day TTL, and the rollups
are materialised views over them, so the steady-state size is a function of the
span rate and nothing else.

## Capacity

Measured on **2026-09-30** on the reference host (a 12-vCPU virtual machine,
3.8 GiB RAM) against an isolated copy of the stack, with a generator sending a
three-tier topology over OTLP/HTTP: seven spans and three log records per
request, 1% errors, database and cache calls on every trace.

| Offered load | Accepted | Lost | collector | ClickHouse | OTLP p50 / p99 |
| --- | --- | --- | --- | --- | --- |
| 350 spans/s + 150 logs/s | all | 0 | 0.35 cores | 0.66 cores | 73 ms / 276 ms |
| 2,100 spans/s + 900 logs/s | all | 0 | 0.71 cores | 0.73 cores ¹ | 65 ms / 228 ms |
| 4,100 spans/s + 1,750 logs/s | all | 0 | 1.27 cores | 1.46 cores | 156 ms / 2.3 s |

¹ with `CLICKHOUSE_CPUSET` pinning ClickHouse to three cores; 1.13 cores
without it.

Past ~4,000 spans a second the collector's two cores are the ceiling: requests
queue in the receiver, OTLP latency climbs into seconds, and nothing is lost —
the ring buffer and WAL absorb it. A service that sends more than that should
sample at the SDK or turn on `HELIOS_SAMPLING_ENABLED`.

What the run changed, and why:

- **The ring buffer moves requests, not records.** A span per channel send was
  43% of the collector's CPU at 2,000 spans/s. One send per request is what
  `internal/pipeline/ingress.go` does now, still bounded in records.
- **Log templating skips the passes that cannot match.** Ten regexp passes per
  line were 7% of the collector; a line with no digit, `@` or `://` now skips
  most of them (22.6 µs → 6.4 µs per line).
- **The collector's inserts are synchronous.** It already batches up to
  `HELIOS_BATCH_MAX_SPANS`; `async_insert` on top only made each flush wait for
  the server's buffer. The API's small writes keep it.
- **Per-service reads run four at a time.** The SLO list, the anomaly scan and
  the predictions were one ClickHouse round trip after another.
- **CPU caps.** The API's 0.75 of a core was throttled in 22% of periods while
  idle — the Go runtime spends 75 ms of quota in one burst on two threads — so
  it is 1.5 now. The collector's 1.25 was throttled in 19–30% of periods at
  2,000 spans/s and is 2.

On a virtual machine, set `CLICKHOUSE_CPUSET`. Every cross-core thread wake-up
is a VM exit there, and ClickHouse wakes hundreds of threads: pinned to three
cores it used 0.09 cores idle instead of 0.24, measured back to back.

To repeat the run, bring up a second stack from a copy of `.env` with its own
`COMPOSE_PROJECT_NAME`, container names and host ports, so the test data never
lands in the instance people use.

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
address collides with the API or either OTLP listener, because that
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
throughput claim. Run them on an otherwise idle host: under load the profile is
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
| Console shows no services | `make traffic`. If spans are arriving, the window is the problem, not the data. |
| Spans arrive but the graph is empty | The graph needs client *and* server spans, matched within `HELIOS_SERVICE_GRAPH_WINDOW`. One uninstrumented side gives an inferred edge at best. |
| `/api/v1/rca` answers 503 | No analyzer: ClickHouse is unreachable. Check the API log at boot. |
| `/api/v1/changes` answers 503 | No control plane. PostgreSQL is down, and RCA is scoring without the deploy term — its `notes` will say so. |
| High host load, low span rate | Part churn. Look at `system.parts` in ClickHouse and at the batching knobs above. |
| The console stops updating | The live stream dropped. The header stops saying **live**, and the console falls back to polling on its own. |
| A container restarts in a loop | Memory limit. Every service has one in `.env`, and the small ones are deliberately tight. |

Useful one-liners:

```bash
make traffic          # what arrived in the last five minutes
make graph            # the service graph as the collector inferred it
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

The owner is created at start-up from `HELIOS_BOOTSTRAP_EMAIL` and
`HELIOS_BOOTSTRAP_PASSWORD`, and only while the `users` table is empty, so a
fresh `docker compose up -d` needs no second step. It never overwrites an
account that already exists — an environment file that leaked would otherwise be
a takeover, and it is also why editing those two values later has no effect.

`.env` ships with `admin@helios.local` / `helios-change-me`. That file is
tracked in git, so those credentials are public knowledge and the first thing to
do on any instance that is reachable by anyone else is to replace them:

```bash
docker compose exec api helios bootstrap --reset-password
```

Blank both variables instead, and no account is created: the instance serves the
login screen, refuses every credential, and says so in its startup log. Set them
to your own values before the first start and that account is the one you get.

```bash
# in .env, before the first `docker compose up -d`
# HELIOS_BOOTSTRAP_EMAIL=you@example.com
# HELIOS_BOOTSTRAP_PASSWORD=<at least twelve characters>
make bootstrap        # only needed if the API started before you set them
```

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

### What a new service is given

A service is watched from its first span, not from the first time somebody
opens the console. When discovery sees a service it has not provisioned before,
HELIOS writes it one objective and three rules:

| What | Value | Why this one |
|------|-------|--------------|
| SLO — Availability | 99.9% over 30 days | the number most teams pick, and high enough that one failed request is not an incident while an outage is |
| Rule — No telemetry | heartbeat, 10 minutes | a service that stops sending has no metric left to breach a threshold |
| Rule — Error rate above 5% | threshold, held 5 minutes, critical | needs no history, so it works on the first day |
| Rule — Latency above baseline | 3σ from the fitted model, held 5 minutes | watches latency without anybody guessing a millisecond figure |

Only a span earns them. A name that arrives with metrics or logs alone — a
host's `hostmetrics`, a database or Redis container named by `docker_stats`, a
sidecar — is still listed and its last sighting still recorded, but it has no
requests to fail, so an availability objective and an error-rate rule would
watch a series that never comes. It is provisioned on the flush that carries
its first span, if one ever does. `unknown_service` — what an SDK sends when
nobody set `service.name`, sometimes as `unknown_service:java` — is never
provisioned: every unnamed agent in the estate lands on it.

No latency *objective* is created. Its threshold has to be a rung on the
latency ladder, and on the day a service is discovered there is nothing to pick
one from — a guessed error budget is worse than none, because releases get
frozen on it. Add one by hand once the service has a week of traffic.

None of the four is bound to a notification channel: a fresh instance has none,
and one chosen for you would page whoever was configured first. They fire into
the console until you route them.

They are ordinary rules. Edit them, disable them, delete them — and a default
you delete stays deleted, because the service is marked as provisioned once
(`service_registry.provisioned_at`, migration 013) rather than checked against
a list on every sighting. The console marks what it wrote itself as
*automatic*; the column is `origin` on both tables and it changes nothing about
how a rule is evaluated.

Purging a service takes its automatic rules and objective with it — what
HELIOS wrote, HELIOS removes — and leaves anything a person wrote about that
service alone. The purge response counts both as `removed_rules` and
`removed_objectives`.

Set `HELIOS_AUTO_PROVISION=false` to turn the whole thing off. Nothing new is
written; what was already written stays. An instance that upgrades into this
gets the defaults for the services it already has, on their next sighting,
which is the next ten seconds.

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
environment file ends up in every `docker compose config` and every screen
share.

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
    # The utilisation metrics are off by default, and they are the ones the
    # investigation reads: system.cpu.time alone is a counter of seconds.
    scrapers:
      cpu: { metrics: { system.cpu.utilization: { enabled: true } } }
      memory: { metrics: { system.memory.utilization: { enabled: true } } }
      filesystem:
        metrics: { system.filesystem.utilization: { enabled: true } }
        exclude_fs_types: { fs_types: [squashfs, overlay, tmpfs], match_type: strict }
      disk: {}
      network: {}
      load: {}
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

How those points are read during an investigation — idle as the complement
of busy, only the `used` memory state, read-only mounts left out — and the
Docker half of the same picture (`docker_stats`, CPU against the container's
own limit, throttling) are in `docs/ulanish/docker.md`. A ready-made agent
for both halves ships in `deploy/agent`.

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

## Ingest buffering

The collector answers 200 once a record is in its ring buffer or, when that is
full, its WAL. What that promise covers depends on how it stops:

| How the collector stops | What is lost |
|---|---|
| SIGTERM (`docker compose stop`, a rolling update) | Nothing: it stops accepting, lets the tail sampler forward its last window, then drains the buffer and batcher. The drain has 20 seconds in all; a write ClickHouse refuses, or one it has not answered by then, goes to the WAL instead. The supervisor's grace is 45s in both `docker-compose.yml` and the chart, so the drain is not cut short. |
| SIGKILL, the OOM killer, a host crash | Whatever was only in memory: up to `HELIOS_RING_BUFFER_SIZE` records per stream, the batch being assembled (up to `HELIOS_BATCH_MAX_DELAY`), and traces still inside the sampler's `HELIOS_TRACE_ASSEMBLY_WINDOW`. The WAL survives if its directory does. |
| Down, for any reason | Whatever the SDKs gave up on. Most retry for a few seconds and then drop. |

The third row is the common one and the cheap one to close: put an
OpenTelemetry Collector beside the applications with its sending queue on disk
(`docs/ulanish/collector.md` has the Compose, `docker run` and DaemonSet
versions). It holds everything HELIOS did not accept, retries without a
deadline, and keeps the queue through its own restart. Tested on 2026-09-27
with `otel/opentelemetry-collector-contrib:0.120.0`: three spans sent while
the backend was down, the collector killed with SIGKILL and started again,
then the backend brought up — all three delivered, once each. The same run
with the queue in memory delivered none.

Two things that setup is easy to get wrong. The collector image runs as uid
10001 and a new volume belongs to root, so the queue directory needs a `chown`
first or it refuses to start with `mkdir ...: permission denied`. And
`retry_on_failure.max_elapsed_time` defaults to five minutes, after which a
queue on disk is discarded anyway; it is `0` in the documented config.

`HELIOS_BATCH_FLUSH_TIMEOUT` (30 s) bounds one insert. An insert into a
ClickHouse that stopped answering used to hold its batch — up to
`HELIOS_BATCH_MAX_SPANS` records — in memory for as long as the outage lasted,
where a SIGKILL would take it; past the timeout the batch goes to the WAL. The
drill below measured it: 2,000 spans sent during an outage and a SIGKILL kept
650 before the timeout and 1,900 after it (everything but a 100-span ring).

`make failure-drill` runs those scenarios — ClickHouse paused mid-ingest, a
SIGKILL during an outage, PostgreSQL down, malformed and oversized payloads,
a graceful stop — on throwaway containers and counts what was stored.
[`failure-matrix.md`](failure-matrix.md) lists every failure scenario, what
proves it and what is not proven.

What it does not close is the second row: a record HELIOS has acknowledged is
HELIOS's to lose. Making that zero means writing every batch to the WAL before
answering, which costs a disk write on the hot path of every request, and a
Kafka between the two, which is deliberately not built. A collector that is
OOM-killed is the thing to alert on instead — its container restarting, or,
with self-metrics on, `helios.pipeline.*` going quiet.

### Delivery semantics: at-least-once, stored once

From the collector to ClickHouse delivery is **at-least-once**: a batch is
deleted from the WAL only after ClickHouse accepted it, so one whose
acknowledgement was lost (a timeout, a cut connection) is inserted again. That
second insert is **dropped by ClickHouse**, in the table and in every rollup
fed from it:

- every insert carries an `insert_deduplication_token` computed from what is
  in it — span and trace ids for spans, the content for logs, points and
  edges (`internal/storage/clickhouse/dedup.go`);
- every table keeps the last 1,000 tokens (`non_replicated_deduplication_window`,
  migration 018), and `deduplicate_blocks_in_dependent_materialized_views`
  carries the decision into the views;
- a batch that failed is replayed from the WAL whole, on its own, never merged
  with newer records — a merged batch would be a new insert with a new token.

So the guarantee is: **a record the collector acknowledged is stored once,
unless the collector is killed with it only in memory** (the table above).
Exactly-once from the SDK is not claimed: an SDK that retries a request HELIOS
did answer sends the same spans again, and those are deduplicated only when
the retry arrives in the same batch shape, which is not guaranteed.

A WAL record whose checksum fails on replay ends that segment — everything
after it came from the same untrustworthy length prefix — and is counted:
`wal_corrupt` in the collector's `pipeline stats` line and
`helios.pipeline.wal_corrupt` with self-metrics on, shown on Admin → System
health as a critical stream.

## Tail sampling and what it counts

`HELIOS_SAMPLING_ENABLED=true` keeps every failed, slow and rare trace and
`HELIOS_SAMPLING_PROBABILITY` of the rest (lowered per service when it
exceeds `HELIOS_PER_SERVICE_RATE_LIMIT` kept spans a second). It is off by
default.

What it saves is disk, not counting. A dropped trace is still written — to
`spans_unsampled`, a `Null` table that stores no rows — and the views on that
table (migration 017) feed the same minute rollups the kept spans reach. So
with sampling on:

| Counted from every span | Counted from kept spans only |
|---|---|
| service and endpoint rates, error rates and latency (`service_ops_*`) | the traces list and trace detail |
| business transactions (`transactions_*`) | the request grades (normal/slow/failed counts) and the requests drawer |
| SLOs and error budgets (`slo_events_*`) | error classes, the latency heatmap, statement and snapshot views |
| instances (`instances_1m`) and the service map edges | |

The right-hand column leans towards failure, because failures are always
kept: the console says so under those views while sampling is on (it reads
`sampling` from `/api/v1/health`). The trace index has no twin on purpose: a
trace that was not kept cannot be opened, so it is not listed.

The collector still receives, buffers and writes every span, so sampling does
not lower its CPU; it lowers what ClickHouse stores. Writes are at-least-once,
as every WAL retry is: the dropped spans are inserted before the kept ones, so
a failure between the two inserts is retried as a rollup count twice, never as
a duplicated raw span.

`TestEveryRollupFromSpansHasAnUnsampledTwin` fails when a migration changes a
view on `helios.spans` without changing its `_unsampled` twin.

## Backup and restore

There was none until phase 18, it was removed with the drill scaffolding on
2026-09-10 before either half had been proven, and it came back on the same day
with the proof attached. The `/opt` deletion of 2026-09-08 was survived by
luck — Docker volumes live outside `/opt` — and by carving git objects off the
raw device. Luck is not a recovery plan.

Two knobs, both in `.env`:

- `HELIOS_BACKUP_DIR` — where backups are written. **Keep it outside the project
  tree.** The one deletion that has actually happened here was `rm -rf /opt`,
  and a backup living beside the thing it backs up is a copy, not a backup.
- `CLICKHOUSE_BACKUP_STAGING` — a bind mount the ClickHouse container writes its
  archive into before `make backup` copies it out. Temporary; it may live inside
  the tree.

### Taking one

```bash
make backup     # writes $HELIOS_BACKUP_DIR/<UTC timestamp>/
make backups    # lists what is already there
```

| File | What it is |
| ---- | ---------- |
| `postgres.dump` | `pg_dump -Fc`: the control plane — users, teams, keys, rules, incidents, dashboards |
| `clickhouse.zip` | `BACKUP DATABASE`: the telemetry — spans, logs, metrics, profiles, rollups |
| `manifest.txt` | When it was taken, the highest applied migration on each side, and a SHA-256 and byte count for each archive |
| `rows.before.tsv`, `rows.after.tsv` | Row counts per table, taken on either side of the dumps |

Both halves are logical dumps rather than volume snapshots, on purpose. A
snapshot of a running ClickHouse is a set of parts caught mid-merge; it restores
into a database that starts and then disagrees with itself.

A run that fails part way deletes its own directory. A half-written backup is
worse than no backup, because it looks like one.

The two row-count files are why the counts are recorded **twice**. Telemetry
keeps arriving while the backup runs, so a count taken before the dump is a
floor and one taken after is a ceiling; what the archive holds is somewhere
between them, and that is the only claim about it that is true. Comparing a
restored copy against the live table instead is what the first version of the
verifier did, and it called ordinary drift a corrupt backup on the first table
HELIOS writes to itself.

### Checking one, without destroying anything

```bash
make backup-verify FROM=/var/backups/helios/20260910T060343Z
```

It restores both halves into throwaway databases beside the live ones —
ClickHouse's `RESTORE ... AS`, and a temporary PostgreSQL database — compares
every table's row count against the floor and ceiling in the backup, drops the
probes, and exits non-zero if anything is outside its bracket or missing
entirely. The live instance is not touched, so this is safe against production
and cheap enough to run on a schedule.

It is not the whole story: it proves the archives restore and are complete, not
that `make restore` puts them back under the names the binaries read. That is
one `DROP`/`RESTORE` apart, and it is what the drill below covers.

### On a schedule, and without make

```bash
scripts/backup-rotate.sh                     # into HELIOS_BACKUP_DIR from .env
scripts/backup-rotate.sh /d/helios-backups   # or anywhere else
```

Takes a backup, runs the verify above on it at once, and then keeps the newest
`HELIOS_BACKUP_KEEP` (7 by default), deleting only directories named like a
backup stamp and only after the new one has passed. It reads `.env` itself, so
it needs neither make nor an exported credential, which is what a scheduler
wants. On Windows, point it at a drive other than the one Docker's volumes live
on and register it once:

```powershell
schtasks /Create /SC DAILY /ST 03:00 /TN "Helios backup" `
  /TR "\"C:\Program Files\Git\bin\bash.exe\" -lc 'cd /c/path/to/Helios-APM && scripts/backup-rotate.sh /d/helios-backups'"
```

### Restoring

```bash
make restore FROM=/var/backups/helios/20260910T060343Z
```

It refuses in three cases, and each one is a way a restore turns a recoverable
outage into an unrecoverable one:

1. **The archives do not match the manifest's digests.** A truncated dump
   restores "successfully" and silently drops everything after the cut.
2. **The backup's schema is newer than this checkout.** The migration numbers in
   the manifest are compared against `internal/storage/*/migrations/`; a backup
   from a later schema cannot be served by this binary. A backup from an
   *earlier* one is fine and is restored, with a reminder to `make migrate`.
3. **The instance already has data** — more users than the one bootstrap owner,
   or any span, log or metric row — unless `FORCE=--force` is added. (Until
   2026-10-20 any *table* counted, so the drill below, which migrates before it
   restores, could only pass with `--force`.) A restore is the one
   operation that destroys data on purpose, and the difference between the
   disaster and the recovery is whether the operator meant it.

Afterwards, `make down && make up`: the API and collector hold pooled
connections to databases that have just been replaced underneath them.

### The drill

A backup nobody has restored is a hypothesis. `make backup-verify` answers most
of it without touching anything; this answers the rest, and needs a host you can
afford to empty:

1. `make backup` on the live stack. Note the directory it printed.
2. `make reset` — this deletes every volume. That is the point: the drill is
   worthless against a database that still has its data.
3. `make up`, and wait for `make ps` to show everything healthy. The migrations
   run and create empty tables. Then `docker compose stop collector`, so nothing
   arrives before the restore (with `HELIOS_SELF_METRICS_ENABLED=true` the
   collector writes its own counters within seconds, and the restore refuses).
4. `make restore FROM=<the directory from step 1>`.
5. `make down && make up`.
6. Log in as the owner. The drill passes when the incident list, the service
   list and one trace from before step 2 are all there — three checks because
   they come from three places: PostgreSQL, ClickHouse's rollups, and its raw
   spans.

If step 6 fails, the backup is not a backup, and finding that out during a drill
is the entire reason to run one.

**Run on 2026-10-20**, on an isolated compose project (`COMPOSE_PROJECT_NAME`,
container names and ports overridden, its own volumes) with the image built
from `cf0039b`, 17,108 spans and the schema at ClickHouse 18 / PostgreSQL 24:
backup 30 s (1.1 MB ClickHouse, 0.15 MB PostgreSQL), `backup-verify` passed on
all 66 tables, then `down -v`, `up`, restore in 17 s, `down && up` in 38 s.
After it: 17,108 spans and 17,108 calls in `service_ops_1m`, as before. The
whole recovery took 6.5 minutes, 5.5 of them the first boot of an empty stack
on this 4-core host — the number to plan an RTO with is the boot, not the
restore. The drill also found the first-boot race below.

On a first boot the stores report healthy before they take a schema (the
PostgreSQL image answers `pg_isready` from the temporary server it runs its
init scripts on, then restarts), and `helios migrate` used to fail once and
leave the API waiting for it. It now retries for up to about a minute and a
half (2, 5, 10, 20, 30 s) before it gives up.

### Why there is one ClickHouse

Decided on 2026-09-27: **the verified backup is the answer to losing
ClickHouse's disk, not a replica.** Every table is a plain `MergeTree`,
`AggregatingMergeTree` or `ReplacingMergeTree`; nothing is replicated, and that
stays so until HELIOS runs on more than one machine.

A replica only protects against losing a disk it does not share. On one host
a second ClickHouse writes to the same drive, doubles the memory and merge CPU
the budget below is already tight on, and dies with the first. Making it real
takes a second machine, ClickHouse Keeper — three nodes for a quorum, since one
is a single point of failure of its own — and every table moved to
`Replicated*MergeTree`, which is a schema migration of the whole store.

What the backup costs instead, stated so nobody has to work it out during the
outage:

- **Telemetry since the last backup is gone.** With the daily schedule above,
  up to a day of spans, logs and metrics. The applications keep sending, so
  the present comes back the moment the stack is up; what is missing is a hole
  in the history, and an incident inside that hole loses its evidence.
- **PostgreSQL is in the same backup and the same position** — users, rules,
  SLOs, incidents — and it is the half that cannot be regenerated by waiting.
  It is small, so backing it up more often than daily is cheap if that hole
  matters more than the telemetry's.
- **Recovery is `make restore`**, rehearsed as far as `make backup-verify`
  goes; the destructive half is still the drill above.

The day a replica is worth it is the day there is a second host to put it on.
Until then a second copy on another drive, verified the moment it is taken,
protects against more than a replica would: `rm -rf` of a volume, a bad
migration, a purge of the wrong service — the last two a replica faithfully
copies.

## ClickHouse's budget

The `CH_*` knobs in `.env` — background pool sizes, merge concurrency, cache
sizes, the query-log TTL — were tuned by hand and every one of them carries its
reasoning in a comment beside it. None of those numbers was ever *measured* on
this host, which means nobody can say whether the next change makes things
better.

```bash
make ch-budget                      # 60 seconds
make ch-budget SECONDS_TO_SAMPLE=300
```

It samples rather than snapshots: a single read of `system.events` is a lifetime
total and says nothing about now, so it reads twice a window apart and reports
the difference. Run it, change **one** knob, run it again. The diff is the
argument.

What the rows mean:

| Row | Reading it |
| --- | ---------- |
| `cpu / memory` | From the cgroup, which is what `CLICKHOUSE_CPU_LIMIT` is enforced against. Sitting at the limit means merges are competing with queries. |
| `OSCPUVirtualTimeMicroseconds` | CPU actually burnt. Divide by the window and by a million for cores used. |
| `Merge`, `MergedRows` | Merge work done. Rising with parts also rising means the pool cannot keep up. |
| `Query`, `SelectQuery`, `InsertQuery` | What the load was. An insert count far above the batch rate means `async_insert` is not batching. |
| `FailedQuery` | Should be zero. Anything else is a memory cap or a timeout, and both are `CH_*` knobs. |
| parts per table | The number that matters most on a small host. A count that climbs while `system.merges` is empty means the merge pool is starved: raise `CH_BACKGROUND_POOL_SIZE`, or accept slower queries. |
| background pools | Pending near the pool size means work is queueing. |

The knobs worth reaching for first, in order: `CH_BACKGROUND_POOL_SIZE` when
parts climb, `CH_MAX_BYTES_TO_MERGE_AT_MAX_SPACE_IN_POOL` when one merge starves
the rest, `CH_MAX_CONCURRENT_QUERIES` when the console is slow while ingest is
fine, and `CH_QUERY_LOG_TTL` when the disk is the constraint.

### The recorded baseline

Taken on **2026-09-10** on this host, over a 60-second window, with no
application sending: the only traffic was HELIOS's own `helios.pipeline.*`
self-monitoring, which is roughly one flush per pillar per five seconds. It is
the floor, not a load test — the "before" that a `CH_*` change is argued
against on an idle box, and the number to re-take once real services are
sending.

```
cpu / memory at start              88.25% 145.2MiB / 1.367GiB
cpu / memory at end                22.34% 145.9MiB / 1.367GiB

event                                  per window     per second
Query                                           3              0
SelectQuery                                     1              0
InsertQuery                                     2              0
Merge                                           2              0
MergedRows                                    841             14
MergedUncompressedBytes                    365577           6092
OSCPUWaitMicroseconds                        33799            563
OSCPUVirtualTimeMicroseconds                312953           5215

parts per table: metric_series 4, schema_migrations 3, metrics 2,
                 logs / spans / log_patterns_1m / slo_events_1m /
                 trace_index / service_ops_1m 1 each
background pools: every pending count 0
```

The start CPU reading is the sample's own first query landing on an otherwise
idle server, not load — read the *end* figure, and both `Merge` and every
pending pool count at rest. `FailedQuery` did not appear at all, which is what
zero looks like here.

### Under real load

Re-taken on **2026-09-14** over the same 60-second window, with two application
services sending — a web tier and its API, together about 3.5 spans a second
plus their logs and metrics, against a database holding ~144k spans. A modest
rate, and already enough to move every row below: this is the number the idle
floor above could not stand in for.

```
cpu / memory at start              85.43% 474.7MiB / 1.367GiB
cpu / memory at end                99.39% 476.6MiB / 1.367GiB

event                                  per window     per second
Query                                          31              0
SelectQuery                                     4              0
InsertQuery                                    25              0
FailedQuery                                     2              0
Merge                                          21              0
MergedRows                                 129593           2159
MergedUncompressedBytes                  30387152         506452
OSCPUWaitMicroseconds                     5569243          92820
OSCPUVirtualTimeMicroseconds             14246801         237446

parts per table: spans 10, logs / log_patterns_1m / service_ops_1m 5 each,
                 slo_events_1m / trace_index 4, service_edges_raw 3,
                 metrics / service_edges_1m / metric_series 2
background pools: every pending count 0
```

What changed against the floor, and what it means:

- **CPU is at the cap.** 14.2 CPU-seconds burnt in a 60-second window is 0.24 of
  a core, but the cgroup reading ends at 99.39% because `CLICKHOUSE_CPU_LIMIT`
  is a fraction of one core on this host. At the limit, merges and queries are
  competing; the first knob is the limit itself, not `CH_BACKGROUND_POOL_SIZE`.
- **Memory went from 145 MiB to 475 MiB** and stayed flat across the window —
  the working set of real ingest, not a leak.
- **Merges keep up.** 21 merges moved 129k rows while every pending pool count
  stayed 0, and `spans` at 10 parts is a table being written to, not a starved
  one. Nothing here argues for a bigger pool yet.
- **`FailedQuery` is 2, and both were ours** — ad-hoc `clickhouse-client`
  queries typed against the wrong column name while the sample ran. Neither
  came from HELIOS. The row is worth checking in `system.query_log` before it
  is read as a symptom: the count does not say who asked.

Re-take it again when the estate grows; the shape to watch is parts climbing
while `Merge` stays flat, which is the one thing this host has not yet shown.

## Retention tiers

Retention is a TTL, and a TTL lives in the table definition — so changing it from
the console issues an `ALTER`, not a row somebody later reads. A retention
setting that does not reach the storage engine is a number an operator believes
while the disk fills anyway. The settings response names every table it
rewrote.

Two instance-wide numbers, and a per-pillar override:

- `raw_days` and `rollup_days` are the defaults, unchanged since phase 11.
- **Administration → Settings → Per-pillar retention** overrides them per signal.
  Each pillar has a *hot* window (its raw rows) and an *aggregated* window (the
  per-minute rollup that outlives them). Zero on either half means "use the
  default", which is why an instance upgrading into phase 18 behaves exactly as
  it did.

Which tables each pillar owns:

| Pillar | Hot | Aggregated |
| ------ | --- | ---------- |
| traces | `spans`, `trace_index`, `service_edges_raw` | `service_ops_1m`, `service_edges_1m` |
| logs | `logs` | `log_patterns_1m` |
| metrics | — | `metrics` |
| profiles | `profiles` | — |

Metrics have no hot tier because a metric point is already an aggregate: a month
of them costs a fraction of a week of spans, and "was it always like this" is the
question they exist to answer. Profiles have no aggregate because a flamegraph
is built from its samples — there is nothing to roll a profile up into that still
answers "which function".

An `ALTER … MODIFY TTL` is cheap: it rewrites metadata and lets the background
merges apply the new expression. It is not instant in its *effect*, which is why
the API reports what was applied rather than claiming the data is already gone.

## Ingest quotas

The guard has always refused a bad key. Since phase 18 it also refuses a valid
one that is sending more than it was allowed — the failure being removed is one
misconfigured exporter in a debug loop filling the ring buffer, spilling to the
WAL, and pushing every other service's spans out with nothing on any screen
saying which key did it.

Two limits per key, set when the key is minted in **Administration → API keys**:

- **requests/s** catches the loop: thousands of tiny batches a second.
- **bytes/min** catches the single enormous payload a request count would wave
  through.

Both default to `0`, which means unlimited — the state of every key issued
before phase 18, because an upgrade must not start refusing traffic that was
flowing yesterday.

A key over its limit gets `429` with a `Retry-After`, which every OTLP SDK
already backs off on without being reconfigured. The refusal is counted as a
fourth ingest outcome, `quota_rejected`, so the quick setup panel says **"The
key is over its quota"** rather than showing a service that mysteriously
stopped. The API keys table shows each key's limit, or `unlimited`.

The counters are per process and in memory. A distributed quota needs shared
state and a decision about what happens when that state is unreachable, and
failing open there would mean the quota silently stops existing during exactly
the incident it was meant to contain.

## HELIOS watching itself

**Off by default since 2026-09-30.** HELIOS is for the applications it is
pointed at; its own row among theirs — in the service list, on the map, with an
SLO page — was noise to everyone who had not asked for it. Either way the
collector logs every counter below every thirty seconds:

```bash
docker logs helios-collector 2>&1 | grep 'pipeline stats' | tail -3
```

Set `HELIOS_SELF_METRICS_ENABLED=true` to have the collector ingest them **as a
service like any other**, under the name `helios`, through the same metrics
ingress every exporter uses — then the metric explorer draws them, a dashboard
panel charts them, and an alert rule fires on them.

| Series | Kind | What it says |
| ------ | ---- | ------------ |
| `helios.pipeline.accepted` | counter | Records taken from the receiver. |
| `helios.pipeline.spilled` | counter | Records the ring buffer could not hold, written to the WAL. Steady spilling means the buffer is too small or the sink too slow. |
| `helios.pipeline.dropped` | counter | Records lost because the WAL was full too. Should be flat at zero. |
| `helios.pipeline.drained` | counter | Records replayed out of the WAL after a sink recovered. |
| `helios.pipeline.flushed` | counter | Records written to ClickHouse. |
| `helios.pipeline.flush_failures` | counter | Failed sink writes. A few during a restart is normal; a rising line is an outage. |
| `helios.pipeline.lost` | counter | Records the sink refused *and* the WAL could not take. The only number here that is unrecoverable data. |
| `helios.pipeline.wal_bytes` | gauge | Bytes on disk. Rising means an outage is being survived; still rising means it is being postponed. |

Each carries a `stream` attribute — `spans`, `logs` or `metrics` — reported
separately rather than summed: one number across three signals would hide the
case this exists to make visible, which is logs flowing while spans are refused.

Label them with `HELIOS_SELF_METRICS_ENVIRONMENT`. Note the one thing it cannot do: a collector
whose pipeline is completely broken cannot report that it is broken. The gap in
the series is the signal.

## Kubernetes

`deploy/helm/helios` is the chart. Its `values.yaml` keys are the same knobs as
`.env`, under the same names, so a value tuned on Compose moves over verbatim —
that is the point of the chart existing at all, rather than the Compose story
being the only story and a Kubernetes deployment being whatever the first person
to write one decided.

```bash
kubectl create secret generic helios-clickhouse --from-literal=password=...
kubectl create secret generic helios-postgres  --from-literal=password=...
helm install helios deploy/helm/helios --set image.repository=your-registry/helios
```

What it ships: a Deployment and Service for the API, the same for the collector,
and a migration Job that runs before both on install and upgrade. The migrations
are additive and idempotent, so re-running them is a no-op rather than a risk.

What it deliberately does not ship is **storage**. A chart that brought its own
StatefulSet ClickHouse would be a database with no backup story, no sizing
decision and no upgrade path, installed by somebody who thought they were
installing an observability tool. Point `clickhouse.host` and `postgres.host` at
storage that somebody owns — and back it up, as above.

The collector's WAL defaults to an `emptyDir`, which survives a container
restart and not a pod one. If a ClickHouse outage should not cost buffered
telemetry, set `collector.persistence.enabled=true`. The Deployment uses the
`Recreate` strategy because the WAL is a directory one process owns; two
collectors sharing a claim would replay each other's records.

The console is its own Deployment and Service (`console.*`, port 8081): the
app, proxying the whole API under `/api/` to the API Service, whose port 8080
is the REST API alone, for scripts and keys. Everything that reaches the
product from outside should be sent to the console. Its pods run as the nginx
user on a read-only root filesystem with no capabilities, and its image tag
follows `image.tag` unless `console.image.tag` is set — both are built from one
commit.

Set `api.trustedProxies` to the cluster's pod CIDR. Every browser request
reaches the API from a console pod, and without it the login limiter counts
all users as one client; NOTES says so after an install that leaves it empty.

### Optional objects

All off unless noted, because each needs something the cluster may not have:

- **Ingress** (`ingress.enabled`) sends `/` on its hosts to the console port.
  With `ingress.otlp.enabled` the same host also carries `/v1/traces`,
  `/v1/logs` and `/v1/metrics` to the collector, as `Exact` paths — worth it
  for browser telemetry and for applications outside the cluster; anything
  inside should use the collector Service.
- **HorizontalPodAutoscaler** (`api.autoscaling.enabled`) scales the API on CPU
  between 2 and 4 replicas. Every background loop in the API — alerting, the
  investigation worker, the weekly report — takes a PostgreSQL advisory lock,
  and sessions are in PostgreSQL, so any replica can serve any request and only
  one evaluates. Needs metrics-server.
- **PodDisruptionBudget** for the API, **on** by default, as
  `maxUnavailable: 1`: with two replicas it keeps one serving through a drain,
  and with one it never blocks the drain, which `minAvailable: 1` would.
- **NetworkPolicy** (`networkPolicy.enabled`) limits the API and the collector
  to their own ports; `apiFrom` and `collectorFrom` narrow who may reach them.
  `networkPolicy.egress.restrict` also holds every HELIOS pod, the migration
  Job included, to DNS and the two storage ports. That silences the alert
  channels until their destinations are listed in
  `networkPolicy.egress.extra`. Only a CNI that enforces NetworkPolicy does
  anything with these, which is why they are off.

There is no autoscaler, second replica or disruption budget for the
**collector**, and the chart refuses `collector.replicaCount` other than 1.
Tail sampling decides on a whole trace, the service graph joins a client span
to its server span, and the ingest quotas count per key — all in one process's
memory. A Service spreads connections, not traces, so a second collector would
sample half-traces, lose edges and double every quota. Scaling it out needs a
trace-ID-aware load balancer in front: an OpenTelemetry Collector with the
`loadbalancing` exporter, routing by trace ID.

`make helm-lint` runs `helm lint`, renders the default manifests, and renders
them again with every optional object switched on.

## Security posture

- Every endpoint but `/api/v1/health`, `/api/v1/ready`, login and the
  invitation pages requires a session or an API key, and each route names the
  permission it needs. See **Identity** above.
  `TestEveryProtectedRouteRefusesWhoMayNotCallIt` calls every route in the
  table without a credential (401) and as a viewer (403 where a viewer lacks
  the permission).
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
- Every API read also carries a row budget, `HELIOS_CLICKHOUSE_MAX_ROWS_TO_READ`
  (two billion rows by default, about a week of spans at 3,000 a second; `0`
  is unbounded). A read over it fails as `422 query_budget` with a sentence
  saying to narrow it. Only the API's reads carry it, never the collector's
  inserts.
- Credentials are removed at ingest, before the WAL or ClickHouse sees them:
  a span, resource, event, log or metric attribute whose key reads as a
  credential (`authorization`, `*_password`, `*token*`, `cookie`, `api_key`, …)
  is stored as `<redacted:key>`, and `password=…` / `token: …` / bearer and
  JWT values are cut out of `db.statement` and `url.full`. A typed number is
  kept whatever its key (a token count is not a token). It is not reversible,
  which is the point.
- Every response carries `nosniff`, `no-referrer` and `DENY`; the console's
  nginx adds, on the app, a content security policy that allows its own bundle
  and nothing else (`web/console/docker/snippets/security-headers.conf`).
- Profiling is off unless configured, and cannot share a port with a public
  listener.
- A notification channel's secrets — a bot token, an SMTP password, a webhook
  secret — are never returned by any endpoint and are redacted in every log
  line. Any config key containing `token`, `password`, `secret` or `key` is
  treated as one, so a new channel kind fails closed rather than leaking.
