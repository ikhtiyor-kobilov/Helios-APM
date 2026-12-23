# Failure matrix

The fourteen failure scenarios of `docs/change.md` §23: what HELIOS is
expected to do, what proves it, and what has not been proven. "Drill" is
`make failure-drill` (`scripts/failure-drill.sh`): throwaway ClickHouse 24.8,
PostgreSQL 17 and a collector built from the checkout, traffic from
`scripts/lib/otlp-load.py` with ids unique per run, and an exact count of
what was stored.

Last drill run: 2026-12-23, all five drill scenarios held (ClickHouse 23 and
PostgreSQL 44 migrations, same host).

| # | Scenario | Expected | Proof | Status |
|---|---|---|---|---|
| 1 | Collector stopped abruptly (SIGKILL) | Everything acknowledged survives except the ring buffer (`HELIOS_RING_BUFFER_SIZE` records per stream) and traces still inside the sampler window; nothing stored twice | Drill 2: 2,000 sent with ClickHouse down, SIGKILL after the flush timeout, 1,900 stored and rolled up once with a ring of 100. Before `HELIOS_BATCH_FLUSH_TIMEOUT` the same run kept 650: a hung insert held its batch in memory | **Verified** |
| 1b | Collector stopped gracefully (SIGTERM) | Nothing lost: drains to ClickHouse or to the WAL within 20 s | Drill 5: 1,000 sent with ClickHouse down, `docker stop`, all 1,000 stored once after restart | **Verified** |
| 2 | WAL disk full | Push refused with `ErrOverloaded` → the exporter gets 503/429 and retries; nothing half-accepted | `TestIngress_ReportsOverloadWhenBufferAndWALAreBothFull`, `TestWAL_RejectsAppendPastTheSizeLimit` | Verified in unit tests; not on a real full disk |
| 3 | ClickHouse unavailable | Ingest keeps answering; records wait in the ring and the WAL; delivered once when it returns; API reads fail with 503, `/ready` says `clickhouse` | Drill 1: paused 20 s mid-ingest, 1,000/1,000 stored and rolled up once. `TestReady_SaysWhichDependencyIsDown` | **Verified** |
| 4 | PostgreSQL unavailable | Ingest unaffected; the API's control-plane routes fail, `/ready` says `postgres`, liveness stays up | Drill 3: 500/500 stored while paused. `TestReady_*` | Ingest **verified**; API behaviour unit-tested only |
| 5 | Notification endpoint timeout | Retried with backoff; a permanent refusal is not retried; every attempt has a receipt | `TestDispatcherRetriesAndRecordsTheAttempt`, `TestDispatcherDoesNotRetryAPermanentRefusal`, `TestWebhookRetriesAServerError`; failures counted on System health | Verified in unit tests |
| 6 | SSE disconnect and reconnect | The console says "polling" rather than "live", reconnects, and keeps showing data | `useEventStream.test.ts` | Unit-tested; not seen in a browser this round |
| 7 | Duplicate batch | Stored and counted once | `TestWriters_ARetriedBatchIsStoredOnce` (real ClickHouse), `TestBatcher_AReplayedBatchIsFlushedAsItWasWritten`; drills 1, 2, 5 count unique = total | **Verified** for WAL replays; an SDK resend in a different batch shape is not deduplicated |
| 8 | Late-arriving telemetry | A span older than the window still lands in its own minute's rollup; the sampler forwards late spans of a decided trace the way the trace was decided | Rollups key on the span's own timestamp; `TestCountDroppedForwardsDroppedTracesMarked` (late span) | Partly: no drill with hour-old spans |
| 9 | Malformed OTLP payload | 400 for bytes that are not OTLP; partial success for spans without ids; never a panic or a 5xx | Drill 4; `FuzzHTTPReceiver` (all signals, protobuf and JSON, gzip) | **Verified** |
| 10 | Huge attribute or cardinality | 413 past `MaxRequestBytes` (16 MiB); per-service span rate limit; the read budget stops a query that would scan too much | Drill 4 (20 MB → 413); `TestQueries_ReadBudgetStopsAWideRead` | Size and read budget **verified**; no cardinality soak |
| 11 | Many incidents at once | One incident per alert (partial unique index); the worker re-investigates at most ten per tick | `TestRunnerOpensAnIncidentWhenAnAlertFires`, `TestFiringIsAnnouncedOnceHoweverOftenItIsEvaluated` | Unit-tested; no load run |
| 12 | Two workers on one job | Advisory lock: one replica evaluates, the other stands by (System health shows `standby`) | `TestRunnerDoesNotEvaluateWithoutTheLock`, `TestWorkerRespectsTheLock` | Unit-tested with a fake lock; not with two real replicas |
| 13 | Restore with a digest or migration mismatch | `restore.sh` refuses a file whose digest does not match, a backup newer than the binaries, and a non-empty target | `scripts/restore.sh` guards; `make backup-verify` run 2026-12-23 on a fresh backup: all 70 tables restored with the same row count (PostgreSQL 44, ClickHouse 23) | **Verified** for the restore into throwaway databases |
| 14 | Another team's resource | 404/403, never the data | `TestEveryProtectedRouteRefusesWhoMayNotCallIt` (every route: 401 anonymous, 403 for a viewer), `TestTopology_AppStillRespectsTeamScope` | **Verified** in tests |

## Not covered

- **24–72 hour soak.** Not run. A 6-hour `make soak` (2026-11-27, 50 traces/s =
  350 spans/s + 150 logs/s, image at `88fd6dd`) was killed with its host shell
  after 3 h 0 min (03:16:30 → 06:16:34 UTC); the cause was not recorded. What it
  stored, read from its ClickHouse afterwards: every full 30-minute window holds
  exactly 630 000 spans, 90 000 traces and 270 000 log lines, every one of the
  540 250 traces has its 7 spans, no span id twice; collector restarts 0.
  Growth (first quarter → last, median): collector RSS 51 → 121 MiB (one step
  after a 30-minute stall of the sampler near 04:40, flat for the second half:
  125 → 121), heap in use 37 → 49 MiB (second half 53 → 48), goroutines 20 → 20,
  ClickHouse active parts 55 → 65 (max 79). Since then the loader rewrites
  `sent.json` every minute, so a run killed part way still has its count.
  A 24-hour run needs a host that stays up that long.
- **Staging.** No staging environment is part of this repository; run one from the same compose file and `.env` with its own values.
- **Two real API replicas** contending for the advisory locks.
- **A full restore drill** (`make backup` → `make reset` → `make restore`):
  `reset` deletes the live data, so only `backup-verify` is run here.
