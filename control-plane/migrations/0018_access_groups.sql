-- Server access groups. System roles stay user/admin; groups only grant
-- access to nodes for ordinary users. Existing effective access is preserved
-- by two editable groups created below.
CREATE TABLE IF NOT EXISTS access_groups (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL COLLATE NOCASE UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS access_group_nodes (
    group_id TEXT NOT NULL REFERENCES access_groups(id) ON DELETE CASCADE,
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    PRIMARY KEY (group_id, node_id)
);
CREATE INDEX IF NOT EXISTS idx_access_group_nodes_node ON access_group_nodes(node_id);

CREATE TABLE IF NOT EXISTS access_group_members (
    group_id TEXT NOT NULL REFERENCES access_groups(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    PRIMARY KEY (group_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_access_group_members_user ON access_group_members(user_id);

-- Preserve the old default pool for every existing non-admin account.
INSERT INTO access_groups(id, name, description, revision, created_at, updated_at)
SELECT 'grp-base-access', 'Базовый доступ',
       'Серверы, доступные всем обычным пользователям до появления групп.',
       1, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE EXISTS (SELECT 1 FROM users WHERE role = 'user')
   OR EXISTS (SELECT 1 FROM nodes WHERE admin_only = 0 AND billing_exclusive = 0);

INSERT OR IGNORE INTO access_group_members(group_id, user_id, created_at)
SELECT 'grp-base-access', id, strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM users WHERE role = 'user'
  AND EXISTS (SELECT 1 FROM access_groups WHERE id = 'grp-base-access');

INSERT OR IGNORE INTO access_group_nodes(group_id, node_id, created_at)
SELECT 'grp-base-access', id, strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM nodes WHERE admin_only = 0 AND billing_exclusive = 0
  AND EXISTS (SELECT 1 FROM access_groups WHERE id = 'grp-base-access');

-- Preserve access of users who previously had the exclusive billing role.
-- The flag is now only a billing attribute and no longer grants access.
INSERT INTO access_groups(id, name, description, revision, created_at, updated_at)
SELECT 'grp-exclusive-access', 'Эксклюзивный доступ',
       'Серверы, ранее доступные только эксклюзивным пользователям.',
       1, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE EXISTS (SELECT 1 FROM nodes WHERE admin_only = 0 AND billing_exclusive = 1)
   OR EXISTS (SELECT 1 FROM users WHERE role = 'user' AND billing_role = 'exclusive');

INSERT OR IGNORE INTO access_group_members(group_id, user_id, created_at)
SELECT 'grp-exclusive-access', id, strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM users WHERE role = 'user' AND billing_role = 'exclusive'
  AND EXISTS (SELECT 1 FROM access_groups WHERE id = 'grp-exclusive-access');

INSERT OR IGNORE INTO access_group_nodes(group_id, node_id, created_at)
SELECT 'grp-exclusive-access', id, strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM nodes WHERE admin_only = 0 AND billing_exclusive = 1
  AND EXISTS (SELECT 1 FROM access_groups WHERE id = 'grp-exclusive-access');
