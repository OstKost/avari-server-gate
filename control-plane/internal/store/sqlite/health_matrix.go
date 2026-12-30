package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"avari-control-plane/internal/store"
)

func (s *DB) RecordHealthMatrixSample(ctx context.Context, sample store.HealthMatrixSample) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB).q()
		at := sample.CheckedAt.UnixMilli()
		slot := sample.CheckedAt.Truncate(2 * time.Minute).Unix()
		if sample.Source == "manual" {
			_, err := db.ExecContext(ctx, `INSERT INTO health_matrix_samples
				(node_id, slot, source, checked_at, status, legacy_health, reason, checks_json, resources_json)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(node_id, slot, source) DO UPDATE SET checked_at=excluded.checked_at,
				status=excluded.status, legacy_health=excluded.legacy_health, reason=excluded.reason,
				checks_json=excluded.checks_json, resources_json=excluded.resources_json
				WHERE excluded.checked_at >= health_matrix_samples.checked_at`,
				sample.NodeID, slot, sample.Source, at, sample.Status, sample.LegacyHealth, sample.Reason, sample.ChecksJSON, sample.ResourcesJSON)
			return err
		}
		insert, err := db.ExecContext(ctx, `INSERT INTO health_matrix_samples
			(node_id, slot, source, checked_at, status, legacy_health, reason, checks_json, resources_json)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(node_id, slot, source) DO NOTHING`,
			sample.NodeID, slot, sample.Source, at, sample.Status, sample.LegacyHealth, sample.Reason, sample.ChecksJSON, sample.ResourcesJSON)
		if err != nil {
			return err
		}
		if n, err := insert.RowsAffected(); err != nil || n == 0 {
			return err
		}
		_, err = db.ExecContext(ctx, `INSERT INTO health_matrix_hours
			(node_id, hour, healthy, attention, degraded, unhealthy, unknown, cpu_max, memory_max, disk_max)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(node_id, hour) DO UPDATE SET healthy=healthy+excluded.healthy,
			attention=attention+excluded.attention, degraded=degraded+excluded.degraded,
			unhealthy=unhealthy+excluded.unhealthy, unknown=unknown+excluded.unknown,
			cpu_max=max(coalesce(cpu_max, excluded.cpu_max), coalesce(excluded.cpu_max, cpu_max)),
			memory_max=max(coalesce(memory_max, excluded.memory_max), coalesce(excluded.memory_max, memory_max)),
			disk_max=max(coalesce(disk_max, excluded.disk_max), coalesce(excluded.disk_max, disk_max))`,
			sample.NodeID, sample.CheckedAt.Truncate(time.Hour).Unix(), boolInt(sample.Status == "healthy"),
			boolInt(sample.Status == "attention"), boolInt(sample.Status == "degraded"), boolInt(sample.Status == "unhealthy"),
			boolInt(sample.Status == "unknown"), sample.CPU, sample.Memory, sample.Disk)
		if err != nil {
			return err
		}
		var newer bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM health_matrix_samples
			WHERE node_id=? AND source='auto' AND checked_at>?)`, sample.NodeID, at).Scan(&newer); err != nil || newer {
			return err
		}
		switch sample.Status {
		case "degraded", "unhealthy":
			_, err = db.ExecContext(ctx, `INSERT INTO health_matrix_incidents
				(node_id, opened_at, last_seen_at, status, reason) VALUES (?, ?, ?, ?, ?)
				ON CONFLICT(node_id) WHERE resolved_at IS NULL DO UPDATE SET last_seen_at=excluded.last_seen_at,
				reason=CASE WHEN status='unhealthy' AND excluded.status='degraded' THEN reason ELSE excluded.reason END,
				status=CASE WHEN status='unhealthy' THEN status ELSE excluded.status END`,
				sample.NodeID, at, at, sample.Status, sample.Reason)
		case "healthy", "attention":
			_, err = db.ExecContext(ctx, `UPDATE health_matrix_incidents SET resolved_at=?
				WHERE node_id=? AND resolved_at IS NULL AND last_seen_at<=?`, at, sample.NodeID, at)
		}
		return err
	})
}

const matrixSampleColumns = `s.node_id, s.source, s.checked_at, s.status, s.legacy_health, s.reason, s.checks_json, s.resources_json`

func scanMatrixSample(row interface{ Scan(...any) error }) (*store.HealthMatrixSample, error) {
	var sample store.HealthMatrixSample
	var at int64
	err := row.Scan(&sample.NodeID, &sample.Source, &at, &sample.Status, &sample.LegacyHealth, &sample.Reason, &sample.ChecksJSON, &sample.ResourcesJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sample.CheckedAt = time.UnixMilli(at).UTC()
	return &sample, nil
}

func (s *DB) LatestAutoHealthMatrixSample(ctx context.Context, nodeID string) (*store.HealthMatrixSample, error) {
	return scanMatrixSample(s.q().QueryRowContext(ctx, `SELECT `+matrixSampleColumns+` FROM health_matrix_samples s WHERE s.node_id=? AND s.source='auto' ORDER BY s.checked_at DESC LIMIT 1`, nodeID))
}

func (s *DB) LatestHealthMatrixSample(ctx context.Context, nodeID string) (*store.HealthMatrixSample, error) {
	return scanMatrixSample(s.q().QueryRowContext(ctx, `SELECT `+matrixSampleColumns+`
		FROM health_matrix_samples s WHERE s.node_id=? ORDER BY s.checked_at DESC, s.source DESC LIMIT 1`, nodeID))
}

func (s *DB) ListLatestHealthMatrixSamples(ctx context.Context) ([]store.HealthMatrixSample, error) {
	return s.listLatestHealthMatrixSamples(ctx, "")
}

func (s *DB) ListLatestAutoHealthMatrixSamples(ctx context.Context) ([]store.HealthMatrixSample, error) {
	return s.listLatestHealthMatrixSamples(ctx, " AND x.source='auto'")
}

func (s *DB) listLatestHealthMatrixSamples(ctx context.Context, filter string) ([]store.HealthMatrixSample, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT `+matrixSampleColumns+` FROM nodes n
		JOIN health_matrix_samples s ON s.rowid=(SELECT x.rowid FROM health_matrix_samples x
		WHERE x.node_id=n.id`+filter+` ORDER BY x.checked_at DESC, x.source DESC LIMIT 1)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	samples := []store.HealthMatrixSample{}
	for rows.Next() {
		sample, err := scanMatrixSample(rows)
		if err != nil {
			return nil, err
		}
		samples = append(samples, *sample)
	}
	return samples, rows.Err()
}

func (s *DB) ListHealthMatrixHours(ctx context.Context, nodeID string, since time.Time) ([]store.HealthMatrixHour, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT hour, healthy, attention, degraded, unhealthy, unknown, cpu_max, memory_max, disk_max
		FROM health_matrix_hours WHERE node_id=? AND hour>=? ORDER BY hour`, nodeID, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hours := []store.HealthMatrixHour{}
	for rows.Next() {
		var hour store.HealthMatrixHour
		var at int64
		if err := rows.Scan(&at, &hour.Healthy, &hour.Attention, &hour.Degraded, &hour.Unhealthy,
			&hour.Unknown, &hour.CPUMax, &hour.MemoryMax, &hour.DiskMax); err != nil {
			return nil, err
		}
		hour.Hour = time.Unix(at, 0).UTC()
		hours = append(hours, hour)
	}
	return hours, rows.Err()
}

