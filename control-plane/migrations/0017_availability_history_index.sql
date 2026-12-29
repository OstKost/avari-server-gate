-- Read path: WHERE audience=? AND slot>? ORDER BY slot.
CREATE INDEX IF NOT EXISTS idx_availability_history_audience_slot
    ON availability_history(audience, slot);
