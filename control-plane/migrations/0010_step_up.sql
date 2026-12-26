-- Step-up подтверждение через Telegram-бота: кнопка/код с 10-минутным
-- окном «GodMode», fallback на пароль/passkey. Коды не хранятся в открытом
-- виде: только keyed-hash в step_up_challenges и AES-GCM конверт в outbox
-- для доставки через avari-bot.
CREATE TABLE IF NOT EXISTS step_up_challenges (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    telegram_user_id TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    code_hash TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'confirmed', 'consumed', 'failed', 'expired', 'cancelled')),
    attempts INTEGER NOT NULL DEFAULT 0,
    failure_reason TEXT NOT NULL DEFAULT '',
    message_chat_id TEXT NOT NULL DEFAULT '',
    message_id TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    confirmed_at TEXT,
    consumed_at TEXT,
    failed_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_stepup_user_session
    ON step_up_challenges(user_id, session_id, created_at);
CREATE INDEX IF NOT EXISTS idx_stepup_expiry
    ON step_up_challenges(status, expires_at);

-- Зашифрованный OTP для доставки avari-bot в режиме telegram_bot.delivery=poll.
CREATE TABLE IF NOT EXISTS telegram_step_up_outbox (
    id TEXT PRIMARY KEY,
    challenge_id TEXT NOT NULL UNIQUE REFERENCES step_up_challenges(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL,
    telegram_user_id TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    code_ciphertext BLOB NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'claimed', 'sent', 'failed')),
    attempts INTEGER NOT NULL DEFAULT 0,
    claimed_at TEXT,
    lease_until TEXT,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    sent_at TEXT,
    message_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_tg_stepup_outbox_status
    ON telegram_step_up_outbox(status, created_at);

-- Команды боту на удаление/замену сообщения с шагом подтверждения:
-- success удаляет сообщение, fail заменяет на сообщение о неудаче.
CREATE TABLE IF NOT EXISTS telegram_message_actions (
    id TEXT PRIMARY KEY,
    chat_id TEXT NOT NULL,
    message_id TEXT NOT NULL,
    action TEXT NOT NULL CHECK (action IN ('delete', 'fail')),
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'claimed', 'done', 'failed')),
    attempts INTEGER NOT NULL DEFAULT 0,
    claimed_at TEXT,
    lease_until TEXT,
    created_at TEXT NOT NULL,
    done_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_tg_message_actions_status
    ON telegram_message_actions(status, created_at);
