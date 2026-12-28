package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"avari-control-plane/internal/store"
)

func (s *DB) GetBillingSettings(ctx context.Context) (*store.BillingSettings, error) {
	var st store.BillingSettings
	var updated string
	err := s.q().QueryRowContext(ctx, `SELECT requisites_text, profile_share_bps, server_share_bps, traffic_share_bps, markup_bps, updated_at, updated_by FROM billing_settings WHERE id=1`).
		Scan(&st.RequisitesText, &st.ProfileShareBPS, &st.ServerShareBPS, &st.TrafficShareBPS, &st.MarkupBPS, &updated, &st.UpdatedBy)
	if err != nil {
		return nil, mapErr(err)
	}
	st.UpdatedAt = parseTime(updated)
	return &st, nil
}

func (s *DB) UpdateBillingSettings(ctx context.Context, st *store.BillingSettings, updatedAt time.Time) error {
	res, err := s.q().ExecContext(ctx, `UPDATE billing_settings SET requisites_text=?, profile_share_bps=?, server_share_bps=?, traffic_share_bps=?, markup_bps=?, updated_at=?, updated_by=? WHERE id=1`,
		st.RequisitesText, st.ProfileShareBPS, st.ServerShareBPS, st.TrafficShareBPS, st.MarkupBPS, fmtTime(updatedAt), st.UpdatedBy)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *DB) EnsureBillingAccount(ctx context.Context, userID string, now time.Time) error {
	_, err := s.q().ExecContext(ctx, `INSERT OR IGNORE INTO billing_accounts(user_id, balance_lmt, updated_at) VALUES (?, 0, ?)`, userID, fmtTime(now))
	return err
}

func (s *DB) GetBillingAccount(ctx context.Context, userID string) (*store.BillingAccount, error) {
	var a store.BillingAccount
	var last sql.NullString
	var updated string
	err := s.q().QueryRowContext(ctx, `SELECT user_id, balance_lmt, last_low_balance_notice_at, updated_at FROM billing_accounts WHERE user_id=?`, userID).
		Scan(&a.UserID, &a.BalanceLMT, &last, &updated)
	if err != nil {
		return nil, mapErr(err)
	}
	a.LastLowBalanceNoticeAt = nTime(last)
	a.UpdatedAt = parseTime(updated)
	return &a, nil
}

// ApplyBillingTransaction inserts an immutable ledger row and updates the
// cached account balance atomically. Daily charges are idempotent by
// (user_id, charge_date); a repeated call returns applied=false.
func (s *DB) ApplyBillingTransaction(ctx context.Context, tx *store.BillingTransaction, now time.Time) (bool, int64, error) {
	var applied bool
	var balance int64
	err := s.WithTx(ctx, func(st store.Store) error {
		db := st.(*DB)
		if tx.Kind == "charge" {
			var existing string
			err := db.q().QueryRowContext(ctx, `SELECT id FROM billing_transactions WHERE user_id=? AND kind='charge' AND charge_date=?`, tx.UserID, tx.ChargeDate).Scan(&existing)
			if err == nil {
				var cur int64
				if err := db.q().QueryRowContext(ctx, `SELECT balance_lmt FROM billing_accounts WHERE user_id=?`, tx.UserID).Scan(&cur); err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				balance = cur
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if _, err := db.q().ExecContext(ctx, `INSERT OR IGNORE INTO billing_accounts(user_id, balance_lmt, updated_at) VALUES (?, 0, ?)`, tx.UserID, fmtTime(now)); err != nil {
			return err
		}
		if _, err := db.q().ExecContext(ctx, `INSERT INTO billing_transactions(id, user_id, kind, amount_lmt, period, charge_date, comment, actor_id, created_at) VALUES (?,?,?,?,?,?,?,?,?)`,
			tx.ID, tx.UserID, tx.Kind, tx.AmountLMT, tx.Period, tx.ChargeDate, tx.Comment, tx.ActorID, fmtTime(tx.CreatedAt)); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return store.ErrConflict
			}
			return err
		}
		res, err := db.q().ExecContext(ctx, `UPDATE billing_accounts SET balance_lmt = balance_lmt + ?, updated_at=? WHERE user_id=?`, tx.AmountLMT, fmtTime(now), tx.UserID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return store.ErrNotFound
		}
		if err := db.q().QueryRowContext(ctx, `SELECT balance_lmt FROM billing_accounts WHERE user_id=?`, tx.UserID).Scan(&balance); err != nil {
			return err
		}
		applied = true
		return nil
	})
	return applied, balance, err
}

