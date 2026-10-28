# HELIOS

Self-hosted, OpenTelemetry-native observability for DevOps and SRE teams.

Most APM tools show you *what* changed and leave *why* to you. HELIOS is built
around the why:

- **Causal RCA** — ranked root causes with the numbers behind every score, not a
  wall of dashboards to correlate by eye.
- **SLO-native** — error budgets and multi-window burn rates are first-class,
  not a plugin.
- **Change Intelligence** — every regression is joined automatically to the
  deploy or config change that caused it.

## Status

Every phase is built. All three pillars are stored, correlated and queryable, and
the deterministic RCA layer — root cause, causal
graph, blast radius, playbooks and autopsies, with no model anywhere in it —
sits on top of them. Phase 19 was built out of order and on purpose: it
depended on neither of the two roadmap phases that were still ahead of it at
the time.
See [`docs/api.md`](docs/api.md) for the endpoint reference,
[`docs/operations.md`](docs/operations.md) for running, tuning and profiling it,
and [`docs/ulanish/`](docs/ulanish/README.md) for the per-language guide to
pointing an application at it.

What is deliberately not built is listed in `APM.md` —
Kafka-backed ingest durability, ML anomaly detection and storage-level
multi-tenancy each have a seam in the code, and none of them is half-finished.

And, across the whole RCA layer: no LLM, no ML model, no embeddings, no vector
store, no RAG. Every diagnosis is deterministic and explainable.

| Phase | Scope | State |
|-------|-------|-------|
| 0 | Scaffold, infra stack, schema migrations, CI | done |
| 1 | OTLP receiver, WAL, ClickHouse writer | done |
| 2 | Demo services, load generator, chaos injector | dropped |
| 3 | Service graph, query layer, REST API | done |
| 4 | Console shell, design system, service map | done |
| 5 | Trace waterfall, RED charts, service detail | done |
| 6 | Baseline, change-point detection, RCA | done |
| 7 | Change intelligence, deploy timeline, live SSE | done |
| 8 | Landing page | done |
| 9 | Hardening, performance, docs | done |
| 10 | Identity, RBAC, service scoping, audit log | done |
| 11 | Admin panel, service registry, quick setup onboarding | done |
| 12 | Alerting, notifications, Telegram with inline Ack and Silence | done |
| 13 | SLOs, error budgets, burn-rate alerting | done |
| 14 | Logs and metrics: the other two pillars, trace↔log correlation, patterns | done |
| 15 | Incidents, timelines, postmortems, chart annotations | done |
| 16 | Latency heatmap, attribute diffing, tail sampling (continuous profiling removed 2026-10-16) | done |
| 17 | New-user experience: translation, glossary, command palette, saved views, dashboards | done |
| 18 | Hardening: tiered retention, per-key quotas, self-monitoring, Helm chart | done |
| 19 | Deterministic RCA, incident engineering, playbooks, autopsies | done |
| 20 | Code intelligence: repository indexing, runtime-to-source mapping, blame | removed 2026-10-16 |
| 21 | Default protection: a discovered service is given an SLO and three rules | done |
| 21 | Measured hotspots, proofs, the incident code panel, the repositories screen | removed 2026-10-16 |
| 22 | Trace replay (span → source removed 2026-10-16) | done |

Every phase is built. Phase 2's demo topology was dropped: it existed to give
the analysis engine something to look at before there was anything real, and
once HELIOS is pointed at real services it is only a second stack competing for
the same host. The per-phase spec files have been dropped with it — `APM.md` is
what was asked for, and the decisions live in the code's comments, as everywhere
else here.

## Quick start

```bash
git clone https://github.com/Helios-APM/helios.git && cd helios
docker compose up -d
```

That is the whole installation. `.env` is tracked in git and compose reads it
on its own, so there is nothing to copy, template or generate first: the command
builds the image, starts ClickHouse and PostgreSQL, applies both schemas,
creates the first owner and starts the collector, the API and the console.

Sign in at **`http://<host>:8081`** with the credentials `.env` ships:

| | |
|---|---|
| e-mail | `admin@helios.local` |
| password | `helios-change-me` |

**Change that password before anyone else can reach the port.** It is in a
public file, so every HELIOS checkout starts with the same one:

```bash
docker compose exec api helios bootstrap --reset-password
```

