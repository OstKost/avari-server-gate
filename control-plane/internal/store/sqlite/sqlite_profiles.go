package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"avari-control-plane/internal/profilename"
	"avari-control-plane/internal/protocolcatalog"
	"avari-control-plane/internal/store"
)

// --- profiles ---

const profileCols = `id, user_id, label, technical_name, protocol, route, node_id, credential_id, status, admin_only, revision, last_observed_at, created_at, updated_at`

func scanProfile(sc interface{ Scan(...any) error }) (*store.Profile, error) {
	var p store.Profile
	var label, observed sql.NullString
	var adminOnly int
	var created, updated string
	err := sc.Scan(&p.ID, &p.UserID, &label, &p.TechnicalName, &p.Protocol, &p.Route, &p.NodeID, &p.CredentialID, &p.Status, &adminOnly, &p.Revision, &observed, &created, &updated)
	if err != nil {
		return nil, err
	}
	p.Label = ns(label)
	p.AdminOnly = adminOnly == 1
	p.LastObservedAt = nTime(observed)
	p.CreatedAt = parseTime(created)
	p.UpdatedAt = parseTime(updated)
	return &p, nil
}

func (s *DB) CreateProfileBundle(ctx context.Context, p *store.Profile, c *store.Credential, op *store.Operation) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB)
		if _, err := db.q().ExecContext(ctx, `INSERT INTO profiles (id, user_id, label, technical_name, protocol, route, node_id, credential_id, status, admin_only, revision, last_observed_at, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			p.ID, p.UserID, optStr(p.Label), p.TechnicalName, p.Protocol, p.Route, p.NodeID, p.CredentialID, p.Status, boolInt(p.AdminOnly), maxRev(p.Revision), optTime(p.LastObservedAt), fmtTime(p.CreatedAt), fmtTime(p.UpdatedAt)); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return store.ErrConflict
			}
			return err
		}
		if c != nil {
			if err := db.insertCredential(ctx, c); err != nil {
				return err
			}
		}
		if op != nil {
			if err := db.insertOperation(ctx, op); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *DB) insertCredential(ctx context.Context, c *store.Credential) error {
	if c.SpecJSON == "" {
		c.SpecJSON = "{}"
	}
	if c.State == "" {
		c.State = "pending"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO credentials (credential_id, node_id, profile_id, protocol, route, spec_json, gate_revision, state, orphan_since, last_seen_at, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		c.CredentialID, c.NodeID, optStr(c.ProfileID), c.Protocol, c.Route, c.SpecJSON, c.GateRevision, c.State, optTime(c.OrphanSince), optTime(c.LastSeenAt), fmtTime(c.CreatedAt), fmtTime(c.UpdatedAt))
	return err
}

func (s *DB) GetProfile(ctx context.Context, id string) (*store.Profile, error) {
	p, err := scanProfile(s.q().QueryRowContext(ctx, `SELECT `+profileCols+` FROM profiles WHERE id=?`, id))
	return p, mapErr(err)
}

func (s *DB) ListProfiles(ctx context.Context, f store.ProfileFilter) ([]store.Profile, string, error) {
	limit := f.Limit
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	where := []string{"1=1"}
	args := []any{}
	if f.UserID != "" {
		where = append(where, "user_id=?")
		args = append(args, f.UserID)
	}
	if f.Protocol != "" {
		where = append(where, "protocol=?")
		args = append(args, f.Protocol)
	}
	if f.Route != "" {
		where = append(where, "route=?")
		args = append(args, f.Route)
	}
	if f.Status != "" {
		where = append(where, "status=?")
		args = append(args, f.Status)
	}
	if f.Cursor != "" {
		where = append(where, "id < ?")
		args = append(args, f.Cursor)
	}
	args = append(args, limit+1)
	rows, err := s.q().QueryContext(ctx, `SELECT `+profileCols+` FROM profiles WHERE `+strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []store.Profile
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, *p)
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

func (s *DB) UpdateProfile(ctx context.Context, p *store.Profile, expectedRevision int64) error {
	res, err := s.q().ExecContext(ctx, `UPDATE profiles SET label=?, status=?, admin_only=?, revision=?, last_observed_at=?, updated_at=? WHERE id=? AND revision=?`,
		optStr(p.Label), p.Status, boolInt(p.AdminOnly), p.Revision, optTime(p.LastObservedAt), fmtTime(p.UpdatedAt), p.ID, expectedRevision)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrRevisionConflict
	}
	return nil
}

func (s *DB) ListProfileTechnicalNames(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT technical_name FROM profiles WHERE user_id=? AND technical_name<>''`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// backfillProfileTechnicalNames заполняет technical_name для профилей,
// созданных до миграции 0009, по тем же правилам, что и новые профили.
func (s *DB) backfillProfileTechnicalNames(ctx context.Context) error {
	rows, err := s.q().QueryContext(ctx, `SELECT p.id, p.user_id, p.technical_name, p.label, p.protocol, p.route, n.display_name
		FROM profiles p JOIN nodes n ON n.id=p.node_id
		ORDER BY p.user_id, p.created_at, p.id`)
	if err != nil {
		return err
	}
	type row struct {
		id, userID, technicalName, label, protocol, route, nodeDisplayName string
	}
	var all []row
	for rows.Next() {
		var r row
		var label sql.NullString
		if err := rows.Scan(&r.id, &r.userID, &r.technicalName, &label, &r.protocol, &r.route, &r.nodeDisplayName); err != nil {
			rows.Close()
			return err
		}
		r.label = label.String
		all = append(all, r)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	namesByUser := map[string][]string{}
	for _, r := range all {
		if r.technicalName != "" {
			namesByUser[r.userID] = append(namesByUser[r.userID], r.technicalName)
		}
	}
	var updates [][2]string
	for _, r := range all {
		if r.technicalName != "" {
			continue
		}
		base := profilename.Base(r.nodeDisplayName, r.protocol, r.route, r.label)
		name := profilename.Next(namesByUser[r.userID], base)
		namesByUser[r.userID] = append(namesByUser[r.userID], name)
		updates = append(updates, [2]string{name, r.id})
	}
	for _, u := range updates {
		if _, err := s.q().ExecContext(ctx, `UPDATE profiles SET technical_name=? WHERE id=?`, u[0], u[1]); err != nil {
			return err
		}
	}
	return nil
}

// countedProfileStatuses — статусы, занимающие слот квоты пользователя:
// pending-создание (provisioning) резервирует слот; failed/revoked освобождают.
const countedProfileStatuses = `('provisioning','active','unavailable','rotation_pending','revocation_pending')`

func (s *DB) CountUserProfiles(ctx context.Context, userID string) (int, map[string]int, error) {
	credentialProtocols := protocolcatalog.CredentialProtocolIDs()
	byProto := make(map[string]int, len(credentialProtocols))
	for _, protocol := range credentialProtocols {
		byProto[protocol] = 0
	}
	rows, err := s.q().QueryContext(ctx, `SELECT protocol, COUNT(1) FROM profiles WHERE user_id=? AND status IN `+countedProfileStatuses+` GROUP BY protocol`, userID)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	total := 0
	for rows.Next() {
		var protocol string
		var n int
		if err := rows.Scan(&protocol, &n); err != nil {
			return 0, nil, err
		}
		byProto[protocol] = n
		total += n
	}
	return total, byProto, rows.Err()
}

// --- credentials ---

const credCols = `credential_id, node_id, profile_id, protocol, route, spec_json, gate_revision, state, orphan_since, last_seen_at, created_at, updated_at`

func scanCredential(sc interface{ Scan(...any) error }) (*store.Credential, error) {
	var c store.Credential
	var profileID, orphan, seen sql.NullString
	var created, updated string
	err := sc.Scan(&c.CredentialID, &c.NodeID, &profileID, &c.Protocol, &c.Route, &c.SpecJSON, &c.GateRevision, &c.State, &orphan, &seen, &created, &updated)
	if err != nil {
		return nil, err
	}
	c.ProfileID = ns(profileID)
	c.OrphanSince = nTime(orphan)
	c.LastSeenAt = nTime(seen)
	c.CreatedAt = parseTime(created)
	c.UpdatedAt = parseTime(updated)
	return &c, nil
}

func (s *DB) GetCredential(ctx context.Context, id string) (*store.Credential, error) {
	c, err := scanCredential(s.q().QueryRowContext(ctx, `SELECT `+credCols+` FROM credentials WHERE credential_id=?`, id))
	return c, mapErr(err)
}

func (s *DB) GetCredentialByProfileID(ctx context.Context, profileID string) (*store.Credential, error) {
	c, err := scanCredential(s.q().QueryRowContext(ctx, `SELECT `+credCols+` FROM credentials WHERE profile_id=? ORDER BY created_at DESC LIMIT 1`, profileID))
	return c, mapErr(err)
}

func (s *DB) UpsertCredential(ctx context.Context, c *store.Credential) error {
	if c.SpecJSON == "" {
		c.SpecJSON = "{}"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO credentials (credential_id, node_id, profile_id, protocol, route, spec_json, gate_revision, state, orphan_since, last_seen_at, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(credential_id) DO UPDATE SET node_id=excluded.node_id, profile_id=COALESCE(excluded.profile_id, credentials.profile_id), protocol=excluded.protocol, route=excluded.route, spec_json=excluded.spec_json, gate_revision=excluded.gate_revision, state=excluded.state, orphan_since=COALESCE(credentials.orphan_since, excluded.orphan_since), last_seen_at=excluded.last_seen_at, updated_at=excluded.updated_at`,
		c.CredentialID, c.NodeID, optStr(c.ProfileID), c.Protocol, c.Route, c.SpecJSON, c.GateRevision, c.State, optTime(c.OrphanSince), optTime(c.LastSeenAt), fmtTime(c.CreatedAt), fmtTime(c.UpdatedAt))
	return err
}

func (s *DB) UpdateCredential(ctx context.Context, c *store.Credential) error {
	if c.SpecJSON == "" {
		c.SpecJSON = "{}"
	}
	_, err := s.q().ExecContext(ctx, `UPDATE credentials SET spec_json=?, gate_revision=?, state=?, orphan_since=?, last_seen_at=?, updated_at=? WHERE credential_id=?`,
		c.SpecJSON, c.GateRevision, c.State, optTime(c.OrphanSince), optTime(c.LastSeenAt), fmtTime(c.UpdatedAt), c.CredentialID)
	return err
}

func (s *DB) ListCredentials(ctx context.Context) ([]store.Credential, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT `+credCols+` FROM credentials ORDER BY credential_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Credential
	for rows.Next() {
		c, err := scanCredential(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *DB) ListOrphanCredentials(ctx context.Context) ([]store.Credential, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT `+credCols+` FROM credentials WHERE state='orphan' ORDER BY credential_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Credential
	for rows.Next() {
		c, err := scanCredential(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *DB) DeleteCredential(ctx context.Context, credentialID string) error {
	_, err := s.q().ExecContext(ctx, `DELETE FROM credentials WHERE credential_id=?`, credentialID)
	return err
}

// --- operations ---

const opCols = `id, idempotency_key, actor_id, type, profile_id, credential_id, node_id, protocol, payload_json, state, attempts, next_attempt_at, lease_owner, lease_until, last_error_class, error_code, error_message, created_at, updated_at, completed_at`

func scanOp(sc interface{ Scan(...any) error }) (*store.Operation, error) {
	var o store.Operation
	var idem, actor, profile, cred, node, protocol, nextAt, leaseUntil, comp sql.NullString
	var leaseOwner, lastErr, errCode, errMsg sql.NullString
	var created, updated string
	err := sc.Scan(&o.ID, &idem, &actor, &o.Type, &profile, &cred, &node, &protocol, &o.PayloadJSON, &o.State, &o.Attempts, &nextAt, &leaseOwner, &leaseUntil, &lastErr, &errCode, &errMsg, &created, &updated, &comp)
	if err != nil {
		return nil, err
	}
	o.IdempotencyKey, o.ActorID, o.ProfileID, o.CredentialID, o.NodeID, o.Protocol = idem.String, ns(actor), ns(profile), ns(cred), ns(node), ns(protocol)
	o.NextAttemptAt, o.LeaseUntil, o.CompletedAt = nTime(nextAt), nTime(leaseUntil), nTime(comp)
	o.LeaseOwner, o.LastErrorClass, o.ErrorCode, o.ErrorMessage = leaseOwner.String, lastErr.String, errCode.String, errMsg.String
	o.CreatedAt, o.UpdatedAt = parseTime(created), parseTime(updated)
	return &o, nil
}

func (s *DB) insertOperation(ctx context.Context, op *store.Operation) error {
	if op.PayloadJSON == "" {
		op.PayloadJSON = "{}"
	}
	if op.State == "" {
		op.State = "pending"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO operations (id, idempotency_key, actor_id, type, profile_id, credential_id, node_id, protocol, payload_json, state, attempts, next_attempt_at, lease_owner, lease_until, last_error_class, error_code, error_message, created_at, updated_at, completed_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		op.ID, op.IdempotencyKey, optStr(op.ActorID), op.Type, optStr(op.ProfileID), optStr(op.CredentialID), optStr(op.NodeID), optStr(op.Protocol), op.PayloadJSON, op.State, op.Attempts, optTime(op.NextAttemptAt), op.LeaseOwner, optTime(op.LeaseUntil), op.LastErrorClass, op.ErrorCode, op.ErrorMessage, fmtTime(op.CreatedAt), fmtTime(op.UpdatedAt), optTime(op.CompletedAt))
	return err
}

func (s *DB) CreateOperation(ctx context.Context, op *store.Operation) error {
	return s.insertOperation(ctx, op)
}

func (s *DB) GetOperation(ctx context.Context, id string) (*store.Operation, error) {
	o, err := scanOp(s.q().QueryRowContext(ctx, `SELECT `+opCols+` FROM operations WHERE id=?`, id))
	return o, mapErr(err)
}

func (s *DB) ListOperations(ctx context.Context, f store.OperationFilter) ([]store.Operation, string, error) {
	limit := f.Limit
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	where := []string{"1=1"}
	args := []any{}
	if f.Status != "" {
		where = append(where, "state=?")
		args = append(args, f.Status)
	}
	if f.UserID != "" {
		where = append(where, "actor_id=?")
		args = append(args, f.UserID)
	}
	if f.Type != "" {
		where = append(where, "type=?")
		args = append(args, f.Type)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		pattern := likePattern(q)
		where = append(where, `(LOWER(id) LIKE ? ESCAPE '\' OR LOWER(type) LIKE ? ESCAPE '\' OR LOWER(COALESCE(actor_id,'')) LIKE ? ESCAPE '\' OR LOWER(COALESCE(profile_id,'')) LIKE ? ESCAPE '\' OR LOWER(COALESCE(node_id,'')) LIKE ? ESCAPE '\' OR LOWER(COALESCE(protocol,'')) LIKE ? ESCAPE '\' OR LOWER(COALESCE(error_code,'')) LIKE ? ESCAPE '\' OR LOWER(COALESCE(error_message,'')) LIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern)
	}
	if f.Cursor != "" {
		where = append(where, "id < ?")
		args = append(args, f.Cursor)
	}
	args = append(args, limit+1)
	rows, err := s.q().QueryContext(ctx, `SELECT `+opCols+` FROM operations WHERE `+strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []store.Operation
	for rows.Next() {
		o, err := scanOp(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, *o)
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

func (s *DB) CountPendingOperations(ctx context.Context) (int, error) {
	var n int
	err := s.q().QueryRowContext(ctx, `SELECT COUNT(1) FROM operations WHERE state IN ('pending','dispatched')`).Scan(&n)
	return n, err
}

func (s *DB) HasPendingOperation(ctx context.Context, profileID string) (bool, error) {
	var n int
	err := s.q().QueryRowContext(ctx, `SELECT COUNT(1) FROM operations WHERE profile_id=? AND state IN ('pending','dispatched','unknown')`, profileID).Scan(&n)
	return n > 0, err
}

func (s *DB) ClaimOperations(ctx context.Context, owner string, now time.Time, lease time.Duration, limit int) ([]store.Operation, error) {
	if limit <= 0 {
		limit = 10
	}
	var claimed []store.Operation
	nowS := fmtTime(now)
	untilS := fmtTime(now.Add(lease))
	err := s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB)
		rows, err := db.q().QueryContext(ctx, `SELECT `+opCols+` FROM operations
			WHERE (state IN ('pending','unknown') AND (next_attempt_at IS NULL OR next_attempt_at <= ?) AND (lease_until IS NULL OR lease_until <= ?))
			   OR (state='dispatched' AND lease_until IS NOT NULL AND lease_until <= ?)
			ORDER BY id LIMIT ?`, nowS, nowS, nowS, limit)
		if err != nil {
			return err
		}
		var candidates []store.Operation
		for rows.Next() {
			o, err := scanOp(rows)
			if err != nil {
				rows.Close()
				return err
			}
			candidates = append(candidates, *o)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, o := range candidates {
			res, err := db.q().ExecContext(ctx, `UPDATE operations SET state='dispatched', lease_owner=?, lease_until=?, attempts=attempts+1, updated_at=? WHERE id=? AND (lease_until IS NULL OR lease_until <= ?)`,
				owner, untilS, nowS, o.ID, nowS)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
			o.State = "dispatched"
			o.LeaseOwner = owner
			lu := now.Add(lease)
			o.LeaseUntil = &lu
			o.Attempts++
			o.UpdatedAt = now
			claimed = append(claimed, o)
		}
		return nil
	})
	return claimed, err
}

func (s *DB) UpdateOperation(ctx context.Context, op *store.Operation) error {
	_, err := s.q().ExecContext(ctx, `UPDATE operations SET state=?, attempts=?, next_attempt_at=?, lease_owner=?, lease_until=?, last_error_class=?, error_code=?, error_message=?, updated_at=?, completed_at=? WHERE id=?`,
		op.State, op.Attempts, optTime(op.NextAttemptAt), op.LeaseOwner, optTime(op.LeaseUntil), op.LastErrorClass, op.ErrorCode, op.ErrorMessage, fmtTime(op.UpdatedAt), optTime(op.CompletedAt), op.ID)
	return err
}

// --- idempotency ---

func (s *DB) GetIdempotency(ctx context.Context, scopeKey string) (*store.IdempotencyRecord, error) {
	var r store.IdempotencyRecord
	var opID sql.NullString
	var created string
	err := s.q().QueryRowContext(ctx, `SELECT scope_key, request_hash, status_code, response_json, operation_id, created_at FROM idempotency_keys WHERE scope_key=?`, scopeKey).
		Scan(&r.ScopeKey, &r.RequestHash, &r.StatusCode, &r.ResponseJSON, &opID, &created)
	if err != nil {
		return nil, mapErr(err)
	}
	r.OperationID = opID.String
	r.CreatedAt = parseTime(created)
	return &r, nil
}

func (s *DB) SaveIdempotency(ctx context.Context, rec *store.IdempotencyRecord) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO idempotency_keys (scope_key, request_hash, status_code, response_json, operation_id, created_at) VALUES (?,?,?,?,?,?)
		ON CONFLICT(scope_key) DO UPDATE SET request_hash=excluded.request_hash, status_code=excluded.status_code, response_json=excluded.response_json, operation_id=excluded.operation_id, created_at=excluded.created_at`,
		rec.ScopeKey, rec.RequestHash, rec.StatusCode, rec.ResponseJSON, nullableStr(rec.OperationID), fmtTime(rec.CreatedAt))
	return err
}

func nullableStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// --- audit ---

func (s *DB) InsertAudit(ctx context.Context, e *store.AuditEvent) error {
	if e.MetadataJSON == "" {
		e.MetadataJSON = "{}"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO audit_events (id, at, actor_id, actor_login, actor_role, action, target_type, target_id, operation_id, result, request_id, metadata_json) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, fmtTime(e.At), e.ActorID, e.ActorLogin, e.ActorRole, e.Action, e.TargetType, e.TargetID, e.OperationID, e.Result, e.RequestID, e.MetadataJSON)
	return err
}

func (s *DB) ListAudit(ctx context.Context, f store.AuditFilter) ([]store.AuditEvent, string, error) {
	limit := f.Limit
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	where := []string{"1=1"}
	args := []any{}
	if f.ActorID != "" {
		where = append(where, "actor_id=?")
		args = append(args, f.ActorID)
	}
	if f.Action != "" {
		where = append(where, "action LIKE ?")
		args = append(args, f.Action+"%")
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		pattern := likePattern(q)
		where = append(where, `(LOWER(action) LIKE ? ESCAPE '\' OR LOWER(COALESCE(actor_login,'')) LIKE ? ESCAPE '\' OR LOWER(target_type) LIKE ? ESCAPE '\' OR LOWER(target_id) LIKE ? ESCAPE '\' OR LOWER(COALESCE(operation_id,'')) LIKE ? ESCAPE '\' OR LOWER(request_id) LIKE ? ESCAPE '\' OR LOWER(id) LIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern, pattern, pattern, pattern, pattern, pattern)
	}
	if f.From != nil {
		where = append(where, "at >= ?")
		args = append(args, fmtTime(*f.From))
	}
	if f.To != nil {
		where = append(where, "at <= ?")
		args = append(args, fmtTime(*f.To))
	}
	if f.Cursor != "" {
		where = append(where, "id < ?")
		args = append(args, f.Cursor)
	}
	args = append(args, limit+1)
	rows, err := s.q().QueryContext(ctx, `SELECT id, at, actor_id, actor_login, actor_role, action, target_type, target_id, operation_id, result, request_id, metadata_json FROM audit_events WHERE `+strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []store.AuditEvent
	for rows.Next() {
		var e store.AuditEvent
		var actorID, actorLogin, actorRole, opID sql.NullString
		var at string
		if err := rows.Scan(&e.ID, &at, &actorID, &actorLogin, &actorRole, &e.Action, &e.TargetType, &e.TargetID, &opID, &e.Result, &e.RequestID, &e.MetadataJSON); err != nil {
			return nil, "", err
		}
		e.At = parseTime(at)
		e.ActorID, e.ActorLogin, e.ActorRole, e.OperationID = actorID.String, actorLogin.String, actorRole.String, opID.String
		out = append(out, e)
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
