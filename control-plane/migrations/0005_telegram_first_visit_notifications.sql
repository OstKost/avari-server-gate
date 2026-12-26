-- Первые входы пользователя в веб-кабинет и Telegram Mini App.
-- Время фиксируется один раз (атомарным UPDATE ... WHERE <col> IS NULL),
-- чтобы уведомление администратору отправлялось ровно один раз на поверхность.
ALTER TABLE users ADD COLUMN cabinet_first_seen_at TEXT;
ALTER TABLE users ADD COLUMN tma_first_seen_at TEXT;

-- Расширяем список kind для уведомлений о первом входе. SQLite не умеет
-- менять CHECK-ограничение, поэтому таблица пересобирается с сохранением данных.
CREATE TABLE telegram_admin_notifications_new (
    id TEXT PRIMARY KEY,
    recipient_tg_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN (
        'registration_new',
        'password_reset_request',
        'password_reset_otp',
        'recovery_otp_sent',
        'cabinet_first_visit',
        'tma_first_visit'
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