The same applies to `CLICKHOUSE_PASSWORD` and `POSTGRES_PASSWORD`: they are
public defaults. `HELIOS_BIND_IP` is `127.0.0.1`,
so the console, the API and the OTLP ports answer only on this machine, and the
stores' ports are local by `HELIOS_DB_BIND_IP` as well. To send telemetry or
open the console from another machine, set `HELIOS_BIND_IP=0.0.0.0` — and
change the passwords first.

The Makefile is a set of conveniences on top, not a requirement:

```bash
make up                # docker compose up -d, then wait until every service answers
make traffic           # what has arrived in ClickHouse in the last five minutes
make graph             # the service graph inferred from those traces
make backup            # dump both stores to HELIOS_BACKUP_DIR, outside the tree
make backup-verify FROM=<dir>   # restore that backup into throwaway databases and diff it
```

Once you are signed in, use **Quick setup** to connect the first service: pick a language or platform, get a
snippet that already carries this instance's endpoint and a freshly minted
ingest key, and watch the panel that says whether the first span arrived — and,
when it did not, which of the three usual causes applies.

Every endpoint but `/api/v1/health` needs a credential: a session cookie for
the console, or an API key for a machine. The owner comes from
`HELIOS_BOOTSTRAP_EMAIL` and `HELIOS_BOOTSTRAP_PASSWORD` and is created only
while the `users` table is empty, so editing those values later changes nothing
— use `--reset-password`. Blank them both and no account is created at all: the
instance then refuses every credential and says so at start-up.
`docs/operations.md` covers roles, service scoping, API keys and recovering a
lost owner password.

Everything runs in Docker. `docker compose up -d` brings up ClickHouse
and PostgreSQL, applies both schemas with a one-shot `migrate` container, then starts the OTLP
collector and the read API — the API waits for the migration to succeed, so it
never serves against a stale schema.

Point any OpenTelemetry SDK at `http://localhost:4318` and its traces appear in
ClickHouse. Both OTLP/protobuf and OTLP/JSON are accepted, gzip included; the
JSON form's hex-encoded identifiers are handled, which the plain protobuf JSON
mapping does not cover.

The first start can take several minutes: ClickHouse is memory-capped
to 1 GiB and starts slowly on a small host, and the image build compiles the
console as well as the binaries.

To step-debug a single binary against the containerised stores, `make
serve-local`, `make collector-local` and `make migrate-local` run it on the host
with the published ports wired in from the same `.env`.

## Console

The stack publishes the console on `:8081` (`HELIOS_CONSOLE_HOST_PORT`). It is a
React 19 + Vite single-page app shipped as its own image, `helios-console`
(`web/console/Dockerfile`): unprivileged nginx serving the bundle and proxying
`/api/` to the API service. A front-end release is
`docker compose up -d --build console` and leaves the API, its sessions and its
background loops running.

The browser still sees one origin. The app calls `/api/` on whatever address
the console is published on — a bare IP, a hostname, behind a proxy — without
an API base URL baked into the bundle or a CORS entry added per address. The
proxy appends to `X-Forwarded-For`, and the API trusts it from the console's
network only (`HELIOS_CONSOLE_NETWORK_SUBNET`), so login limits and the audit
log still see each user's own address. Port `8080` stays the API-only surface
for scrape jobs and `curl`.

The views, reading the API below:

| View | What it shows |
|------|---------------|
| Services | the system's requests graded (normal, slow, very slow, stalled, failed, 5xx, 4xx, suspicious) and charted against a baseline, the problems behind the failures, what is being handled, and the RED rollup per service |
| Applications | the estate as its owners group it; inside one, its flow map beside its request scorecard, its charts, its business transactions and its problems |
| Service map | the discovered graph as a left-to-right flow map drawn by WebGL, requests moving along every line (count = throughput, speed = latency, red = failures); above 120 nodes grouped by application and backend technology, a click opens a group; pick a node for its graded requests and why it is red, or a line for the calls along it |
| Service detail | one service: throughput, errors and latency over time, the latency heatmap with the traces and attributes behind a slow band, the kinds of failure it is producing, the instances answering for it (pick one for its runtime over time: CPU, heap by pool, GC, threads, event loop, DB connection pool), its operations and its neighbours |
| Databases & backends | where the database time goes, statement by statement, and every database, cache, broker and third-party API the estate calls but does not run, ranked by time spent waiting, with who calls one and what they ask it to do |
| Dashboards | panels anybody builds from the same sources the pages read: requests by grade, RED, metrics, heatmaps, error budgets, log patterns, incidents |
| Traces | the trace list, filterable by service and status |
| Trace waterfall | one trace: every span in time and depth, with the attributes behind a slow or failed call |
| Changes | the deploy and config timeline, grouped by day, filterable by kind |
| Alerts | what is firing, the cause frozen when it fired, and the silences in force |
| SLOs | every objective ranked by budget remaining, and the burndown behind one |
| Logs | the stream with its volume histogram, and the patterns a million lines collapse into |
| Metrics | a metric picker and one chart, broken down by any attribute the series carry |
| Incidents | the Incident Center — critical services, anomalies, potential failures, top root causes, recent deployments — over what is broken now, least handled first |
| Incident | one outage: the investigation — root cause, why, first bad event, evidence, causal chain, blast radius, timeline, deployments, traces, actions, autopsy — beside the frozen analysis and the postmortem |

