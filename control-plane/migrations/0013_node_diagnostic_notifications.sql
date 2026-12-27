-- Уведомления администраторам о недоступности/восстановлении узлов и
-- состояние антиспама (переходы + cooldown), чтобы не слать частые сообщения.
-- SQLite не умеет менять CHECK-ограничение kind, поэтому таблица
-- telegram_admin_notifications пересобирается с прежними и новыми kind.

CREATE TABLE telegram_admin_notifications_new (
    id TEXT PRIMARY KEY,
    recipient_tg_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN (
        'registration_new',
        'password_reset_request',
        'password_reset_otp',
        'recovery_otp_sent',
        'cabinet_first_visit',
        'tma_first_visit',
        'node_unavailable',
        'node_recovered'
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
INSERT INTO telegram_admin_notifications_new (
    id, recipient_tg_id, kind, user_id, registration_id, recovery_request_id,
    login, payload_json, code_ciphertext, status, attempts, claimed_at,
    lease_until, created_at, expires_at, sent_at
)
SELECT
    id, recipient_tg_id, kind, user_id, registration_id, recovery_request_id,
    login, payload_json, code_ciphertext, status, attempts, claimed_at,
    lease_until, created_at, expires_at, sent_at
FROM telegram_admin_notifications;
DROP TABLE telegram_admin_notifications;
ALTER TABLE telegram_admin_notifications_new RENAME TO telegram_admin_notifications;
CREATE INDEX IF NOT EXISTS idx_tg_admin_notif_status
    ON telegram_admin_notifications(status, created_at);

CREATE TABLE IF NOT EXISTS node_diagnostic_notify_state (
    node_id TEXT PRIMARY KEY REFERENCES nodes(id) ON DELETE CASCADE,
    state TEXT NOT NULL DEFAULT 'unknown' CHECK (state IN ('up', 'down', 'unknown')),
    block_type TEXT NOT NULL DEFAULT 'unknown',
    notified_down INTEGER NOT NULL DEFAULT 0,
    last_notified_at TEXT,
    updated_at TEXT NOT NULL
);
