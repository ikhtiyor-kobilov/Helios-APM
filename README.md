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

Under active construction. See
[`docs/design/2026-08-30-helios-design.md`](docs/design/2026-08-30-helios-design.md)
for the full design and the build sequence.

| Phase | Scope | State |
|-------|-------|-------|
| 0 | Scaffold, infra stack, schema migrations, CI | done |
| 1 | OTLP receiver, WAL, ClickHouse writer | done |
| 2 | Demo services, load generator, chaos injector | done |
| 3 | Service graph, query layer, REST API | next |
| 4 | Console shell, design system, WebGL service map | |
| 5 | Trace waterfall, RED charts, service detail | |
| 6 | Baseline, change-point detection, RCA | |
| 7 | Change intelligence, deploy timeline, live SSE | |
| 8 | Landing page | |
| 9 | Hardening, performance, docs | |

## Quick start

```bash
make up            # ClickHouse, PostgreSQL, Redis
make migrate       # apply both schemas
make demo          # collector, six instrumented services, load generator
make demo-traffic  # what has arrived in the last five minutes
make demo-graph    # the service graph discovered from those traces
```

Point any OpenTelemetry SDK at `http://localhost:4318` and its traces appear in
ClickHouse. Both OTLP/protobuf and OTLP/JSON are accepted, gzip included; the
JSON form's hex-encoded identifiers are handled, which the plain protobuf JSON
mapping does not cover.

`make up` can take several minutes the first time: ClickHouse is memory-capped
to 1 GiB and starts slowly on a small host.

## Demo topology

`make demo` starts an instrumented storefront and drives traffic through it.

```
loadgen -> edge-gateway -> auth (redis)
                        -> checkout -> inventory    -> postgres
                                    -> payment      -> postgres, auth
                                    -> notification -> publish
```

Six services, one binary; `HELIOS_DEMO_ROLE` selects the role and the topology
lives in `demo/services/topology.go`. The queries are real, so the database
spans carry genuine statements and durations.

Each service exposes `/chaos`, which sets a failure profile:

```bash
curl -X POST localhost:8081/chaos -d '{"error_rate":0.3}'   # inject errors
curl -X DELETE localhost:8081/chaos                          # stop
```

`demo/chaos` defines five scripted incidents — `deploy-regression`,
`db-slowdown`, `error-burst`, `cascade-failure` and `memory-leak` — each aimed
at a specific capability of the analysis engine. A profile that names a version
rebuilds the tracer, so a simulated deploy produces spans that genuinely carry
the new `service.version` rather than only claiming to.

The load generator uses exponential inter-arrival times on a compressed daily
cycle. A flat load produces a flat baseline, and a flat baseline cannot
demonstrate seasonal anomaly detection.

## Architecture

Two Go binaries and three infrastructure containers.

```
demo services --OTLP--> helios-collector --> ClickHouse --> helios --> console
                        ring buffer + WAL   spans          REST/SSE   React SPA
                        tail sampler        trace_index    RCA
                        service graph       RED rollups    SLO
                                            PostgreSQL (control plane)
```

`helios-collector` owns the ingest hot path and holds no query state.
`helios` serves the API and the embedded console, and is the only component
permitted to change the schema.

## Layout

| Path | Contents |
|------|----------|
| `cmd/` | binaries |
| `internal/otlp/` | OTLP receiver and decode |
| `internal/pipeline/` | ring buffer, WAL, batching, backpressure |
| `internal/sampler/` | tail-sampling policies |
| `internal/servicegraph/` | client/server span matching |
| `internal/storage/` | ClickHouse and PostgreSQL, plus shared migrations |
| `internal/intelligence/` | baseline, change-point, correlation, RCA |
| `web/console/` | React 19 + Vite console |
| `web/landing/` | marketing site |
| `demo/` | instrumented microservices, load generator, chaos injector |
| `deploy/` | docker-compose and ClickHouse tuning |

## Configuration

Every setting has a default that works against `make up`. See
[`.env.example`](.env.example).

## License

Not yet chosen.
