package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"avari-control-plane/internal/billing"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

const billingCurrency = "LMT"
const billingSymbol = "Ł"

var billingMSK = time.FixedZone("MSK", 3*60*60)

const (
	billingMaxTopupLMT   = int64(10_000_000)
	billingMaxRequisites = 4000
)

type BillingRunResult struct {
	Period            string `json:"period"`
	PlansCreated      int    `json:"plans_created"`
	ChargesApplied    int    `json:"charges_applied"`
	EstimatesCreated  int    `json:"estimates_created"`
	NotificationsSent int    `json:"notifications_sent"`
}

func billingPeriodFor(t time.Time) string { return t.In(billingMSK).Format("2006-01") }
func billingDateFor(t time.Time) string   { return t.In(billingMSK).Format("2006-01-02") }

func billingDaysInMonth(period string) int {
	t, err := time.Parse("2006-01", period)
	if err != nil {
		return 30
	}
	return time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func billingPrevPeriod(period string) string {
	t, err := time.Parse("2006-01", period)
	if err != nil {
		return period
	}
	return t.AddDate(0, -1, 0).Format("2006-01")
}

func billingPeriodRange(period string) (string, string) {
	t, err := time.Parse("2006-01", period)
	if err != nil {
		return period + "-01", period + "-31"
	}
	next := t.AddDate(0, 1, 0)
	return t.Format("2006-01") + "-01", next.Format("2006-01") + "-01"
}

func billingFormula(st *store.BillingSettings) billing.Formula {
	return billing.Formula{
		ProfileShareBPS: st.ProfileShareBPS,
		ServerShareBPS:  st.ServerShareBPS,
		TrafficShareBPS: st.TrafficShareBPS,
		MarkupBPS:       st.MarkupBPS,
	}
}

func billingIsPayer(u *store.User) bool {
	if u == nil || u.Role != "user" || u.Status != "active" {
		return false
	}
	return u.BillingRole == "standard" || u.BillingRole == "premium"
}

func (a *App) listAllUsers(ctx context.Context, st store.Store) ([]store.User, error) {
	var all []store.User
	cursor := ""
	for {
		users, next, err := st.ListUsers(ctx, store.UserFilter{Cursor: cursor, Limit: 100})
		if err != nil {
			return nil, err
		}
		all = append(all, users...)
		if next == "" {
			break
		}
		cursor = next
	}
	return all, nil
}

func (a *App) billingCommonCost(ctx context.Context, st store.Store) (int64, error) {
	nodes, err := st.ListBillingNodes(ctx)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, node := range nodes {
		if !node.BillingExclusive && node.MonthlyCostLMT > 0 {
			total += node.MonthlyCostLMT
		}
	}
	return total, nil
}

func usageMap(rows []store.UsageProfileTotal) map[string]billing.Usage {
	out := map[string]billing.Usage{}
	for _, r := range rows {
		u := out[r.UserID]
		if u.Profiles == nil {
			u.Profiles = map[string]int64{}
		}
		u.Profiles[r.ProfileID] += r.Bytes
		out[r.UserID] = u
	}
	return out
}

func billingPayerIDs(users []store.User) []string {
	out := make([]string, 0, len(users))
	for i := range users {
		if billingIsPayer(&users[i]) {
			out = append(out, users[i].ID)
		}
	}
	sort.Strings(out)
	return out
}

func (a *App) calculateCharges(ctx context.Context, st store.Store, periodStart, periodEnd string, projectFromDay int) ([]billing.Charge, map[string]store.User, error) {
	settings, err := st.GetBillingSettings(ctx)
	if err != nil {
		return nil, nil, err
	}
	formula := billingFormula(settings)
	if err := formula.Validate(); err != nil {
		return nil, nil, err
	}
	cost, err := a.billingCommonCost(ctx, st)
	if err != nil {
		return nil, nil, err
	}
	rows, err := st.UsageProfileTotals(ctx, periodStart, periodEnd)
	if err != nil {
		return nil, nil, err
	}
	usage := usageMap(rows)
	if projectFromDay > 0 {
		days := billingDaysInMonth(periodStart[:7])
		for id, u := range usage {
			usage[id] = billing.ProjectUsage(u, projectFromDay, days)
		}
	}
	users, err := a.listAllUsers(ctx, st)
	if err != nil {
		return nil, nil, err
	}
	payers := billingPayerIDs(users)
	byID := map[string]store.User{}
	for _, u := range users {
		byID[u.ID] = u
	}
	charges, err := billing.Calculate(cost, formula, payers, usage)
	if err != nil {
		return nil, nil, err
	}
	return charges, byID, nil
}

func planDailyAmount(p *store.BillingPlan, day int) int64 {
	if p == nil || p.MonthlyAmountLMT <= 0 || p.DaysInMonth <= 0 || day < 1 || day > p.DaysInMonth {
		return 0
	}
	base := p.MonthlyAmountLMT / int64(p.DaysInMonth)
	rem := p.MonthlyAmountLMT % int64(p.DaysInMonth)
	if int64(day) <= rem {
		return base + 1
	}
	return base
}

// RunBillingOnce performs the idempotent daily billing tick.
func (a *App) RunBillingOnce(ctx context.Context, now time.Time) (BillingRunResult, error) {
	var result BillingRunResult
	now = now.UTC()
	msk := now.In(billingMSK)
	period := msk.Format("2006-01")
	result.Period = period

	settings, err := a.Store.GetBillingSettings(ctx)
	if err != nil {
		return result, err
	}
	state, err := a.Store.GetBillingPeriod(ctx, period)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return result, err
	}

	if state == nil || state.PlanGeneratedAt == nil {
		prev := billingPrevPeriod(period)
		start, end := billingPeriodRange(prev)
		charges, _, cerr := a.calculateCharges(ctx, a.Store, start, end, 0)
		if cerr != nil {
			return result, cerr
		}
		days := billingDaysInMonth(period)
		cost, _ := a.billingCommonCost(ctx, a.Store)
		formulaJSON, _ := json.Marshal(map[string]any{
			"formula":          billingFormula(settings),
			"monthly_cost_lmt": cost,
			"model_version":    1,
			"source_period":    prev,
			"days_in_month":    days,
		})
		plans := make([]store.BillingPlan, 0, len(charges))
		for _, c := range charges {
			plans = append(plans, store.BillingPlan{
				UserID: c.UserID, Period: period, MonthlyAmountLMT: c.MonthlyAmountLMT,
				DaysInMonth: days, ProfilesWithTraffic: c.ProfilesWithTraffic,
				TrafficBytes: c.TrafficBytes, FormulaJSON: string(formulaJSON), CreatedAt: now,
			})
		}
		if err := a.Store.InsertBillingPlans(ctx, plans); err != nil {
			return result, err
		}
		if err := a.Store.MarkBillingPeriodPlan(ctx, period, now); err != nil {
			return result, err
		}
		result.PlansCreated = len(plans)
	}

	plans, err := a.Store.ListBillingPlans(ctx, period)
	if err != nil {
		return result, err
	}
	for i := range plans {
		plan := &plans[i]
		for day := 1; day <= msk.Day(); day++ {
			amount := planDailyAmount(plan, day)
			if amount <= 0 {
				continue
			}
			tx := &store.BillingTransaction{
				ID: newID(), UserID: plan.UserID, Kind: "charge", AmountLMT: -amount,
				Period: period, ChargeDate: fmt.Sprintf("%s-%02d", period, day),
				Comment: "Ежедневное списание", CreatedAt: now,
			}
			applied, _, aerr := a.Store.ApplyBillingTransaction(ctx, tx, now)
			if aerr != nil {
				return result, aerr
			}
			if applied {
				result.ChargesApplied++
			}
		}
	}

	state, _ = a.Store.GetBillingPeriod(ctx, period)
	if msk.Day() >= 20 && (state == nil || state.EstimateGeneratedAt == nil) {
		charges, _, cerr := a.calculateCharges(ctx, a.Store, period+"-01", period+"-20", 20)
		if cerr != nil {
			return result, cerr
		}
		estimates := make([]store.BillingEstimate, 0, len(charges))
		for _, c := range charges {
			estimates = append(estimates, store.BillingEstimate{
				UserID: c.UserID, Period: period, EstimatedMonthlyLMT: c.MonthlyAmountLMT,
				ProfilesWithTraffic: c.ProfilesWithTraffic, TrafficBytes: c.TrafficBytes, CreatedAt: now,
			})
		}
		if err := a.Store.ReplaceBillingEstimates(ctx, period, estimates, now); err != nil {
			return result, err
		}
		if err := a.Store.MarkBillingPeriodEstimate(ctx, period, now); err != nil {
			return result, err
		}
		result.EstimatesCreated = len(estimates)
	}

	notified, err := a.notifyLowBalances(ctx, now, msk, plans)
	if err != nil {
		return result, err
	}
	result.NotificationsSent = notified
	return result, nil
}