The window — a preset, or a fixed from/to picked in the top bar or dragged
across any chart — the environment, the refresh interval, the comparison, the
selected node and the selected span all live in the query string, so the
useful artefact of any view is its link.

The shell subscribes to `/api/v1/stream` once and stops polling while that
subscription is up: a live connection already says when the rollup moved, so a
timer asking the same question would be duplicate load and a second source of
truth. The header says **live** when the stream is connected, because a console
on a wall display is only trustworthy if it can admit it has stopped being one.
Change events arrive on the same channel and are merged into the timeline as
they land — a deploy that happens while somebody is looking at that page is
exactly the deploy they need to see.

Charts are drawn as SVG by the console itself rather than by a plotting
library, and each measure gets its own axes: throughput, error rate and latency
share nothing as numbers, and putting two of them on one pair of axes would
draw a relationship the data does not claim. Every chart answers "what was the
value at 14:32" on hover, opens the requests of the bucket under a click, zooms
the whole console into a stretch dragged across it (Back undoes it), and
carries the same numbers as a table for screen readers.

The waterfall keeps working on the traces that matter during an incident: a
span whose parent was never sampled is shown at the top level and marked
detached rather than dropped, a child that outlives its root widens the window
instead of overflowing it, and a parent cycle from broken instrumentation is
drawn rather than recursed into. Self time is the span minus the *union* of its
children, so a service that fans out never reports a negative.

The map is SVG, laid out left to right in the direction requests travel:
whatever nobody calls first, what they call next, databases in the last column,
cycles broken and columns ordered to cut crossings. The layout depends on the
graph's shape only, so a refresh moves nothing and the eye learns the map.
Every card carries calls a minute, error rate and p95, every line its own
traffic, and a line is as thick as what flows along it. Drag to pan, wheel or
the buttons to zoom, point at a card to light its neighbours, click it — or
Enter on it — to select it, and the side panel turns to it.

The console speaks English, Uzbek and Russian, and the picker in the top bar
changes every string on every page rather than only the chrome. A missing
translation falls back to English, so a partial catalogue degrades to a usable
screen instead of a page of dotted key names; `web/console/src/i18n` holds the
whole of it, and its tests insist the two translations carry every key English
defines. Sentences with a link, a command or a path inside them keep the
placeholder in the one translated string, because the element does not sit in
the same place in all three languages.

Nothing renders without a boundary above it: a panel that throws leaves the
rail and the top bar standing so the way out of a broken view is a click rather
than a reload, and a throw in the chrome itself still leaves a message rather
than an empty document.

To work on it:

```bash
make console-deps   # once
make serve-local &  # the API on :8080, against the containerised stores
make console-dev    # Vite on :5173, proxying /api to it
make console-check  # typecheck, unused code (knip) and unit tests
make console        # build the bundle into web/console/dist
make console-image-test  # build the image and drive it against a stub API
```

The Go build needs none of it: the API image holds no front-end toolchain and
no bundle. What the console image promises — the caching and security headers,
the SPA fallback, a 404 for a stale bundle, the `/api/` proxy and what it tells
the API about the client, a 503 in the API's error shape while the API is away
— is nginx's, so `scripts/console-image.test.sh` checks it against the image
that ships, hardened as compose runs it.

## Landing page

`web/landing/` is the marketing site: a static bundle with no API, no runtime
configuration and no server of its own, built for whatever fronts the domain.

```bash
make landing-deps   # once
make landing-dev    # the page on :5174
make landing-check  # typecheck and unit tests
make landing        # the bundle, into web/landing/dist
```

It is plain TypeScript and Vite — no framework, no animation library, no
3D engine. The console already hand-writes its maps and its charts, and a
page advertising a tool that talks about resource cost should not ship a
heavier runtime than the product it advertises. The whole thing is about 5 kB
of JavaScript over the wire.

