-- Исходящие уведомления администраторам через avari-bot.
-- Коды (если есть) хранятся только зашифрованными; plaintext очищается после
-- доставки. Получатель — Telegram ID из telegram_bot.allowed_user_ids.
CREATE TABLE IF NOT EXISTS telegram_admin_notifications (
    id TEXT PRIMARY KEY,
    recipient_tg_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN (
        'registration_new',
        'password_reset_request',
        'password_reset_otp',
        'recovery_otp_sent'
    )),
    user_id TEXT,
    registration_id TEXT,
    recovery_request_id TEXT,
    login TEXT NOT NULL DEFAULT '',
    payload_json TEXT NOT NULL DEFAULT '{}',
    code_ciphertext BLOB,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'claimed', 'sent', 'failed')),
    attempts INTEGER NOT NULL DEFAULT 0,
    claimed_at TEXT,
    lease_until TEXT,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    sent_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_tg_admin_notif_status
    ON telegram_admin_notifications(status, created_at);
