package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"avari-control-plane/internal/protocolcatalog"
	"avari-control-plane/internal/store"
)

const nodeCols = `id, slug, display_name, country, domain, ip, wan_iface, enabled, admin_only, billing_exclusive, monthly_cost_lmt, gate_url, ssh_host, ssh_port, ssh_user, ssh_key_ref, host_key_pin, gate_exit_id, probe_tcp_ports_json, gate_token_ciphertext, token_version, revision, health, gate_reachable, last_checked_at, last_error_class, created_at, updated_at`

func scanNode(sc interface{ Scan(...any) error }) (*store.Node, error) {
	var n store.Node
	var enabled, adminOnly, billingExclusive, gateReach int
	var domain, ip, wan, gateURL, sshHost, sshUser, keyRef, hostPin, exitID, probePorts, lastErr, lastChecked sql.NullString
	var token []byte
	var created, updated string
	err := sc.Scan(&n.ID, &n.Slug, &n.DisplayName, &n.Country, &domain, &ip, &wan, &enabled, &adminOnly, &billingExclusive, &n.MonthlyCostLMT, &gateURL,
		&sshHost, &n.SSHPort, &sshUser, &keyRef, &hostPin, &exitID, &probePorts, &token, &n.TokenVersion, &n.Revision, &n.Health, &gateReach,
		&lastChecked, &lastErr, &created, &updated)
	if err != nil {
		return nil, err
	}
	n.Domain, n.IP, n.WANIface, n.GateURL = domain.String, ip.String, wan.String, gateURL.String
	n.SSHHost, n.SSHUser, n.SSHKeyRef, n.HostKeyPin, n.GateExitID = sshHost.String, sshUser.String, keyRef.String, hostPin.String, exitID.String
	if probePorts.Valid {
		var ports []int
		if err := json.Unmarshal([]byte(probePorts.String), &ports); err == nil {
			if ports == nil {
				ports = []int{}
			}
			n.ProbeTCPPorts = &ports
		}
	}
	n.Enabled, n.AdminOnly, n.BillingExclusive, n.GateReachable = enabled == 1, adminOnly == 1, billingExclusive == 1, gateReach == 1
	n.GateTokenCiphertext = token
	n.LastErrorClass = lastErr.String
	n.LastCheckedAt = nTime(lastChecked)
	n.CreatedAt = parseTime(created)
	n.UpdatedAt = parseTime(updated)
	return &n, nil
}

const nodeSelect = `SELECT id, slug, display_name, country, domain, ip, wan_iface, enabled, admin_only, billing_exclusive, monthly_cost_lmt, gate_url, ssh_host, ssh_port, ssh_user, ssh_key_ref, host_key_pin, gate_exit_id, probe_tcp_ports_json, gate_token_ciphertext, token_version, revision, health, gate_reachable, last_checked_at, last_error_class, created_at, updated_at FROM nodes`

