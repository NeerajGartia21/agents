-- Runs once on first Postgres startup (provisioning, not an in-app migration).
-- POSTGRES_DB=conversations is created by the image; this file adds its schema
-- and then creates + populates the separate `logs` database.

-- ---- conversations database (already connected as POSTGRES_DB) ----
CREATE TABLE IF NOT EXISTS conversations (
    id         TEXT PRIMARY KEY,
    user_id    TEXT,
    title      TEXT,
    status     TEXT,
    created_at TEXT,
    updated_at TEXT
);

CREATE TABLE IF NOT EXISTS messages (
    id              TEXT PRIMARY KEY,
    conversation_id TEXT,
    role            TEXT,
    content         TEXT,
    created_at      TEXT
);

CREATE INDEX IF NOT EXISTS idx_msg_conv ON messages(conversation_id);
CREATE INDEX IF NOT EXISTS idx_conversations_user ON conversations(user_id, updated_at);

-- ---- logs database ----
CREATE DATABASE logs OWNER app;
\connect logs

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
