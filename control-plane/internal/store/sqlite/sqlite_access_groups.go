package sqlite

import (
	"context"
	"strings"
	"time"

	"avari-control-plane/internal/store"
)

const accessGroupCols = `id, name, description, revision, created_at, updated_at`

func (s *DB) scanAccessGroup(sc interface{ Scan(...any) error }) (*store.AccessGroup, error) {
	var g store.AccessGroup
	var created, updated string
	if err := sc.Scan(&g.ID, &g.Name, &g.Description, &g.Revision, &created, &updated); err != nil {
		return nil, err
	}
	g.CreatedAt, g.UpdatedAt = parseTime(created), parseTime(updated)
	return &g, nil
}

func (s *DB) accessGroupNodes(ctx context.Context, groupID string) ([]string, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT node_id FROM access_group_nodes WHERE group_id=? ORDER BY node_id`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *DB) accessGroupUsers(ctx context.Context, groupID string) ([]string, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT user_id FROM access_group_members WHERE group_id=? ORDER BY user_id`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *DB) ListAccessGroups(ctx context.Context) ([]store.AccessGroup, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT `+accessGroupCols+` FROM access_groups ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	var out []store.AccessGroup
	for rows.Next() {
		g, err := s.scanAccessGroup(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, *g)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i := range out {
		if out[i].NodeIDs, err = s.accessGroupNodes(ctx, out[i].ID); err != nil {
			return nil, err
		}
		if out[i].UserIDs, err = s.accessGroupUsers(ctx, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *DB) GetAccessGroup(ctx context.Context, id string) (*store.AccessGroup, error) {
	g, err := s.scanAccessGroup(s.q().QueryRowContext(ctx, `SELECT `+accessGroupCols+` FROM access_groups WHERE id=?`, id))
	if err != nil {
		return nil, mapErr(err)
	}
	if g.NodeIDs, err = s.accessGroupNodes(ctx, id); err != nil {
		return nil, err
	}
	if g.UserIDs, err = s.accessGroupUsers(ctx, id); err != nil {
		return nil, err
	}
	return g, nil
}

func (s *DB) CreateAccessGroup(ctx context.Context, g *store.AccessGroup) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO access_groups(id, name, description, revision, created_at, updated_at) VALUES (?,?,?,?,?,?)`,
		g.ID, strings.TrimSpace(g.Name), g.Description, maxRev(g.Revision), fmtTime(g.CreatedAt), fmtTime(g.UpdatedAt))
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
		return store.ErrConflict
	}
	return err
}

func (s *DB) UpdateAccessGroup(ctx context.Context, g *store.AccessGroup, expectedRevision int64) error {
	res, err := s.q().ExecContext(ctx, `UPDATE access_groups SET name=?, description=?, revision=?, updated_at=? WHERE id=? AND revision=?`,
		strings.TrimSpace(g.Name), g.Description, g.Revision, fmtTime(g.UpdatedAt), g.ID, expectedRevision)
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

func (s *DB) DeleteAccessGroup(ctx context.Context, id string, expectedRevision int64) error {
	res, err := s.q().ExecContext(ctx, `DELETE FROM access_groups WHERE id=? AND revision=?`, id, expectedRevision)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return store.ErrRevisionConflict
	}
	return nil
}

func (s *DB) ReplaceAccessGroupNodes(ctx context.Context, groupID string, nodeIDs []string, now time.Time) error {
	if _, err := s.q().ExecContext(ctx, `DELETE FROM access_group_nodes WHERE group_id=?`, groupID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, nodeID := range nodeIDs {
		if seen[nodeID] {
			continue
		}
		seen[nodeID] = true
		if _, err := s.q().ExecContext(ctx, `INSERT INTO access_group_nodes(group_id, node_id, created_at) VALUES (?,?,?)`, groupID, nodeID, fmtTime(now)); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "foreign key") || strings.Contains(strings.ToLower(err.Error()), "constraint") {
				return store.ErrNotFound
			}
			return err
		}
	}
	return nil
}

func (s *DB) ReplaceAccessGroupUsers(ctx context.Context, groupID string, userIDs []string, now time.Time) error {
	if _, err := s.q().ExecContext(ctx, `DELETE FROM access_group_members WHERE group_id=?`, groupID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, userID := range userIDs {
		if seen[userID] {
			continue
		}
		seen[userID] = true
		if _, err := s.q().ExecContext(ctx, `INSERT INTO access_group_members(group_id, user_id, created_at) VALUES (?,?,?)`, groupID, userID, fmtTime(now)); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "foreign key") || strings.Contains(strings.ToLower(err.Error()), "constraint") {
				return store.ErrNotFound
			}
			return err
		}
	}
	return nil
}

func (s *DB) SetUserAccessGroups(ctx context.Context, userID string, groupIDs []string, now time.Time) error {
	if _, err := s.q().ExecContext(ctx, `DELETE FROM access_group_members WHERE user_id=?`, userID); err != nil {
		return err
	}
	if err := ValidateUserExists(s, ctx, userID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, groupID := range groupIDs {
		if seen[groupID] {
			continue
		}
		seen[groupID] = true
		if _, err := s.q().ExecContext(ctx, `INSERT INTO access_group_members(group_id, user_id, created_at) VALUES (?,?,?)`, groupID, userID, fmtTime(now)); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "foreign key") || strings.Contains(strings.ToLower(err.Error()), "constraint") {
				return store.ErrNotFound
			}
			return err
		}
	}
	return nil
}

func (s *DB) AddUserAccessGroups(ctx context.Context, userID string, groupIDs []string, now time.Time) error {
	seen := map[string]bool{}
	for _, groupID := range groupIDs {
		if seen[groupID] {
			continue
		}
		seen[groupID] = true
		if _, err := s.q().ExecContext(ctx, `INSERT OR IGNORE INTO access_group_members(group_id, user_id, created_at) VALUES (?,?,?)`, groupID, userID, fmtTime(now)); err != nil {
			return err
		}
	}
	return nil
}

func (s *DB) ListUserAccessNodeIDs(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT DISTINCT gn.node_id
		FROM access_group_nodes gn
		JOIN access_group_members gm ON gm.group_id = gn.group_id
		WHERE gm.user_id=?
		ORDER BY gn.node_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ValidateUserExists is a small helper for transactional membership writes.
func ValidateUserExists(s *DB, ctx context.Context, userID string) error {
	var n int
	if err := s.q().QueryRowContext(ctx, `SELECT COUNT(1) FROM users WHERE id=?`, userID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}