The hero draws a small storefront topology — six services and two stores —
with one particle per request travelling the edge it was made on. Successful
calls arrive and vanish; failed ones hold at the callee,
redden and decay, which is the page's argument stated as a picture. The
simulation is seeded, so everyone sees the same field and a screenshot can be
reproduced. Without WebGL2 the canvas falls back to a still gradient, and the
loop stops entirely when the tab is hidden or the hero scrolls out of view.

Reduced motion is honoured throughout: no reveals, no loop, and the hero draws
one primed frame instead of an empty graph.

## API

`make up` starts the read API on `:8080` (`HELIOS_API_HOST_PORT` in `.env`). Every endpoint is REST and JSON;
durations are nanoseconds throughout, named with an `_ns` suffix.

```
GET /api/v1/health
GET /api/v1/services                  registry with a RED rollup per service
GET /api/v1/services/{name}           operations, upstreams, downstreams
GET /api/v1/topology                  nodes and edges of the service map
GET /api/v1/edges/red                 the series of one line on the map, or of every call into a database
GET /api/v1/requests/summary          requests graded one by one, with a series and the problems
GET /api/v1/requests                  the requests of one grade or class, worst first; attr=key=value narrows to one data-collector value, and each request carries the configured data collectors (settings.data_collectors)
GET /api/v1/transactions              what the system was asked to do, end to end
GET /api/v1/transactions/detail       one transaction: where its time goes, and which traces to open
GET /api/v1/backends                  what the estate calls but does not run
GET /api/v1/backends/{name}           one backend: its callers and its statements
GET /api/v1/errors                    failures grouped into the kinds of failure they are
GET /api/v1/services/{name}/instances the processes answering for one service
GET /api/v1/traces                    trace list
GET /api/v1/traces/{id}               one trace with every stored span
GET /api/v1/metrics/red               a rate/error/duration time series
POST /api/v1/rca                      ranked causes, with the evidence for each
GET /api/v1/changes                   the deploy and config timeline
POST /api/v1/ingest/changes           record what a pipeline just did
GET /api/v1/deploy-gate               may this service ship now? (error budget policy)
GET /api/v1/stream                    live updates, as server-sent events

GET  /api/v1/alerts                   firing and recent alerts
POST /api/v1/alerts/{fp}/ack          acknowledge one, by fingerprint
GET  /api/v1/alerts/{fp}/cause        the RCA snapshot taken when it fired
GET|POST /api/v1/alert-rules          rules; PUT|DELETE on /alert-rules/{id}
GET|POST /api/v1/silences             silences; DELETE on /silences/{id}
GET|POST /api/v1/channels             channels; PUT|DELETE on /channels/{id}
POST /api/v1/channels/{id}/test       send a real message now
GET  /api/v1/notifications            delivery receipts, one row per attempt

GET /api/v1/logs                      the log stream, filtered and paged by timestamp
GET /api/v1/logs/volume               the histogram above it, split by band
GET /api/v1/logs/patterns             the shapes the window's lines take, busiest first
GET /api/v1/logs/tail                 live tail, as server-sent events
GET /api/v1/metrics/names             the metrics that have reported
GET /api/v1/metrics/series            the series of one metric, with their attributes
GET /api/v1/metrics/query             one chart: bucketed, grouped, aggregated

GET|POST /api/v1/slos                 objectives, each with its budget
PUT|DELETE /api/v1/slos/{id}          edit or remove one
GET  /api/v1/slos/{id}/burndown       the budget remaining over the window
```

Every endpoint takes `from` and `to` (RFC 3339 or a Unix timestamp) and `env`,
defaulting to the last fifteen minutes. `/traces` also takes `service`,
`operation`, `status` (`error` or `ok`), `min_duration_ns` and `limit`;
`/metrics/red` takes `service` (required), `operation`, `kind` and `step`.

A list endpoint caps `limit` at 1000, and `/metrics/red` caps a series at 5000
buckets: a week at one-second resolution is 604 800 points, which nothing can
draw and no operator asked for. Past either the API answers 400 and names the
knob rather than silently returning less than it was asked for.

`/rca` takes the same window, plus `service` (required), `operation`, `metric`
(`latency_p99`, `latency_p50`, `error_rate` or `rate`), `max_hops` and
`max_causes`. It reads a JSON body or a query string, so it can be asked from a
script without writing one.

