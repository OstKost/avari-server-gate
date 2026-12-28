package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"avari-control-plane/internal/store"
	"avari-control-plane/migrations"
)

type DB struct {
	db *sql.DB
	tx *sql.Tx
}

type execQuerier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *DB) q() execQuerier {
	if s.tx != nil {
		return s.tx
	}
	return s.db
}

// Open открывает SQLite в WAL-режиме. Путь может быть файлом или :memory:.
func Open(path string) (*DB, error) {
	dsn := path
	if !strings.HasPrefix(path, "file:") {
		if path == ":memory:" {
			dsn = "file:cp-mem-" + fmt.Sprint(time.Now().UnixNano()) + "?mode=memory&cache=shared"
		} else {
			dsn = "file:" + path
		}
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	dsn += sep + "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return &DB{db: db}, nil
}

func (s *DB) Close() error {
	if s.tx != nil {
		return nil
	}
	return s.db.Close()
}

func (s *DB) WithTx(ctx context.Context, fn func(tx store.Store) error) error {
	if s.tx != nil {
		return fn(s)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	txDB := &DB{db: s.db, tx: tx}
	if err := fn(txDB); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *DB) Migrate(ctx context.Context) error {
	if _, err := s.q().ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return err
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	for _, name := range files {
		version := strings.TrimSuffix(name, filepath.Ext(name))
		var n int
		if err := s.q().QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, version).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		body, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			return err
		}
		if _, err := s.q().ExecContext(ctx, string(body)); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := s.q().ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (?, ?)`, version, fmtTime(time.Now())); err != nil {
			return err
		}
	}
	if err := s.backfillProfileTechnicalNames(ctx); err != nil {
		return fmt.Errorf("backfill profile technical names: %w", err)
	}
	return nil
}

// --- helpers ---

func fmtTime(t time.Time) string {
	// Фиксированная ширина nanoseconds обеспечивает корректное лексикографическое
	// сравнение RFC3339-строк в SQL (expires_at > ?, lease_until < ?).
	return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

func parseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t, _ = time.Parse(time.RFC3339, s)
	}
	return t
}

func ns(ss sql.NullString) *string {
	if !ss.Valid {
		return nil
	}
	v := ss.String
	return &v
}

func optStr(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func optTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return fmtTime(*t)
}

func nTime(ss sql.NullString) *time.Time {
	if !ss.Valid || ss.String == "" {
		return nil
	}
	t := parseTime(ss.String)
	return &t
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func mapErr(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	return err
}

// --- users ---

const userCols = `id, login, password_hash, role, billing_role, status, telegram_user_id, telegram_username, telegram_linked_at, quota_override_json, revision, last_login_at, created_at, updated_at, cabinet_first_seen_at, tma_first_seen_at`

func scanUser(sc interface{ Scan(...any) error }) (*store.User, error) {
	var u store.User
	var tgID, tgName, tgAt, lastLogin, cabinetSeen, tmaSeen sql.NullString
	var quota sql.NullString
	var rev int64
	var created, updated string
	err := sc.Scan(&u.ID, &u.Login, &u.PasswordHash, &u.Role, &u.BillingRole, &u.Status, &tgID, &tgName, &tgAt, &quota, &rev, &lastLogin, &created, &updated, &cabinetSeen, &tmaSeen)
	if err != nil {
		return nil, err
	}
	if u.BillingRole == "" {
		u.BillingRole = "standard"
	}
	u.TelegramUserID = ns(tgID)
	u.TelegramUsername = ns(tgName)
	u.TelegramLinkedAt = nTime(tgAt)
	u.QuotaOverrideJSON = quota.String
	u.Revision = rev
	u.LastLoginAt = nTime(lastLogin)
	u.CabinetFirstSeenAt = nTime(cabinetSeen)
	u.TMAFirstSeenAt = nTime(tmaSeen)
	u.CreatedAt = parseTime(created)
	u.UpdatedAt = parseTime(updated)
	return &u, nil
}

func (s *DB) RegisterUser(ctx context.Context, u *store.User, reg *store.Registration) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		_, err := tx.(*DB).q().ExecContext(ctx, `INSERT INTO registration_requests
			(id, user_id, login, note, telegram_username, telegram_user_id, status, submitted_at, bootstrap_status)
			VALUES (?,?,?,?,?,?,?,?,?)`,
			reg.ID, reg.UserID, reg.Login, optStr(reg.Note), optStr(reg.TelegramUsername), optStr(reg.TelegramUserID),
			reg.Status, fmtTime(reg.SubmittedAt), reg.BootstrapStatus)
		return err
	})
}

func (s *DB) CreateUser(ctx context.Context, u *store.User) error {
	if u.BillingRole == "" {
		u.BillingRole = "standard"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO users
		(id, login, password_hash, role, billing_role, status, telegram_user_id, telegram_username, telegram_linked_at, quota_override_json, revision, last_login_at, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		u.ID, u.Login, u.PasswordHash, u.Role, u.BillingRole, u.Status, optStr(u.TelegramUserID), optStr(u.TelegramUsername),
		optTime(u.TelegramLinkedAt), u.QuotaOverrideJSON, maxRev(u.Revision), optTime(u.LastLoginAt), fmtTime(u.CreatedAt), fmtTime(u.UpdatedAt))
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
		return store.ErrConflict
	}
	return err
}

func maxRev(r int64) int64 {
	if r < 1 {
		return 1
	}
	return r
}

func (s *DB) GetUserByID(ctx context.Context, id string) (*store.User, error) {
	u, err := scanUser(s.q().QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
	return u, mapErr(err)
}

func (s *DB) GetUserByLogin(ctx context.Context, login string) (*store.User, error) {
	u, err := scanUser(s.q().QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE login = ?`, login))
	return u, mapErr(err)
}

