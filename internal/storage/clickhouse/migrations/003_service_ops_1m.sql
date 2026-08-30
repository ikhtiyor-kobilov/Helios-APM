-- RED metrics, pre-aggregated at write time. No console query ever computes
-- rates or percentiles from raw spans.
CREATE TABLE IF NOT EXISTS helios.service_ops_1m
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
    -- t-digest keeps percentiles mergeable across any time window the console
    -- asks for, which a fixed histogram bucket set could not.
    duration_quantiles AggregateFunction(quantilesTDigest(0.5, 0.9, 0.95, 0.99), UInt64)
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(ts)
ORDER BY (service_name, span_name, span_kind, deployment_env, service_version, ts)
TTL ts + INTERVAL 30 DAY DELETE
SETTINGS index_granularity = 8192;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.service_ops_1m_mv TO helios.service_ops_1m AS
SELECT
    toStartOfMinute(timestamp)                            AS ts,
    service_name,
    span_name,
    span_kind,
    deployment_env,
    service_version,
    count()                                               AS calls,
    countIf(status_code = 'error')                        AS errors,
    sum(duration_ns)                                      AS duration_sum,
    max(duration_ns)                                      AS duration_max,
    quantilesTDigestState(0.5, 0.9, 0.95, 0.99)(duration_ns) AS duration_quantiles
FROM helios.spans
GROUP BY ts, service_name, span_name, span_kind, deployment_env, service_version;
