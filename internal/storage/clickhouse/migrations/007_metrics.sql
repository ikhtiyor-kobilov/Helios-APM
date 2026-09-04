-- The metric pillar.
--
-- One table for all three point kinds. Gauges and sums fill `value`; histograms
-- fill hist_count/hist_sum/bucket_counts/explicit_bounds and leave `value` at
-- zero. Three tables would mean three query paths, three retention policies and
-- three places to get the time bucketing wrong, for what is always asked as one
-- question: show me this metric over this window.
--
-- Temporality is stored rather than normalised away. A cumulative counter must
-- be differenced before it can be rated, and a query that guesses wrong reports
-- a process restart as a spike of the counter's whole lifetime value.
CREATE TABLE IF NOT EXISTS helios.metrics
(
    timestamp           DateTime64(9, 'UTC') CODEC(Delta(8), ZSTD(1)),
    -- When the cumulative series began. A change in it means the process
    -- restarted and the counter went back to zero, which is the one signal that
    -- keeps a rate from reading a restart as a giant negative jump.
    start_timestamp     DateTime64(9, 'UTC') CODEC(Delta(8), ZSTD(1)),

    metric_name         LowCardinality(String),
    description         String CODEC(ZSTD(1)),
    unit                LowCardinality(String),
    kind                Enum8('unspecified' = 0, 'gauge' = 1, 'sum' = 2, 'histogram' = 3),
    temporality         Enum8('unspecified' = 0, 'delta' = 1, 'cumulative' = 2),
    monotonic           UInt8,

    service_name        LowCardinality(String),
    service_instance_id LowCardinality(String),
    deployment_env      LowCardinality(String),
    scope_name          LowCardinality(String),

    attrs               Map(LowCardinality(String), String) CODEC(ZSTD(1)),
    resource_attrs      Map(LowCardinality(String), String) CODEC(ZSTD(1)),

    -- Gorilla is the codec metric values were designed for: consecutive samples
    -- of one series differ in a handful of mantissa bits.
    value               Float64 CODEC(Gorilla, ZSTD(1)),

    -- Histogram. Named hist_* because `count` and `sum` are function names, and
    -- a column that shadows an aggregate makes every query that touches it read
    -- like a bug.
    hist_count          UInt64  CODEC(T64, ZSTD(1)),
    hist_sum            Float64 CODEC(Gorilla, ZSTD(1)),
    bucket_counts       Array(UInt64)  CODEC(ZSTD(1)),
    explicit_bounds     Array(Float64) CODEC(ZSTD(1)),

    -- The series identity: name plus the attributes that distinguish one line
    -- of a chart from another. MATERIALIZED so nothing upstream can compute it
    -- a second, different way.
    series_hash         UInt64 MATERIALIZED cityHash64(metric_name, service_name, attrs) CODEC(T64, ZSTD(1)),

    INDEX idx_series    series_hash    TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_attr_keys mapKeys(attrs) TYPE bloom_filter(0.01) GRANULARITY 1
)
ENGINE = MergeTree
PARTITION BY toDate(timestamp)
-- A metric query names the metric first and the service second; the reverse of
-- the span key, because "cpu across every host" is a normal question and "every
-- metric of one service" is not.
ORDER BY (metric_name, service_name, timestamp)
-- Longer than spans on purpose. A metric point is already an aggregate, so a
-- month of them costs a fraction of a week of spans and answers the "was it
-- always like this" question a trace never can.
TTL toDateTime(timestamp) + INTERVAL 30 DAY DELETE
SETTINGS index_granularity = 8192, ttl_only_drop_parts = 1;

-- The series catalogue, for the metric picker.
--
-- Without it, offering a list of metric names means a DISTINCT over a month of
-- points every time the console opens a chart. ReplacingMergeTree keyed by the
-- series hash collapses every repeat of a series to one row and keeps the
-- newest last_seen, so the picker can hide series nothing has reported for a
-- week.
CREATE TABLE IF NOT EXISTS helios.metric_series
(
    metric_name    LowCardinality(String),
    series_hash    UInt64,
    service_name   LowCardinality(String),
    deployment_env LowCardinality(String),
    unit           LowCardinality(String),
    kind           Enum8('unspecified' = 0, 'gauge' = 1, 'sum' = 2, 'histogram' = 3),
    description    String CODEC(ZSTD(1)),
    attrs          Map(LowCardinality(String), String) CODEC(ZSTD(1)),
    last_seen      DateTime
)
ENGINE = ReplacingMergeTree(last_seen)
PARTITION BY tuple()
ORDER BY (metric_name, series_hash)
TTL last_seen + INTERVAL 30 DAY DELETE
SETTINGS index_granularity = 8192;

CREATE MATERIALIZED VIEW IF NOT EXISTS helios.metric_series_mv
TO helios.metric_series
AS SELECT
    metric_name,
    cityHash64(metric_name, service_name, attrs) AS series_hash,
    service_name,
    deployment_env,
    unit,
    kind,
    description,
    attrs,
    max(toDateTime(timestamp)) AS last_seen
FROM helios.metrics
GROUP BY metric_name, series_hash, service_name, deployment_env, unit, kind, description, attrs;
