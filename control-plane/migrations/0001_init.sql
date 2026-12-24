-- CP-1/CP-3 initial schema. All timestamps are RFC3339 UTC strings.
-- Секреты Gate в БД не хранятся: только шифротекст gate_token_ciphertext (AES-256-GCM).
-- Client secrets профилей не хранятся в CP никогда.

CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    login TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin')),
    status TEXT NOT NULL DEFAULT 'pending_approval' CHECK (status IN ('pending_approval', 'active', 'rejected', 'suspended')),
    telegram_user_id TEXT UNIQUE,
    telegram_username TEXT,
    telegram_linked_at TEXT,
    quota_override_json TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 1,
    last_login_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS registration_requests (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id),
    login TEXT NOT NULL,
    note TEXT,
    telegram_username TEXT,
    telegram_user_id TEXT,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    reason TEXT,
    decided_by TEXT,
    submitted_at TEXT NOT NULL,
    decided_at TEXT,
    bootstrap_status TEXT NOT NULL DEFAULT 'awaiting_node',
    bootstrap_profile_id TEXT,
    bootstrap_operation_id TEXT,
    bootstrap_reason TEXT
);
CREATE INDEX IF NOT EXISTS idx_registrations_user ON registration_requests(user_id);
CREATE INDEX IF NOT EXISTS idx_registrations_status ON registration_requests(status, submitted_at);

CREATE TABLE IF NOT EXISTS passkeys (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id),
    credential_id TEXT NOT NULL UNIQUE,
    public_key BLOB NOT NULL,
    sign_count INTEGER NOT NULL DEFAULT 0,
    label TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    last_used_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_passkeys_user ON passkeys(user_id);

CREATE TABLE IF NOT EXISTS passkey_challenges (
    id TEXT PRIMARY KEY,
    user_id TEXT,
    kind TEXT NOT NULL CHECK (kind IN ('login', 'register', 'stepup')),
    challenge TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    used_at TEXT,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id),
    family_id TEXT NOT NULL,
    csrf_hash TEXT NOT NULL,
    auth_time TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    revoked_at TEXT,
    ip TEXT,
    user_agent TEXT,
    created_at TEXT NOT NULL,
    last_seen_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_family ON sessions(family_id);