`/changes` takes the window plus `service`, `limit` and `kind` — one or more of
`deploy`, `rollback`, `config`, `feature_flag`, `scale`, `infrastructure` and
`manual`, comma-separated. `/ingest/changes` takes one JSON event: `service` is
required, `kind` defaults to `deploy`, `occurred_at` defaults to now, and an
unknown field is rejected rather than quietly dropped — a deploy job that
misspells `commit_sha` runs unattended and should hear about it on the first
run, not lose the field for a year. Both endpoints need the control-plane
database; without PostgreSQL they answer 503, because "nothing was deployed"
and "nobody told us what was deployed" are different claims.

Every deploy is **judged on its own**, `HELIOS_DEPLOY_VERDICT_DELAY` (15m) after
it ships, whether or not anybody opens its releases page — the deploy that
needed the question is the one nobody asked it for. The new build is compared
with the one it replaced, operation by operation, through the same comparison
as `/services/{name}/releases`; a service that sends no `service.version` is
compared by time instead (the minutes after the deploy against the half hour
before), and the verdict says which it was, because that one is weaker. The
verdict — `regressed`, `improved`, `unchanged` or `insufficient` — rides on the
event in `/changes` and as a mark on the console's timeline; a regression is
also sent, as a warning, to the channels named in `HELIOS_DEPLOY_CHANNELS`. A
deploy is judged once: the minutes after it do not change, and a deploy still
unjudged six hours later is left alone.

`/stream` is server-sent events, not a socket: everything flows one way, the
browser reconnects on its own, and `curl -N` reads it during an incident. It
sends a `hello` frame naming what the server has behind it, a `services` frame
when the five-minute rollup actually moves, and a `changes` frame per new event,
plus a comment every 20 seconds so no proxy closes an idle connection.
Unchanged rollups are not resent — a wall display would otherwise receive the
same numbers forever, with no way to tell a live system from a frozen one — and
`Last-Event-ID` is honoured, so a reconnect after a short outage still catches
the deploy it missed.

```bash
curl 'localhost:8080/api/v1/topology'
curl 'localhost:8080/api/v1/traces?service=checkout&status=error&limit=10'
curl 'localhost:8080/api/v1/metrics/red?service=checkout&step=1m'
curl -XPOST 'localhost:8080/api/v1/rca?service=checkout&from=1756814400&to=1756818000'
curl 'localhost:8080/api/v1/changes?kind=deploy,rollback&limit=20'
curl -XPOST localhost:8080/api/v1/ingest/changes \
  -d '{"service":"checkout","kind":"deploy","version":"v2.4.1","author":"ci"}'
curl -N 'localhost:8080/api/v1/stream'
```

Full parameter, error and streaming reference: [`docs/api.md`](docs/api.md).

## Alerting

A rule fires when its condition holds for its whole `for` window: one scrape
over a bound is a spike, five minutes over it is a problem. Three kinds are
evaluated today — a `threshold` on a metric, a `baseline_deviation` from the
band the Holt-Winters model predicts, and a `heartbeat` for a service that was
reporting and stopped, which is the failure a threshold cannot see. `slo_burn`
is in the schema and refused by the evaluator until phase 13 fills
`internal/slo/`.

The state machine is `ok → pending → firing → resolved`, and only the firing
transition notifies. What keeps that survivable is everything around it:

- **Deduplication** by a fingerprint over rule, service, environment and
  operation, so a condition re-evaluated every 30 seconds updates one row
  rather than sending a message every 30 seconds.
- **Grouping** of alerts that fire together and share their group labels: a
  deploy that breaks six services is one incident to a human.
- **Silences** with a matcher, a reason, an author and an expiry — and a weekly
  recurrence for the batch job that always spikes at 02:00. Nothing is silenced
  forever by accident.
- **Escalation** to a second set of channels when nobody acknowledges in time,
  which stops on acknowledgement or resolution and never on repetition.
- **The cause**, frozen at the moment the alert fired. By the time somebody
  opens it the telemetry has moved on, and what fired it is the question.

**Telegram** is the first-class channel, because it is the one that works on
the device an engineer actually has at 03:00. It uses long polling rather than
a webhook: `getUpdates` needs no inbound port, no public DNS name and no TLS
certificate, none of which a self-hosted install behind NAT can assume. The
message carries the RCA summary and inline **Acknowledge**, **Silence 1h** and
**Open** buttons, and is edited in place when somebody taps one, so a group
chat shows who acknowledged instead of accumulating replies. A tap is recorded
as the Telegram user who made it, not as a HELIOS account: claiming otherwise
would put a name in the audit log that nobody proved. Webhook, Slack and email
share the same queue, retry policy and receipts.

