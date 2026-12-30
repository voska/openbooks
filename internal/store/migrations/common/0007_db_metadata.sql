-- Migration 0007: Database metadata (encryption key fingerprint) and
-- short-lived CLI device/browser login sessions (`books login`).

CREATE TABLE IF NOT EXISTS db_metadata (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS cli_login_sessions (
    id               TEXT PRIMARY KEY,
    user_code        TEXT NOT NULL UNIQUE,
    poll_secret_hash TEXT NOT NULL,
    status           TEXT NOT NULL DEFAULT 'pending', -- pending | approved | consumed | expired
    token_plaintext  TEXT NULL,
    actor_id         TEXT NULL,
    label            TEXT NOT NULL DEFAULT 'cli-login',
    expires_at       TEXT NOT NULL,
    created_at       TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_cli_login_sessions_expires ON cli_login_sessions(expires_at);