func (s *DB) InsertNode(ctx context.Context, n *store.Node, caps []store.NodeCapability) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB)
		_, err := db.q().ExecContext(ctx, `INSERT INTO nodes
			(id, slug, display_name, country, domain, ip, wan_iface, enabled, admin_only, billing_exclusive, monthly_cost_lmt, gate_url, ssh_host, ssh_port, ssh_user, ssh_key_ref, host_key_pin, gate_exit_id, probe_tcp_ports_json, gate_token_ciphertext, token_version, revision, health, gate_reachable, last_checked_at, last_error_class, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			n.ID, n.Slug, n.DisplayName, n.Country, n.Domain, n.IP, n.WANIface, boolInt(n.Enabled), boolInt(n.AdminOnly), boolInt(n.BillingExclusive), n.MonthlyCostLMT, n.GateURL,
			n.SSHHost, portOr22(n.SSHPort), n.SSHUser, n.SSHKeyRef, n.HostKeyPin, n.GateExitID, probePortsValue(n.ProbeTCPPorts), n.GateTokenCiphertext, maxRev(int64(n.TokenVersion)), maxRev(n.Revision),
			defaultStr(n.Health, "unknown"), boolInt(n.GateReachable), optTime(n.LastCheckedAt), n.LastErrorClass, fmtTime(n.CreatedAt), fmtTime(n.UpdatedAt))
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return store.ErrConflict
			}
			return err
		}
		for _, c := range caps {
			if err := insertCapability(ctx, db, n.ID, c); err != nil {
				return err
			}
		}
		return nil
	})
}

func portOr22(p int) int {
	if p <= 0 {
		return 22
	}
	return p
}

func defaultStr(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

func insertCapability(ctx context.Context, db *DB, nodeID string, c store.NodeCapability) error {
	warn := c.CapacityWarningPercent
	if warn <= 0 {
		warn = 80
	}
	_, err := db.q().ExecContext(ctx, `INSERT INTO node_capabilities (node_id, protocol, direct, cascade_entry, cascade_exit, split_enabled, max_credentials, capacity_warning_percent)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(node_id, protocol) DO UPDATE SET direct=excluded.direct, cascade_entry=excluded.cascade_entry, cascade_exit=excluded.cascade_exit, split_enabled=excluded.split_enabled, max_credentials=excluded.max_credentials, capacity_warning_percent=excluded.capacity_warning_percent`,
		nodeID, c.Protocol, boolInt(c.Direct), boolInt(c.CascadeEntry), boolInt(c.CascadeExit), boolInt(c.SplitEnabled), c.MaxCredentials, warn)
	return err
}

func (s *DB) UpdateSeedNode(ctx context.Context, n *store.Node, caps []store.NodeCapability) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		db := tx.(*DB)
		_, err := db.q().ExecContext(ctx, `UPDATE nodes SET display_name=?, country=?, domain=?, ip=?, wan_iface=?, enabled=?, admin_only=?, gate_url=?, ssh_host=?, ssh_port=?, ssh_user=?, ssh_key_ref=?, host_key_pin=?, gate_exit_id=?, probe_tcp_ports_json=?, revision=revision+1, updated_at=? WHERE id=?`,
			n.DisplayName, n.Country, n.Domain, n.IP, n.WANIface, boolInt(n.Enabled), boolInt(n.AdminOnly), n.GateURL, n.SSHHost, portOr22(n.SSHPort), n.SSHUser, n.SSHKeyRef, n.HostKeyPin, n.GateExitID, probePortsValue(n.ProbeTCPPorts), fmtTime(n.UpdatedAt), n.ID)
		if err != nil {
			return err
		}
		if err := db.ReplaceCapabilities(ctx, n.ID, caps); err != nil {
			return err
		}
		return nil
	})
}

func (s *DB) GetNode(ctx context.Context, id string) (*store.Node, error) {
	n, err := scanNode(s.q().QueryRowContext(ctx, nodeSelect+` WHERE id = ?`, id))
	return n, mapErr(err)
}

func (s *DB) GetNodeBySlug(ctx context.Context, slug string) (*store.Node, error) {
	n, err := scanNode(s.q().QueryRowContext(ctx, nodeSelect+` WHERE slug = ?`, slug))
	return n, mapErr(err)
}

func (s *DB) ListNodes(ctx context.Context) ([]store.Node, error) {
	rows, err := s.q().QueryContext(ctx, nodeSelect+` ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Node
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

func (s *DB) capsForNode(ctx context.Context, nodeID string) ([]store.NodeCapability, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT node_id, protocol, direct, cascade_entry, cascade_exit, split_enabled, max_credentials, capacity_warning_percent FROM node_capabilities WHERE node_id=? ORDER BY protocol`, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.NodeCapability
	for rows.Next() {
		var c store.NodeCapability
		var direct, entry, exit, split int
		if err := rows.Scan(&c.NodeID, &c.Protocol, &direct, &entry, &exit, &split, &c.MaxCredentials, &c.CapacityWarningPercent); err != nil {
			return nil, err
		}
		c.Direct, c.CascadeEntry, c.CascadeExit, c.SplitEnabled = direct == 1, entry == 1, exit == 1, split == 1
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *DB) GetNodeWithCapabilities(ctx context.Context, id string) (*store.NodeWithCapabilities, error) {
	n, err := s.GetNode(ctx, id)
	if err != nil {
		return nil, err
	}
	caps, err := s.capsForNode(ctx, id)
	if err != nil {
		return nil, err
	}
	return &store.NodeWithCapabilities{Node: *n, Capabilities: caps}, nil
}

func (s *DB) ListNodesWithCapabilities(ctx context.Context) ([]store.NodeWithCapabilities, error) {
	nodes, err := s.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.NodeWithCapabilities, 0, len(nodes))
	for _, n := range nodes {
		caps, err := s.capsForNode(ctx, n.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, store.NodeWithCapabilities{Node: n, Capabilities: caps})
	}
	return out, nil
}

func (s *DB) UpdateNode(ctx context.Context, n *store.Node, expectedRevision int64) error {
	res, err := s.q().ExecContext(ctx, `UPDATE nodes SET display_name=?, country=?, domain=?, ip=?, wan_iface=?, enabled=?, admin_only=?, billing_exclusive=?, monthly_cost_lmt=?, gate_url=?, ssh_host=?, ssh_port=?, ssh_user=?, ssh_key_ref=?, host_key_pin=?, gate_exit_id=?, probe_tcp_ports_json=?, revision=?, updated_at=? WHERE id=? AND revision=?`,
		n.DisplayName, n.Country, n.Domain, n.IP, n.WANIface, boolInt(n.Enabled), boolInt(n.AdminOnly), boolInt(n.BillingExclusive), n.MonthlyCostLMT, n.GateURL, n.SSHHost, portOr22(n.SSHPort), n.SSHUser, n.SSHKeyRef, n.HostKeyPin, n.GateExitID, probePortsValue(n.ProbeTCPPorts), n.Revision, fmtTime(n.UpdatedAt), n.ID, expectedRevision)
	if err != nil {
		return err
	}
	if cnt, _ := res.RowsAffected(); cnt == 0 {
		return store.ErrRevisionConflict
	}
	return nil
}

func (s *DB) ReplaceCapabilities(ctx context.Context, nodeID string, caps []store.NodeCapability) error {
	if _, err := s.q().ExecContext(ctx, `DELETE FROM node_capabilities WHERE node_id=?`, nodeID); err != nil {
		return err
	}
	for _, c := range caps {
		if err := insertCapability(ctx, s, nodeID, c); err != nil {
			return err
		}
	}
	return nil
}

func (s *DB) UpdateNodeHealth(ctx context.Context, id, health string, gateReachable bool, checked time.Time, errClass string) error {
	_, err := s.q().ExecContext(ctx, `UPDATE nodes SET health=?, gate_reachable=?, last_checked_at=?, last_error_class=?, updated_at=? WHERE id=?`,
		health, boolInt(gateReachable), fmtTime(checked), errClass, fmtTime(checked), id)
	return err
}

func (s *DB) UpdateNodeToken(ctx context.Context, id string, ciphertext []byte, tokenVersion int, now time.Time) error {
	res, err := s.q().ExecContext(ctx, `UPDATE nodes SET gate_token_ciphertext=?, token_version=?, updated_at=? WHERE id=?`, ciphertext, tokenVersion, fmtTime(now), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *DB) CountNodeProfiles(ctx context.Context, nodeID, protocol string) (int, error) {
	var n int
	err := s.q().QueryRowContext(ctx, `SELECT COUNT(1) FROM profiles WHERE node_id=? AND protocol=? AND status NOT IN ('revoked','failed')`, nodeID, protocol).Scan(&n)
	return n, err
}

func (s *DB) ListNodeProfileCounts(ctx context.Context) ([]store.NodeProfileCount, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT node_id, protocol, COUNT(1) FROM profiles
		WHERE node_id IS NOT NULL AND status NOT IN ('revoked','failed') GROUP BY node_id, protocol`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := []store.NodeProfileCount{}
	for rows.Next() {
		var count store.NodeProfileCount
		if err := rows.Scan(&count.NodeID, &count.Protocol, &count.Count); err != nil {
			return nil, err
		}
		counts = append(counts, count)
	}
	return counts, rows.Err()
}

// --- cascades ---

func (s *DB) GetCascadeState(ctx context.Context, protocol string) (*store.CascadeState, error) {
	var c store.CascadeState
	var active, observed, checked sql.NullString
	var split int
	var updated string
	err := s.q().QueryRowContext(ctx, `SELECT protocol, gate_state, version, phase, active_exit_node_id, exits_json, active_source, split_enabled, observed_at, last_checked_at, reason, updated_at FROM cascade_states WHERE protocol=?`, protocol).
		Scan(&c.Protocol, &c.GateState, &c.Version, &c.Phase, &active, &c.ExitsJSON, &c.ActiveSource, &split, &observed, &checked, &c.Reason, &updated)
	if err != nil {
		return nil, mapErr(err)
	}
	c.ActiveExitNodeID = ns(active)
	c.SplitEnabled = split == 1
	c.ObservedAt = nTime(observed)
	c.LastCheckedAt = nTime(checked)
	c.UpdatedAt = parseTime(updated)
	return &c, nil
}

func (s *DB) ListCascadeStates(ctx context.Context) ([]store.CascadeState, error) {
	var out []store.CascadeState
	for _, p := range protocolcatalog.CascadeProtocolIDs() {
		c, err := s.GetCascadeState(ctx, p)
		if err == store.ErrNotFound {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, nil
}

func (s *DB) UpsertCascadeState(ctx context.Context, c *store.CascadeState) error {
	if c.ExitsJSON == "" {
		c.ExitsJSON = "[]"
	}
	if c.GateState == "" {
		c.GateState = "unknown"
	}
	if c.ActiveSource == "" {
		c.ActiveSource = "gate_failover"
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO cascade_states (protocol, gate_state, version, phase, active_exit_node_id, exits_json, active_source, split_enabled, observed_at, last_checked_at, reason, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(protocol) DO UPDATE SET gate_state=excluded.gate_state, version=excluded.version, phase=excluded.phase, active_exit_node_id=excluded.active_exit_node_id, exits_json=excluded.exits_json, active_source=excluded.active_source, split_enabled=excluded.split_enabled, observed_at=excluded.observed_at, last_checked_at=excluded.last_checked_at, reason=excluded.reason, updated_at=excluded.updated_at`,
		c.Protocol, c.GateState, c.Version, c.Phase, optStr(c.ActiveExitNodeID), c.ExitsJSON, c.ActiveSource, boolInt(c.SplitEnabled), optTime(c.ObservedAt), optTime(c.LastCheckedAt), c.Reason, fmtTime(c.UpdatedAt))
	return err
}

// --- settings ---

func (s *DB) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.q().QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

func (s *DB) SetSetting(ctx context.Context, key, value string, now time.Time) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, value, fmtTime(now))
	return err
}

func (s *DB) ListSettings(ctx context.Context) (map[string]string, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *DB) SaveAvailability(ctx context.Context, audience string, p store.AvailabilityPoint) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO availability_history(slot,audience,healthy,degraded,unhealthy,unknown)
 VALUES(?,?,?,?,?,?) ON CONFLICT(slot,audience) DO NOTHING`, p.Slot, audience, p.Healthy, p.Degraded, p.Unhealthy, p.Unknown)
	if err != nil {
		return err
	}
	_, err = s.q().ExecContext(ctx, "DELETE FROM availability_history WHERE slot <= ?", p.Slot-30*86400)
	return err
}

func (s *DB) AvailabilityHistory(ctx context.Context, audience string, after int64) ([]store.AvailabilityPoint, error) {
	rows, err := s.q().QueryContext(ctx, "SELECT slot,healthy,degraded,unhealthy,unknown FROM availability_history WHERE audience=? AND slot>? ORDER BY slot", audience, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := []store.AvailabilityPoint{}
	for rows.Next() {
		var p store.AvailabilityPoint
		if err := rows.Scan(&p.Slot, &p.Healthy, &p.Degraded, &p.Unhealthy, &p.Unknown); err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, rows.Err()
}

func probePortsValue(ports *[]int) any {
	if ports == nil {
		return nil
	}
	list := *ports
	if list == nil {
		list = []int{}
	}
	b, err := json.Marshal(list)
	if err != nil {
		return nil
	}
	return string(b)
}
