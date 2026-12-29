package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"avari-control-plane/internal/store"
)

const mcpTokenCols = `id, user_id, name, token_hash, created_at, expires_at, revoked_at, last_used_at, call_count`
const mcpActionCols = `id, user_id, token_id, tool, client_request_id, params_json, params_digest, summary, status, created_at, expires_at, decided_at, decided_by, result_profile_id, result_operation_id, error_code, error_message, notified_at`

func scanMCPToken(sc interface{ Scan(...any) error }) (*store.MCPToken, error) {
	var t store.MCPToken
	var created, expires string
	var revoked, lastUsed sql.NullString
	if err := sc.Scan(&t.ID, &t.UserID, &t.Name, &t.TokenHash, &created, &expires, &revoked, &lastUsed, &t.CallCount); err != nil {
		return nil, err
	}
	t.CreatedAt = parseTime(created)
	t.ExpiresAt = parseTime(expires)
	t.RevokedAt = nTime(revoked)
	t.LastUsedAt = nTime(lastUsed)
	return &t, nil
}

func scanMCPAction(sc interface{ Scan(...any) error }) (*store.MCPAction, error) {
	var a store.MCPAction
	var created, expires string
	var decidedAt, decidedBy, profileID, opID, errCode, errMsg, notifiedAt sql.NullString
	if err := sc.Scan(&a.ID, &a.UserID, &a.TokenID, &a.Tool, &a.ClientRequestID, &a.ParamsJSON, &a.ParamsDigest, &a.Summary, &a.Status, &created, &expires, &decidedAt, &decidedBy, &profileID, &opID, &errCode, &errMsg, &notifiedAt); err != nil {
		return nil, err
	}
	a.CreatedAt = parseTime(created)
	a.ExpiresAt = parseTime(expires)
	a.DecidedAt = nTime(decidedAt)
	a.DecidedBy = decidedBy.String
	a.ResultProfileID = profileID.String
	a.ResultOperationID = opID.String
	a.ErrorCode = errCode.String
	a.ErrorMessage = errMsg.String
	a.NotifiedAt = nTime(notifiedAt)
	return &a, nil
}

