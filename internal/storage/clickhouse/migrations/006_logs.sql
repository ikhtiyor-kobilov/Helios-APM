-- The log pillar.
--
-- Logs are stored beside spans rather than in a separate system because the
-- question that makes them worth keeping is "what did this process say while
-- this request was slow", and that join is only cheap when both sides live in
-- one engine. trace_id and span_id are therefore first-class columns, not
-- attributes: correlation must hit an index, not a Map lookup.
--
-- The severity number is stored as OTLP sent it (0-24) instead of a band name.
-- A band is derivable from a number and a number is not derivable from a band,
-- and "warn and above" is a range scan on a UInt8 either way.
CREATE TABLE IF NOT EXISTS helios.logs
(
    timestamp           DateTime64(9, 'UTC') CODEC(Delta(8), ZSTD(1)),
    -- When the collector saw the line. An application clock minutes out of step
    -- is common, and this is the only way to tell a late arrival from a
    -- mis-stamped one.
    observed_timestamp  DateTime64(9, 'UTC') CODEC(Delta(8), ZSTD(1)),

    trace_id            FixedString(16)      CODEC(ZSTD(1)),
    span_id             FixedString(8)       CODEC(ZSTD(1)),
    trace_flags         UInt8                CODEC(ZSTD(1)),

    severity_number     UInt8                CODEC(T64, ZSTD(1)),
    severity_text       LowCardinality(String),

    service_name        LowCardinality(String),
    service_version     LowCardinality(String),
    service_instance_id LowCardinality(String),
    deployment_env      LowCardinality(String),

    scope_name          LowCardinality(String),
    scope_version       LowCardinality(String),

    -- ZSTD(3) rather than (1): bodies are the bulk of the table and they
    -- compress far better than the rest of it, so the extra CPU is repaid in
    -- disk and in every read that follows.
    body                String CODEC(ZSTD(3)),
    -- The template computed at ingest by internal/logs. Deriving it at query
    -- time would mean reading every body of every window, which is the exact
    -- cost the pattern view exists to avoid.
    pattern_template    String CODEC(ZSTD(3)),
    -- MATERIALIZED so the hash cannot disagree with the template it came from.
    -- The pattern rollup recomputes the same expression rather than reading
    -- this column, because a materialized view sees the inserted block and not
    -- necessarily the columns the table derives from it.
    pattern_hash        UInt64 MATERIALIZED cityHash64(pattern_template) CODEC(T64, ZSTD(1)),

    log_attrs           Map(LowCardinality(String), String) CODEC(ZSTD(1)),
    resource_attrs      Map(LowCardinality(String), String) CODEC(ZSTD(1)),

    INDEX idx_trace_id  trace_id            TYPE bloom_filter(0.01)      GRANULARITY 1,
    INDEX idx_severity  severity_number     TYPE set(32)                 GRANULARITY 4,
    -- Full-text search is a token bloom filter, not a scan. It answers "does
    -- this granule possibly contain this word" and lets ClickHouse skip the
    -- rest; the LIKE that follows is exact, so a false positive costs time and
    -- never correctness.
    INDEX idx_body      body                TYPE tokenbf_v1(30720, 3, 0) GRANULARITY 4,
    INDEX idx_attr_keys mapKeys(log_attrs)  TYPE bloom_filter(0.01)      GRANULARITY 1
)
ENGINE = MergeTree
PARTITION BY toDate(timestamp)
-- Log search is always scoped to a service and a window; the trace lookup goes
-- through idx_trace_id instead, exactly as spans do.
ORDER BY (service_name, timestamp)
TTL toDateTime(timestamp) + INTERVAL 7 DAY DELETE
SETTINGS index_granularity = 8192, ttl_only_drop_parts = 1;

-- Pattern counts per minute.
--
-- The pattern view answers "which twenty shapes do these million lines take",
-- and answering it from the raw table would read every body in the window. This
-- rollup keeps one row per pattern per minute, so the same question costs a
-- range scan over a few thousand rows and survives the raw table's seven-day
-- TTL by three weeks.
CREATE TABLE IF NOT EXISTS helios.log_patterns_1m
(
    ts             DateTime CODEC(DoubleDelta, ZSTD(1)),
    service_name   LowCardinality(String),
    deployment_env LowCardinality(String),
    pattern_hash   UInt64 CODEC(T64, ZSTD(1)),

    -- any() and not min(): the template is a function of the hash, so every row
    -- in a group carries the same value and picking one is free.
    template       SimpleAggregateFunction(any, String) CODEC(ZSTD(3)),
    -- One real line per pattern, so the list can show what the shape looks like
    -- filled in without going back to the raw table.
    sample_body    SimpleAggregateFunction(any, String) CODEC(ZSTD(3)),

    lines          SimpleAggregateFunction(sum, UInt64),
    errors         SimpleAggregateFunction(sum, UInt64),
    max_severity   SimpleAggregateFunction(max, UInt8)
)
ENGINE = AggregatingMergeTree
PARTITION BY toDate(ts)
ORDER BY (service_name, deployment_env, pattern_hash, ts)
TTL ts + INTERVAL 30 DAY DELETE
SETTINGS index_granularity = 8192, ttl_only_drop_parts = 1;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.log_patterns_1m_mv
TO helios.log_patterns_1m
AS SELECT
    toStartOfMinute(timestamp)          AS ts,
    service_name,
    deployment_env,
    cityHash64(pattern_template)        AS pattern_hash,
    any(pattern_template)               AS template,
    any(body)                           AS sample_body,
    count()                             AS lines,
    -- 17 is OTLP SEVERITY_NUMBER_ERROR; the constant is duplicated in Go as
    -- model.SeverityError and the two must stay in step.
    countIf(severity_number >= 17)      AS errors,
    max(severity_number)                AS max_severity
FROM helios.logs
GROUP BY ts, service_name, deployment_env, pattern_hash;
