-- Trace lookup table. Without it, "fetch trace X" scans every partition in the
-- retention window because trace_id is not in the spans sort key.
--
-- Rows are pre-aggregated per trace. Queries must still GROUP BY trace_id:
-- AggregatingMergeTree merges lazily, and a trace crossing midnight lands in
-- two partitions.
CREATE TABLE IF NOT EXISTS helios.trace_index
(
    trace_id        FixedString(16),
    start_ts        SimpleAggregateFunction(min, DateTime64(9, 'UTC')),
    end_ts          SimpleAggregateFunction(max, DateTime64(9, 'UTC')),
    -- Root fields use max over a value that is '' for non-root spans, so the
    -- real name always wins the merge.
    root_service    SimpleAggregateFunction(max, String),
    root_operation  SimpleAggregateFunction(max, String),
    duration_ns     SimpleAggregateFunction(max, UInt64),
    span_count      SimpleAggregateFunction(sum, UInt64),
    error_count     SimpleAggregateFunction(sum, UInt64),
    services        SimpleAggregateFunction(groupUniqArrayArray, Array(String)),
    deployment_env  SimpleAggregateFunction(max, String)
)
ENGINE = AggregatingMergeTree
PARTITION BY toDate(start_ts)
ORDER BY (trace_id)
TTL toDateTime(start_ts) + INTERVAL 7 DAY DELETE
SETTINGS index_granularity = 8192, ttl_only_drop_parts = 1;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.trace_index_mv TO helios.trace_index AS
-- Source columns are qualified with the table alias throughout. An unqualified
-- `duration_ns` inside `... AS duration_ns` resolves to the alias itself, and
-- ClickHouse rejects it as an aggregate nested in an aggregate.
--
-- empty() on a FixedString is true when every byte is zero, which is exactly
-- how OTLP encodes "no parent" — that is the root span.
SELECT
    s.trace_id                                                     AS trace_id,
    min(s.timestamp)                                               AS start_ts,
    max(s.timestamp + toIntervalNanosecond(s.duration_ns))          AS end_ts,
    max(if(empty(s.parent_span_id), toString(s.service_name), ''))  AS root_service,
    max(if(empty(s.parent_span_id), toString(s.span_name), ''))     AS root_operation,
    max(if(empty(s.parent_span_id), s.duration_ns, 0))              AS duration_ns,
    count()                                                        AS span_count,
    countIf(s.status_code = 'error')                               AS error_count,
    groupUniqArray(toString(s.service_name))                       AS services,
    max(toString(s.deployment_env))                                AS deployment_env
FROM helios.spans AS s
GROUP BY s.trace_id;