func (s *DB) GetUserByTelegramID(ctx context.Context, tgID string) (*store.User, error) {
	u, err := scanUser(s.q().QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE telegram_user_id = ?`, tgID))
	return u, mapErr(err)
}

func (s *DB) UpdateUser(ctx context.Context, u *store.User, expectedRevision int64) error {
	if u.BillingRole == "" {
		u.BillingRole = "standard"
	}
	res, err := s.q().ExecContext(ctx, `UPDATE users SET login=?, password_hash=?, role=?, billing_role=?, status=?, telegram_user_id=?, telegram_username=?, telegram_linked_at=?, quota_override_json=?, revision=?, updated_at=? WHERE id=? AND revision=?`,
		u.Login, u.PasswordHash, u.Role, u.BillingRole, u.Status, optStr(u.TelegramUserID), optStr(u.TelegramUsername), optTime(u.TelegramLinkedAt), u.QuotaOverrideJSON, u.Revision, fmtTime(u.UpdatedAt), u.ID, expectedRevision)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return store.ErrConflict
		}
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return store.ErrRevisionConflict
	}
	return nil
}

func (s *DB) UpdateUserLogin(ctx context.Context, id string, at time.Time) error {
	_, err := s.q().ExecContext(ctx, `UPDATE users SET last_login_at=?, updated_at=? WHERE id=?`, fmtTime(at), fmtTime(at), id)
	return err
}

// MarkUserFirstVisit атомарно фиксирует первый вход пользователя в указанную
// поверхность (cabinet|tma). Возвращает true только для самого первого вызова:
// последующие вызовы видят уже заполненную колонку и ничего не меняют.
func (s *DB) MarkUserFirstVisit(ctx context.Context, userID, surface string, at time.Time) (bool, error) {
	var col string
	switch surface {
	case "cabinet":
		col = "cabinet_first_seen_at"
	case "tma":
		col = "tma_first_seen_at"
	default:
		return false, errors.New("invalid visit surface")
	}
	res, err := s.q().ExecContext(ctx, `UPDATE users SET `+col+`=? WHERE id=? AND `+col+` IS NULL`, fmtTime(at), userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *DB) LinkTelegram(ctx context.Context, userID, tgID, username string, at time.Time) error {
	var existing sql.NullString
	err := s.q().QueryRowContext(ctx, `SELECT id FROM users WHERE telegram_user_id = ? AND id <> ?`, tgID, userID).Scan(&existing)
	if err == nil {
		return store.ErrConflict
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	res, err := s.q().ExecContext(ctx, `UPDATE users SET telegram_user_id=?, telegram_username=?, telegram_linked_at=?, updated_at=? WHERE id=?`,
		tgID, username, fmtTime(at), fmtTime(at), userID)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return store.ErrConflict
		}
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *DB) UnlinkTelegram(ctx context.Context, userID string, now time.Time) error {
	res, err := s.q().ExecContext(ctx, `UPDATE users SET telegram_user_id=NULL, telegram_username=NULL, telegram_linked_at=NULL, updated_at=? WHERE id=? AND telegram_user_id IS NOT NULL`, fmtTime(now), userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *DB) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.q().QueryRowContext(ctx, `SELECT COUNT(1) FROM users`).Scan(&n)
	return n, err
}

func likePattern(query string) string {
	q := strings.ToLower(strings.TrimSpace(query))
	q = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
	return "%" + q + "%"
}

func (s *DB) ListUsers(ctx context.Context, f store.UserFilter) ([]store.User, string, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 20
	}
	where := []string{"1=1"}
	args := []any{}
	if f.Role != "" {
		where = append(where, "role = ?")
		args = append(args, f.Role)
	}
	if f.Status != "" {
		where = append(where, "status = ?")
		args = append(args, f.Status)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		pattern := likePattern(q)
		where = append(where, `(LOWER(login) LIKE ? ESCAPE '\' OR LOWER(COALESCE(telegram_username,'')) LIKE ? ESCAPE '\' OR COALESCE(telegram_user_id,'') LIKE ? ESCAPE '\' OR LOWER(id) LIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern, pattern, pattern)
	}
	if f.Cursor != "" {
		where = append(where, "id > ?")
		args = append(args, f.Cursor)
	}
	args = append(args, f.Limit+1)
	rows, err := s.q().QueryContext(ctx, `SELECT `+userCols+` FROM users WHERE `+strings.Join(where, " AND ")+` ORDER BY id LIMIT ?`, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []store.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, *u)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > f.Limit {
		out = out[:f.Limit]
		next = out[len(out)-1].ID
	}
	return out, next, nil
}

// --- registrations ---

const regCols = `id, user_id, login, note, telegram_username, telegram_user_id, status, reason, decided_by, submitted_at, decided_at, bootstrap_status, bootstrap_profile_id, bootstrap_operation_id, bootstrap_reason`

func scanReg(sc interface{ Scan(...any) error }) (*store.Registration, error) {
	var r store.Registration
	var note, tgName, tgID, reason, decidedBy, decidedAt, bProf, bOp, bReason sql.NullString
	var submitted string
	err := sc.Scan(&r.ID, &r.UserID, &r.Login, &note, &tgName, &tgID, &r.Status, &reason, &decidedBy, &submitted, &decidedAt, &r.BootstrapStatus, &bProf, &bOp, &bReason)
	if err != nil {
		return nil, err
	}
	r.Note, r.TelegramUsername, r.TelegramUserID, r.Reason, r.DecidedBy = ns(note), ns(tgName), ns(tgID), ns(reason), ns(decidedBy)
	r.SubmittedAt = parseTime(submitted)
	r.DecidedAt = nTime(decidedAt)
	r.BootstrapProfileID, r.BootstrapOperationID, r.BootstrapReason = ns(bProf), ns(bOp), ns(bReason)
	return &r, nil
}

func (s *DB) GetRegistration(ctx context.Context, id string) (*store.Registration, error) {
	r, err := scanReg(s.q().QueryRowContext(ctx, `SELECT `+regCols+` FROM registration_requests WHERE id = ?`, id))
	return r, mapErr(err)
}

func (s *DB) GetRegistrationByUserID(ctx context.Context, userID string) (*store.Registration, error) {
	r, err := scanReg(s.q().QueryRowContext(ctx, `SELECT `+regCols+` FROM registration_requests WHERE user_id = ? ORDER BY submitted_at DESC LIMIT 1`, userID))
	return r, mapErr(err)
}

func (s *DB) ListRegistrations(ctx context.Context, status, query, cursor string, limit int) ([]store.Registration, string, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	where := []string{"1=1"}
	args := []any{}
	if status != "" {
		where = append(where, "status = ?")
		args = append(args, status)
	}
	if q := strings.TrimSpace(query); q != "" {
		pattern := likePattern(q)
		where = append(where, `(LOWER(login) LIKE ? ESCAPE '\' OR LOWER(COALESCE(note,'')) LIKE ? ESCAPE '\' OR LOWER(COALESCE(telegram_username,'')) LIKE ? ESCAPE '\' OR COALESCE(telegram_user_id,'') LIKE ? ESCAPE '\' OR LOWER(id) LIKE ? ESCAPE '\' OR LOWER(COALESCE(reason,'')) LIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern, pattern, pattern, pattern, pattern)
	}
	if cursor != "" {
		where = append(where, "id > ?")
		args = append(args, cursor)
	}
	args = append(args, limit+1)
	rows, err := s.q().QueryContext(ctx, `SELECT `+regCols+` FROM registration_requests WHERE `+strings.Join(where, " AND ")+` ORDER BY id LIMIT ?`, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []store.Registration
	for rows.Next() {
		r, err := scanReg(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, *r)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[len(out)-1].ID
	}
	return out, next, nil
}

func (s *DB) CountPendingRegistrations(ctx context.Context) (int, error) {
	var n int
	err := s.q().QueryRowContext(ctx, `SELECT COUNT(1) FROM registration_requests WHERE status='pending'`).Scan(&n)
	return n, err
}

func (s *DB) DecideRegistration(ctx context.Context, id string, approve bool, reason, adminID string, now time.Time) (*store.Registration, error) {
	status := "rejected"
	if approve {
		status = "approved"
	}
	res, err := s.q().ExecContext(ctx, `UPDATE registration_requests SET status=?, reason=?, decided_by=?, decided_at=? WHERE id=? AND status='pending'`,
		status, reason, adminID, fmtTime(now), id)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		if _, gerr := s.GetRegistration(ctx, id); gerr != nil {
			return nil, gerr
		}
		return nil, store.ErrConflict
	}
	return s.GetRegistration(ctx, id)
}

func (s *DB) UpdateRegistrationBootstrap(ctx context.Context, id, status, profileID, operationID, reason string, now time.Time) error {
	res, err := s.q().ExecContext(ctx, `UPDATE registration_requests SET bootstrap_status=?, bootstrap_profile_id=?, bootstrap_operation_id=?, bootstrap_reason=? WHERE id=?`,
		status, nullable(profileID), nullable(operationID), nullable(reason), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// --- passkeys ---

func (s *DB) CreatePasskey(ctx context.Context, p *store.Passkey) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO passkeys (id, user_id, credential_id, public_key, sign_count, label, created_at, last_used_at) VALUES (?,?,?,?,?,?,?,?)`,
		p.ID, p.UserID, p.CredentialID, p.PublicKey, p.SignCount, p.Label, fmtTime(p.CreatedAt), optTime(p.LastUsedAt))
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
		return store.ErrConflict
	}
	return err
}

func scanPasskey(sc interface{ Scan(...any) error }) (*store.Passkey, error) {
	var p store.Passkey
	var created string
	var last sql.NullString
	if err := sc.Scan(&p.ID, &p.UserID, &p.CredentialID, &p.PublicKey, &p.SignCount, &p.Label, &created, &last); err != nil {
		return nil, err
	}
	p.CreatedAt = parseTime(created)
	p.LastUsedAt = nTime(last)
	return &p, nil
}

func (s *DB) ListPasskeys(ctx context.Context, userID string) ([]store.Passkey, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT id, user_id, credential_id, public_key, sign_count, label, created_at, last_used_at FROM passkeys WHERE user_id=? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Passkey
	for rows.Next() {
		p, err := scanPasskey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *DB) CountPasskeys(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.q().QueryRowContext(ctx, `SELECT COUNT(1) FROM passkeys WHERE user_id=?`, userID).Scan(&n)
	return n, err
}

func (s *DB) GetPasskeyByCredentialID(ctx context.Context, credID string) (*store.Passkey, error) {
	p, err := scanPasskey(s.q().QueryRowContext(ctx, `SELECT id, user_id, credential_id, public_key, sign_count, label, created_at, last_used_at FROM passkeys WHERE credential_id=?`, credID))
	return p, mapErr(err)
}

func (s *DB) GetPasskeyByID(ctx context.Context, id string) (*store.Passkey, error) {
	p, err := scanPasskey(s.q().QueryRowContext(ctx, `SELECT id, user_id, credential_id, public_key, sign_count, label, created_at, last_used_at FROM passkeys WHERE id=?`, id))
	return p, mapErr(err)
}

func (s *DB) UpdatePasskeyUsage(ctx context.Context, id string, signCount int64, at time.Time) error {
	_, err := s.q().ExecContext(ctx, `UPDATE passkeys SET sign_count=?, last_used_at=? WHERE id=?`, signCount, fmtTime(at), id)
	return err
}

func (s *DB) DeletePasskey(ctx context.Context, userID, id string) (bool, error) {
	res, err := s.q().ExecContext(ctx, `DELETE FROM passkeys WHERE id=? AND user_id=?`, id, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *DB) CreatePasskeyChallenge(ctx context.Context, c *store.PasskeyChallenge) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO passkey_challenges (id, user_id, kind, challenge, expires_at, used_at, created_at) VALUES (?,?,?,?,?,?,?)`,
		c.ID, optStr(c.UserID), c.Kind, c.Challenge, fmtTime(c.ExpiresAt), optTime(c.UsedAt), fmtTime(c.CreatedAt))
	return err
}

func (s *DB) GetPasskeyChallenge(ctx context.Context, id string) (*store.PasskeyChallenge, error) {
	var c store.PasskeyChallenge
	var uid, used sql.NullString
	var exp, created string
	err := s.q().QueryRowContext(ctx, `SELECT id, user_id, kind, challenge, expires_at, used_at, created_at FROM passkey_challenges WHERE id=?`, id).
		Scan(&c.ID, &uid, &c.Kind, &c.Challenge, &exp, &used, &created)
	if err != nil {
		return nil, mapErr(err)
	}
	c.UserID = ns(uid)
	c.ExpiresAt = parseTime(exp)
	c.UsedAt = nTime(used)
	c.CreatedAt = parseTime(created)
	return &c, nil
}

func (s *DB) MarkPasskeyChallengeUsed(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE passkey_challenges SET used_at=? WHERE id=? AND used_at IS NULL`, fmtTime(now), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// --- sessions ---

func scanSession(sc interface{ Scan(...any) error }) (*store.Session, error) {
	var ss store.Session
	var revoked, lastSeen, ip, ua sql.NullString
	var authTime, expires, created string
	err := sc.Scan(&ss.ID, &ss.UserID, &ss.FamilyID, &ss.CSRFHash, &authTime, &expires, &revoked, &ip, &ua, &created, &lastSeen)
	if err != nil {
		return nil, err
	}
	ss.AuthTime = parseTime(authTime)
	ss.ExpiresAt = parseTime(expires)
	ss.RevokedAt = nTime(revoked)
	ss.IP, ss.UserAgent = ip.String, ua.String
	ss.CreatedAt = parseTime(created)
	ss.LastSeenAt = nTime(lastSeen)
	return &ss, nil
}

func (s *DB) CreateSessionWithRefresh(ctx context.Context, sess *store.Session, rt *store.RefreshToken) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		q := tx.(*DB).q()
		_, err := q.ExecContext(ctx, `INSERT INTO sessions (id, user_id, family_id, csrf_hash, auth_time, expires_at, revoked_at, ip, user_agent, created_at, last_seen_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
			sess.ID, sess.UserID, sess.FamilyID, sess.CSRFHash, fmtTime(sess.AuthTime), fmtTime(sess.ExpiresAt), optTime(sess.RevokedAt), sess.IP, sess.UserAgent, fmtTime(sess.CreatedAt), optTime(sess.LastSeenAt))
		if err != nil {
			return err
		}
		_, err = q.ExecContext(ctx, `INSERT INTO refresh_tokens (jti_hash, session_id, family_id, user_id, expires_at, used_at, revoked_at, created_at) VALUES (?,?,?,?,?,?,?,?)`,
			rt.JTIHash, rt.SessionID, rt.FamilyID, rt.UserID, fmtTime(rt.ExpiresAt), optTime(rt.UsedAt), optTime(rt.RevokedAt), fmtTime(rt.CreatedAt))
		return err
	})
}

func (s *DB) GetSession(ctx context.Context, id string) (*store.Session, error) {
	ss, err := scanSession(s.q().QueryRowContext(ctx, `SELECT id, user_id, family_id, csrf_hash, auth_time, expires_at, revoked_at, ip, user_agent, created_at, last_seen_at FROM sessions WHERE id=?`, id))
	return ss, mapErr(err)
}

func (s *DB) GetRefreshToken(ctx context.Context, jtiHash string) (*store.RefreshToken, error) {
	var rt store.RefreshToken
	var used, revoked sql.NullString
	var exp, created string
	err := s.q().QueryRowContext(ctx, `SELECT jti_hash, session_id, family_id, user_id, expires_at, used_at, revoked_at, created_at FROM refresh_tokens WHERE jti_hash=?`, jtiHash).
		Scan(&rt.JTIHash, &rt.SessionID, &rt.FamilyID, &rt.UserID, &exp, &used, &revoked, &created)
	if err != nil {
		return nil, mapErr(err)
	}
	rt.ExpiresAt = parseTime(exp)
	rt.UsedAt = nTime(used)
	rt.RevokedAt = nTime(revoked)
	rt.CreatedAt = parseTime(created)
	return &rt, nil
}

func (s *DB) MarkRefreshTokenUsed(ctx context.Context, jtiHash string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE refresh_tokens SET used_at=? WHERE jti_hash=? AND used_at IS NULL AND revoked_at IS NULL`, fmtTime(now), jtiHash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *DB) CreateRefreshToken(ctx context.Context, rt *store.RefreshToken) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO refresh_tokens (jti_hash, session_id, family_id, user_id, expires_at, used_at, revoked_at, created_at) VALUES (?,?,?,?,?,?,?,?)`,
		rt.JTIHash, rt.SessionID, rt.FamilyID, rt.UserID, fmtTime(rt.ExpiresAt), optTime(rt.UsedAt), optTime(rt.RevokedAt), fmtTime(rt.CreatedAt))
	return err
}

func (s *DB) RevokeSessionFamily(ctx context.Context, sessionID string, at time.Time) (int, error) {
	return s.revokeSessions(ctx, "id = ?", []any{sessionID}, at, true)
}

func (s *DB) RevokeFamily(ctx context.Context, familyID string, at time.Time) (int, error) {
	return s.revokeSessions(ctx, "family_id = ?", []any{familyID}, at, true)
}

func (s *DB) RevokeAllUserSessions(ctx context.Context, userID string, at time.Time) (int, error) {
	return s.RevokeAllUserSessionsAt(ctx, userID, at)
}

// RevokeAllUserSessionsAt used to avoid name clash with interface helper.
func (s *DB) RevokeAllUserSessionsAt(ctx context.Context, userID string, at time.Time) (int, error) {
	return s.revokeSessions(ctx, "user_id = ?", []any{userID}, at, false)
}

// revokeSessions отзывает сессии по условию и все refresh-токены их пользователя/семейства.
// При bySession=true условие задаёт одну сессию (и family_id находится по ней).
func (s *DB) revokeSessions(ctx context.Context, cond string, args []any, at time.Time, bySession bool) (int, error) {
	var count int
	err := s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB)
		rows, err := db.q().QueryContext(ctx, `SELECT id, family_id, user_id FROM sessions WHERE `+cond+` AND revoked_at IS NULL`, args...)
		if err != nil {
			return err
		}
		type srow struct{ id, family, user string }
		var list []srow
		for rows.Next() {
			var r srow
			if err := rows.Scan(&r.id, &r.family, &r.user); err != nil {
				rows.Close()
				return err
			}
			list = append(list, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, r := range list {
			if _, err := db.q().ExecContext(ctx, `UPDATE sessions SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, fmtTime(at), r.id); err != nil {
				return err
			}
			if _, err := db.q().ExecContext(ctx, `UPDATE refresh_tokens SET revoked_at=? WHERE family_id=? AND revoked_at IS NULL`, fmtTime(at), r.family); err != nil {
				return err
			}
			// также отзываем refresh-токены, привязанные к этой сессии, даже если family_id иной
			if _, err := db.q().ExecContext(ctx, `UPDATE refresh_tokens SET revoked_at=? WHERE session_id=? AND revoked_at IS NULL`, fmtTime(at), r.id); err != nil {
				return err
			}
			count++
		}
		if bySession && len(list) == 0 {
			return nil
		}
		if !bySession && count == 0 {
			// даже если активных сессий нет, отзываем оставшиеся refresh-токены пользователя
			_, err := db.q().ExecContext(ctx, `UPDATE refresh_tokens SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL`, fmtTime(at), args[0])
			return err
		}
		return nil
	})
	return count, err
}

