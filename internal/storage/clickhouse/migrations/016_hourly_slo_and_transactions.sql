-- Hourly tiers of the two rollups an objective is judged from.
--
-- An objective's budget is its whole window, thirty days by default, and the
-- burn evaluator reads it every tick for every objective. From the minute
-- tables that is ~43,000 rows per operation per objective per tick; with an
-- objective on every discovered service a thousand-service estate scanned
-- most of slo_events_1m every minute. The hour tier holds the same states
-- merged to the hour, and the query layer reads whole hours from it and only
-- the ragged minutes from the minute tables (tiers.go), so the counts are the
-- counts.
--
-- Built as migration 015 built the service tiers: views on the minute tables,
-- created before a backfill that stops at the start of the current hour. See
-- 015 for why the current hour is never read from an hour tier.

CREATE TABLE IF NOT EXISTS helios.slo_events_1h
(
    ts                 DateTime CODEC(DoubleDelta, ZSTD(1)),
    service_name       LowCardinality(String),
    span_name          LowCardinality(String),
    span_kind          Enum8('unspecified' = 0, 'internal' = 1, 'server' = 2,
                             'client' = 3, 'producer' = 4, 'consumer' = 5),
    deployment_env     LowCardinality(String),

    total              SimpleAggregateFunction(sum, UInt64),
    errors             SimpleAggregateFunction(sum, UInt64),
    fast               AggregateFunction(sumForEach, Array(UInt64))
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(ts)
ORDER BY (service_name, span_name, span_kind, deployment_env, ts)
TTL ts + INTERVAL 45 DAY DELETE
SETTINGS index_granularity = 8192;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.slo_events_1h_mv TO helios.slo_events_1h AS
SELECT
    hour                    AS ts,
    service_name,
    span_name,
    span_kind,
    deployment_env,
    sum(total)              AS total,
    sum(errors)             AS errors,
    sumForEachMergeState(fast) AS fast
FROM
(
    SELECT toStartOfHour(ts) AS hour, service_name, span_name, span_kind, deployment_env,
           total, errors, fast
    FROM helios.slo_events_1m
)
GROUP BY hour, service_name, span_name, span_kind, deployment_env;

INSERT INTO helios.slo_events_1h
SELECT
    hour                    AS ts,
    service_name,
    span_name,
    span_kind,
    deployment_env,
    sum(total)              AS total,
    sum(errors)             AS errors,
    sumForEachMergeState(fast) AS fast
FROM
(
    SELECT toStartOfHour(ts) AS hour, service_name, span_name, span_kind, deployment_env,
           total, errors, fast
    FROM helios.slo_events_1m
    WHERE ts < toStartOfHour(now())
)
GROUP BY hour, service_name, span_name, span_kind, deployment_env;

CREATE TABLE IF NOT EXISTS helios.transactions_1h
(
    ts                 DateTime CODEC(DoubleDelta, ZSTD(1)),
    service            LowCardinality(String),
    name               LowCardinality(String),
    deployment_env     LowCardinality(String),

    calls              SimpleAggregateFunction(sum, UInt64),
    errors             SimpleAggregateFunction(sum, UInt64),
    duration_sum       SimpleAggregateFunction(sum, UInt64),
    duration_max       SimpleAggregateFunction(max, UInt64),
    duration_quantiles AggregateFunction(quantilesTDigest(0.5, 0.9, 0.95, 0.99), UInt64),
    fast               AggregateFunction(sumForEach, Array(UInt64))
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(ts)
ORDER BY (service, name, deployment_env, ts)
TTL ts + INTERVAL 45 DAY DELETE
SETTINGS index_granularity = 8192;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.transactions_1h_mv TO helios.transactions_1h AS
SELECT
    hour                                                          AS ts,
    service,
    name,
    deployment_env,
    sum(calls)                                                    AS calls,
    sum(errors)                                                   AS errors,
    sum(duration_sum)                                             AS duration_sum,
    max(duration_max)                                             AS duration_max,
    quantilesTDigestMergeState(0.5, 0.9, 0.95, 0.99)(duration_quantiles) AS duration_quantiles,
    sumForEachMergeState(fast)                                    AS fast
FROM
(
    SELECT toStartOfHour(ts) AS hour, service, name, deployment_env,
           calls, errors, duration_sum, duration_max, duration_quantiles, fast
    FROM helios.transactions_1m
)
GROUP BY hour, service, name, deployment_env;

INSERT INTO helios.transactions_1h
SELECT
    hour                                                          AS ts,
    service,
    name,
    deployment_env,
    sum(calls)                                                    AS calls,
    sum(errors)                                                   AS errors,
    sum(duration_sum)                                             AS duration_sum,
    max(duration_max)                                             AS duration_max,
    quantilesTDigestMergeState(0.5, 0.9, 0.95, 0.99)(duration_quantiles) AS duration_quantiles,
    sumForEachMergeState(fast)                                    AS fast
FROM
(
    SELECT toStartOfHour(ts) AS hour, service, name, deployment_env,
           calls, errors, duration_sum, duration_max, duration_quantiles, fast
    FROM helios.transactions_1m
    WHERE ts < toStartOfHour(now())
)
GROUP BY hour, service, name, deployment_env;
