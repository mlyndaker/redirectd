-- Telemetry schema for redirectd. The server creates this table itself when
-- clickhouse.auto_migrate is enabled; keep the two in sync (see
-- telemetry.SchemaDDL).
CREATE DATABASE IF NOT EXISTS redirects;

CREATE TABLE IF NOT EXISTS redirects.redirect_events
(
    ts              DateTime64(3, 'UTC') CODEC(Delta, ZSTD(1)),
    method          LowCardinality(String),
    host            LowCardinality(String),
    path            String CODEC(ZSTD(1)),
    query           String CODEC(ZSTD(1)),
    user_agent      String CODEC(ZSTD(1)),
    referer         String CODEC(ZSTD(1)),
    client_ip       IPv6,
    country         LowCardinality(String),
    region          LowCardinality(String),
    city            String CODEC(ZSTD(1)),
    asn             UInt32 CODEC(T64, ZSTD(1)),
    rules_evaluated UInt16 CODEC(T64, ZSTD(1)),
    matched_rule    LowCardinality(String),
    matched_index   Int32 CODEC(T64, ZSTD(1)),
    status          UInt16 CODEC(T64, ZSTD(1)),
    location        String CODEC(ZSTD(1)),
    duration_ns     UInt32 CODEC(T64, ZSTD(1))
)
ENGINE = MergeTree
PARTITION BY toYYYYMMDD(ts)
ORDER BY (host, matched_rule, ts)
TTL toDateTime(ts) + INTERVAL 90 DAY
SETTINGS index_granularity = 8192;

-- Per-minute rollup used by dashboards: rule hit rate, evaluation depth and
-- latency quantiles without scanning the raw table.
CREATE TABLE IF NOT EXISTS redirects.redirect_events_1m
(
    minute          DateTime('UTC'),
    host            LowCardinality(String),
    country         LowCardinality(String),
    matched_rule    LowCardinality(String),
    status          UInt16,
    hits            AggregateFunction(count, UInt64),
    rules_evaluated AggregateFunction(avg, UInt16),
    duration_ns     AggregateFunction(quantiles(0.5, 0.9, 0.99), UInt32)
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(minute)
ORDER BY (host, matched_rule, country, status, minute);

CREATE MATERIALIZED VIEW IF NOT EXISTS redirects.redirect_events_1m_mv
TO redirects.redirect_events_1m AS
SELECT
    toStartOfMinute(ts) AS minute,
    host,
    country,
    matched_rule,
    status,
    countState() AS hits,
    avgState(rules_evaluated) AS rules_evaluated,
    quantilesState(0.5, 0.9, 0.99)(duration_ns) AS duration_ns
FROM redirects.redirect_events
GROUP BY minute, host, country, matched_rule, status;
