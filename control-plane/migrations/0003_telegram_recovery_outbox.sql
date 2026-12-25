-- Очередь OTP восстановления пароля для доставки через Telegram-бота.
-- Plaintext-код не хранится: code_ciphertext — AES-256-GCM конверт с
-- AAD telegram_recovery:<id>; после доставки шифротекст очищается.
CREATE TABLE IF NOT EXISTS telegram_recovery_outbox (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id),
    telegram_user_id TEXT NOT NULL,
    code_ciphertext BLOB NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'claimed', 'sent', 'failed')),
    attempts INTEGER NOT NULL DEFAULT 0,
    claimed_at TEXT,
    lease_until TEXT,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    sent_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_tg_recovery_status
    ON telegram_recovery_outbox(status, created_at);
