-- One row per process, per minute.
--
-- Every rollup until now is keyed by service, and a service is a pool. That
-- hides the failure mode that wastes the most time in practice: one instance
-- in the pool is broken — a bad disk, a half-applied deploy, a node whose
-- connection pool is exhausted — and the service average is fine because
-- nineteen others are answering. The error rate ticks up two per cent, no
-- endpoint is obviously to blame, and the afternoon goes into traces.
--
-- service.instance.id is already on every span's resource, and it is already
-- hoisted into a column. What was missing is somewhere to read it from that is
-- not the span table.
--
-- Server and consumer spans only, matching the service rollups: an instance's
-- own work is what it was asked to do, and counting its outbound calls as well
-- would count every request twice.
CREATE TABLE IF NOT EXISTS helios.instances_1m
(
    ts                 DateTime CODEC(DoubleDelta, ZSTD(1)),
    service_name       LowCardinality(String),
    -- Not LowCardinality: instance ids are unique per process and a pool that
    -- redeploys every day produces thousands of them over the retention
    -- window, which is precisely the case LowCardinality is worse at than a
    -- plain String.
    instance_id        String,
    deployment_env     LowCardinality(String),
    service_version    LowCardinality(String),

    calls              SimpleAggregateFunction(sum, UInt64),
    errors             SimpleAggregateFunction(sum, UInt64),
    duration_sum       SimpleAggregateFunction(sum, UInt64),
    duration_quantiles AggregateFunction(quantilesTDigest(0.5, 0.9, 0.95, 0.99), UInt64)
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(ts)
ORDER BY (service_name, instance_id, deployment_env, service_version, ts)
-- Thirty days, matching service_ops_1m: the two are read side by side, and a
-- service page whose instance list ended earlier than its chart would be read
-- as instances that went away.
TTL ts + INTERVAL 30 DAY DELETE
SETTINGS index_granularity = 8192;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.instances_1m_mv TO helios.instances_1m AS
SELECT
    toStartOfMinute(timestamp)                               AS ts,
    service_name,
    toString(service_instance_id)                            AS instance_id,
    deployment_env,
    service_version,
    count()                                                  AS calls,
    countIf(status_code = 'error')                           AS errors,
    sum(duration_ns)                                         AS duration_sum,
    quantilesTDigestState(0.5, 0.9, 0.95, 0.99)(duration_ns) AS duration_quantiles
FROM helios.spans
WHERE span_kind IN ('server', 'consumer') AND service_instance_id != ''
GROUP BY ts, service_name, instance_id, deployment_env, service_version;

-- Backfill from the spans still on disk, so a service page has an instance
-- list the day this is applied rather than a week later.
INSERT INTO helios.instances_1m
SELECT
    toStartOfMinute(timestamp)                               AS ts,
    service_name,
    toString(service_instance_id)                            AS instance_id,
    deployment_env,
    service_version,
    count()                                                  AS calls,
    countIf(status_code = 'error')                           AS errors,
    sum(duration_ns)                                         AS duration_sum,
    quantilesTDigestState(0.5, 0.9, 0.95, 0.99)(duration_ns) AS duration_quantiles
FROM helios.spans
WHERE span_kind IN ('server', 'consumer')
  AND service_instance_id != ''
  AND timestamp < toStartOfMinute(now())
GROUP BY ts, service_name, instance_id, deployment_env, service_version;