func (s *DB) ListBillingTransactions(ctx context.Context, userID string, limit int) ([]store.BillingTransaction, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.q().QueryContext(ctx, `SELECT id, user_id, kind, amount_lmt, period, charge_date, comment, actor_id, created_at FROM billing_transactions WHERE user_id=? ORDER BY created_at DESC, id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.BillingTransaction
	for rows.Next() {
		var t store.BillingTransaction
		var created string
		if err := rows.Scan(&t.ID, &t.UserID, &t.Kind, &t.AmountLMT, &t.Period, &t.ChargeDate, &t.Comment, &t.ActorID, &created); err != nil {
			return nil, err
		}
		t.CreatedAt = parseTime(created)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *DB) UpdateBillingLowBalanceNotice(ctx context.Context, userID string, at time.Time) error {
	_, err := s.q().ExecContext(ctx, `UPDATE billing_accounts SET last_low_balance_notice_at=?, updated_at=? WHERE user_id=?`, fmtTime(at), fmtTime(at), userID)
	return err
}

func (s *DB) GetBillingPeriod(ctx context.Context, period string) (*store.BillingPeriod, error) {
	var p store.BillingPeriod
	var plan, est sql.NullString
	err := s.q().QueryRowContext(ctx, `SELECT period, plan_generated_at, estimate_generated_at FROM billing_periods WHERE period=?`, period).Scan(&p.Period, &plan, &est)
	if err != nil {
		return nil, mapErr(err)
	}
	p.PlanGeneratedAt = nTime(plan)
	p.EstimateGeneratedAt = nTime(est)
	return &p, nil
}

func (s *DB) ensureBillingPeriod(ctx context.Context, period string) error {
	_, err := s.q().ExecContext(ctx, `INSERT OR IGNORE INTO billing_periods(period) VALUES (?)`, period)
	return err
}

func (s *DB) MarkBillingPeriodPlan(ctx context.Context, period string, now time.Time) error {
	if err := s.ensureBillingPeriod(ctx, period); err != nil {
		return err
	}
	_, err := s.q().ExecContext(ctx, `UPDATE billing_periods SET plan_generated_at=? WHERE period=?`, fmtTime(now), period)
	return err
}

func (s *DB) MarkBillingPeriodEstimate(ctx context.Context, period string, now time.Time) error {
	if err := s.ensureBillingPeriod(ctx, period); err != nil {
		return err
	}
	_, err := s.q().ExecContext(ctx, `UPDATE billing_periods SET estimate_generated_at=? WHERE period=?`, fmtTime(now), period)
	return err
}

func (s *DB) InsertBillingPlans(ctx context.Context, plans []store.BillingPlan) error {
	return s.WithTx(ctx, func(st store.Store) error {
		db := st.(*DB)
		for _, p := range plans {
			if _, err := db.q().ExecContext(ctx, `INSERT OR IGNORE INTO billing_plans(user_id, period, monthly_amount_lmt, days_in_month, profiles_with_traffic, traffic_bytes, formula_json, created_at) VALUES (?,?,?,?,?,?,?,?)`,
				p.UserID, p.Period, p.MonthlyAmountLMT, p.DaysInMonth, p.ProfilesWithTraffic, p.TrafficBytes, p.FormulaJSON, fmtTime(p.CreatedAt)); err != nil {
				return err
			}
		}
		return nil
	})
}

func scanBillingPlan(sc interface{ Scan(...any) error }) (*store.BillingPlan, error) {
	var p store.BillingPlan
	var created string
	if err := sc.Scan(&p.UserID, &p.Period, &p.MonthlyAmountLMT, &p.DaysInMonth, &p.ProfilesWithTraffic, &p.TrafficBytes, &p.FormulaJSON, &created); err != nil {
		return nil, err
	}
	p.CreatedAt = parseTime(created)
	return &p, nil
}

func (s *DB) GetBillingPlan(ctx context.Context, userID, period string) (*store.BillingPlan, error) {
	p, err := scanBillingPlan(s.q().QueryRowContext(ctx, `SELECT user_id, period, monthly_amount_lmt, days_in_month, profiles_with_traffic, traffic_bytes, formula_json, created_at FROM billing_plans WHERE user_id=? AND period=?`, userID, period))
	return p, mapErr(err)
}

func (s *DB) ListBillingPlans(ctx context.Context, period string) ([]store.BillingPlan, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT user_id, period, monthly_amount_lmt, days_in_month, profiles_with_traffic, traffic_bytes, formula_json, created_at FROM billing_plans WHERE period=? ORDER BY user_id`, period)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.BillingPlan
	for rows.Next() {
		p, err := scanBillingPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *DB) ReplaceBillingEstimates(ctx context.Context, period string, items []store.BillingEstimate, now time.Time) error {
	return s.WithTx(ctx, func(st store.Store) error {
		db := st.(*DB)
		if _, err := db.q().ExecContext(ctx, `DELETE FROM billing_estimates WHERE period=?`, period); err != nil {
			return err
		}
		for _, e := range items {
			if _, err := db.q().ExecContext(ctx, `INSERT INTO billing_estimates(user_id, period, estimated_monthly_lmt, profiles_with_traffic, traffic_bytes, created_at) VALUES (?,?,?,?,?,?)`,
				e.UserID, period, e.EstimatedMonthlyLMT, e.ProfilesWithTraffic, e.TrafficBytes, fmtTime(now)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *DB) ListBillingEstimates(ctx context.Context, period string) ([]store.BillingEstimate, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT user_id, period, estimated_monthly_lmt, profiles_with_traffic, traffic_bytes, created_at FROM billing_estimates WHERE period=? ORDER BY user_id`, period)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.BillingEstimate
	for rows.Next() {
		var e store.BillingEstimate
		var created string
		if err := rows.Scan(&e.UserID, &e.Period, &e.EstimatedMonthlyLMT, &e.ProfilesWithTraffic, &e.TrafficBytes, &created); err != nil {
			return nil, err
		}
		e.CreatedAt = parseTime(created)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *DB) GetBillingEstimate(ctx context.Context, userID, period string) (*store.BillingEstimate, error) {
	var e store.BillingEstimate
	var created string
	err := s.q().QueryRowContext(ctx, `SELECT user_id, period, estimated_monthly_lmt, profiles_with_traffic, traffic_bytes, created_at FROM billing_estimates WHERE user_id=? AND period=?`, userID, period).
		Scan(&e.UserID, &e.Period, &e.EstimatedMonthlyLMT, &e.ProfilesWithTraffic, &e.TrafficBytes, &created)
	if err != nil {
		return nil, mapErr(err)
	}
	e.CreatedAt = parseTime(created)
	return &e, nil
}

func (s *DB) ListBillingUserAccounts(ctx context.Context, period string) ([]store.BillingUserAccount, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT u.id, u.login, u.role, u.status, u.billing_role,
		COALESCE(a.balance_lmt, 0),
		COALESCE(p.monthly_amount_lmt, 0), COALESCE(p.profiles_with_traffic, 0), COALESCE(p.traffic_bytes, 0),
		COALESCE(e.estimated_monthly_lmt, 0), COALESCE(e.profiles_with_traffic, 0), COALESCE(e.traffic_bytes, 0)
		FROM users u
		LEFT JOIN billing_accounts a ON a.user_id = u.id
		LEFT JOIN billing_plans p ON p.user_id = u.id AND p.period = ?
		LEFT JOIN billing_estimates e ON e.user_id = u.id AND e.period = ?
		WHERE u.role = 'user'
		ORDER BY u.login, u.id`, period, period)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.BillingUserAccount
	for rows.Next() {
		var a store.BillingUserAccount
		if err := rows.Scan(&a.UserID, &a.Login, &a.Role, &a.Status, &a.BillingRole, &a.BalanceLMT,
			&a.MonthlyAmountLMT, &a.PlanProfiles, &a.PlanTrafficBytes,
			&a.EstimateMonthlyLMT, &a.EstimateProfiles, &a.EstimateTrafficBytes); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *DB) ListBillingNodes(ctx context.Context) ([]store.BillingNodeCost, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT id, slug, display_name, enabled, billing_exclusive, monthly_cost_lmt FROM nodes ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.BillingNodeCost
	for rows.Next() {
		var n store.BillingNodeCost
		var enabled, excl int
		if err := rows.Scan(&n.NodeID, &n.Slug, &n.DisplayName, &enabled, &excl, &n.MonthlyCostLMT); err != nil {
			return nil, err
		}
		n.Enabled = enabled == 1
		n.BillingExclusive = excl == 1
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *DB) CreateBillingPaymentNotice(ctx context.Context, n *store.BillingPaymentNotice) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO billing_payment_notices(id, user_id, amount_lmt, status, created_at) VALUES (?,?,?,?,?)`,
		n.ID, n.UserID, n.AmountLMT, n.Status, fmtTime(n.CreatedAt))
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
		return store.ErrConflict
	}
	return err
}

func scanBillingNotice(sc interface{ Scan(...any) error }) (*store.BillingPaymentNotice, error) {
	var n store.BillingPaymentNotice
	var created string
	var resolved sql.NullString
	if err := sc.Scan(&n.ID, &n.UserID, &n.Login, &n.AmountLMT, &n.Status, &created, &resolved, &n.ResolvedBy, &n.TransactionID); err != nil {
		return nil, err
	}
	n.CreatedAt = parseTime(created)
	n.ResolvedAt = nTime(resolved)
	return &n, nil
}

const billingNoticeSelect = `SELECT n.id, n.user_id, COALESCE(u.login, ''), n.amount_lmt, n.status, n.created_at, n.resolved_at, n.resolved_by, n.transaction_id FROM billing_payment_notices n LEFT JOIN users u ON u.id = n.user_id`

func (s *DB) GetBillingPaymentNotice(ctx context.Context, id string) (*store.BillingPaymentNotice, error) {
	n, err := scanBillingNotice(s.q().QueryRowContext(ctx, billingNoticeSelect+` WHERE n.id=?`, id))
	return n, mapErr(err)
}

func (s *DB) ListBillingPaymentNotices(ctx context.Context, status string, limit int) ([]store.BillingPaymentNotice, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	where := "1=1"
	args := []any{}
	if status != "" {
		where = "n.status=?"
		args = append(args, status)
	}
	args = append(args, limit)
	rows, err := s.q().QueryContext(ctx, billingNoticeSelect+` WHERE `+where+` ORDER BY n.created_at DESC, n.id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.BillingPaymentNotice
	for rows.Next() {
		n, err := scanBillingNotice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

func (s *DB) ListBillingPaymentNoticesByUser(ctx context.Context, userID string, limit int) ([]store.BillingPaymentNotice, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.q().QueryContext(ctx, billingNoticeSelect+` WHERE n.user_id=? ORDER BY n.created_at DESC, n.id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.BillingPaymentNotice
	for rows.Next() {
		n, err := scanBillingNotice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

func (s *DB) ResolveBillingPaymentNotice(ctx context.Context, id, status, resolvedBy, transactionID string, now time.Time) (bool, error) {
	res, err := s.q().ExecContext(ctx, `UPDATE billing_payment_notices SET status=?, resolved_at=?, resolved_by=?, transaction_id=? WHERE id=? AND status='new'`,
		status, fmtTime(now), resolvedBy, transactionID, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// --- usage ---

func (s *DB) GetUsageCounterState(ctx context.Context, nodeID, credentialID string) (*store.UsageCounterState, error) {
	var st store.UsageCounterState
	var captured, updated string
	err := s.q().QueryRowContext(ctx, `SELECT node_id, credential_id, rx_bytes, tx_bytes, generation, captured_at, updated_at FROM usage_counter_state WHERE node_id=? AND credential_id=?`, nodeID, credentialID).
		Scan(&st.NodeID, &st.CredentialID, &st.RxBytes, &st.TxBytes, &st.Generation, &captured, &updated)
	if err != nil {
		return nil, mapErr(err)
	}
	st.CapturedAt = parseTime(captured)
	st.UpdatedAt = parseTime(updated)
	return &st, nil
}

func (s *DB) UpsertUsageCounterState(ctx context.Context, st *store.UsageCounterState) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO usage_counter_state(node_id, credential_id, rx_bytes, tx_bytes, generation, captured_at, updated_at)
		VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(node_id, credential_id) DO UPDATE SET rx_bytes=excluded.rx_bytes, tx_bytes=excluded.tx_bytes, generation=excluded.generation, captured_at=excluded.captured_at, updated_at=excluded.updated_at`,
		st.NodeID, st.CredentialID, st.RxBytes, st.TxBytes, st.Generation, fmtTime(st.CapturedAt), fmtTime(st.UpdatedAt))
	return err
}

func (s *DB) AddUsageDaily(ctx context.Context, day, profileID, userID, nodeID, protocol, route string, rxBytes, txBytes int64, now time.Time) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO usage_daily(day, profile_id, user_id, node_id, protocol, route, rx_bytes, tx_bytes, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(day, profile_id) DO UPDATE SET rx_bytes=rx_bytes+excluded.rx_bytes, tx_bytes=tx_bytes+excluded.tx_bytes, updated_at=excluded.updated_at`,
		day, profileID, userID, nodeID, protocol, route, rxBytes, txBytes, fmtTime(now))
	return err
}

func (s *DB) UsageProfileTotals(ctx context.Context, fromDay, toDay string) ([]store.UsageProfileTotal, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT user_id, profile_id, SUM(rx_bytes + tx_bytes) AS bytes FROM usage_daily WHERE day >= ? AND day <= ? GROUP BY user_id, profile_id HAVING bytes > 0 ORDER BY user_id, profile_id`, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.UsageProfileTotal
	for rows.Next() {
		var u store.UsageProfileTotal
		if err := rows.Scan(&u.UserID, &u.ProfileID, &u.Bytes); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UsageProfileTotalsForUser использует индекс idx_usage_daily_user_day и не
// читает чужие строки usage_daily при пользовательских запросах.
func (s *DB) UsageProfileTotalsForUser(ctx context.Context, userID, fromDay, toDay string) ([]store.UsageProfileTotal, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT user_id, profile_id, SUM(rx_bytes + tx_bytes) AS bytes FROM usage_daily WHERE user_id = ? AND day >= ? AND day <= ? GROUP BY user_id, profile_id HAVING bytes > 0 ORDER BY profile_id`, userID, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.UsageProfileTotal
	for rows.Next() {
		var u store.UsageProfileTotal
		if err := rows.Scan(&u.UserID, &u.ProfileID, &u.Bytes); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *DB) UpdateUsageNodeStatus(ctx context.Context, nodeID string, success bool, errText string, now time.Time) error {
	if success {
		_, err := s.q().ExecContext(ctx, `INSERT INTO usage_node_status(node_id, last_success_at, last_error, updated_at) VALUES (?,?,?,?)
			ON CONFLICT(node_id) DO UPDATE SET last_success_at=excluded.last_success_at, last_error='', updated_at=excluded.updated_at`,
			nodeID, fmtTime(now), "", fmtTime(now))
		return err
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO usage_node_status(node_id, last_success_at, last_error, updated_at) VALUES (?,NULL,?,?)
		ON CONFLICT(node_id) DO UPDATE SET last_error=excluded.last_error, updated_at=excluded.updated_at`,
		nodeID, errText, fmtTime(now))
	return err
}

func (s *DB) ListUsageNodeStatuses(ctx context.Context) ([]store.UsageNodeStatus, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT node_id, last_success_at, last_error, updated_at FROM usage_node_status ORDER BY node_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.UsageNodeStatus
	for rows.Next() {
		var n store.UsageNodeStatus
		var success sql.NullString
		var updated string
		if err := rows.Scan(&n.NodeID, &success, &n.LastError, &updated); err != nil {
			return nil, err
		}
		n.LastSuccessAt = nTime(success)
		n.UpdatedAt = parseTime(updated)
		out = append(out, n)
	}
	return out, rows.Err()
}
