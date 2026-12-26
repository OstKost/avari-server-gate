-- MCP agent access: scoped user tokens for the standalone MCP gateway and
-- two-phase profile-creation actions confirmed in the Web cabinet.

CREATE TABLE IF NOT EXISTS mcp_tokens (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    revoked_at TEXT,
    last_used_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_mcp_tokens_user ON mcp_tokens(user_id, created_at);

CREATE TABLE IF NOT EXISTS mcp_actions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_id TEXT NOT NULL REFERENCES mcp_tokens(id) ON DELETE CASCADE,
    tool TEXT NOT NULL,
    client_request_id TEXT NOT NULL DEFAULT '',
    params_json TEXT NOT NULL,
    params_digest TEXT NOT NULL,
    summary TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'accepted', 'failed', 'rejected', 'expired')),
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    decided_at TEXT,
    decided_by TEXT,
    result_profile_id TEXT,
    result_operation_id TEXT,
    error_code TEXT,
    error_message TEXT
);
CREATE INDEX IF NOT EXISTS idx_mcp_actions_user ON mcp_actions(user_id, created_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_mcp_actions_client_request
    ON mcp_actions(user_id, client_request_id)
    WHERE client_request_id != '';
