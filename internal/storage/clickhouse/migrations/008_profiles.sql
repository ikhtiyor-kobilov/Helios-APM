-- The profiling pillar.
--
-- One row per (sample, sample type), holding the whole stack as an array. The
-- obvious alternative — a node table with parent pointers — is smaller and
-- cannot be aggregated: merging two profiles then needs application code,
-- while merging two sets of rows is a GROUP BY. Every profiling question here
-- (one instance, a whole service, two windows compared) is that GROUP BY with
-- a different WHERE.
--
-- The array is affordable because of LowCardinality: a frame string repeats in
-- nearly every sample of every profile of a service, so the dictionary is
-- written once per part and the column becomes a list of small integers.
CREATE TABLE IF NOT EXISTS helios.profiles
(
    timestamp           DateTime64(9, 'UTC') CODEC(Delta(8), ZSTD(1)),

    service_name        LowCardinality(String),
    service_version     LowCardinality(String),
    deployment_env      LowCardinality(String),

    -- What was collected. Supplied by the ingest endpoint rather than read out
    -- of the payload: pprof records a period type, not the profiler's intent,
    -- and "cpu" versus "allocs" is the caller's fact.
    profile_type        LowCardinality(String),
    -- pprof's own measurement names. One heap profile carries alloc_objects,
    -- alloc_space, inuse_objects and inuse_space; summing across them is
    -- meaningless, so the sample type is part of the sort key and not a tag.
    sample_type         LowCardinality(String),
    sample_unit         LowCardinality(String),

    -- Root first, leaf last: the order a flamegraph is drawn in, so a prefix
    -- of the array is a subtree and startsWith() is a subtree filter.
    stack               Array(LowCardinality(String)) CODEC(ZSTD(1)),
    value               Int64 CODEC(T64, ZSTD(1)),

    -- pprof labels (goroutine id, mutex profile fraction, anything an
    -- application attaches). Kept as a Map for the same reason span
    -- attributes are: they have no stable schema.
    labels              Map(LowCardinality(String), String) CODEC(ZSTD(1)),

    -- The leaf is what a "top functions" table ranks by, and computing it at
    -- query time means reading the whole array of every row in the window.
    leaf                LowCardinality(String) MATERIALIZED if(empty(stack), '', stack[-1]),

    INDEX idx_leaf      leaf  TYPE bloom_filter(0.01) GRANULARITY 4,
    INDEX idx_stack     stack TYPE bloom_filter(0.01) GRANULARITY 4
)
ENGINE = MergeTree
PARTITION BY toDate(timestamp)
-- Sorted for the only access pattern that exists: one service, one profile
-- type, one measurement, a time range.
ORDER BY (service_name, profile_type, sample_type, timestamp)
TTL toDateTime(timestamp) + INTERVAL 7 DAY DELETE
SETTINGS index_granularity = 8192, ttl_only_drop_parts = 1;
