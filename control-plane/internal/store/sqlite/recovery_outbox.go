package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"avari-control-plane/internal/store"
)

const recoveryOutboxCols = `id, user_id, telegram_user_id, code_ciphertext, status, attempts, claimed_at, lease_until, created_at, expires_at, sent_at`

func scanRecoveryOutbox(sc interface{ Scan(...any) error }) (*store.RecoveryOutbox, error) {
	var item store.RecoveryOutbox
	var status string
	var claimedAt, leaseUntil, sentAt sql.NullString
	var createdAt, expiresAt string
	if err := sc.Scan(&item.ID, &item.UserID, &item.TelegramUserID, &item.CodeCiphertext, &status, &item.Attempts, &claimedAt, &leaseUntil, &createdAt, &expiresAt, &sentAt); err != nil {
		return nil, err
	}
	item.Status = status
	item.ClaimedAt = nTime(claimedAt)
	item.LeaseUntil = nTime(leaseUntil)
	item.CreatedAt = parseTime(createdAt)
	item.ExpiresAt = parseTime(expiresAt)
	item.SentAt = nTime(sentAt)
	return &item, nil
}

func (s *DB) CreateRecoveryOutbox(ctx context.Context, item *store.RecoveryOutbox) error {
	if item.Status == "" {
		item.Status = "pending"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO telegram_recovery_outbox
		(id, user_id, telegram_user_id, code_ciphertext, status, attempts, claimed_at, lease_until, created_at, expires_at, sent_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.ID, item.UserID, item.TelegramUserID, item.CodeCiphertext, item.Status, item.Attempts,
		optTime(item.ClaimedAt), optTime(item.LeaseUntil), fmtTime(item.CreatedAt), fmtTime(item.ExpiresAt), optTime(item.SentAt))
	return err
}

// ClaimRecoveryOutbox атомарно выдаёт одно ожидающее уведомление и ставит
// lease на время доставки. Просроченные записи удаляются, чтобы зашифрованный
// OTP не жил после истечения срока.
func (s *DB) ClaimRecoveryOutbox(ctx context.Context, now time.Time, lease time.Duration) (*store.RecoveryOutbox, error) {
	if lease <= 0 {
		lease = time.Minute
	}
	var claimed *store.RecoveryOutbox
	err := s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB)
		if _, err := db.q().ExecContext(ctx, `DELETE FROM telegram_recovery_outbox WHERE expires_at <= ?`, fmtTime(now)); err != nil {
			return err
		}
		row := db.q().QueryRowContext(ctx, `SELECT `+recoveryOutboxCols+` FROM telegram_recovery_outbox
			WHERE expires_at > ? AND (status = 'pending' OR (status = 'claimed' AND (lease_until IS NULL OR lease_until <= ?)))
			ORDER BY created_at LIMIT 1`, fmtTime(now), fmtTime(now))
		item, err := scanRecoveryOutbox(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return store.ErrNotFound
			}
			return err
		}
		leaseUntil := now.Add(lease)
		res, err := db.q().ExecContext(ctx, `UPDATE telegram_recovery_outbox
			SET status = 'claimed', claimed_at = ?, lease_until = ?, attempts = attempts + 1
			WHERE id = ? AND (status = 'pending' OR (status = 'claimed' AND (lease_until IS NULL OR lease_until <= ?)))`,
			fmtTime(now), fmtTime(leaseUntil), item.ID, fmtTime(now))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return store.ErrNotFound
		}
		item.Status = "claimed"
		item.ClaimedAt = &now
		item.LeaseUntil = &leaseUntil
		item.Attempts++
		claimed = item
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

func (s *DB) AckRecoveryOutbox(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE telegram_recovery_outbox
		SET status = 'sent', sent_at = ?, claimed_at = NULL, lease_until = NULL, code_ciphertext = X''
		WHERE id = ? AND status = 'claimed'`, fmtTime(now), id)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return true, nil
	}
	var status string
	err = s.q().QueryRowContext(ctx, `SELECT status FROM telegram_recovery_outbox WHERE id = ?`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Повторный ack после потерянного ответа идемпотентен.
	return status == "sent", nil
}

func (s *DB) FailRecoveryOutbox(ctx context.Context, id string, now time.Time, maxAttempts int) (bool, error) {
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	res, err := s.q().ExecContext(ctx, `UPDATE telegram_recovery_outbox
		SET status = CASE WHEN attempts >= ? THEN 'failed' ELSE 'pending' END,
			claimed_at = NULL,
			lease_until = NULL,
			code_ciphertext = CASE WHEN attempts >= ? THEN X'' ELSE code_ciphertext END
		WHERE id = ? AND status = 'claimed'`, maxAttempts, maxAttempts, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
