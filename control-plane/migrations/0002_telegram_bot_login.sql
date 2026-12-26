-- Telegram bot deep-link login requests. Only SHA-256 hashes of the login
-- token (embedded in the t.me deep link) and poll token (browser secret) are
-- stored; raw tokens never reach the database.
CREATE TABLE IF NOT EXISTS telegram_bot_login_requests (
    id TEXT PRIMARY KEY,
    token_hash TEXT NOT NULL UNIQUE,
    poll_token_hash TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'approved', 'consumed', 'cancelled')),
    user_id TEXT REFERENCES users(id),
    telegram_user_id TEXT,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    approved_at TEXT,
    consumed_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_tg_login_status ON telegram_bot_login_requests(status, expires_at);
