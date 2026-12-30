CREATE TABLE health_matrix_samples (
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    slot INTEGER NOT NULL,
    source TEXT NOT NULL CHECK (source IN ('auto', 'manual')),
    checked_at INTEGER NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('healthy', 'attention', 'degraded', 'unhealthy', 'unknown')),
    legacy_health TEXT NOT NULL,
    reason TEXT NOT NULL,
    checks_json TEXT NOT NULL,
    resources_json TEXT,
    PRIMARY KEY (node_id, slot, source)
);

CREATE INDEX health_matrix_samples_latest ON health_matrix_samples(node_id, checked_at DESC, source DESC);
CREATE INDEX health_matrix_samples_retention ON health_matrix_samples(checked_at);

CREATE TABLE health_matrix_hours (
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    hour INTEGER NOT NULL,
    healthy INTEGER NOT NULL,
    attention INTEGER NOT NULL,
    degraded INTEGER NOT NULL,
    unhealthy INTEGER NOT NULL,
    unknown INTEGER NOT NULL,
    cpu_max REAL,
    memory_max REAL,
    disk_max REAL,
    PRIMARY KEY (node_id, hour)
);

CREATE INDEX health_matrix_hours_retention ON health_matrix_hours(hour);

CREATE TABLE health_matrix_incidents (
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    opened_at INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    resolved_at INTEGER,
    status TEXT NOT NULL CHECK (status IN ('degraded', 'unhealthy')),
    reason TEXT NOT NULL,
    PRIMARY KEY (node_id, opened_at)
);

CREATE UNIQUE INDEX health_matrix_incidents_open ON health_matrix_incidents(node_id) WHERE resolved_at IS NULL;
CREATE INDEX health_matrix_incidents_retention ON health_matrix_incidents(resolved_at);