func (a *App) notifyLowBalances(ctx context.Context, now time.Time, msk time.Time, plans []store.BillingPlan) (int, error) {
	users, err := a.listAllUsers(ctx, a.Store)
	if err != nil {
		return 0, err
	}
	byID := map[string]store.User{}
	for _, u := range users {
		byID[u.ID] = u
	}
	sent := 0
	for i := range plans {
		plan := &plans[i]
		daily := planDailyAmount(plan, msk.Day())
		if daily <= 0 {
			daily = plan.MonthlyAmountLMT / int64(maxInt(1, plan.DaysInMonth))
		}
		if daily <= 0 {
			continue
		}
		acc, err := a.Store.GetBillingAccount(ctx, plan.UserID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return sent, err
		}
		days := int64(0)
		if acc.BalanceLMT > 0 {
			days = acc.BalanceLMT / daily
		}
		if acc.BalanceLMT > 0 && days > 7 {
			continue
		}
		u := byID[plan.UserID]
		if !billingIsPayer(&u) || u.TelegramUserID == nil {
			continue
		}
		if acc.LastLowBalanceNoticeAt != nil && now.Sub(*acc.LastLowBalanceNoticeAt) < 7*24*time.Hour {
			continue
		}
		tgID, err := parseTelegramID(*u.TelegramUserID)
		if err != nil {
			continue
		}
		var text string
		if acc.BalanceLMT <= 0 {
			text = fmt.Sprintf("Баланс «Лимит»: %d Ł. Пополните кошелёк: пополнение вносится администратором после перевода по реквизитам в личном кабинете.", acc.BalanceLMT)
		} else {
			text = fmt.Sprintf("Баланс «Лимит»: %d Ł — по прогнозу хватит примерно на %d дн. Пополните кошелёк, чтобы не уйти в минус.", acc.BalanceLMT, days)
		}
		if err := a.Notifier.SendBillingMessage(ctx, tgID, text); err != nil {
			a.Log.Warn("billing low balance notification failed", "user_id", plan.UserID, "error", err.Error())
			continue
		}
		if err := a.Store.UpdateBillingLowBalanceNotice(ctx, plan.UserID, now); err != nil {
			return sent, err
		}
		sent++
	}
	return sent, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (a *App) RunBillingLoop(ctx context.Context) {
	if !a.Cfg.Billing.Enabled {
		return
	}
	interval := time.Duration(a.Cfg.Billing.BillingPollIntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 60 * time.Second
	}
	tick := func() {
		if _, err := a.RunBillingOnce(ctx, a.now()); err != nil {
			a.Log.Error("billing loop failed", "error", err.Error())
		}
	}
	tick()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
			tick()
		}
	}
}

