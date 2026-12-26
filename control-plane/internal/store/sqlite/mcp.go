package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"avari-control-plane/internal/store"
)

const mcpTokenCols = `id, user_id, name, token_hash, created_at, expires_at, revoked_at, last_used_at`
const mcpActionCols = `id, user_id, token_id, tool, client_request_id, params_json, params_digest, summary, status, created_at, expires_at, decided_at, decided_by, result_profile_id, result_operation_id, error_code, error_message`

func scanMCPToken(sc interface{ Scan(...any) error }) (*store.MCPToken, error) {
	var t store.MCPToken
	var created, expires string
	var revoked, lastUsed sql.NullString
	if err := sc.Scan(&t.ID, &t.UserID, &t.Name, &t.TokenHash, &created, &expires, &revoked, &lastUsed); err != nil {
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
	var decidedAt, decidedBy, profileID, opID, errCode, errMsg sql.NullString
	if err := sc.Scan(&a.ID, &a.UserID, &a.TokenID, &a.Tool, &a.ClientRequestID, &a.ParamsJSON, &a.ParamsDigest, &a.Summary, &a.Status, &created, &expires, &decidedAt, &decidedBy, &profileID, &opID, &errCode, &errMsg); err != nil {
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
	return &a, nil
}

func (s *DB) CreateMCPToken(ctx context.Context, t *store.MCPToken) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO mcp_tokens(`+mcpTokenCols+`) VALUES(?,?,?,?,?,?,?,?)`,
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

func (s *DB) TouchMCPToken(ctx context.Context, id string, at time.Time) error {
	_, err := s.q().ExecContext(ctx, `UPDATE mcp_tokens SET last_used_at=? WHERE id=?`, fmtTime(at), id)
	return err
}

func (s *DB) ExpireMCPActionsForToken(ctx context.Context, tokenID string, now time.Time) error {
	_, err := s.q().ExecContext(ctx, `UPDATE mcp_actions SET status='expired', decided_at=?, decided_by='system' WHERE token_id=? AND status='pending'`, fmtTime(now), tokenID)
	return err
}

func (s *DB) CreateMCPAction(ctx context.Context, a *store.MCPAction) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO mcp_actions(`+mcpActionCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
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

func (s *DB) ListMCPActions(ctx context.Context, userID, status string, limit int) ([]store.MCPAction, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	where := []string{"user_id=?"}
	args := []any{userID}
	if status != "" {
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
