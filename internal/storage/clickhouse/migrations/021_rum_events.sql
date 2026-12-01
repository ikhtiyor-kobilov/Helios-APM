-- Real user monitoring: what happened to people in their browser or on their
-- phone (internal/rum). One row per event — a page or screen shown, a Web
-- Vital measured, a script error, a crash, an ANR, a slow frame, a session's
-- start and end.
--
-- The spans a browser or phone sends (fetch, XHR, app start, screens) are not
-- here: they go to helios.spans like every other span, which is what joins a
-- user's click to the server span it caused. This table holds what is not a
-- span.
--
-- Kept 30 days, past the spans' seven: "were users worse off this month than
-- last" is asked of RUM far more than of traces, and an event row is small.
-- value is Nullable because a page that was closed before it loaded has no
-- load time, and zero would be a lie the percentiles would average in.
CREATE TABLE IF NOT EXISTS helios.rum_events
(
    timestamp       DateTime64(3, 'UTC')     CODEC(Delta(8), ZSTD(1)),
    app             LowCardinality(String),
    platform        LowCardinality(String),
    deployment_env  LowCardinality(String),
    app_version     LowCardinality(String),
    session_id      String                   CODEC(ZSTD(1)),
    view_id         String                   CODEC(ZSTD(1)),
    event           LowCardinality(String),

    page_route      LowCardinality(String),
    page_url        String                   CODEC(ZSTD(1)),

    metric          LowCardinality(String),
    value           Nullable(Float64),
    rating          LowCardinality(String),

    error_type      LowCardinality(String),
    message         String                   CODEC(ZSTD(3)),
    stack           String                   CODEC(ZSTD(3)),
    source          String                   CODEC(ZSTD(1)),
    fingerprint     UInt64,

    trace_id        FixedString(16)          CODEC(ZSTD(1)),
    span_id         FixedString(8)           CODEC(ZSTD(1)),

    browser         LowCardinality(String),
    browser_version LowCardinality(String),
    os              LowCardinality(String),
    os_version      LowCardinality(String),
    device_type     LowCardinality(String),
    device_model    LowCardinality(String),

    attrs           Map(LowCardinality(String), String) CODEC(ZSTD(1)),

    INDEX idx_session     session_id  TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_fingerprint fingerprint TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_trace_id    trace_id    TYPE bloom_filter(0.01) GRANULARITY 1
)
ENGINE = MergeTree
PARTITION BY toDate(timestamp)
-- Every Experience page is one app, one kind of event, a window of time.
ORDER BY (app, event, timestamp)
TTL toDateTime(timestamp) + INTERVAL 30 DAY DELETE
SETTINGS index_granularity = 8192, ttl_only_drop_parts = 1, non_replicated_deduplication_window = 1000;
