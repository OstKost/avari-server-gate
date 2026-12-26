package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"avari-control-plane/internal/store"
)

const stepUpChallengeCols = `id, user_id, session_id, telegram_user_id, summary, code_hash, status, attempts,
	failure_reason, message_chat_id, message_id, created_at, expires_at, confirmed_at, consumed_at, failed_at`

func scanStepUpChallenge(sc interface{ Scan(...any) error }) (*store.StepUpChallenge, error) {
	var c store.StepUpChallenge
	var confirmedAt, consumedAt, failedAt sql.NullString
	var createdAt, expiresAt string
	if err := sc.Scan(&c.ID, &c.UserID, &c.SessionID, &c.TelegramUserID, &c.Summary, &c.CodeHash, &c.Status,
		&c.Attempts, &c.FailureReason, &c.MessageChatID, &c.MessageID, &createdAt, &expiresAt,
		&confirmedAt, &consumedAt, &failedAt); err != nil {
		return nil, err
	}
	c.CreatedAt = parseTime(createdAt)
	c.ExpiresAt = parseTime(expiresAt)
	c.ConfirmedAt = nTime(confirmedAt)
	c.ConsumedAt = nTime(consumedAt)
	c.FailedAt = nTime(failedAt)
	return &c, nil
}

func (s *DB) CreateStepUpChallenge(ctx context.Context, c *store.StepUpChallenge) error {
	if c.Status == "" {
		c.Status = "pending"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO step_up_challenges
		(id, user_id, session_id, telegram_user_id, summary, code_hash, status, attempts, failure_reason,
		 message_chat_id, message_id, created_at, expires_at, confirmed_at, consumed_at, failed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.UserID, c.SessionID, c.TelegramUserID, c.Summary, c.CodeHash, c.Status, c.Attempts, c.FailureReason,
		c.MessageChatID, c.MessageID, fmtTime(c.CreatedAt), fmtTime(c.ExpiresAt),
		optTime(c.ConfirmedAt), optTime(c.ConsumedAt), optTime(c.FailedAt))
	return err
}

func (s *DB) GetStepUpChallenge(ctx context.Context, id string) (*store.StepUpChallenge, error) {
	c, err := scanStepUpChallenge(s.q().QueryRowContext(ctx, `SELECT `+stepUpChallengeCols+` FROM step_up_challenges WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	return c, err
}

func (s *DB) ListPendingStepUpChallenges(ctx context.Context, userID, sessionID string) ([]store.StepUpChallenge, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT `+stepUpChallengeCols+` FROM step_up_challenges
		WHERE user_id = ? AND session_id = ? AND status = 'pending' ORDER BY created_at`, userID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.StepUpChallenge
	for rows.Next() {
		c, err := scanStepUpChallenge(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *DB) ConfirmStepUpChallenge(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE step_up_challenges
		SET status = 'confirmed', confirmed_at = ?
		WHERE id = ? AND status = 'pending' AND expires_at > ?`, fmtTime(now), id, fmtTime(now))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ConsumeStepUpChallenge атомарно переводит pending (код) или confirmed
// (кнопка) в consumed. Повторный вызов для уже consumed идемпотентен и
// возвращает время первого потребления.
func (s *DB) ConsumeStepUpChallenge(ctx context.Context, id string, requireConfirmed bool, now time.Time) (time.Time, bool, error) {
	fromStatus := "pending"
	if requireConfirmed {
		fromStatus = "confirmed"
	}
	res, err := s.q().ExecContext(ctx, `UPDATE step_up_challenges
		SET status = 'consumed', consumed_at = ?
		WHERE id = ? AND status = ? AND expires_at > ?`, fmtTime(now), id, fromStatus, fmtTime(now))
	if err != nil {
		return time.Time{}, false, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return now, true, nil
	}
	var status string
	var consumedAt sql.NullString
	err = s.q().QueryRowContext(ctx, `SELECT status, consumed_at FROM step_up_challenges WHERE id = ?`, id).Scan(&status, &consumedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, store.ErrNotFound
	}
	if err != nil {
		return time.Time{}, false, err
	}
	if status == "consumed" && consumedAt.Valid {
		return parseTime(consumedAt.String), true, nil
	}
	return time.Time{}, false, nil
}

func (s *DB) RecordStepUpFailure(ctx context.Context, id string, now time.Time, maxAttempts int) (attempts int, failed bool, updated bool, err error) {
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	res, err := s.q().ExecContext(ctx, `UPDATE step_up_challenges
		SET attempts = attempts + 1,
			status = CASE WHEN attempts + 1 >= ? THEN 'failed' ELSE status END,
			failed_at = CASE WHEN attempts + 1 >= ? THEN ? ELSE failed_at END,
			failure_reason = CASE WHEN attempts + 1 >= ? THEN 'too_many_attempts' ELSE failure_reason END
		WHERE id = ? AND status = 'pending' AND expires_at > ?`,
		maxAttempts, maxAttempts, fmtTime(now), maxAttempts, id, fmtTime(now))
	if err != nil {
		return 0, false, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, false, false, nil
	}
	var status string
	if err := s.q().QueryRowContext(ctx, `SELECT attempts, status FROM step_up_challenges WHERE id = ?`, id).Scan(&attempts, &status); err != nil {
		return 0, false, true, err
	}
	return attempts, status == "failed", true, nil
}

func (s *DB) FailStepUpChallenge(ctx context.Context, id, reason string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE step_up_challenges
		SET status = 'failed', failure_reason = ?, failed_at = ?
		WHERE id = ? AND status IN ('pending', 'confirmed')`, reason, fmtTime(now), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *DB) CancelStepUpChallenge(ctx context.Context, id, reason string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE step_up_challenges
		SET status = 'cancelled', failure_reason = ?, failed_at = ?
		WHERE id = ? AND status IN ('pending', 'confirmed')`, reason, fmtTime(now), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *DB) ExpireStepUpChallenges(ctx context.Context, now time.Time) ([]store.StepUpChallenge, error) {
	var expired []store.StepUpChallenge
	err := s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB)
		rows, err := db.q().QueryContext(ctx, `SELECT `+stepUpChallengeCols+` FROM step_up_challenges
			WHERE status = 'pending' AND expires_at <= ? ORDER BY created_at`, fmtTime(now))
		if err != nil {
			return err
		}
		for rows.Next() {
			c, err := scanStepUpChallenge(rows)
			if err != nil {
				rows.Close()
				return err
			}
			expired = append(expired, *c)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if _, err := db.q().ExecContext(ctx, `UPDATE step_up_challenges
			SET status = 'expired', failure_reason = 'expired', failed_at = ?
			WHERE status IN ('pending', 'confirmed') AND expires_at <= ?`, fmtTime(now), fmtTime(now)); err != nil {
			return err
		}
		for i := range expired {
			expired[i].Status = "expired"
			expired[i].FailureReason = "expired"
			at := now
			expired[i].FailedAt = &at
		}
		return nil
	})
	return expired, err
}

func (s *DB) UpdateStepUpMessage(ctx context.Context, id, chatID, messageID string) error {
	_, err := s.q().ExecContext(ctx, `UPDATE step_up_challenges
		SET message_chat_id = ?, message_id = ? WHERE id = ?`, chatID, messageID, id)
	return err
}

// --- Telegram step-up outbox (poll delivery) ---

const stepUpOutboxCols = `id, challenge_id, user_id, telegram_user_id, summary, code_ciphertext, status,
	attempts, claimed_at, lease_until, created_at, expires_at, sent_at, message_id`

func scanStepUpOutbox(sc interface{ Scan(...any) error }) (*store.StepUpOutbox, error) {
	var o store.StepUpOutbox
	var claimedAt, leaseUntil, sentAt sql.NullString
	var createdAt, expiresAt string
	if err := sc.Scan(&o.ID, &o.ChallengeID, &o.UserID, &o.TelegramUserID, &o.Summary, &o.CodeCiphertext,
		&o.Status, &o.Attempts, &claimedAt, &leaseUntil, &createdAt, &expiresAt, &sentAt, &o.MessageID); err != nil {
		return nil, err
	}
	o.ClaimedAt = nTime(claimedAt)
	o.LeaseUntil = nTime(leaseUntil)
	o.CreatedAt = parseTime(createdAt)
	o.ExpiresAt = parseTime(expiresAt)
	o.SentAt = nTime(sentAt)
	return &o, nil
}

func (s *DB) CreateStepUpOutbox(ctx context.Context, item *store.StepUpOutbox) error {
	if item.Status == "" {
		item.Status = "pending"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO telegram_step_up_outbox
		(id, challenge_id, user_id, telegram_user_id, summary, code_ciphertext, status, attempts,
		 claimed_at, lease_until, created_at, expires_at, sent_at, message_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.ID, item.ChallengeID, item.UserID, item.TelegramUserID, item.Summary, item.CodeCiphertext,
		item.Status, item.Attempts, optTime(item.ClaimedAt), optTime(item.LeaseUntil),
		fmtTime(item.CreatedAt), fmtTime(item.ExpiresAt), optTime(item.SentAt), item.MessageID)
	return err
}

func (s *DB) DeleteStepUpOutboxByChallenge(ctx context.Context, challengeID string) error {
	_, err := s.q().ExecContext(ctx, `DELETE FROM telegram_step_up_outbox WHERE challenge_id = ? AND status = 'pending'`, challengeID)
	return err
}

func (s *DB) ClaimStepUpOutbox(ctx context.Context, now time.Time, lease time.Duration) (*store.StepUpOutbox, error) {
	if lease <= 0 {
		lease = time.Minute
	}
	var claimed *store.StepUpOutbox
	err := s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB)
		if _, err := db.q().ExecContext(ctx, `DELETE FROM telegram_step_up_outbox WHERE expires_at <= ?`, fmtTime(now)); err != nil {
			return err
		}
		row := db.q().QueryRowContext(ctx, `SELECT `+stepUpOutboxCols+` FROM telegram_step_up_outbox
			WHERE expires_at > ? AND (status = 'pending' OR (status = 'claimed' AND (lease_until IS NULL OR lease_until <= ?)))
			ORDER BY created_at LIMIT 1`, fmtTime(now), fmtTime(now))
		item, err := scanStepUpOutbox(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return store.ErrNotFound
			}
			return err
		}
		leaseUntil := now.Add(lease)
		res, err := db.q().ExecContext(ctx, `UPDATE telegram_step_up_outbox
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

func (s *DB) AckStepUpOutbox(ctx context.Context, id, messageID string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE telegram_step_up_outbox
		SET status = 'sent', sent_at = ?, claimed_at = NULL, lease_until = NULL, message_id = ?, code_ciphertext = X''
		WHERE id = ? AND status = 'claimed'`, fmtTime(now), messageID, id)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return true, nil
	}
	var status string
	err = s.q().QueryRowContext(ctx, `SELECT status FROM telegram_step_up_outbox WHERE id = ?`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return status == "sent", nil
}

func (s *DB) FailStepUpOutbox(ctx context.Context, id string, now time.Time, maxAttempts int) (bool, bool, error) {
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	res, err := s.q().ExecContext(ctx, `UPDATE telegram_step_up_outbox
		SET status = CASE WHEN attempts >= ? THEN 'failed' ELSE 'pending' END,
			claimed_at = NULL,
			lease_until = NULL,
			code_ciphertext = CASE WHEN attempts >= ? THEN X'' ELSE code_ciphertext END
		WHERE id = ? AND status = 'claimed'`, maxAttempts, maxAttempts, id)
	if err != nil {
		return false, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, false, nil
	}
	var status string
	if err := s.q().QueryRowContext(ctx, `SELECT status FROM telegram_step_up_outbox WHERE id = ?`, id).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, true, nil
		}
		return false, true, err
	}
	return status == "failed", true, nil
}

// --- Telegram message lifecycle actions ---

const messageActionCols = `id, chat_id, message_id, action, status, attempts, claimed_at, lease_until, created_at, done_at`

func scanMessageAction(sc interface{ Scan(...any) error }) (*store.TelegramMessageAction, error) {
	var a store.TelegramMessageAction
	var claimedAt, leaseUntil, doneAt sql.NullString
	var createdAt string
	if err := sc.Scan(&a.ID, &a.ChatID, &a.MessageID, &a.Action, &a.Status, &a.Attempts,
		&claimedAt, &leaseUntil, &createdAt, &doneAt); err != nil {
		return nil, err
	}
	a.ClaimedAt = nTime(claimedAt)
	a.LeaseUntil = nTime(leaseUntil)
	a.CreatedAt = parseTime(createdAt)
	a.DoneAt = nTime(doneAt)
	return &a, nil
}

func (s *DB) CreateTelegramMessageAction(ctx context.Context, a *store.TelegramMessageAction) error {
	if a.Status == "" {
		a.Status = "pending"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO telegram_message_actions
		(id, chat_id, message_id, action, status, attempts, claimed_at, lease_until, created_at, done_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.ChatID, a.MessageID, a.Action, a.Status, a.Attempts,
		optTime(a.ClaimedAt), optTime(a.LeaseUntil), fmtTime(a.CreatedAt), optTime(a.DoneAt))
	return err
}

func (s *DB) ClaimTelegramMessageAction(ctx context.Context, now time.Time, lease time.Duration) (*store.TelegramMessageAction, error) {
	if lease <= 0 {
		lease = time.Minute
	}
	var claimed *store.TelegramMessageAction
	err := s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB)
		row := db.q().QueryRowContext(ctx, `SELECT `+messageActionCols+` FROM telegram_message_actions
			WHERE status = 'pending' OR (status = 'claimed' AND (lease_until IS NULL OR lease_until <= ?))
			ORDER BY created_at LIMIT 1`, fmtTime(now))
		a, err := scanMessageAction(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return store.ErrNotFound
			}
			return err
		}
		leaseUntil := now.Add(lease)
		res, err := db.q().ExecContext(ctx, `UPDATE telegram_message_actions
			SET status = 'claimed', claimed_at = ?, lease_until = ?, attempts = attempts + 1
			WHERE id = ? AND (status = 'pending' OR (status = 'claimed' AND (lease_until IS NULL OR lease_until <= ?)))`,
			fmtTime(now), fmtTime(leaseUntil), a.ID, fmtTime(now))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return store.ErrNotFound
		}
		a.Status = "claimed"
		a.ClaimedAt = &now
		a.LeaseUntil = &leaseUntil
		a.Attempts++
		claimed = a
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

func (s *DB) AckTelegramMessageAction(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE telegram_message_actions
		SET status = 'done', done_at = ?, claimed_at = NULL, lease_until = NULL
		WHERE id = ? AND status = 'claimed'`, fmtTime(now), id)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return true, nil
	}
	var status string
	err = s.q().QueryRowContext(ctx, `SELECT status FROM telegram_message_actions WHERE id = ?`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return status == "done", nil
}

func (s *DB) FailTelegramMessageAction(ctx context.Context, id string, now time.Time, maxAttempts int) (bool, error) {
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	res, err := s.q().ExecContext(ctx, `UPDATE telegram_message_actions
		SET status = CASE WHEN attempts >= ? THEN 'failed' ELSE 'pending' END,
			claimed_at = NULL, lease_until = NULL
		WHERE id = ? AND status = 'claimed'`, maxAttempts, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
