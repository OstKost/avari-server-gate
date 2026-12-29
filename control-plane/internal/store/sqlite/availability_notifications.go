package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"avari-control-plane/internal/store"
)

const availabilityEventCols = `id, node_id, node_slug, display_name, country, block_type, status, started_at, recovered_at, created_at, updated_at`

func scanAvailabilityEvent(sc interface{ Scan(...any) error }) (*store.AvailabilityEvent, error) {
	var e store.AvailabilityEvent
	var recoveredAt sql.NullString
	var startedAt, createdAt, updatedAt string
	if err := sc.Scan(&e.ID, &e.NodeID, &e.NodeSlug, &e.DisplayName, &e.Country, &e.BlockType, &e.Status,
		&startedAt, &recoveredAt, &createdAt, &updatedAt); err != nil {
		return nil, err
	}
	e.StartedAt = parseTime(startedAt)
	e.RecoveredAt = nTime(recoveredAt)
	e.CreatedAt = parseTime(createdAt)
	e.UpdatedAt = parseTime(updatedAt)
	return &e, nil
}

func (s *DB) CreateAvailabilityEvent(ctx context.Context, e *store.AvailabilityEvent) error {
	if e.Status == "" {
		e.Status = "open"
	}
	if e.BlockType == "" {
		e.BlockType = "unknown"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO availability_events
		(id, node_id, node_slug, display_name, country, block_type, status, started_at, recovered_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.NodeID, e.NodeSlug, e.DisplayName, e.Country, e.BlockType, e.Status,
		fmtTime(e.StartedAt), optTime(e.RecoveredAt), fmtTime(e.CreatedAt), fmtTime(e.UpdatedAt))
	return err
}

func (s *DB) GetOpenAvailabilityEvent(ctx context.Context, nodeID string) (*store.AvailabilityEvent, error) {
	e, err := scanAvailabilityEvent(s.q().QueryRowContext(ctx, `SELECT `+availabilityEventCols+` FROM availability_events
		WHERE node_id=? AND status='open' ORDER BY started_at DESC LIMIT 1`, nodeID))
	return e, mapErr(err)
}

func (s *DB) MarkAvailabilityEventRecovered(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE availability_events
		SET status='recovered', recovered_at=?, updated_at=? WHERE id=? AND status='open'`,
		fmtTime(now), fmtTime(now), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		return true, nil
	}
	var status string
	err = s.q().QueryRowContext(ctx, `SELECT status FROM availability_events WHERE id=?`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return status == "recovered", nil
}

const telegramUserNotificationCols = `id, event_id, user_id, recipient_tg_id, kind, affected_profiles, payload_json, status, attempts, claimed_at, lease_until, created_at, expires_at, sent_at`

func scanTelegramUserNotification(sc interface{ Scan(...any) error }) (*store.TelegramUserNotification, error) {
	var n store.TelegramUserNotification
	var claimedAt, leaseUntil, sentAt sql.NullString
	var createdAt, expiresAt string
	if err := sc.Scan(&n.ID, &n.EventID, &n.UserID, &n.RecipientTelegramID, &n.Kind, &n.AffectedProfiles,
		&n.PayloadJSON, &n.Status, &n.Attempts, &claimedAt, &leaseUntil, &createdAt, &expiresAt, &sentAt); err != nil {
		return nil, err
	}
	n.ClaimedAt = nTime(claimedAt)
	n.LeaseUntil = nTime(leaseUntil)
	n.CreatedAt = parseTime(createdAt)
	n.ExpiresAt = parseTime(expiresAt)
	n.SentAt = nTime(sentAt)
	return &n, nil
}

func (s *DB) CreateTelegramUserNotification(ctx context.Context, n *store.TelegramUserNotification) error {
	if n.Status == "" {
		n.Status = "pending"
	}
	if n.PayloadJSON == "" {
		n.PayloadJSON = "{}"
	}
	_, err := s.q().ExecContext(ctx, `INSERT OR IGNORE INTO telegram_user_notifications
		(id, event_id, user_id, recipient_tg_id, kind, affected_profiles, payload_json,
		 status, attempts, claimed_at, lease_until, created_at, expires_at, sent_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.ID, n.EventID, n.UserID, n.RecipientTelegramID, n.Kind, n.AffectedProfiles, n.PayloadJSON,
		n.Status, n.Attempts, optTime(n.ClaimedAt), optTime(n.LeaseUntil),
		fmtTime(n.CreatedAt), fmtTime(n.ExpiresAt), optTime(n.SentAt))
	return err
}

func (s *DB) ClaimTelegramUserNotification(ctx context.Context, now time.Time, lease time.Duration) (*store.TelegramUserNotification, error) {
	if lease <= 0 {
		lease = time.Minute
	}
	var claimed *store.TelegramUserNotification
	err := s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB)
		if _, err := db.q().ExecContext(ctx, `DELETE FROM telegram_user_notifications
			WHERE expires_at <= ? AND status IN ('pending', 'failed')`, fmtTime(now)); err != nil {
			return err
		}
		row := db.q().QueryRowContext(ctx, `SELECT `+telegramUserNotificationCols+` FROM telegram_user_notifications
			WHERE expires_at > ? AND (status = 'pending' OR (status = 'claimed' AND (lease_until IS NULL OR lease_until <= ?)))
			ORDER BY created_at LIMIT 1`, fmtTime(now), fmtTime(now))
		n, err := scanTelegramUserNotification(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return store.ErrNotFound
			}
			return err
		}
		leaseUntil := now.Add(lease)
		res, err := db.q().ExecContext(ctx, `UPDATE telegram_user_notifications
			SET status = 'claimed', claimed_at = ?, lease_until = ?, attempts = attempts + 1
			WHERE id = ? AND (status = 'pending' OR (status = 'claimed' AND (lease_until IS NULL OR lease_until <= ?)))`,
			fmtTime(now), fmtTime(leaseUntil), n.ID, fmtTime(now))
		if err != nil {
			return err
		}
		if affected, _ := res.RowsAffected(); affected == 0 {
			return store.ErrNotFound
		}
		n.Status = "claimed"
		n.ClaimedAt = &now
		n.LeaseUntil = &leaseUntil
		n.Attempts++
		claimed = n
		return nil
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, store.ErrNotFound
		}
		return nil, err
	}
	return claimed, nil
}