CREATE TABLE IF NOT EXISTS refresh_tokens (
    jti_hash TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    family_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    used_at TEXT,
    revoked_at TEXT,
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_refresh_session ON refresh_tokens(session_id);
CREATE INDEX IF NOT EXISTS idx_refresh_family ON refresh_tokens(family_id);

CREATE TABLE IF NOT EXISTS one_time_codes (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    purpose TEXT NOT NULL,
    code_hash TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    used_at TEXT,
    created_at TEXT NOT NULL,
    metadata_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_otc_user_purpose ON one_time_codes(user_id, purpose);

CREATE TABLE IF NOT EXISTS used_init_data (
    hash TEXT PRIMARY KEY,
    expires_at TEXT NOT NULL,
    used_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS nodes (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL,
    country TEXT NOT NULL DEFAULT '',
    domain TEXT NOT NULL DEFAULT '',
    ip TEXT NOT NULL DEFAULT '',
    wan_iface TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1,
    admin_only INTEGER NOT NULL DEFAULT 0,
    gate_url TEXT NOT NULL DEFAULT '',
    ssh_host TEXT NOT NULL DEFAULT '',
    ssh_port INTEGER NOT NULL DEFAULT 22,
    ssh_user TEXT NOT NULL DEFAULT 'avari-cp',
    ssh_key_ref TEXT NOT NULL DEFAULT '',
    host_key_pin TEXT NOT NULL DEFAULT '',
    gate_exit_id TEXT NOT NULL DEFAULT '',
    gate_token_ciphertext BLOB,
    token_version INTEGER NOT NULL DEFAULT 1,
    revision INTEGER NOT NULL DEFAULT 1,
    health TEXT NOT NULL DEFAULT 'unknown' CHECK (health IN ('healthy', 'unhealthy', 'unknown')),
    gate_reachable INTEGER NOT NULL DEFAULT 0,
    last_checked_at TEXT,
    last_error_class TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS node_capabilities (
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    protocol TEXT NOT NULL CHECK (protocol IN ('mieru', 'hy2', 'awg')),
    direct INTEGER NOT NULL DEFAULT 0,
    cascade_entry INTEGER NOT NULL DEFAULT 0,
    cascade_exit INTEGER NOT NULL DEFAULT 0,
    split_enabled INTEGER NOT NULL DEFAULT 0,
    max_credentials INTEGER NOT NULL DEFAULT 0,
    capacity_warning_percent INTEGER NOT NULL DEFAULT 80,
    PRIMARY KEY (node_id, protocol)
);

CREATE TABLE IF NOT EXISTS profiles (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id),
    label TEXT,
    protocol TEXT NOT NULL CHECK (protocol IN ('mieru', 'hy2', 'awg')),
    route TEXT NOT NULL CHECK (route IN ('direct', 'cascade')),
    node_id TEXT NOT NULL REFERENCES nodes(id),
    credential_id TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL CHECK (status IN ('provisioning', 'active', 'unavailable', 'rotation_pending', 'revocation_pending', 'revoked', 'failed')),
    admin_only INTEGER NOT NULL DEFAULT 0,
    revision INTEGER NOT NULL DEFAULT 1,
    last_observed_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_profiles_user ON profiles(user_id, created_at, id);
CREATE INDEX IF NOT EXISTS idx_profiles_node ON profiles(node_id, protocol, status);

CREATE TABLE IF NOT EXISTS credentials (
    credential_id TEXT PRIMARY KEY,
    node_id TEXT NOT NULL REFERENCES nodes(id),
    profile_id TEXT,
    protocol TEXT NOT NULL,
    route TEXT NOT NULL,
    spec_json TEXT NOT NULL DEFAULT '{}',
    gate_revision INTEGER NOT NULL DEFAULT 0,
    state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'active', 'revoked', 'orphan', 'missing')),
    orphan_since TEXT,
    last_seen_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_credentials_node ON credentials(node_id);
CREATE INDEX IF NOT EXISTS idx_credentials_profile ON credentials(profile_id);

CREATE TABLE IF NOT EXISTS operations (
    id TEXT PRIMARY KEY,
    idempotency_key TEXT,
    actor_id TEXT,
    type TEXT NOT NULL,
    profile_id TEXT,
    credential_id TEXT,
    node_id TEXT,
    protocol TEXT,
    payload_json TEXT NOT NULL DEFAULT '{}',
    state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'dispatched', 'applied', 'failed', 'unknown')),
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TEXT,
    lease_owner TEXT,
    lease_until TEXT,
    last_error_class TEXT,
    error_code TEXT,
    error_message TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    completed_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_operations_claim ON operations(state, next_attempt_at, lease_until);
CREATE INDEX IF NOT EXISTS idx_operations_profile ON operations(profile_id, created_at);

CREATE TABLE IF NOT EXISTS audit_events (
    id TEXT PRIMARY KEY,
    at TEXT NOT NULL,
    actor_id TEXT,
    actor_login TEXT,
    actor_role TEXT,
    action TEXT NOT NULL,
    target_type TEXT NOT NULL DEFAULT '',
    target_id TEXT NOT NULL DEFAULT '',
    operation_id TEXT,
    result TEXT NOT NULL DEFAULT 'success',
    request_id TEXT NOT NULL DEFAULT '',
    metadata_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_audit_at ON audit_events(at, id);
CREATE INDEX IF NOT EXISTS idx_audit_action ON audit_events(action);

CREATE TABLE IF NOT EXISTS settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS cascade_states (
    protocol TEXT PRIMARY KEY CHECK (protocol IN ('mieru', 'hy2', 'awg')),
    gate_state TEXT NOT NULL DEFAULT 'unknown' CHECK (gate_state IN ('known', 'unknown')),
    version INTEGER NOT NULL DEFAULT 0,
    phase TEXT NOT NULL DEFAULT 'unknown',
    active_exit_node_id TEXT,
    exits_json TEXT NOT NULL DEFAULT '[]',
    active_source TEXT NOT NULL DEFAULT 'gate_failover',
    split_enabled INTEGER NOT NULL DEFAULT 1,
    observed_at TEXT,
    last_checked_at TEXT,
    reason TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS idempotency_keys (
    scope_key TEXT PRIMARY KEY,
    request_hash TEXT NOT NULL,
    status_code INTEGER NOT NULL,
    response_json BLOB NOT NULL,
    operation_id TEXT,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS password_recovery_requests (
    id TEXT PRIMARY KEY,
    login TEXT NOT NULL,
    user_id TEXT,
    channel TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    created_at TEXT NOT NULL,
    resolved_at TEXT
);
