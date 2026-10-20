-- Spans the tail sampler did not keep, counted anyway.
--
-- With HELIOS_SAMPLING_ENABLED the collector keeps every failed, slow and rare
-- trace and a fraction of the rest. Before this migration the rollups were fed
-- only from what it kept, so a service whose successes were thinned to a tenth
-- read ten times its real error rate, and an availability SLO burned budget it
-- had not spent.
--
-- The spans the sampler drops are now written here instead of being thrown
-- away. The table stores nothing (Null engine); each view below is the twin of
-- a rollup view on helios.spans, with the same SELECT, so a dropped span lands
-- in the same per-minute rollups a kept one does. Raw rows — traces, the
-- waterfall, snapshots — remain the kept ones only, which is the point of
-- sampling. The trace index has no twin: a trace that was not kept cannot be
-- opened, so it must not be listed.
--
-- The hourly rollups need no twins: they are fed from the minute rollups.
-- TestEveryRollupFromSpansHasAnUnsampledTwin fails when a later migration
-- changes one of the span views without its twin.

CREATE TABLE IF NOT EXISTS helios.spans_unsampled AS helios.spans ENGINE = Null;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.service_ops_1m_mv_unsampled TO helios.service_ops_1m AS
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
FROM helios.spans_unsampled
GROUP BY ts, service_name, span_name, span_kind, deployment_env, service_version;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.slo_events_1m_mv_unsampled TO helios.slo_events_1m AS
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
FROM helios.spans_unsampled
GROUP BY ts, service_name, span_name, span_kind, deployment_env;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.entity_facets_service_mv_unsampled TO helios.entity_facets AS
SELECT
    toString(s.service_name)                                  AS name,
    s.deployment_env                                          AS deployment_env,
    'service'                                                 AS kind,
    ''                                                        AS technology,
    max(s.resource_attrs['telemetry.sdk.language'])           AS language,
    max(s.resource_attrs['process.runtime.name'])             AS runtime,
    max(s.resource_attrs['process.runtime.version'])          AS runtime_version,
    max(s.resource_attrs['telemetry.sdk.name'])               AS sdk,
    max(toDateTime(s.timestamp))                              AS last_seen
FROM helios.spans_unsampled AS s
WHERE s.span_kind IN ('server', 'consumer')
GROUP BY name, deployment_env;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.entity_facets_peer_mv_unsampled TO helios.entity_facets AS
SELECT
    if(s.peer_service != '', toString(s.peer_service),
    if(s.db_system != '', toString(s.db_system),
    if(s.messaging_system != '', toString(s.messaging_system),
       toString(s.rpc_service))))                             AS name,
    s.deployment_env                                          AS deployment_env,
    ''                                                        AS kind,
    max(if(s.db_system != '', toString(s.db_system),
        if(s.messaging_system != '', toString(s.messaging_system),
           toString(s.rpc_system))))                          AS technology,
    ''                                                        AS language,
    ''                                                        AS runtime,
    ''                                                        AS runtime_version,
    ''                                                        AS sdk,
    max(toDateTime(s.timestamp))                              AS last_seen
FROM helios.spans_unsampled AS s
WHERE s.span_kind IN ('client', 'producer')
GROUP BY name, deployment_env
HAVING name != '';

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.transactions_1m_mv_unsampled TO helios.transactions_1m AS
SELECT
    toStartOfMinute(timestamp)                               AS ts,
    toString(service_name)                                   AS service,
    arrayStringConcat(arrayMap(part -> multiIf(
        match(part, '^[0-9]+$'),                                                                             '{id}',
        match(part, '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'),        '{uuid}',
        match(part, '^[0-9a-fA-F]{16,}$'),                                                                   '{hash}',
        match(part, '^[^@/ ]+@[^@/ ]+[.][^@/ ]+$'),                                                          '{email}',
        part), splitByChar('/', toString(span_name))), '/')  AS name,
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
FROM helios.spans_unsampled
WHERE empty(parent_span_id) AND span_kind IN ('server', 'consumer') AND span_attrs['next.bubble'] != 'true'
GROUP BY ts, service, name, deployment_env;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.instances_1m_mv_unsampled TO helios.instances_1m AS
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
FROM helios.spans_unsampled
WHERE span_kind IN ('server', 'consumer') AND service_instance_id != ''
GROUP BY ts, service_name, instance_id, deployment_env, service_version;
