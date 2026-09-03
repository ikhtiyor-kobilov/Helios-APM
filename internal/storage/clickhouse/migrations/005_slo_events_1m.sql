-- SLI counts, pre-aggregated at write time.
--
-- An availability SLO can be answered from service_ops_1m, which already keeps
-- calls and errors. A latency SLO cannot: that rollup stores a t-digest, which
-- answers "what is p99" and not "how many requests were under 300ms", and the
-- second question is the one an error budget asks. Raw spans could answer it
-- exactly but they live for seven days, while an SLO window is thirty.
--
-- So this table keeps, per minute, the number of successful requests under each
-- rung of a fixed ladder. The ladder is duplicated in Go as slo.LatencyLadder;
-- the two must stay in step, which is why both carry the same comment.
--
--   5, 10, 25, 50, 75, 100, 150, 200, 250, 300, 400, 500, 750, 1000, 1500,
--   2000, 3000, 5000, 10000 milliseconds
--
-- An errored request is never counted as fast: a request that fails in 4ms
-- served nobody, and a latency SLO that counted it would report a broken
-- service as meeting its promise.
CREATE TABLE IF NOT EXISTS helios.slo_events_1m
(
    ts                 DateTime CODEC(DoubleDelta, ZSTD(1)),
    service_name       LowCardinality(String),
    span_name          LowCardinality(String),
    span_kind          Enum8('unspecified' = 0, 'internal' = 1, 'server' = 2,
                             'client' = 3, 'producer' = 4, 'consumer' = 5),
    deployment_env     LowCardinality(String),

    total              SimpleAggregateFunction(sum, UInt64),
    errors             SimpleAggregateFunction(sum, UInt64),
    -- One count per rung, mergeable across any window the console asks for —
    -- the same property the t-digest gives percentiles.
    fast               AggregateFunction(sumForEach, Array(UInt64))
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(ts)
ORDER BY (service_name, span_name, span_kind, deployment_env, ts)
-- Forty-five days: a thirty-day window, plus enough history to look at the
-- window that closed last week.
TTL ts + INTERVAL 45 DAY DELETE
SETTINGS index_granularity = 8192;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.slo_events_1m_mv TO helios.slo_events_1m AS
SELECT
    toStartOfMinute(timestamp)     AS ts,
    service_name,
    span_name,
    span_kind,
    deployment_env,
    count()                        AS total,
    countIf(status_code = 'error') AS errors,
    sumForEachState(arrayMap(bound -> toUInt64(status_code != 'error' AND duration_ns <= bound),
        [5000000, 10000000, 25000000, 50000000, 75000000, 100000000, 150000000,
         200000000, 250000000, 300000000, 400000000, 500000000, 750000000,
         1000000000, 1500000000, 2000000000, 3000000000, 5000000000, 10000000000])) AS fast
FROM helios.spans
GROUP BY ts, service_name, span_name, span_kind, deployment_env;

-- Backfill from the spans that are still on disk.
--
-- A materialized view only sees rows inserted after it exists, so without this
-- an instance that has been running for a week would show every SLO as "no
-- data" until tomorrow — which reads as a broken feature rather than as a
-- feature that just started. Spans live seven days, so this is bounded.
--
-- Rows for the current minute are left to the view: a span arriving while this
-- statement runs would otherwise be counted twice.
INSERT INTO helios.slo_events_1m
SELECT
    toStartOfMinute(timestamp)     AS ts,
    service_name,
    span_name,
    span_kind,
    deployment_env,
    count()                        AS total,
    countIf(status_code = 'error') AS errors,
    sumForEachState(arrayMap(bound -> toUInt64(status_code != 'error' AND duration_ns <= bound),
        [5000000, 10000000, 25000000, 50000000, 75000000, 100000000, 150000000,
         200000000, 250000000, 300000000, 400000000, 500000000, 750000000,
         1000000000, 1500000000, 2000000000, 3000000000, 5000000000, 10000000000])) AS fast
FROM helios.spans
WHERE timestamp < toStartOfMinute(now())
GROUP BY ts, service_name, span_name, span_kind, deployment_env;