Channels, rules and silences are stored in PostgreSQL and edited in the
console, not in `.env` — a bot token in an environment file ends up in every
`docker compose config` and every screen share. The evaluator runs inside `helios
serve` on a 30-second ticker, holding a PostgreSQL advisory lock so two API
replicas cannot both evaluate and both notify.

## Incidents and postmortems

An alert is a moment. An incident is the story of that moment, and it is the
artefact that outlives the telemetry: the evaluator opens one when an alert
starts firing, freezes the RCA answer onto it, and resolves it when the alert
recovers.

- **One incident per alert**, enforced by a partial unique index on the
  fingerprint rather than by a check in the evaluator. An alert that flaps
  every few minutes appends to the story it already has instead of starting a
  new one, and two evaluators racing cannot both win.
- **A silenced alert still opens an incident.** A silence says do not tell
  anybody, not do not record it: an outage during a maintenance window still
  has a postmortem to write.
- **One timeline.** Comments, status changes and assignments are rows in one
  table with a kind, because a postmortem reads one chronology. The actor is a
  display name copied at write time, so the timeline still says who did what
  after somebody leaves.
- **Reopening is allowed.** A problem that returns twenty minutes later is the
  same problem, and splitting it into a second incident splits its evidence.
  Reopening clears the resolution stamp so the duration stays honest.
- **The postmortem is Markdown**, generated from what HELIOS already knows and
  marked where only a human can fill it in. It is pasted into whatever the team
  already uses; a document that needs HELIOS running to be read is one nobody
  keeps.

**Annotations** put the rest of the context on the axis — a deploy nobody
logged, a maintenance window, a load test. They are drawn under the latency and
error charts as a hairline, or as a band when they have an end. Change events
stay their own store and are drawn beside them: neither owns the other.

## SLOs and error budgets

An SLO is a sentence — *99.9% of checkout requests succeed in under 300ms over
30 days* — and everything else is arithmetic on it. 99.9% over 30 days is 43
minutes of failure; a **burn rate** says how fast that allowance is going. Rate
1 spends it exactly over the window, rate 14.4 spends it in two days.

Two kinds of indicator are measured:

- **availability** — a request that did not fail.
- **latency** — and finished inside a threshold. An error is never good however
  fast it was: a request that fails in 4ms served nobody.

and about two kinds of subject:

- **a service** — what that service itself served.
- **a transaction** — one entry point end to end, across every service it
  crosses. Eight services each holding 99.9% multiply out to 99.2% for a
  checkout that crosses all eight: one failure in a hundred and twenty, with
  every service objective met while it happens. A promise that can only name a
  service can only promise something nobody asked for.

A latency threshold must be one of a fixed ladder (5ms … 10s). The counts
behind it are pre-aggregated per minute at write time, which is the only way to
answer "how many requests were under 300ms" over thirty days when raw spans are
kept for seven; interpolating between rungs would put an estimate inside a
number people freeze releases on, so the console offers a dropdown instead.

The console ranks objectives by **budget remaining**, not by name — during an
incident the only question is which promise is closest to broken — and each row
carries its SLI, its current burn rate and, when the rate is one the window
cannot absorb, when the budget runs out at it. Opening one draws the burndown:
budget consumed across the window, with a line at the point it is exhausted.
That shape is what says whether an incident was survived or is still being paid
for.

The **deploy gate** makes the budget a policy rather than a chart. A pipeline
asks `GET /api/v1/deploy-gate?service=checkout&env=production` before it ships
(`scripts/deploy-gate.sh` is that step, POSIX sh and curl only) and gets
`allow`, `warn` or `block` with the numbers behind it: a spent budget or a
critical burn pair blocks, less than a quarter left or a warning pair warns. A
rollback is always let through — it is how a burning service gets fixed — and
`HELIOS_GATE_OVERRIDE="<why>"` ships through a block with the reason in the
job log. If HELIOS cannot be reached the gate opens, so an observability outage
never becomes a deploy freeze.

Alerting on a budget is **multi-window, multi-burn-rate**: four pairs, each a
long window that says the burn is real and a short one that says it is still
happening, at 14.4x, 6x, 3x and 1x. Both windows must exceed the factor, which
is what stops an alert firing for an hour after the incident ended. A phase 12
`slo_burn` rule points at an objective and ignores its own `for` window — the
short half of the pair already is that delay.

## Why, not just what

