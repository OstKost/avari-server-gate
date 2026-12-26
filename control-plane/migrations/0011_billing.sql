-- Billing «Лимит» (Ł / LMT) + traffic usage accounting.
-- Единица баланса: целые Ł (1 Ł = 1 ₽, внутренние баллы). Формула хранится
-- в базисных пунктах (basis points), чтобы не использовать float.

ALTER TABLE users ADD COLUMN billing_role TEXT NOT NULL DEFAULT 'standard';
ALTER TABLE nodes ADD COLUMN billing_exclusive INTEGER NOT NULL DEFAULT 0;
ALTER TABLE nodes ADD COLUMN monthly_cost_lmt INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS billing_settings (
    id INTEGER PRIMARY KEY CHECK(id=1),
    requisites_text TEXT NOT NULL DEFAULT '',
    profile_share_bps INTEGER NOT NULL DEFAULT 3750 CHECK(profile_share_bps BETWEEN 0 AND 10000),
    server_share_bps INTEGER NOT NULL DEFAULT 3750 CHECK(server_share_bps BETWEEN 0 AND 10000),
    traffic_share_bps INTEGER NOT NULL DEFAULT 2500 CHECK(traffic_share_bps BETWEEN 0 AND 10000),
    markup_bps INTEGER NOT NULL DEFAULT 5000 CHECK(markup_bps BETWEEN 0 AND 100000),
    updated_at TEXT NOT NULL,
    updated_by TEXT NOT NULL DEFAULT ''
);
INSERT OR IGNORE INTO billing_settings(id, updated_at) VALUES (1, '1970-01-01T00:00:00.000000000Z');

CREATE TABLE IF NOT EXISTS billing_accounts (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    balance_lmt INTEGER NOT NULL DEFAULT 0,
    last_low_balance_notice_at TEXT,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS billing_transactions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK(kind IN ('topup', 'charge', 'adjustment')),
    amount_lmt INTEGER NOT NULL,
    period TEXT NOT NULL DEFAULT '',
    charge_date TEXT NOT NULL DEFAULT '',
    comment TEXT NOT NULL DEFAULT '',
    actor_id TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_billing_tx_daily_charge
    ON billing_transactions(user_id, charge_date) WHERE kind = 'charge';
CREATE INDEX IF NOT EXISTS idx_billing_tx_user
    ON billing_transactions(user_id, created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS billing_periods (
    period TEXT PRIMARY KEY,
    plan_generated_at TEXT,
    estimate_generated_at TEXT
);

CREATE TABLE IF NOT EXISTS billing_plans (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    period TEXT NOT NULL,
    monthly_amount_lmt INTEGER NOT NULL CHECK(monthly_amount_lmt >= 0),
    days_in_month INTEGER NOT NULL CHECK(days_in_month BETWEEN 1 AND 31),
    profiles_with_traffic INTEGER NOT NULL DEFAULT 0,
    traffic_bytes INTEGER NOT NULL DEFAULT 0,
    formula_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL,
    PRIMARY KEY (user_id, period)
);

CREATE TABLE IF NOT EXISTS billing_estimates (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    period TEXT NOT NULL,
    estimated_monthly_lmt INTEGER NOT NULL CHECK(estimated_monthly_lmt >= 0),
    profiles_with_traffic INTEGER NOT NULL DEFAULT 0,
    traffic_bytes INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    PRIMARY KEY (user_id, period)
);

CREATE TABLE IF NOT EXISTS billing_payment_notices (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    amount_lmt INTEGER NOT NULL CHECK(amount_lmt > 0),
    status TEXT NOT NULL DEFAULT 'new' CHECK(status IN ('new', 'done', 'dismissed')),
    created_at TEXT NOT NULL,
    resolved_at TEXT,
    resolved_by TEXT NOT NULL DEFAULT '',
    transaction_id TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_billing_notice_new_per_user
    ON billing_payment_notices(user_id) WHERE status = 'new';
CREATE INDEX IF NOT EXISTS idx_billing_notice_status
    ON billing_payment_notices(status, created_at DESC);

-- Traffic counters: CP stores the last cumulative totals reported by Gate.
CREATE TABLE IF NOT EXISTS usage_counter_state (
    node_id TEXT NOT NULL,
    credential_id TEXT NOT NULL,
    rx_bytes INTEGER NOT NULL DEFAULT 0,
    tx_bytes INTEGER NOT NULL DEFAULT 0,
    generation TEXT NOT NULL DEFAULT '',
    captured_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (node_id, credential_id)
);

CREATE TABLE IF NOT EXISTS usage_daily (
    day TEXT NOT NULL,
    profile_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    node_id TEXT NOT NULL,
    protocol TEXT NOT NULL,
    route TEXT NOT NULL,
    rx_bytes INTEGER NOT NULL DEFAULT 0,
    tx_bytes INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (day, profile_id)
);
CREATE INDEX IF NOT EXISTS idx_usage_daily_user_day ON usage_daily(user_id, day);
CREATE INDEX IF NOT EXISTS idx_usage_daily_day ON usage_daily(day);

CREATE TABLE IF NOT EXISTS usage_node_status (
    node_id TEXT PRIMARY KEY,
    last_success_at TEXT,
    last_error TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL
);