// PollUsageOnce fetches cumulative counters from all healthy enabled nodes.
func (a *App) PollUsageOnce(ctx context.Context, now time.Time) (int, error) {
	nodes, err := a.Store.ListNodesWithCapabilities(ctx)
	if err != nil {
		return 0, err
	}
	polled := 0
	for i := range nodes {
		node := nodes[i].Node
		if !node.Enabled || node.Health != "healthy" {
			continue
		}
		ep, err := a.Endpoint(ctx, &node)
		if err != nil {
			_ = a.Store.UpdateUsageNodeStatus(ctx, node.ID, false, "token_unavailable", now)
			continue
		}
		snap, err := a.Gate.GetUsage(ctx, ep)
		if err != nil {
			terr := gate.ErrorCode(err)
			if terr == "" {
				terr = "unavailable"
			}
			_ = a.Store.UpdateUsageNodeStatus(ctx, node.ID, false, terr, now)
			a.Log.Warn("usage poll failed", "node_id", node.ID, "error", terr)
			continue
		}
		if err := a.ingestUsageSnapshot(ctx, node.ID, snap, now); err != nil {
			_ = a.Store.UpdateUsageNodeStatus(ctx, node.ID, false, "ingest_failed", now)
			return polled, err
		}
		_ = a.Store.UpdateUsageNodeStatus(ctx, node.ID, true, "", now)
		polled++
	}
	return polled, nil
}

