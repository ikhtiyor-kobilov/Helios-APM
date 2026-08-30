-- Service graph edges. The collector matches a client span to its server span
-- in memory (10s window) and writes one raw edge row per matched call; the
-- materialized view rolls those into minute buckets.
--
-- Edges are not derived from spans by SQL because the join is between a parent
-- span and its child across two different services, which is a streaming
-- problem, not a batch one.
CREATE TABLE IF NOT EXISTS helios.service_edges_raw
(
    timestamp        DateTime64(9, 'UTC') CODEC(Delta(8), ZSTD(1)),
    client_service   LowCardinality(String),
    server_service   LowCardinality(String),
    client_operation LowCardinality(String),
    server_operation LowCardinality(String),
    connection_type  LowCardinality(String),  -- http | grpc | db | messaging | unknown
    deployment_env   LowCardinality(String),
    duration_ns      UInt64 CODEC(T64, ZSTD(1)),
    is_error         UInt8,
    trace_id         FixedString(16) CODEC(ZSTD(1))
)
ENGINE = MergeTree
PARTITION BY toDate(timestamp)
ORDER BY (client_service, server_service, timestamp)
TTL toDateTime(timestamp) + INTERVAL 7 DAY DELETE
SETTINGS index_granularity = 8192, ttl_only_drop_parts = 1;

CREATE TABLE IF NOT EXISTS helios.service_edges_1m
(
    ts                 DateTime CODEC(DoubleDelta, ZSTD(1)),
    client_service     LowCardinality(String),
    server_service     LowCardinality(String),
    connection_type    LowCardinality(String),
    deployment_env     LowCardinality(String),
    calls              SimpleAggregateFunction(sum, UInt64),
    errors             SimpleAggregateFunction(sum, UInt64),
    duration_sum       SimpleAggregateFunction(sum, UInt64),
    duration_quantiles AggregateFunction(quantilesTDigest(0.5, 0.9, 0.95, 0.99), UInt64)
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(ts)
ORDER BY (client_service, server_service, connection_type, deployment_env, ts)
TTL ts + INTERVAL 30 DAY DELETE
SETTINGS index_granularity = 8192;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.service_edges_1m_mv TO helios.service_edges_1m AS
SELECT
    toStartOfMinute(timestamp)                            AS ts,
    client_service,
    server_service,
    connection_type,
    deployment_env,
    count()                                               AS calls,
    sum(is_error)                                         AS errors,
    sum(duration_ns)                                      AS duration_sum,
    quantilesTDigestState(0.5, 0.9, 0.95, 0.99)(duration_ns) AS duration_quantiles
FROM helios.service_edges_raw
GROUP BY ts, client_service, server_service, connection_type, deployment_env;
