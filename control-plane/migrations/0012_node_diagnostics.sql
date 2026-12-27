-- Диагностика недоступности узлов: различаем IP-блокировку,
-- DPI/протокольную блокировку и ТСПУ (блокировку только из РФ).
-- Детали (block_type, checks) доступны только администраторам; пользователи
-- получают итоговый health через availability/public topology.

CREATE TABLE IF NOT EXISTS node_diagnostics (
    node_id TEXT PRIMARY KEY REFERENCES nodes(id) ON DELETE CASCADE,
    verdict TEXT NOT NULL DEFAULT 'unknown' CHECK (verdict IN ('available', 'blocked', 'degraded', 'unknown')),
    block_type TEXT NOT NULL DEFAULT 'unknown' CHECK (block_type IN ('none', 'ip', 'dpi', 'tspu', 'service', 'unknown')),
    summary TEXT NOT NULL DEFAULT '',
    confidence TEXT NOT NULL DEFAULT 'low' CHECK (confidence IN ('low', 'medium', 'high')),
    checked_at TEXT NOT NULL,
    results_json TEXT NOT NULL DEFAULT '[]',
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_node_diagnostics_block_type ON node_diagnostics(block_type, updated_at DESC);

CREATE TABLE IF NOT EXISTS node_diagnostic_runs (
    id TEXT PRIMARY KEY,
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    verdict TEXT NOT NULL,
    block_type TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    confidence TEXT NOT NULL DEFAULT 'low',
    source TEXT NOT NULL DEFAULT 'auto' CHECK (source IN ('auto', 'manual', 'ingest')),
    checked_at TEXT NOT NULL,
    results_json TEXT NOT NULL DEFAULT '[]',
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_node_diagnostic_runs_node ON node_diagnostic_runs(node_id, checked_at DESC, id DESC);
