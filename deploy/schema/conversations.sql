-- Conversations database schema (owned by the chatbot service).
-- Apply locally with:  sqlite3 conversations.db < deploy/schema/conversations.sql
CREATE TABLE IF NOT EXISTS conversations (
    id         TEXT PRIMARY KEY,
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
