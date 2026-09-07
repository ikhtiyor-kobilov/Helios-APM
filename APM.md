# APM.md — Intelligent RCA + Incident Engineering + Runtime-to-Code Intelligence

Status of the AI-free RCA layer specified for HELIOS. Sections that are built,
tested and green have been removed from this file; what remains below is the
work that is still open, plus the deviations from the original specification
that were decided deliberately rather than skipped.

Constraints are unchanged and non-negotiable: no LLM, no ML model, no
embeddings, no vector store, no RAG. Every diagnosis stays deterministic and
explainable — root cause, evidence, timeline, causal chain, score, why it was
selected, competing candidates, blast radius, next actions.

---

## 1. Still open

### 1.1 The caller's timeout budget is never read from telemetry

`playbook.Signals.TimeoutNS` is the client's configured timeout, and nothing
populates it. The `DEPENDENCY_TIMEOUT` rule's strongest condition — "the
dependency's p99 exceeds the caller's own timeout" — is therefore always
unevaluable, and the rule matches on its weaker conditions alone.

The number exists in two places and neither reaches the rule:

- the source, via `code.Prove` (`internal/code/correlate.go`), which already
  reports `LocalTimeoutMS` for a proven location;
- the span, when an instrumentation happens to export the budget as an
  attribute, which most do not.

Closing it means the investigate engine reading the code layer, which it does
not depend on today. That dependency is the actual decision to make: either
`investigate` gains an optional code-intelligence port, or the playbook is
matched a second time at the API boundary where both are already in hand.

Do not fabricate a default. A rule that assumes a three-second budget will
accuse a batch job that legitimately waits a minute.

### 1.2 A uniform latency rise has no nameable root cause

Scenario 13 of the failure suite (`network latency increase`) asserts only the
negative: with every edge slower, no errors anywhere and nothing saturated, the
engine must not diagnose a connection pool or a slow query. It cannot name the
network, because nothing in the telemetry measures it — there is no host,
link or DNS signal in the pipeline.

The honest options are to leave it as it is (an explained latency incident with
no root-cause candidate) or to ingest a network-level signal and make it a
component like any other. The second is a new telemetry source, not an
algorithm change.

### 1.3 Repository indexing is single-node

`internal/code` indexes a working tree on the instance's own disk. A repository
per service across a hundred-service estate is bounded by that disk and by one
process's parse throughput. The incremental path (`ModeIncremental`, diff since
the indexed commit) keeps steady-state cost proportional to what changed, so
this is a scale ceiling rather than a defect — but it is a real one, and the
seam to move indexing to a worker pool has not been cut.

---

## 2. Deliberate deviations from the original specification

These were specified and are not built. Each is a decision with a reason, not
an omission.

**No "read this file" endpoint** (spec §50, `GET /api/code/:repositoryId/:file`).
Source belongs in the provider's UI, and every code view in the console links
to it. HELIOS serves the index, the blame, the diff and the hotspots — the
derived facts — and never becomes a second place where source is read and
cached. `internal/api/code_routes.go` says so at the top.

**No `GET /api/v1/simulations/{id}`.** A simulation is a pure function of the
observed topology and the scenario; there is nothing to store and nothing to
poll. `POST /api/v1/simulations` answers in the request.

**Incident sub-resources follow the existing API's shapes**, as §50 itself
instructs. `traces`, `deployments` and `git` are not separate endpoints:
`/api/v1/incidents/{id}/investigation` already carries the trace samples and
the correlated deploys, and `/api/v1/incidents/{id}/code` carries the Git join.
Splitting them would mean four round trips for one page.

**No generic health score as the primary indicator** (spec §45, honoured).
SLOs and error budgets lead; `/services/{name}/health` exists and is
supplementary, with its factors exposed.

---

## 3. Where the built layer lives

For anyone extending it, the map rather than the specification:

| Concern | Package |
|---|---|
| Normalised event model, evidence and causal vocabulary | `internal/model` (`signal.go`, `causal.go`) |
| Classification, fingerprinting, first bad event, causal graph, scoring, blast radius, grouping, DNA, prediction, what-if, similarity, redaction | `internal/causal` |
| Pipeline: projection → detection → graph → score → playbook → explanation | `internal/investigate` |
| Deterministic playbooks and safe command generation | `internal/playbook` |
| Repository connector, indexer, AST/IR, call graph, endpoint and runtime mapping, hotspots, Git correlation, static rules, proofs | `internal/code` |
| Incident-engineering queries (issues, events, coverage, counts, resources) | `internal/storage/clickhouse/signals.go` |
| Incident centre, investigation view, root cause panel, time machine, trace replay, code panel | `web/console/src/{incident,rca,trace,code}` |

The failure suite is `internal/investigate/scenario_test.go`: fifteen shapes,
each with its answer decided before the engine runs, including the negative
cases — correlated-but-not-causal, two simultaneous incidents, and a deploy
that landed after the failure and is therefore not a regression.

---

## 4. Rules for changing any of it

1. A conclusion without evidence is a bug, not a shortcut.
2. Correlation is labelled `correlated_with`. `caused` requires a dependency
   path, a shared trace and an ordering.
3. A condition nobody measured leaves the denominator. It never scores zero.
4. No RCA work on a request thread. The worker computes; the API serves what
   was computed.
5. Destructive commands are written down, labelled, and dropped at the package
   boundary. Nothing in HELIOS runs one.
6. No AI.