The intelligence plane answers the question an operator actually has at 03:00.

- **Baseline** (`internal/intelligence/baseline`) fits Holt-Winters triple
  exponential smoothing per series — a level, a trend and a repeating shape —
  and reports a departure as a multiple of its own prediction interval, so
  "abnormal" is a number rather than a threshold somebody guessed.
- **Change-point detection** (`internal/intelligence/changepoint`) runs CUSUM
  over a series and reports the bucket at which a shift *began*, not the one at
  which it became obvious. That distinction is the difference between "the
  deploy landed 23 seconds before" and "the deploy landed two minutes after".
- **RCA** (`internal/intelligence/rca`) walks the service graph downstream from
  the symptom, up to three hops, and scores every candidate on four terms:
  correlation (0.30), how much of the symptom's change it accounts for (0.35),
  whether it moved first (0.20), and how close a logged deploy or config change
  was (0.15).

A candidate can be a service or a *call*: PostgreSQL and Redis emit no spans, so
the edge that reaches them is the only evidence they exist, and the only way
they can be named as a cause.

Every weight and every intermediate value is in the response, and the console
puts the four terms on screen with the numbers they came from — they add up to
the score exactly. An opaque ranking would not be trusted during an incident, so
the design refuses one. The response also carries `notes`: when the control
plane is unreachable, "nothing was deployed" and "nobody told us what was
deployed" are different claims, and the API makes the second one out loud.

The service page shows the ranking under the rollup, one metric at a time, and
re-runs only when asked. Analysis is a dozen ClickHouse queries and a question
somebody asked, not a dashboard tile that polls.

## Business transactions

A service rollup measures a service. A customer does not buy a service: they
buy a checkout, which crosses eight of them, and none of those eight is the
thing that either worked or did not. A checkout that takes four seconds because
it makes forty 100ms calls has no slow service in it anywhere.

So the root operation of every trace is rolled up on its own, kept for
forty-five days — long enough for an objective to be made over it — and named
after what was asked for rather than after which one: `GET /orders/8412` and
`GET /orders/8413` are one transaction called `GET /orders/{id}`. Only whole
path segments are replaced, so `/v2/orders` keeps its `v2`, and the trace keeps
the raw name for whoever is debugging one order.

Each window is graded call by call against what that transaction normally costs
— its own median over the week before, three times it is slow, five very slow,
ten stalled — because a percentile says where the tail was and not how many
people were in it. A failed call is counted as failed and nowhere else,
however fast it was.

Selecting one shows where its time goes, measured **exclusively**: a span's own
duration minus what its children took. Inclusive time ranks the entry point
first every time — a checkout's root span is by definition as slow as the
checkout — and a list topped by it answers nothing. Beside it are the traces
worth opening: the most recent failures and the slowest calls, asked for
separately, because "show me one that broke" and "show me one that crawled" are
two questions.

## Backends

A database is usually the busiest thing in a system and the only one with no
page of its own, which is why "the database is slow" is said in every incident
and nobody can put a number on it.

Everything the estate calls but does not run — databases, caches, brokers,
third-party APIs — is listed with what it costs, ranked by time spent waiting
rather than by latency: a 2ms cache read taken a million times costs more than
a 4s report taken twice. Opening one shows who calls it and what they ask it to
do, with the literals collapsed out of the statements, so a thousand queries
that differ only in an order id are one row taken a thousand times.

Set `peer.service` on the calls that leave your processes. Without it a
database is named after its engine, and every PostgreSQL in the estate is drawn
as a single node called `postgresql`.

An investigation reads the same statements a second way: each one against
itself before the incident. A lookup that went from 5ms to 340ms never errors
and never crosses a one-second line, so a fixed threshold never sees it and the
service that waited on it takes the blame. Compared with its own p95 it is
sixty-eight times slower, and that puts the database on the timeline, in the
root cause's summary and in the plan command — `EXPLAIN (GENERIC_PLAN)` with
the statement's literals numbered as `$1, $2…`, which PostgreSQL 16 plans
without running. A MySQL or MariaDB is asked the same questions in its own
catalogue — `information_schema`, `performance_schema`, plain `EXPLAIN` with a
`?` where each value goes — and a database with no dialect here is offered its
logs rather than SQL it would only reject. A statement made fifteen times per
request where it used to be made once is an N+1: it gets its own playbook, and is not mistaken for a
retry storm.

## Service graph

The collector matches each client span to the server span it invoked, joining
them on the server span's parent id inside a ten-second window. The join cannot
be done in SQL: the two spans arrive independently, from two processes, seconds
apart.