func (a *App) ingestUsageSnapshot(ctx context.Context, nodeID string, snap *gate.UsageSnapshot, now time.Time) error {
	if snap == nil {
		return nil
	}
	captured := now
	if snap.CapturedAt != "" {
		if t, err := time.Parse(time.RFC3339Nano, snap.CapturedAt); err == nil {
			captured = t
		}
	}
	day := billingDateFor(captured)
	return a.Store.WithTx(ctx, func(tx store.Store) error {
		for _, e := range snap.Entries {
			if e.RxBytes < 0 || e.TxBytes < 0 {
				continue
			}
			cred, err := tx.GetCredential(ctx, e.CredentialID)
			if err != nil || cred.ProfileID == nil {
				continue
			}
			profile, err := tx.GetProfile(ctx, *cred.ProfileID)
			if err != nil || profile.NodeID != nodeID {
				continue
			}
			state, err := tx.GetUsageCounterState(ctx, nodeID, e.CredentialID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			var dRx, dTx int64
			if state == nil {
				dRx, dTx = e.RxBytes, e.TxBytes
			} else if state.Generation == snap.Generation {
				if e.RxBytes >= state.RxBytes {
					dRx = e.RxBytes - state.RxBytes
				} else {
					dRx = e.RxBytes
				}
				if e.TxBytes >= state.TxBytes {
					dTx = e.TxBytes - state.TxBytes
				} else {
					dTx = e.TxBytes
				}
			} else {
				dRx, dTx = e.RxBytes, e.TxBytes
			}
			if dRx < 0 {
				dRx = 0
			}
			if dTx < 0 {
				dTx = 0
			}
			if err := tx.UpsertUsageCounterState(ctx, &store.UsageCounterState{
				NodeID: nodeID, CredentialID: e.CredentialID,
				RxBytes: e.RxBytes, TxBytes: e.TxBytes, Generation: snap.Generation,
				CapturedAt: captured, UpdatedAt: now,
			}); err != nil {
				return err
			}
			if dRx > 0 || dTx > 0 {
				if err := tx.AddUsageDaily(ctx, day, profile.ID, profile.UserID, nodeID, profile.Protocol, profile.Route, dRx, dTx, now); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (a *App) RunUsageLoop(ctx context.Context) {
	if !a.Cfg.Billing.Enabled {
		return
	}
	interval := time.Duration(a.Cfg.Billing.UsagePollIntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 60 * time.Second
	}
	tick := func() {
		if _, err := a.PollUsageOnce(ctx, a.now()); err != nil {
			a.Log.Error("usage loop failed", "error", err.Error())
		}
	}
	tick()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
			tick()
		}
	}
}

func (a *App) currentMonthUsage(ctx context.Context, userID, fromDay, toDay string) (profiles int, traffic int64) {
	rows, err := a.Store.UsageProfileTotals(ctx, fromDay, toDay)
	if err != nil {
		return 0, 0
	}
	for _, r := range rows {
		if r.UserID == userID && r.Bytes > 0 {
			profiles++
			traffic += r.Bytes
		}
	}
	return profiles, traffic
}

func billingNoticeJSON(n *store.BillingPaymentNotice) map[string]any {
	return map[string]any{
		"id": n.ID, "user_id": n.UserID, "login": n.Login, "amount_lmt": n.AmountLMT,
		"status": n.Status, "created_at": fmtTS(n.CreatedAt), "resolved_at": fmtTSP(n.ResolvedAt),
		"resolved_by": n.ResolvedBy, "transaction_id": n.TransactionID,
	}
}

func billingTxJSON(t *store.BillingTransaction) map[string]any {
	return map[string]any{
		"id": t.ID, "kind": t.Kind, "amount_lmt": t.AmountLMT, "period": t.Period,
		"charge_date": t.ChargeDate, "comment": t.Comment, "created_at": fmtTS(t.CreatedAt),
	}
}

func billingSettingsJSON(s *store.BillingSettings) map[string]any {
	return map[string]any{
		"currency": billingCurrency, "symbol": billingSymbol, "requisites_text": s.RequisitesText,
		"profile_share_bps": s.ProfileShareBPS, "server_share_bps": s.ServerShareBPS,
		"traffic_share_bps": s.TrafficShareBPS, "markup_bps": s.MarkupBPS,
		"markup_percent": float64(s.MarkupBPS) / 100,
		"updated_at":     fmtTS(s.UpdatedAt), "updated_by": s.UpdatedBy,
	}
}

func validBillingRole(role string) bool {
	return role == "standard" || role == "premium" || role == "exclusive"
}

// BillingUserView is a safe user-facing projection: no formula coefficients,
// no server costs, no budget and no other users' data.
func (a *App) billingUserView(ctx context.Context, u *store.User, now time.Time) (map[string]any, error) {
	settings, err := a.Store.GetBillingSettings(ctx)
	if err != nil {
		return nil, err
	}
	acc, err := a.Store.GetBillingAccount(ctx, u.ID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		acc = &store.BillingAccount{UserID: u.ID}
	}
	period := billingPeriodFor(now)
	mskDay := now.In(billingMSK).Day()
	txns, err := a.Store.ListBillingTransactions(ctx, u.ID, 100)
	if err != nil {
		return nil, err
	}
	notices, err := a.Store.ListBillingPaymentNoticesByUser(ctx, u.ID, 100)
	if err != nil {
		return nil, err
	}
	myNotices := make([]map[string]any, 0)
	for i := range notices {
		myNotices = append(myNotices, billingNoticeJSON(&notices[i]))
		if len(myNotices) >= 10 {
			break
		}
	}
	txs := make([]map[string]any, 0, len(txns))
	for i := range txns {
		txs = append(txs, billingTxJSON(&txns[i]))
	}

	var plan map[string]any
	daily := int64(0)
	var daysLeft any
	if p, err := a.Store.GetBillingPlan(ctx, u.ID, period); err == nil {
		daily = planDailyAmount(p, mskDay)
		if daily == 0 {
			daily = p.MonthlyAmountLMT / int64(maxInt(1, p.DaysInMonth))
		}
		plan = map[string]any{
			"period": p.Period, "monthly_amount_lmt": p.MonthlyAmountLMT, "daily_amount_lmt": daily,
			"profiles_with_traffic": p.ProfilesWithTraffic, "traffic_bytes": p.TrafficBytes,
			"created_at": fmtTS(p.CreatedAt),
		}
		if daily > 0 {
			if acc.BalanceLMT <= 0 {
				daysLeft = 0
			} else {
				daysLeft = acc.BalanceLMT / daily
			}
		}
	}
	var estimate map[string]any
	if e, err := a.Store.GetBillingEstimate(ctx, u.ID, period); err == nil {
		dailyEst := e.EstimatedMonthlyLMT / int64(maxInt(1, billingDaysInMonth(period)))
		estimate = map[string]any{
			"period": e.Period, "estimated_monthly_lmt": e.EstimatedMonthlyLMT, "estimated_daily_lmt": dailyEst,
			"profiles_with_traffic": e.ProfilesWithTraffic, "traffic_bytes": e.TrafficBytes,
			"created_at": fmtTS(e.CreatedAt),
		}
	}
	periodStart := period + "-01"
	today := billingDateFor(now)
	curProfiles, curTraffic := a.currentMonthUsage(ctx, u.ID, periodStart, today)
	if estimate != nil {
		if v, ok := estimate["profiles_with_traffic"].(int); ok {
			curProfiles = v
		}
		if v, ok := estimate["traffic_bytes"].(int64); ok {
			curTraffic = v
		}
	}
	return map[string]any{
		"currency": billingCurrency, "symbol": billingSymbol, "balance_lmt": acc.BalanceLMT,
		"billing_role": billingRoleOrDefault(u.BillingRole), "requisites_text": settings.RequisitesText,
		"current_period": period, "plan": plan, "estimate": estimate, "days_left": daysLeft,
		"low_balance": plan != nil && (acc.BalanceLMT <= 0 || (daily > 0 && acc.BalanceLMT/daily <= 7)),
		"explanation": map[string]any{
			"profiles_with_traffic": curProfiles,
			"traffic_bytes":         curTraffic,
			"server_share_note":     "Стоимость общих серверов распределяется между пользователями",
			"note":                  "Точная сумма появится после закрытия периода; расчёт учитывает ваши профили, трафик и общую долю серверов",
		},
		"transactions": txs,
		"notices":      myNotices,
	}, nil
}
