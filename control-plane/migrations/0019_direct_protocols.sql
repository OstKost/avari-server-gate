-- Direct-only protocols (Qeli, TrustTunnel) and future catalog entries.
-- Protocol values are validated by the API/domain against the canonical
-- api/protocols.yaml catalog. Rebuild the two tables that still had the
-- original three-protocol CHECK constraint, preserving rows and indexes.
CREATE TABLE profiles_0019 (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id),
    label TEXT,
    technical_name TEXT NOT NULL DEFAULT '',
    protocol TEXT NOT NULL,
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

INSERT INTO profiles_0019 (id, user_id, label, technical_name, protocol, route, node_id, credential_id, status, admin_only, revision, last_observed_at, created_at, updated_at)
SELECT id, user_id, label, technical_name, protocol, route, node_id, credential_id, status, admin_only, revision, last_observed_at, created_at, updated_at
FROM profiles;

DROP TABLE profiles;
ALTER TABLE profiles_0019 RENAME TO profiles;
CREATE INDEX IF NOT EXISTS idx_profiles_user ON profiles(user_id, created_at, id);
CREATE INDEX IF NOT EXISTS idx_profiles_node ON profiles(node_id, protocol, status);
CREATE INDEX IF NOT EXISTS idx_profiles_user_technical_name ON profiles(user_id, technical_name);

CREATE TABLE node_capabilities_0019 (
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    protocol TEXT NOT NULL,
    direct INTEGER NOT NULL DEFAULT 0,
    cascade_entry INTEGER NOT NULL DEFAULT 0,
    cascade_exit INTEGER NOT NULL DEFAULT 0,
    split_enabled INTEGER NOT NULL DEFAULT 0,
    max_credentials INTEGER NOT NULL DEFAULT 0,
    capacity_warning_percent INTEGER NOT NULL DEFAULT 80,
    PRIMARY KEY (node_id, protocol)
);

INSERT INTO node_capabilities_0019 (node_id, protocol, direct, cascade_entry, cascade_exit, split_enabled, max_credentials, capacity_warning_percent)
SELECT node_id, protocol, direct, cascade_entry, cascade_exit, split_enabled, max_credentials, capacity_warning_percent
FROM node_capabilities;

DROP TABLE node_capabilities;
ALTER TABLE node_capabilities_0019 RENAME TO node_capabilities;