A client span whose peer never reports is not always a lost edge. A database,
a broker or a third-party API emits no span of its own, so where the span names
its peer — `db.system`, `messaging.system` or an explicit `peer.service` — the
edge is inferred. Where it does not, the span is dropped rather than inventing
a node from a hostname: `payment.internal` and `payment` as two nodes would be
worse than one missing edge.

That is why PostgreSQL, Redis and Kafka appear on the map without being
instrumented, tagged `infrastructure` rather than `service`.

## Architecture

Two Go binaries and three infrastructure containers.

```
your services --OTLP--> helios-collector --> ClickHouse --> helios --> console
                        ring buffer + WAL   spans          REST/SSE   React SPA
                        tail sampler        trace_index    RCA
                        service graph       RED rollups    SLO
                                            PostgreSQL (control plane)
```

`helios-collector` owns the ingest hot path and holds no query state.
`helios` serves the API, and is the only component permitted to change the
schema. `helios-console` serves the app and proxies `/api/` to it.

## Operating it

[`docs/operations.md`](docs/operations.md) covers the deployment shape, the
knobs that matter on a small host and what one wrong number does to ClickHouse,
sizing, a troubleshooting table, upgrades, backup and restore, and the security
posture.

Backups are logical dumps of each half — `pg_dump -Fc` and ClickHouse's
`BACKUP DATABASE` — beside a manifest naming the highest applied migration on
each side, a digest per archive, and the row counts taken on either side of the
dump. `make restore` refuses a backup whose digests do not match, one whose
schema is newer than the checkout, and an instance that still holds data.
`make backup-verify` restores a backup into throwaway databases beside the live
ones and compares every table against those recorded counts, so a backup can be
proven without emptying anything.

Both binaries can serve `net/http/pprof` on a separate listener, off unless
`HELIOS_PPROF_ADDR` is set and refused at boot if it collides with a public
port:

```bash
HELIOS_PPROF_ADDR=127.0.0.1:6060
go tool pprof http://127.0.0.1:6060/debug/pprof/profile?seconds=30
make bench   # the per-span and per-question paths, for comparison
```

## Layout

| Path | Contents |
|------|----------|
| `cmd/` | binaries |
| `internal/otlp/` | OTLP receiver and decode |
| `internal/pipeline/` | ring buffer, WAL, batching, backpressure |
| `internal/sampler/` | tail-sampling policies |
| `internal/servicegraph/` | client/server span matching |
| `internal/api/` | REST handlers, routing, request validation |
| `internal/storage/` | ClickHouse and PostgreSQL, plus shared migrations |
| `internal/intelligence/` | baseline, change-point, correlation, RCA |
| `internal/alerting/` | rule kinds, the state machine, silences, grouping, the evaluator |
| `internal/slo/` | error budgets, burn rates, the multi-window pairs |
| `internal/incident/` | the incident lifecycle, its timeline, the postmortem |
| `internal/logs/` | log pattern templating, computed at ingest |
| `internal/notify/` | delivery channels: Telegram, webhook, Slack, email |
| `web/console/` | React 19 + Vite console and its image (`Dockerfile`, `docker/` nginx config) |
| `web/landing/` | marketing site |
| `deploy/` | ClickHouse server and profile configuration |

## Configuration

`.env` is the only place configuration lives. Compose interpolates it, the
Makefile includes it, the Go binaries receive it as environment variables, and
the ClickHouse XML in `deploy/clickhouse/` reads it through `from_env` — so
there is no port, credential, image tag, memory cap or timeout written into any
other file.

It is tracked in git, which is what makes `docker compose up -d` sufficient on
its own. The cost is that its passwords are public defaults. Once you have set
your own, keep them out of a commit:

```bash
git update-index --skip-worktree .env   # local edits stop showing up in git status
make config                             # the fully interpolated compose configuration
```

`.env` documents every variable in place: what it does and what changes if you
alter it. Two rules are worth repeating here:

- Compose reads `.env` when a container is **created**, so apply changes with
  `docker compose up -d --force-recreate`, not `docker restart`.
- Container-side and host-side addresses are separate on purpose. Services reach
  each other by compose service name (`clickhouse:9000`); the host reaches them
  only on the published ports (`CLICKHOUSE_NATIVE_HOST_PORT`).

The Go binaries still carry a working default for every setting, so `go run`
without any environment starts against a stack on the standard host ports.

## License

Not yet chosen.