func (s *DB) ListHealthMatrixAvailability(ctx context.Context, nodeID string, since time.Time) ([]store.HealthMatrixAvailability, error) {
	query := `SELECT node_id, SUM(status IN ('healthy','attention','degraded')),
		SUM(status != 'unknown'), SUM(status = 'unknown') FROM health_matrix_samples
		WHERE source='auto' AND checked_at>=?`
	args := []any{since.UnixMilli()}
	if nodeID != "" {
		query += " AND node_id=?"
		args = append(args, nodeID)
	}
	rows, err := s.q().QueryContext(ctx, query+" GROUP BY node_id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.HealthMatrixAvailability{}
	for rows.Next() {
		var row store.HealthMatrixAvailability
		if err := rows.Scan(&row.NodeID, &row.Available, &row.Measured, &row.Unknown); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *DB) ListHealthMatrixIncidents(ctx context.Context, nodeID string, since time.Time) ([]store.HealthMatrixIncident, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT opened_at, last_seen_at, resolved_at, status, reason FROM health_matrix_incidents
		WHERE node_id=? AND (resolved_at IS NULL OR resolved_at>=?) ORDER BY opened_at DESC LIMIT 50`, nodeID, since.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.HealthMatrixIncident{}
	for rows.Next() {
		var row store.HealthMatrixIncident
		var opened, lastSeen int64
		var resolved sql.NullInt64
		if err := rows.Scan(&opened, &lastSeen, &resolved, &row.Status, &row.Reason); err != nil {
			return nil, err
		}
		row.OpenedAt, row.LastSeenAt = time.UnixMilli(opened).UTC(), time.UnixMilli(lastSeen).UTC()
		if resolved.Valid {
			at := time.UnixMilli(resolved.Int64).UTC()
			row.ResolvedAt = &at
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *DB) PruneHealthMatrix(ctx context.Context, rawSince, summarySince time.Time) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB).q()
		if _, err := db.ExecContext(ctx, `DELETE FROM health_matrix_samples WHERE checked_at<?`, rawSince.UnixMilli()); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM health_matrix_hours WHERE hour<?`, summarySince.Unix()); err != nil {
			return err
		}
		_, err := db.ExecContext(ctx, `DELETE FROM health_matrix_incidents WHERE resolved_at<?`, summarySince.UnixMilli())
		return err
	})
}

func (s *DB) CompareHealthMatrix(ctx context.Context, since, until time.Time) ([]store.HealthMatrixComparison, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT node_id, legacy_health, status, reason, COUNT(1), MIN(checked_at), MAX(checked_at)
		FROM health_matrix_samples
		WHERE source='auto' AND checked_at>=? AND checked_at<=?
		GROUP BY node_id, legacy_health, status, reason
		ORDER BY node_id, COUNT(1) DESC, legacy_health, status, reason`, since.UnixMilli(), until.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.HealthMatrixComparison{}
	for rows.Next() {
		var row store.HealthMatrixComparison
		var first, last int64
		if err := rows.Scan(&row.NodeID, &row.LegacyHealth, &row.MatrixHealth, &row.Reason, &row.Samples, &first, &last); err != nil {
			return nil, err
		}
		row.FirstSample, row.LastSample = time.UnixMilli(first).UTC(), time.UnixMilli(last).UTC()
		out = append(out, row)
	}
	return out, rows.Err()
}
