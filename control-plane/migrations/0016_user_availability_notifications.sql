-- Пользовательские уведомления о доступности серверов и статистика отзывов.
-- Событие объединяет падение и восстановление узла. Отзывы видны только как
-- агрегат; сами голоса привязаны к пользователю для защиты от накрутки и
-- повторных нажатий. Настройка отключения уведомлений хранится отдельно,
-- отсутствие строки означает «включено».

CREATE TABLE IF NOT EXISTS availability_events (
    id TEXT PRIMARY KEY,
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    node_slug TEXT NOT NULL DEFAULT '',
    display_name TEXT NOT NULL DEFAULT '',
    country TEXT NOT NULL DEFAULT '',
    block_type TEXT NOT NULL DEFAULT 'unknown',
    status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'recovered')),
    started_at TEXT NOT NULL,
    recovered_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_availability_events_node
    ON availability_events(node_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_availability_events_open
    ON availability_events(status, node_id);

CREATE TABLE IF NOT EXISTS telegram_user_notifications (
    id TEXT PRIMARY KEY,
    event_id TEXT NOT NULL REFERENCES availability_events(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    recipient_tg_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('node_unavailable', 'node_recovered')),
    affected_profiles INTEGER NOT NULL DEFAULT 0,
    payload_json TEXT NOT NULL DEFAULT '{}',
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'claimed', 'sent', 'failed')),
    attempts INTEGER NOT NULL DEFAULT 0,
    claimed_at TEXT,
    lease_until TEXT,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    sent_at TEXT,
    UNIQUE(event_id, kind, user_id)
);
CREATE INDEX IF NOT EXISTS idx_tg_user_notif_status
    ON telegram_user_notifications(status, created_at);
CREATE INDEX IF NOT EXISTS idx_tg_user_notif_event
    ON telegram_user_notifications(event_id, kind);

CREATE TABLE IF NOT EXISTS availability_feedback (
    event_id TEXT NOT NULL REFERENCES availability_events(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('node_unavailable', 'node_recovered')),
    vote TEXT NOT NULL CHECK (vote IN ('works', 'not_works')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (event_id, user_id, kind)
);
CREATE INDEX IF NOT EXISTS idx_availability_feedback_event
    ON availability_feedback(event_id, kind, vote);

CREATE TABLE IF NOT EXISTS user_notification_settings (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    availability_enabled INTEGER NOT NULL DEFAULT 1,
    updated_at TEXT NOT NULL
);