func (s *DB) UpdateSessionAuthTime(ctx context.Context, sessionID string, at time.Time) error {
	res, err := s.q().ExecContext(ctx, `UPDATE sessions SET auth_time=?, last_seen_at=? WHERE id=? AND revoked_at IS NULL`, fmtTime(at), fmtTime(at), sessionID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *DB) UpdateSessionCSRF(ctx context.Context, sessionID, csrfHash string) error {
	res, err := s.q().ExecContext(ctx, `UPDATE sessions SET csrf_hash=?, last_seen_at=? WHERE id=? AND revoked_at IS NULL`, csrfHash, fmtTime(time.Now()), sessionID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *DB) CountActiveSessions(ctx context.Context, userID string, now time.Time) (int, error) {
	var n int
	err := s.q().QueryRowContext(ctx, `SELECT COUNT(1) FROM sessions WHERE user_id=? AND revoked_at IS NULL AND expires_at > ?`, userID, fmtTime(now)).Scan(&n)
	return n, err
}

// --- one-time codes / initData ---

func (s *DB) CreateOneTimeCode(ctx context.Context, c *store.OneTimeCode) error {
	if c.MetadataJSON == "" {
		c.MetadataJSON = "{}"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO one_time_codes (id, user_id, purpose, code_hash, expires_at, used_at, created_at, metadata_json) VALUES (?,?,?,?,?,?,?,?)`,
		c.ID, c.UserID, c.Purpose, c.CodeHash, fmtTime(c.ExpiresAt), optTime(c.UsedAt), fmtTime(c.CreatedAt), c.MetadataJSON)
	return err
}

// InvalidateOneTimeCodes помечает неиспользованные коды указанного назначения
// пользователя как использованные (одноразовые reset-коды инвалидируются при выдаче нового).
func (s *DB) InvalidateOneTimeCodes(ctx context.Context, userID, purpose string, now time.Time) error {
	_, err := s.q().ExecContext(ctx, `UPDATE one_time_codes SET used_at=? WHERE user_id=? AND purpose=? AND used_at IS NULL`,
		fmtTime(now), userID, purpose)
	return err
}

func (s *DB) ConsumeOneTimeCode(ctx context.Context, userID, purpose, codeHash string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE one_time_codes SET used_at=? WHERE user_id=? AND purpose=? AND code_hash=? AND used_at IS NULL AND expires_at > ?`,
		fmtTime(now), userID, purpose, codeHash, fmtTime(now))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *DB) ConsumeOneTimeCodeAnyUser(ctx context.Context, purpose, codeHash string, now time.Time) (*store.OneTimeCode, bool, error) {
	var c store.OneTimeCode
	var used sql.NullString
	var exp, created string
	err := s.q().QueryRowContext(ctx, `SELECT id, user_id, purpose, code_hash, expires_at, used_at, created_at, metadata_json FROM one_time_codes WHERE purpose=? AND code_hash=? AND used_at IS NULL AND expires_at > ? ORDER BY created_at LIMIT 1`,
		purpose, codeHash, fmtTime(now)).Scan(&c.ID, &c.UserID, &c.Purpose, &c.CodeHash, &exp, &used, &created, &c.MetadataJSON)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	c.ExpiresAt = parseTime(exp)
	c.UsedAt = nTime(used)
	c.CreatedAt = parseTime(created)
	res, err := s.q().ExecContext(ctx, `UPDATE one_time_codes SET used_at=? WHERE id=? AND used_at IS NULL`, fmtTime(now), c.ID)
	if err != nil {
		return nil, false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, false, nil
	}
	c.UsedAt = &now
	return &c, true, nil
}

func (s *DB) UseInitData(ctx context.Context, hash string, expiresAt, now time.Time) (bool, error) {
	var reused bool
	err := s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB)
		_, err := db.q().ExecContext(ctx, `DELETE FROM used_init_data WHERE expires_at <= ?`, fmtTime(now))
		if err != nil {
			return err
		}
		res, err := db.q().ExecContext(ctx, `INSERT OR IGNORE INTO used_init_data (hash, expires_at, used_at) VALUES (?,?,?)`, hash, fmtTime(expiresAt), fmtTime(now))
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		reused = n == 0
		return nil
	})
	return reused, err
}

func (s *DB) CreateRecoveryRequest(ctx context.Context, r *store.RecoveryRequest) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO password_recovery_requests (id, login, user_id, channel, status, created_at, resolved_at) VALUES (?,?,?,?,?,?,?)`,
		r.ID, r.Login, optStr(r.UserID), r.Channel, r.Status, fmtTime(r.CreatedAt), optTime(r.ResolvedAt))
	return err
}
