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

### 1.1 Repository indexing is bounded by one node's disk

`internal/code` indexes a working tree on the instance's own disk, and that has
not changed: a repository per service across a hundred-service estate is
bounded by how much of them one filesystem holds.

The throughput half of this is closed. A run parses its files in parallel
(`Indexer.Workers`, capped so a re-index cannot starve the API beside it), the
incremental path keeps steady-state cost proportional to what changed, and
indexing no longer happens on the request's goroutine: `code.Queue` is the
seam, `code.Pool` the in-process implementation, and `POST
/api/v1/repositories/{id}/index?async=true` queues rather than blocks.

What is left is genuinely distribution — the working trees themselves. Moving
indexing to another machine means replacing `Pool` with a dispatcher and giving
those machines the repositories, which is shared storage or a clone per worker.
The interface above it does not change; the operational story does, so it waits
for an estate that needs it.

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

**A uniform latency rise is explained, not blamed** (was an open gap). When
every measured path slows by the same factor, with no errors and nothing
saturated, the investigation adds a note saying so: no component stands out,
the candidates are separated by which anomaly was confirmed first rather than
by evidence, and nothing in this telemetry measures the network, the hosts or
DNS. The note is deliberately not a candidate — "the network" with nothing
behind it is a shrug wearing a diagnosis's clothes, and rule 1 below forbids
it. Naming it for real needs a network-level signal ingested as a component
like any other, which is a new telemetry source rather than an algorithm
change. `uniformLatencyRise` in `internal/investigate/timeout.go`.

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
| The caller's timeout budget: span attributes, then the indexed source | `internal/investigate/timeout.go`, `internal/code/timeout.go` |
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
