package sqlite

import (
	"context"
	"database/sql"
	"time"

	"avari-control-plane/internal/store"
)

const telegramBotLoginCols = `id, token_hash, poll_token_hash, status, user_id, telegram_user_id, created_at, expires_at, approved_at, consumed_at`

func scanTelegramBotLogin(sc interface{ Scan(...any) error }) (*store.TelegramBotLogin, error) {
	var item store.TelegramBotLogin
	var userID, tgID, approvedAt, consumedAt sql.NullString
	var createdAt, expiresAt string
	if err := sc.Scan(&item.ID, &item.TokenHash, &item.PollTokenHash, &item.Status, &userID, &tgID, &createdAt, &expiresAt, &approvedAt, &consumedAt); err != nil {
		return nil, err
	}
	item.UserID = ns(userID)
	item.TelegramUserID = ns(tgID)
	item.CreatedAt = parseTime(createdAt)
	item.ExpiresAt = parseTime(expiresAt)
	item.ApprovedAt = nTime(approvedAt)
	item.ConsumedAt = nTime(consumedAt)
	return &item, nil
}

func (s *DB) CreateTelegramBotLogin(ctx context.Context, req *store.TelegramBotLogin) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO telegram_bot_login_requests
		(id, token_hash, poll_token_hash, status, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		req.ID, req.TokenHash, req.PollTokenHash, req.Status, fmtTime(req.CreatedAt), fmtTime(req.ExpiresAt))
	return err
}

func (s *DB) getTelegramBotLogin(ctx context.Context, where string, arg any) (*store.TelegramBotLogin, error) {
	row := s.q().QueryRowContext(ctx, `SELECT `+telegramBotLoginCols+` FROM telegram_bot_login_requests WHERE `+where+` = ?`, arg)
	item, err := scanTelegramBotLogin(row)
	if err != nil {
		return nil, mapErr(err)
	}
	return item, nil
}

func (s *DB) GetTelegramBotLoginByTokenHash(ctx context.Context, hash string) (*store.TelegramBotLogin, error) {
	return s.getTelegramBotLogin(ctx, "token_hash", hash)
}

func (s *DB) GetTelegramBotLoginByPollTokenHash(ctx context.Context, hash string) (*store.TelegramBotLogin, error) {
	return s.getTelegramBotLogin(ctx, "poll_token_hash", hash)
}

func (s *DB) ApproveTelegramBotLogin(ctx context.Context, id, userID, telegramUserID string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE telegram_bot_login_requests
		SET status = 'approved', user_id = ?, telegram_user_id = ?, approved_at = ?
		WHERE id = ? AND status = 'pending' AND expires_at > ?`,
		userID, telegramUserID, fmtTime(now), id, fmtTime(now))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *DB) CancelTelegramBotLogin(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE telegram_bot_login_requests
		SET status = 'cancelled'
		WHERE id = ? AND status = 'pending' AND expires_at > ?`, id, fmtTime(now))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *DB) ConsumeTelegramBotLogin(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE telegram_bot_login_requests
		SET status = 'consumed', consumed_at = ?
		WHERE id = ? AND status = 'approved' AND expires_at > ?`,
		fmtTime(now), id, fmtTime(now))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
