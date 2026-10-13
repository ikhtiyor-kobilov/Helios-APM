-- Hourly tiers of the two rollups every overview reads.
--
-- service_ops_1m and service_edges_1m hold one row per series per minute. At a
-- thousand services with twenty operations each that is ~29M rows a day, and a
-- seven-day service list merges ~200M t-digest states to answer a page that
-- shows a thousand lines. The hourly tier holds the same states merged to the
-- hour, sixty times fewer rows; the query layer reads whole hours from it and
-- only the ragged minutes at either end of a window from the minute tier
-- (see tieredSource), so an answer from the two tiers is the same answer.
--
-- The hourly views read the minute tables, not spans: an insert into a
-- materialized view's target fires the views on that target, so each span is
-- digested once and the hour is built from the minute's states, which costs
-- the ingest path almost nothing.
--
-- Backfill runs after the views exist and stops at the start of the current
-- hour. Rows of the current hour that arrived before the view was created are
-- therefore missing from the hour tier, once, for one hour — the price of not
-- double-counting every late minute instead. The query layer never reads the
-- current hour from this tier.

CREATE TABLE IF NOT EXISTS helios.service_ops_1h
(
    ts                 DateTime CODEC(DoubleDelta, ZSTD(1)),
    service_name       LowCardinality(String),
    span_name          LowCardinality(String),
    span_kind          Enum8('unspecified' = 0, 'internal' = 1, 'server' = 2,
                             'client' = 3, 'producer' = 4, 'consumer' = 5),
    deployment_env     LowCardinality(String),
    service_version    LowCardinality(String),

    calls              SimpleAggregateFunction(sum, UInt64),
    errors             SimpleAggregateFunction(sum, UInt64),
    duration_sum       SimpleAggregateFunction(sum, UInt64),
    duration_max       SimpleAggregateFunction(max, UInt64),
    duration_quantiles AggregateFunction(quantilesTDigest(0.5, 0.9, 0.95, 0.99), UInt64)
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(ts)
ORDER BY (service_name, span_name, span_kind, deployment_env, service_version, ts)
TTL ts + INTERVAL 30 DAY DELETE
SETTINGS index_granularity = 8192;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.service_ops_1h_mv TO helios.service_ops_1h AS
SELECT
    hour                                                          AS ts,
    service_name,
    span_name,
    span_kind,
    deployment_env,
    service_version,
    sum(calls)                                                    AS calls,
    sum(errors)                                                   AS errors,
    sum(duration_sum)                                             AS duration_sum,
    max(duration_max)                                             AS duration_max,
    quantilesTDigestMergeState(0.5, 0.9, 0.95, 0.99)(duration_quantiles) AS duration_quantiles
FROM
(
    SELECT toStartOfHour(ts) AS hour, service_name, span_name, span_kind, deployment_env,
           service_version, calls, errors, duration_sum, duration_max, duration_quantiles
    FROM helios.service_ops_1m
)
GROUP BY hour, service_name, span_name, span_kind, deployment_env, service_version;

INSERT INTO helios.service_ops_1h
SELECT
    hour                                                          AS ts,
    service_name,
    span_name,
    span_kind,
    deployment_env,
    service_version,
    sum(calls)                                                    AS calls,
    sum(errors)                                                   AS errors,
    sum(duration_sum)                                             AS duration_sum,
    max(duration_max)                                             AS duration_max,
    quantilesTDigestMergeState(0.5, 0.9, 0.95, 0.99)(duration_quantiles) AS duration_quantiles
FROM
(
    SELECT toStartOfHour(ts) AS hour, service_name, span_name, span_kind, deployment_env,
           service_version, calls, errors, duration_sum, duration_max, duration_quantiles
    FROM helios.service_ops_1m
    WHERE ts < toStartOfHour(now())
)
GROUP BY hour, service_name, span_name, span_kind, deployment_env, service_version;

CREATE TABLE IF NOT EXISTS helios.service_edges_1h
(
    ts                 DateTime CODEC(DoubleDelta, ZSTD(1)),
    client_service     LowCardinality(String),
    server_service     LowCardinality(String),
    connection_type    LowCardinality(String),
    deployment_env     LowCardinality(String),
    calls              SimpleAggregateFunction(sum, UInt64),
    errors             SimpleAggregateFunction(sum, UInt64),
    duration_sum       SimpleAggregateFunction(sum, UInt64),
    duration_quantiles AggregateFunction(quantilesTDigest(0.5, 0.9, 0.95, 0.99), UInt64),
    timeouts           SimpleAggregateFunction(sum, UInt64) DEFAULT 0
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(ts)
ORDER BY (client_service, server_service, connection_type, deployment_env, ts)
TTL ts + INTERVAL 30 DAY DELETE
SETTINGS index_granularity = 8192;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.service_edges_1h_mv TO helios.service_edges_1h AS
SELECT
    hour                                                          AS ts,
    client_service,
    server_service,
    connection_type,
    deployment_env,
    sum(calls)                                                    AS calls,
    sum(errors)                                                   AS errors,
    sum(duration_sum)                                             AS duration_sum,
    quantilesTDigestMergeState(0.5, 0.9, 0.95, 0.99)(duration_quantiles) AS duration_quantiles,
    sum(timeouts)                                                 AS timeouts
FROM
(
    SELECT toStartOfHour(ts) AS hour, client_service, server_service, connection_type,
           deployment_env, calls, errors, duration_sum, duration_quantiles, timeouts
    FROM helios.service_edges_1m
)
GROUP BY hour, client_service, server_service, connection_type, deployment_env;

INSERT INTO helios.service_edges_1h
SELECT
    hour                                                          AS ts,
    client_service,
    server_service,
    connection_type,
    deployment_env,
    sum(calls)                                                    AS calls,
    sum(errors)                                                   AS errors,
    sum(duration_sum)                                             AS duration_sum,
    quantilesTDigestMergeState(0.5, 0.9, 0.95, 0.99)(duration_quantiles) AS duration_quantiles,
    sum(timeouts)                                                 AS timeouts
FROM
(
    SELECT toStartOfHour(ts) AS hour, client_service, server_service, connection_type,
           deployment_env, calls, errors, duration_sum, duration_quantiles, timeouts
    FROM helios.service_edges_1m
    WHERE ts < toStartOfHour(now())
)
GROUP BY hour, client_service, server_service, connection_type, deployment_env;
