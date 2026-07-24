-- Logs database schema (owned by the ingestion service).
-- Apply locally with:  sqlite3 logs.db < deploy/schema/logs.sql
CREATE TABLE IF NOT EXISTS inference_logs (
    event_id          TEXT PRIMARY KEY,
    conversation_id   TEXT,
    provider          TEXT,
    model             TEXT,
    status            TEXT,
    error             TEXT,
    latency_ms        REAL,
    prompt_tokens     INTEGER,
    completion_tokens INTEGER,
    total_tokens      INTEGER,
    request_ts        TEXT,
    response_ts       TEXT,
    input_preview     TEXT,
    output_preview    TEXT,
    created_at        TEXT
);

CREATE INDEX IF NOT EXISTS idx_log_conv ON inference_logs(conversation_id);
CREATE INDEX IF NOT EXISTS idx_log_created ON inference_logs(created_at);
