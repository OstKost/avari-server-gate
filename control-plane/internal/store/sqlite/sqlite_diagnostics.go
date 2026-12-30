package sqlite

import (
	"context"
	"database/sql"
	"time"

	"avari-control-plane/internal/store"
)

const diagnosticCols = `node_id, verdict, block_type, summary, confidence, checked_at, results_json, updated_at`

func scanDiagnostic(sc interface{ Scan(...any) error }) (*store.NodeDiagnostic, error) {
	var d store.NodeDiagnostic
	var checkedAt, updatedAt string
	if err := sc.Scan(&d.NodeID, &d.Verdict, &d.BlockType, &d.Summary, &d.Confidence, &checkedAt, &d.ResultsJSON, &updatedAt); err != nil {
		return nil, err
	}
	d.CheckedAt = parseTime(checkedAt)
	d.UpdatedAt = parseTime(updatedAt)
	return &d, nil
}

func (s *DB) UpsertNodeDiagnostic(ctx context.Context, d *store.NodeDiagnostic) error {
	if d.ResultsJSON == "" {
		d.ResultsJSON = "[]"
	}
	if d.Verdict == "" {
		d.Verdict = "unknown"
	}
	if d.BlockType == "" {
		d.BlockType = "unknown"
	}
	if d.Confidence == "" {
		d.Confidence = "low"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO node_diagnostics (node_id, verdict, block_type, summary, confidence, checked_at, results_json, updated_at)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(node_id) DO UPDATE SET verdict=excluded.verdict, block_type=excluded.block_type, summary=excluded.summary,
			confidence=excluded.confidence, checked_at=excluded.checked_at, results_json=excluded.results_json, updated_at=excluded.updated_at`,
		d.NodeID, d.Verdict, d.BlockType, d.Summary, d.Confidence, fmtTime(d.CheckedAt), d.ResultsJSON, fmtTime(d.UpdatedAt))
	return err
}

func (s *DB) GetNodeDiagnostic(ctx context.Context, nodeID string) (*store.NodeDiagnostic, error) {
	d, err := scanDiagnostic(s.q().QueryRowContext(ctx, `SELECT `+diagnosticCols+` FROM node_diagnostics WHERE node_id=?`, nodeID))
	return d, mapErr(err)
}

func (s *DB) ListNodeDiagnostics(ctx context.Context) ([]store.NodeDiagnostic, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT `+diagnosticCols+` FROM node_diagnostics`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.NodeDiagnostic{}
	for rows.Next() {
		d, err := scanDiagnostic(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

func (s *DB) InsertNodeDiagnosticRun(ctx context.Context, r *store.NodeDiagnosticRun) error {
	if r.ResultsJSON == "" {
		r.ResultsJSON = "[]"
	}
	if r.Source == "" {
		r.Source = "auto"
	}
	if r.Confidence == "" {
		r.Confidence = "low"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO node_diagnostic_runs
		(id, node_id, verdict, block_type, summary, confidence, source, checked_at, results_json, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.NodeID, r.Verdict, r.BlockType, r.Summary, r.Confidence, r.Source,
		fmtTime(r.CheckedAt), r.ResultsJSON, fmtTime(r.CreatedAt))
	return err
}

func (s *DB) GetNodeDiagnosticNotifyState(ctx context.Context, nodeID string) (*store.NodeDiagnosticNotifyState, error) {
	var st store.NodeDiagnosticNotifyState
	var notified, awaiting int
	var lastNotified sql.NullString
	var updated string
	err := s.q().QueryRowContext(ctx, `SELECT node_id, state, block_type, notified_down, last_notified_at, updated_at, health_source, await_agreement
		FROM node_diagnostic_notify_state WHERE node_id=?`, nodeID).
		Scan(&st.NodeID, &st.State, &st.BlockType, &notified, &lastNotified, &updated, &st.HealthSource, &awaiting)
	if err != nil {
		return nil, mapErr(err)
	}
	st.AwaitAgreement = awaiting == 1
	st.NotifiedDown = notified == 1
	if lastNotified.Valid {
		st.LastNotifiedAt = parseOptTime(lastNotified.String)
	}
	st.UpdatedAt = parseTime(updated)
	return &st, nil
}

func (s *DB) UpsertNodeDiagnosticNotifyState(ctx context.Context, st *store.NodeDiagnosticNotifyState) error {
	if st.State == "" {
		st.State = "unknown"
	}
	if st.BlockType == "" {
		st.BlockType = "unknown"
	}
	source := st.HealthSource
	if source == "" {
		source = "legacy"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO node_diagnostic_notify_state
		(node_id, state, block_type, notified_down, last_notified_at, updated_at, health_source, await_agreement)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(node_id) DO UPDATE SET state=excluded.state, block_type=excluded.block_type,
			notified_down=excluded.notified_down, last_notified_at=excluded.last_notified_at, updated_at=excluded.updated_at, health_source=excluded.health_source, await_agreement=excluded.await_agreement`,
		st.NodeID, st.State, st.BlockType, boolInt(st.NotifiedDown), optTime(st.LastNotifiedAt), fmtTime(st.UpdatedAt), source, boolInt(st.AwaitAgreement))
	return err
}

func parseOptTime(value string) *time.Time {
	if value == "" {
		return nil
	}
	t := parseTime(value)
	return &t
}

func (s *DB) ListNodeDiagnosticRuns(ctx context.Context, nodeID string, limit int) ([]store.NodeDiagnosticRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.q().QueryContext(ctx, `SELECT id, node_id, verdict, block_type, summary, confidence, source, checked_at, results_json, created_at
		FROM node_diagnostic_runs WHERE node_id=? ORDER BY checked_at DESC, id DESC LIMIT ?`, nodeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.NodeDiagnosticRun{}
	for rows.Next() {
		var r store.NodeDiagnosticRun
		var checkedAt, createdAt string
		if err := rows.Scan(&r.ID, &r.NodeID, &r.Verdict, &r.BlockType, &r.Summary, &r.Confidence, &r.Source, &checkedAt, &r.ResultsJSON, &createdAt); err != nil {
			return nil, err
		}
		r.CheckedAt = parseTime(checkedAt)
		r.CreatedAt = parseTime(createdAt)
		out = append(out, r)
	}
	return out, rows.Err()
}
