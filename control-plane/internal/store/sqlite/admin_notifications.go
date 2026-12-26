package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"avari-control-plane/internal/store"
)

const adminNotificationCols = `id, recipient_tg_id, kind, user_id, registration_id, recovery_request_id, login, payload_json, code_ciphertext, status, attempts, claimed_at, lease_until, created_at, expires_at, sent_at`

func scanAdminNotification(sc interface{ Scan(...any) error }) (*store.AdminNotification, error) {
	var n store.AdminNotification
	var userID, registrationID, recoveryRequestID sql.NullString
	var codeCiphertext []byte
	var claimedAt, leaseUntil, sentAt sql.NullString
	var createdAt, expiresAt string
	if err := sc.Scan(&n.ID, &n.RecipientTelegramID, &n.Kind, &userID, &registrationID, &recoveryRequestID,
		&n.Login, &n.PayloadJSON, &codeCiphertext, &n.Status, &n.Attempts,
		&claimedAt, &leaseUntil, &createdAt, &expiresAt, &sentAt); err != nil {
		return nil, err
	}
	n.UserID = ns(userID)
	n.RegistrationID = ns(registrationID)
	n.RecoveryRequestID = ns(recoveryRequestID)
	n.CodeCiphertext = codeCiphertext
	n.ClaimedAt = nTime(claimedAt)
	n.LeaseUntil = nTime(leaseUntil)
	n.CreatedAt = parseTime(createdAt)
	n.ExpiresAt = parseTime(expiresAt)
	n.SentAt = nTime(sentAt)
	return &n, nil
}

func (s *DB) CreateAdminNotification(ctx context.Context, n *store.AdminNotification) error {
	if n.Status == "" {
		n.Status = "pending"
	}
	if n.PayloadJSON == "" {
		n.PayloadJSON = "{}"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO telegram_admin_notifications
		(id, recipient_tg_id, kind, user_id, registration_id, recovery_request_id, login, payload_json, code_ciphertext,
		 status, attempts, claimed_at, lease_until, created_at, expires_at, sent_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.ID, n.RecipientTelegramID, n.Kind, optStr(n.UserID), optStr(n.RegistrationID), optStr(n.RecoveryRequestID),
		n.Login, n.PayloadJSON, nullBytes(n.CodeCiphertext), n.Status, n.Attempts,
		optTime(n.ClaimedAt), optTime(n.LeaseUntil), fmtTime(n.CreatedAt), fmtTime(n.ExpiresAt), optTime(n.SentAt))
	return err
}

func nullBytes(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

func (s *DB) ClaimAdminNotification(ctx context.Context, now time.Time, lease time.Duration) (*store.AdminNotification, error) {
	if lease <= 0 {
		lease = time.Minute
	}
	var claimed *store.AdminNotification
	err := s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB)
		if _, err := db.q().ExecContext(ctx, `DELETE FROM telegram_admin_notifications WHERE expires_at <= ?`, fmtTime(now)); err != nil {
			return err
		}
		row := db.q().QueryRowContext(ctx, `SELECT `+adminNotificationCols+` FROM telegram_admin_notifications
			WHERE expires_at > ? AND (status = 'pending' OR (status = 'claimed' AND (lease_until IS NULL OR lease_until <= ?)))
			ORDER BY created_at LIMIT 1`, fmtTime(now), fmtTime(now))
		n, err := scanAdminNotification(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return store.ErrNotFound
			}
			return err
		}
		leaseUntil := now.Add(lease)
		res, err := db.q().ExecContext(ctx, `UPDATE telegram_admin_notifications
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

func (s *DB) AckAdminNotification(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE telegram_admin_notifications
		SET status = 'sent', sent_at = ?, claimed_at = NULL, lease_until = NULL, code_ciphertext = NULL
		WHERE id = ? AND status = 'claimed'`, fmtTime(now), id)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return true, nil
	}
	var status string
	err = s.q().QueryRowContext(ctx, `SELECT status FROM telegram_admin_notifications WHERE id = ?`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return status == "sent", nil
}

func (s *DB) FailAdminNotification(ctx context.Context, id string, now time.Time, maxAttempts int) (bool, error) {
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	res, err := s.q().ExecContext(ctx, `UPDATE telegram_admin_notifications
		SET status = CASE WHEN attempts >= ? THEN 'failed' ELSE 'pending' END,
			claimed_at = NULL,
			lease_until = NULL,
			code_ciphertext = CASE WHEN attempts >= ? THEN NULL ELSE code_ciphertext END
		WHERE id = ? AND status = 'claimed'`, maxAttempts, maxAttempts, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *DB) ResolvePendingRecoveryRequests(ctx context.Context, userID string, now time.Time) error {
	_, err := s.q().ExecContext(ctx, `UPDATE password_recovery_requests
		SET status = 'resolved', resolved_at = ?
		WHERE user_id = ? AND channel = 'admin' AND status = 'pending'`, fmtTime(now), userID)
	return err
}