func (s *DB) AckTelegramUserNotification(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE telegram_user_notifications
		SET status = 'sent', sent_at = ?, claimed_at = NULL, lease_until = NULL
		WHERE id = ? AND status = 'claimed'`, fmtTime(now), id)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return true, nil
	}
	var status string
	err = s.q().QueryRowContext(ctx, `SELECT status FROM telegram_user_notifications WHERE id = ?`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return status == "sent", nil
}

func (s *DB) FailTelegramUserNotification(ctx context.Context, id string, now time.Time, maxAttempts int) (bool, error) {
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	res, err := s.q().ExecContext(ctx, `UPDATE telegram_user_notifications
		SET status = CASE WHEN attempts >= ? THEN 'failed' ELSE 'pending' END,
			claimed_at = NULL, lease_until = NULL
		WHERE id = ? AND status = 'claimed'`, maxAttempts, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *DB) GetTelegramUserNotificationForFeedback(ctx context.Context, eventID, kind, userID string) (*store.TelegramUserNotification, error) {
	n, err := scanTelegramUserNotification(s.q().QueryRowContext(ctx, `SELECT `+telegramUserNotificationCols+`
		FROM telegram_user_notifications WHERE event_id=? AND kind=? AND user_id=?`, eventID, kind, userID))
	return n, mapErr(err)
}

func (s *DB) UpsertAvailabilityFeedback(ctx context.Context, eventID, userID, kind, vote string, now time.Time) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO availability_feedback
		(event_id, user_id, kind, vote, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(event_id, user_id, kind) DO UPDATE SET vote=excluded.vote, updated_at=excluded.updated_at`,
		eventID, userID, kind, vote, fmtTime(now), fmtTime(now))
	return err
}

func (s *DB) AvailabilityFeedbackCounts(ctx context.Context, eventID, kind string) (int, int, error) {
	var works, notWorks int
	err := s.q().QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN vote='works' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN vote='not_works' THEN 1 ELSE 0 END), 0)
		FROM availability_feedback WHERE event_id=? AND kind=?`, eventID, kind).Scan(&works, &notWorks)
	return works, notWorks, err
}

func (s *DB) AvailabilityFeedbackCountsForNodeSince(ctx context.Context, nodeID string, since time.Time) (int, int, error) {
	var works, notWorks int
	err := s.q().QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN f.vote='works' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN f.vote='not_works' THEN 1 ELSE 0 END), 0)
		FROM availability_feedback f JOIN availability_events e ON e.id=f.event_id
		WHERE e.node_id=? AND f.updated_at>=?`, nodeID, fmtTime(since)).Scan(&works, &notWorks)
	return works, notWorks, err
}

func (s *DB) ListAvailabilityNotificationRecipients(ctx context.Context) ([]store.AvailabilityRecipient, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT u.id, u.login, u.role, COALESCE(u.billing_role, 'standard'), u.telegram_user_id
		FROM users u
		LEFT JOIN user_notification_settings s ON s.user_id = u.id
		WHERE u.status = 'active'
		  AND u.telegram_user_id IS NOT NULL
		  AND TRIM(u.telegram_user_id) <> ''
		  AND COALESCE(s.availability_enabled, 1) = 1
		ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.AvailabilityRecipient
	for rows.Next() {
		var r store.AvailabilityRecipient
		var tgID sql.NullString
		if err := rows.Scan(&r.UserID, &r.Login, &r.Role, &r.BillingRole, &tgID); err != nil {
			return nil, err
		}
		r.TelegramUserID = tgID.String
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Role == "admin" {
			continue
		}
		ids, err := s.ListUserAccessNodeIDs(ctx, out[i].UserID)
		if err != nil {
			return nil, err
		}
		out[i].AccessNodeIDs = ids
	}
	return out, nil
}

func (s *DB) GetAvailabilityNotificationsEnabled(ctx context.Context, userID string) (bool, error) {
	var enabled int
	err := s.q().QueryRowContext(ctx, `SELECT availability_enabled FROM user_notification_settings WHERE user_id=?`, userID).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return enabled != 0, nil
}

func (s *DB) SetAvailabilityNotificationsEnabled(ctx context.Context, userID string, enabled bool, now time.Time) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO user_notification_settings
		(user_id, availability_enabled, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET availability_enabled=excluded.availability_enabled, updated_at=excluded.updated_at`,
		userID, boolInt(enabled), fmtTime(now))
	return err
}

func (s *DB) ListNotificationProfiles(ctx context.Context) ([]store.Profile, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT `+profileCols+` FROM profiles
		WHERE status IN ('provisioning', 'active', 'unavailable', 'rotation_pending', 'revocation_pending')
		ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Profile
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}
