-- What the system was asked to do, per minute, kept for as long as an SLO
-- window.
--
-- `trace_index` already answers this over a short window, and it answers it
-- better: it knows every service a trace crossed and how many spans it took.
-- What it cannot do is answer it for longer than seven days, which is its TTL,
-- and seven days is shorter than the thirty a promise is made over. A
-- transaction is the thing a person cares about most and the thing this
-- instance could remember for the least time.
--
-- So the same measurement is rolled up the way every other measurement here
-- is: one row per minute, per entry point, written at insert time. What is
-- lost is the path — a rollup cannot keep the set of services a trace touched
-- without keeping a row per trace — and that is what `trace_index` stays for.
-- Reads take the numbers from here and the path from there, so a window that
-- runs past the trace TTL loses the path and keeps the numbers rather than
-- going blank.
--
-- Root spans only. A trace has exactly one span with no parent, so counting
-- them counts traces without having to collapse anything first, and a root
-- span's duration is the end-to-end duration by definition.
CREATE TABLE IF NOT EXISTS helios.transactions_1m
(
    ts                 DateTime CODEC(DoubleDelta, ZSTD(1)),
    -- The entry point: who was asked, and what for. `name` rather than
    -- `span_name`, because this is the transaction's name — what the console
    -- prints and what an objective is attached to.
    service            LowCardinality(String),
    name               LowCardinality(String),
    deployment_env     LowCardinality(String),

    calls              SimpleAggregateFunction(sum, UInt64),
    -- A transaction failed when its entry point failed. An error deeper in the
    -- trace that the entry point recovered from is not a failed checkout: the
    -- customer got their order. This is the one place that definition is made,
    -- and every reader of this table inherits it.
    errors             SimpleAggregateFunction(sum, UInt64),
    duration_sum       SimpleAggregateFunction(sum, UInt64),
    duration_max       SimpleAggregateFunction(max, UInt64),
    duration_quantiles AggregateFunction(quantilesTDigest(0.5, 0.9, 0.95, 0.99), UInt64),

    -- The same fixed ladder slo_events_1m keeps, for the same reason: a
    -- percentile cannot answer "how many of these finished inside 300ms", and
    -- that is the question an error budget asks. Duplicated in Go as
    -- slo.LatencyLadder; the two must stay in step.
    --
    --   5, 10, 25, 50, 75, 100, 150, 200, 250, 300, 400, 500, 750, 1000, 1500,
    --   2000, 3000, 5000, 10000 milliseconds
    fast               AggregateFunction(sumForEach, Array(UInt64))
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(ts)
ORDER BY (service, name, deployment_env, ts)
-- Forty-five days, matching slo_events_1m: a thirty-day objective window plus
-- enough history to look at the window that closed last week.
TTL ts + INTERVAL 45 DAY DELETE
SETTINGS index_granularity = 8192;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.transactions_1m_mv TO helios.transactions_1m AS
SELECT
    toStartOfMinute(timestamp)                               AS ts,
    toString(service_name)                                   AS service,
    toString(span_name)                                      AS name,
    deployment_env                                           AS deployment_env,
    count()                                                  AS calls,
    countIf(status_code = 'error')                           AS errors,
    sum(duration_ns)                                         AS duration_sum,
    max(duration_ns)                                         AS duration_max,
    quantilesTDigestState(0.5, 0.9, 0.95, 0.99)(duration_ns) AS duration_quantiles,
    sumForEachState(arrayMap(bound -> toUInt64(status_code != 'error' AND duration_ns <= bound),
        [5000000, 10000000, 25000000, 50000000, 75000000, 100000000, 150000000,
         200000000, 250000000, 300000000, 400000000, 500000000, 750000000,
         1000000000, 1500000000, 2000000000, 3000000000, 5000000000, 10000000000])) AS fast
-- empty() on a FixedString is true when every byte is zero, which is how OTLP
-- encodes "no parent". That is the root span, and there is one per trace.
FROM helios.spans
WHERE empty(parent_span_id)
GROUP BY ts, service, name, deployment_env;

-- Backfill from the spans that are still on disk.
--
-- A materialized view only sees rows inserted after it exists. Without this,
-- an instance that has been running for a week would show every transaction as
-- new today, and the "what it was before" column — the whole point of the
-- panel — would compare this hour against nothing. Spans live seven days, so
-- the scan is bounded.
--
-- The current minute is left to the view: a span arriving while this runs
-- would otherwise be counted twice.
INSERT INTO helios.transactions_1m
SELECT
    toStartOfMinute(timestamp)                               AS ts,
    toString(service_name)                                   AS service,
    toString(span_name)                                      AS name,
    deployment_env                                           AS deployment_env,
    count()                                                  AS calls,
    countIf(status_code = 'error')                           AS errors,
    sum(duration_ns)                                         AS duration_sum,
    max(duration_ns)                                         AS duration_max,
    quantilesTDigestState(0.5, 0.9, 0.95, 0.99)(duration_ns) AS duration_quantiles,
    sumForEachState(arrayMap(bound -> toUInt64(status_code != 'error' AND duration_ns <= bound),
        [5000000, 10000000, 25000000, 50000000, 75000000, 100000000, 150000000,
         200000000, 250000000, 300000000, 400000000, 500000000, 750000000,
         1000000000, 1500000000, 2000000000, 3000000000, 5000000000, 10000000000])) AS fast
FROM helios.spans
WHERE empty(parent_span_id) AND timestamp < toStartOfMinute(now())
GROUP BY ts, service, name, deployment_env;
