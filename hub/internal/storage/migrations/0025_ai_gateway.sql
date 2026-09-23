-- 0025_ai_gateway.sql  (module: AI)
-- The ai module's first schema: registered workloads and their gateway keys
-- (design/2026-09-22-ai-gateway.md). Same ReplacingMergeTree + FINAL +
-- tombstone idiom as project (0012) and auth_ingest_key (0013) — small,
-- mutable, admin-authored tables. Both carry Project: the enterprise seam.
CREATE TABLE IF NOT EXISTS {db}.ai_workload
(
    `Id`          String,
    `Project`     String,
    `Name`        String,
    `Kind`        LowCardinality(String),
    `Owner`       String,
    `Environment` String,
    `CreatedBy`   String,
    `Deleted`     UInt8 DEFAULT 0,
    `CreatedAt`   DateTime64(3) DEFAULT now64(3),
    `UpdatedAt`   DateTime64(3) DEFAULT now64(3)
)
ENGINE = ReplacingMergeTree(UpdatedAt)
ORDER BY (Project, Id);

-- A key's Project and WorkloadId are IMMUTABLE after insert: telemetry emitted
-- while the key was live must never move. State is pending -> active ->
-- revoked. A revoked row STAYS (no Deleted flag): the resolve read includes it
-- so spans the key emitted while live still find their owner. The raw secret
-- is never stored — Prefix is the first characters for identification, and
-- UpstreamId is the gateway's own id for the key (what its spans carry).
CREATE TABLE IF NOT EXISTS {db}.ai_gateway_key
(
    `Id`           String,
    `Project`      String,
    `WorkloadId`   String,
    `Name`         String,
    `UpstreamName` String,
    `UpstreamId`   String DEFAULT '',
    `Prefix`       String DEFAULT '',
    `State`        LowCardinality(String),
    `ExpiresAt`    Nullable(DateTime64(3)),
    `CreatedBy`    String,
    `CreatedAt`    DateTime64(3) DEFAULT now64(3),
    `UpdatedAt`    DateTime64(3) DEFAULT now64(3)
)
ENGINE = ReplacingMergeTree(UpdatedAt)
ORDER BY (Project, Id);