func (s *DB) CreateMCPToken(ctx context.Context, t *store.MCPToken) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO mcp_tokens(id, user_id, name, token_hash, created_at, expires_at, revoked_at, last_used_at) VALUES(?,?,?,?,?,?,?,?)`,
		t.ID, t.UserID, t.Name, t.TokenHash, fmtTime(t.CreatedAt), fmtTime(t.ExpiresAt), optTime(t.RevokedAt), optTime(t.LastUsedAt))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return store.ErrConflict
		}
		return err
	}
	return nil
}

func (s *DB) ListMCPTokens(ctx context.Context, userID string) ([]store.MCPToken, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT `+mcpTokenCols+` FROM mcp_tokens WHERE user_id=? ORDER BY created_at DESC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.MCPToken{}
	for rows.Next() {
		t, err := scanMCPToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

func (s *DB) GetMCPTokenByID(ctx context.Context, userID, id string) (*store.MCPToken, error) {
	t, err := scanMCPToken(s.q().QueryRowContext(ctx, `SELECT `+mcpTokenCols+` FROM mcp_tokens WHERE user_id=? AND id=?`, userID, id))
	return t, mapErr(err)
}

func (s *DB) GetMCPTokenByHash(ctx context.Context, hash string) (*store.MCPToken, error) {
	t, err := scanMCPToken(s.q().QueryRowContext(ctx, `SELECT `+mcpTokenCols+` FROM mcp_tokens WHERE token_hash=?`, hash))
	return t, mapErr(err)
}

// RevokeMCPToken отзывает токен владельца. false означает, что токен не найден.
func (s *DB) RevokeMCPToken(ctx context.Context, userID, id string, now time.Time) (bool, error) {
	existing, err := s.GetMCPTokenByID(ctx, userID, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if existing.RevokedAt != nil {
		return true, nil
	}
	if _, err := s.q().ExecContext(ctx, `UPDATE mcp_tokens SET revoked_at=? WHERE id=? AND user_id=? AND revoked_at IS NULL`, fmtTime(now), id, userID); err != nil {
		return false, err
	}
	if err := s.ExpireMCPActionsForToken(ctx, id, now); err != nil {
		return false, err
	}
	return true, nil
}

func (s *DB) RevokeMCPTokenByID(ctx context.Context, id string, now time.Time) (bool, error) {
	existing, err := scanMCPToken(s.q().QueryRowContext(ctx, `SELECT `+mcpTokenCols+` FROM mcp_tokens WHERE id=?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if existing.RevokedAt == nil {
		if _, err := s.q().ExecContext(ctx, `UPDATE mcp_tokens SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, fmtTime(now), id); err != nil {
			return false, err
		}
	}
	if err := s.ExpireMCPActionsForToken(ctx, id, now); err != nil {
		return false, err
	}
	return true, nil
}

func (s *DB) TouchMCPToken(ctx context.Context, id string, at time.Time) error {
	_, err := s.q().ExecContext(ctx, `UPDATE mcp_tokens SET last_used_at=?, call_count=call_count+1 WHERE id=?`, fmtTime(at), id)
	return err
}

func (s *DB) ExpireMCPActionsForToken(ctx context.Context, tokenID string, now time.Time) error {
	_, err := s.q().ExecContext(ctx, `UPDATE mcp_actions SET status='expired', decided_at=?, decided_by='system' WHERE token_id=? AND status='pending'`, fmtTime(now), tokenID)
	return err
}

func (s *DB) CreateMCPAction(ctx context.Context, a *store.MCPAction) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO mcp_actions(id, user_id, token_id, tool, client_request_id, params_json, params_digest, summary, status, created_at, expires_at, decided_at, decided_by, result_profile_id, result_operation_id, error_code, error_message) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.UserID, a.TokenID, a.Tool, a.ClientRequestID, a.ParamsJSON, a.ParamsDigest, a.Summary, a.Status,
		fmtTime(a.CreatedAt), fmtTime(a.ExpiresAt), optTime(a.DecidedAt), a.DecidedBy, a.ResultProfileID, a.ResultOperationID, a.ErrorCode, a.ErrorMessage)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return store.ErrConflict
		}
		return err
	}
	return nil
}

func (s *DB) GetMCPAction(ctx context.Context, id string) (*store.MCPAction, error) {
	a, err := scanMCPAction(s.q().QueryRowContext(ctx, `SELECT `+mcpActionCols+` FROM mcp_actions WHERE id=?`, id))
	return a, mapErr(err)
}

func (s *DB) GetMCPActionByClientRequestID(ctx context.Context, userID, requestID string) (*store.MCPAction, error) {
	a, err := scanMCPAction(s.q().QueryRowContext(ctx, `SELECT `+mcpActionCols+` FROM mcp_actions WHERE user_id=? AND client_request_id=?`, userID, requestID))
	return a, mapErr(err)
}

// ListMCPActions — read-only список заявок с эффективным статусом на момент now.
// Просроченные pending-строки проецируются как expired без записи в БД;
// фильтр статуса применяется до LIMIT, поэтому пагинация сохраняет семантику.
func (s *DB) ListMCPActions(ctx context.Context, userID, status string, limit int, now time.Time) ([]store.MCPAction, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	nowTS := fmtTime(now)
	where := []string{"user_id=?"}
	args := []any{userID}
	switch status {
	case "":
	case "pending":
		where = append(where, "status='pending' AND expires_at>?")
		args = append(args, nowTS)
	case "expired":
		where = append(where, "(status='expired' OR (status='pending' AND expires_at<=?))")
		args = append(args, nowTS)
	default:
		where = append(where, "status=?")
		args = append(args, status)
	}
	args = append(args, limit)
	rows, err := s.q().QueryContext(ctx, `SELECT `+mcpActionCols+` FROM mcp_actions WHERE `+strings.Join(where, " AND ")+` ORDER BY created_at DESC, id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.MCPAction{}
	for rows.Next() {
		a, err := scanMCPAction(rows)
		if err != nil {
			return nil, err
		}
		if a.Status == "pending" && !a.ExpiresAt.After(now) {
			a.Status = "expired"
			d := now
			a.DecidedAt = &d
			a.DecidedBy = "system"
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (s *DB) CountPendingMCPActions(ctx context.Context, userID string, now time.Time) (int, error) {
	var n int
	err := s.q().QueryRowContext(ctx, `SELECT COUNT(1) FROM mcp_actions WHERE user_id=? AND status='pending' AND expires_at>?`, userID, fmtTime(now)).Scan(&n)
	return n, err
}

func (s *DB) ExpireOverdueMCPActions(ctx context.Context, userID string, now time.Time) error {
	_, err := s.q().ExecContext(ctx,
		`UPDATE mcp_actions SET status='expired', decided_at=?, decided_by='system' WHERE user_id=? AND status='pending' AND expires_at<=?`,
		fmtTime(now), userID, fmtTime(now))
	return err
}

func (s *DB) ExpireOverdueMCPActionsAll(ctx context.Context, now time.Time) error {
	_, err := s.q().ExecContext(ctx,
		`UPDATE mcp_actions SET status='expired', decided_at=?, decided_by='system' WHERE status='pending' AND expires_at<=?`,
		fmtTime(now), fmtTime(now))
	return err
}

// ResolveMCPAction атомарно переводит действие из fromStatus в toStatus.
// false означает, что состояние уже изменилось (гонка/повтор).
func (s *DB) ResolveMCPAction(ctx context.Context, id, fromStatus, toStatus, decidedBy string, now time.Time, profileID, operationID, errorCode, errorMessage string) (bool, error) {
	res, err := s.q().ExecContext(ctx,
		`UPDATE mcp_actions SET status=?, decided_at=?, decided_by=?, result_profile_id=?, result_operation_id=?, error_code=?, error_message=? WHERE id=? AND status=?`,
		toStatus, fmtTime(now), decidedBy, profileID, operationID, errorCode, errorMessage, id, fromStatus)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *DB) ListAdminMCPTokens(ctx context.Context, now time.Time) ([]store.MCPAdminToken, error) {
	nowTS := fmtTime(now)
	rows, err := s.q().QueryContext(ctx, `
SELECT t.id, t.user_id, u.login, u.role, u.status, t.name, t.created_at, t.expires_at, t.revoked_at, t.last_used_at, t.call_count,
  (SELECT COUNT(1) FROM mcp_actions a WHERE a.token_id=t.id),
  (SELECT COUNT(1) FROM mcp_actions a WHERE a.token_id=t.id AND a.status='pending' AND a.expires_at>?),
  (SELECT COUNT(1) FROM mcp_actions a WHERE a.token_id=t.id AND a.status='accepted'),
  (SELECT COUNT(1) FROM mcp_actions a WHERE a.token_id=t.id AND a.status='failed'),
  (SELECT COUNT(1) FROM mcp_actions a WHERE a.token_id=t.id AND a.status='rejected'),
  (SELECT COUNT(1) FROM mcp_actions a WHERE a.token_id=t.id AND (a.status='expired' OR (a.status='pending' AND a.expires_at<=?)))
FROM mcp_tokens t JOIN users u ON u.id=t.user_id
ORDER BY t.created_at DESC, t.id DESC`, nowTS, nowTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.MCPAdminToken{}
	for rows.Next() {
		var t store.MCPAdminToken
		var created, expires string
		var revoked, lastUsed sql.NullString
		if err := rows.Scan(&t.ID, &t.UserID, &t.Login, &t.UserRole, &t.UserStatus, &t.Name, &created, &expires, &revoked, &lastUsed, &t.CallCount,
			&t.ActionsTotal, &t.ActionsPending, &t.ActionsAccepted, &t.ActionsFailed, &t.ActionsRejected, &t.ActionsExpired); err != nil {
			return nil, err
		}
		t.CreatedAt = parseTime(created)
		t.ExpiresAt = parseTime(expires)
		t.RevokedAt = nTime(revoked)
		t.LastUsedAt = nTime(lastUsed)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *DB) CountMCPUsageSince(ctx context.Context, since time.Time) (calls int, actions int, err error) {
	sinceTS := fmtTime(since)
	if err = s.q().QueryRowContext(ctx, `SELECT COUNT(1) FROM audit_events WHERE action='mcp_agent.call' AND at>=?`, sinceTS).Scan(&calls); err != nil {
		return 0, 0, err
	}
	if err = s.q().QueryRowContext(ctx, `SELECT COUNT(1) FROM mcp_actions WHERE created_at>=?`, sinceTS).Scan(&actions); err != nil {
		return 0, 0, err
	}
	return calls, actions, nil
}

func (s *DB) MCPToolUsage(ctx context.Context) ([]store.MCPToolUsage, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT target_id, COUNT(1) FROM audit_events WHERE action='mcp_agent.call' GROUP BY target_id ORDER BY COUNT(1) DESC, target_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.MCPToolUsage{}
	for rows.Next() {
		var u store.MCPToolUsage
		if err := rows.Scan(&u.Tool, &u.Calls); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ClaimMCPConfirmation выдаёт одну pending-заявку привязанному к Telegram
// пользователю и атомарно помечает её как отправленную в чат.
func (s *DB) ClaimMCPConfirmation(ctx context.Context, now time.Time) (*store.MCPAction, string, error) {
	db := s
	var tx *sql.Tx
	if s.tx == nil {
		started, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, "", err
		}
		tx = started
		db = &DB{db: s.db, tx: tx}
		defer func() {
			if tx != nil {
				_ = tx.Rollback()
			}
		}()
	}
	nowTS := fmtTime(now)
	row := db.q().QueryRowContext(ctx, `
SELECT a.id, u.telegram_user_id
FROM mcp_actions a JOIN users u ON u.id=a.user_id
WHERE a.status='pending' AND a.expires_at>? AND a.notified_at IS NULL
  AND u.status='active' AND u.telegram_user_id IS NOT NULL AND u.telegram_user_id != ''
ORDER BY a.created_at ASC, a.id ASC LIMIT 1`, nowTS)
	var id, tgID string
	if err := row.Scan(&id, &tgID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", store.ErrNotFound
		}
		return nil, "", err
	}
	res, err := db.q().ExecContext(ctx, `UPDATE mcp_actions SET notified_at=? WHERE id=? AND notified_at IS NULL`, nowTS, id)
	if err != nil {
		return nil, "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, "", store.ErrConflict
	}
	action, err := scanMCPAction(db.q().QueryRowContext(ctx, `SELECT `+mcpActionCols+` FROM mcp_actions WHERE id=?`, id))
	if err != nil {
		return nil, "", err
	}
	if tx != nil {
		if err := tx.Commit(); err != nil {
			return nil, "", err
		}
		tx = nil
	}
	return action, tgID, nil
}
