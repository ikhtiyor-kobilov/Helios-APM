-- The fact table. Everything else in HELIOS is derived from it.
--
-- Semantic-convention attributes are hoisted out of the attribute maps into
-- typed columns: a filter on http_status_code hits a real column with a real
-- codec, while the same value inside a Map costs a lookup per row. Anything
-- without a stable meaning stays in the maps.
CREATE TABLE IF NOT EXISTS helios.spans
(
    timestamp           DateTime64(9, 'UTC') CODEC(Delta(8), ZSTD(1)),
    trace_id            FixedString(16)      CODEC(ZSTD(1)),
    span_id             FixedString(8)       CODEC(ZSTD(1)),
    parent_span_id      FixedString(8)       CODEC(ZSTD(1)),
    trace_flags         UInt8                CODEC(ZSTD(1)),

    service_name        LowCardinality(String),
    service_version     LowCardinality(String),
    service_instance_id LowCardinality(String),
    deployment_env      LowCardinality(String),

    scope_name          LowCardinality(String),
    scope_version       LowCardinality(String),

    span_name           LowCardinality(String),
    span_kind           Enum8('unspecified' = 0, 'internal' = 1, 'server' = 2,
                              'client' = 3, 'producer' = 4, 'consumer' = 5),
    duration_ns         UInt64 CODEC(T64, ZSTD(1)),
    status_code         Enum8('unset' = 0, 'ok' = 1, 'error' = 2),
    status_message      String CODEC(ZSTD(1)),

    -- hoisted semantic conventions
    http_method         LowCardinality(String),
    http_route          LowCardinality(String),
    http_url            String CODEC(ZSTD(1)),
    http_status_code    UInt16 CODEC(T64, ZSTD(1)),
    rpc_system          LowCardinality(String),
    rpc_service         LowCardinality(String),
    rpc_method          LowCardinality(String),
    db_system           LowCardinality(String),
    db_name             LowCardinality(String),
    db_operation        LowCardinality(String),
    db_statement        String CODEC(ZSTD(3)),
    messaging_system    LowCardinality(String),
    messaging_operation LowCardinality(String),
    peer_service        LowCardinality(String),
    net_peer_name       LowCardinality(String),

    -- everything else
    span_attrs          Map(LowCardinality(String), String) CODEC(ZSTD(1)),
    resource_attrs      Map(LowCardinality(String), String) CODEC(ZSTD(1)),

    -- span events, stored columnar so a trace fetch reads them in one pass
    event_ts            Array(DateTime64(9, 'UTC')) CODEC(ZSTD(1)),
    event_name          Array(LowCardinality(String)) CODEC(ZSTD(1)),
    event_attrs         Array(Map(LowCardinality(String), String)) CODEC(ZSTD(1)),

    link_trace_id       Array(FixedString(16)) CODEC(ZSTD(1)),
    link_span_id        Array(FixedString(8)) CODEC(ZSTD(1)),

    INDEX idx_trace_id    trace_id             TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_span_id     span_id              TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_duration    duration_ns          TYPE minmax             GRANULARITY 1,
    INDEX idx_http_status http_status_code     TYPE set(64)            GRANULARITY 4,
    INDEX idx_attr_keys   mapKeys(span_attrs)  TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_attr_vals   mapValues(span_attrs) TYPE bloom_filter(0.01) GRANULARITY 4
)
ENGINE = MergeTree
PARTITION BY toDate(timestamp)
-- Sorted for the dashboard access pattern (one service, one operation, a time
-- range). Trace lookup deliberately does NOT use this key; see trace_index.
ORDER BY (service_name, span_name, timestamp)
TTL toDateTime(timestamp) + INTERVAL 7 DAY DELETE
SETTINGS index_granularity = 8192, ttl_only_drop_parts = 1;
