ALTER TABLE node_diagnostic_notify_state ADD COLUMN health_source TEXT NOT NULL DEFAULT 'legacy'
    CHECK (health_source IN ('legacy', 'matrix'));
ALTER TABLE node_diagnostic_notify_state ADD COLUMN await_agreement INTEGER NOT NULL DEFAULT 0
    CHECK (await_agreement IN (0, 1));
