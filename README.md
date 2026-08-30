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
| 2 | Demo services, load generator, chaos injector | next |
| 3 | Service graph, query layer, REST API | |
| 4 | Console shell, design system, WebGL service map | |
| 5 | Trace waterfall, RED charts, service detail | |
| 6 | Baseline, change-point detection, RCA | |
| 7 | Change intelligence, deploy timeline, live SSE | |
| 8 | Landing page | |
| 9 | Hardening, performance, docs | |

## Quick start

```bash
make up          # ClickHouse, PostgreSQL, Redis
make migrate     # apply both schemas
make check       # formatting, vet, unit tests
make collector   # OTLP on :4317 (gRPC) and :4318 (HTTP)
```

Point any OpenTelemetry SDK at `http://localhost:4318` and its traces appear in
ClickHouse. Both OTLP/protobuf and OTLP/JSON are accepted, gzip included; the
JSON form's hex-encoded identifiers are handled, which the plain protobuf JSON
mapping does not cover.

`make up` can take several minutes the first time: ClickHouse is memory-capped
to 1 GiB and starts slowly on a small host.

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
