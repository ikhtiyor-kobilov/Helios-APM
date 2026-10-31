-- A span the profiler made is code, not an operation.
--
-- Java's inferred spans (opentelemetry-inferred-spans) turn a profile into
-- ordinary spans named `Class#method`, marked span_attrs['is_inferred'] =
-- 'true'. They belong in a trace's call graph, and nowhere else: fed into
-- service_ops_1m, every method of every sampled request would become an
-- operation — the operations list, an alert rule's operation picker and the
-- rollup's cardinality all grown by the size of the codebase.
--
-- The other rollups read only server/consumer or client/producer spans and an
-- inferred span is internal, so this one, and its unsampled twin, are the only
-- views that change.
--
-- DROP and CREATE rather than ALTER ... MODIFY QUERY, as in 009, 012 and 014:
-- the view writes TO a table, so the rows already rolled up are untouched,
-- and a span inserted in the instant between the two statements is missing
-- from one minute's rollup — accepted. No inferred span had reached
-- production before this migration, so there is nothing to clean up.

DROP VIEW IF EXISTS helios.service_ops_1m_mv;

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
WHERE span_attrs['is_inferred'] != 'true'
GROUP BY ts, service_name, span_name, span_kind, deployment_env, service_version;

DROP VIEW IF EXISTS helios.service_ops_1m_mv_unsampled;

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
WHERE span_attrs['is_inferred'] != 'true'
GROUP BY ts, service_name, span_name, span_kind, deployment_env, service_version;
