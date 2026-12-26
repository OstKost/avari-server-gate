package app

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"avari-control-plane/internal/store"
)

func (a *App) handleGetMyBilling(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireActive(w, r, ac) {
		return
	}
	setNoStore(w)
	view, err := a.billingUserView(r.Context(), ac.User, a.now())
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (a *App) handleGetMyBillingExplanation(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireActive(w, r, ac) {
		return
	}
	setNoStore(w)
	view, err := a.billingUserView(r.Context(), ac.User, a.now())
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"currency":       view["currency"],
		"symbol":         view["symbol"],
		"current_period": view["current_period"],
		"explanation":    view["explanation"],
		"estimate":       view["estimate"],
	})
}

func (a *App) handleCreateMyBillingPaymentNotice(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireActive(w, r, ac) {
		return
	}
	if ok, retry := a.allowRate("billing-notice:user:"+ac.User.ID, 10, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		AmountLMT int64 `json:"amount_lmt"`
	}
	body, e := decodeJSONBody(r, &req, false)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	if req.AmountLMT < 1 || req.AmountLMT > billingMaxTopupLMT {
		a.writeError(w, r, badRequest("amount_lmt must be between 1 and 10000000"))
		return
	}
	setNoStore(w)
	a.runIdempotent(w, r, ac, body, false, func() (int, any, string, *apiError) {
		now := a.now()
		notice := &store.BillingPaymentNotice{
			ID: newID(), UserID: ac.User.ID, Login: ac.User.Login,
			AmountLMT: req.AmountLMT, Status: "new", CreatedAt: now,
		}
		if err := a.Store.CreateBillingPaymentNotice(r.Context(), notice); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return 0, nil, "", errf(http.StatusConflict, "PAYMENT_NOTICE_PENDING", "Уже есть отправленное сообщение о пополнении")
			}
			return 0, nil, "", errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		a.audit(r.Context(), r, ac, "billing.payment_notice_created", "user", ac.User.ID, "", "success", auditMeta{"notice_id": notice.ID, "amount_lmt": notice.AmountLMT})
		return http.StatusCreated, map[string]any{"notice": billingNoticeJSON(notice)}, "", nil
	})
}

// --- Admin billing ---

func (a *App) handleAdminBillingOverview(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireAdmin(w, r, ac) {
		return
	}
	ctx := r.Context()
	now := a.now()
	period := billingPeriodFor(now)
	settings, err := a.Store.GetBillingSettings(ctx)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	nodes, _ := a.Store.ListBillingNodes(ctx)
	users, _ := a.Store.ListBillingUserAccounts(ctx, period)
	notices, _ := a.Store.ListBillingPaymentNotices(ctx, "", 100)
	usageNodes, _ := a.Store.ListUsageNodeStatuses(ctx)
	cost, _ := a.billingCommonCost(ctx, a.Store)
	var preview []map[string]any
	var previewSum int64
	if charges, _, cerr := a.calculateCharges(ctx, a.Store, period+"-01", period+"-31", 0); cerr == nil {
		for _, c := range charges {
			previewSum += c.MonthlyAmountLMT
			preview = append(preview, map[string]any{
				"user_id": c.UserID, "monthly_amount_lmt": c.MonthlyAmountLMT,
				"profiles_with_traffic": c.ProfilesWithTraffic, "traffic_bytes": c.TrafficBytes,
			})
		}
	}
	nodeItems := make([]map[string]any, 0, len(nodes))
	for _, n := range nodes {
		nodeItems = append(nodeItems, map[string]any{
			"node_id": n.NodeID, "slug": n.Slug, "display_name": n.DisplayName,
			"enabled": n.Enabled, "billing_exclusive": n.BillingExclusive, "monthly_cost_lmt": n.MonthlyCostLMT,
		})
	}
	userItems := make([]map[string]any, 0, len(users))
	for _, u := range users {
		userItems = append(userItems, map[string]any{
			"user_id": u.UserID, "login": u.Login, "role": u.Role, "status": u.Status,
			"billing_role": u.BillingRole, "balance_lmt": u.BalanceLMT,
			"monthly_amount_lmt": u.MonthlyAmountLMT, "plan_profiles": u.PlanProfiles,
			"plan_traffic_bytes":   u.PlanTrafficBytes,
			"estimate_monthly_lmt": u.EstimateMonthlyLMT, "estimate_profiles": u.EstimateProfiles,
			"estimate_traffic_bytes": u.EstimateTrafficBytes,
		})
	}
	noticeItems := make([]map[string]any, 0, len(notices))
	for i := range notices {
		noticeItems = append(noticeItems, billingNoticeJSON(&notices[i]))
	}
	usageNodeItems := make([]map[string]any, 0, len(usageNodes))
	for _, n := range usageNodes {
		usageNodeItems = append(usageNodeItems, map[string]any{
			"node_id": n.NodeID, "last_success_at": fmtTSP(n.LastSuccessAt),
			"last_error": n.LastError, "updated_at": fmtTS(n.UpdatedAt),
		})
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"currency":         billingCurrency,
		"symbol":           billingSymbol,
		"period":           period,
		"settings":         billingSettingsJSON(settings),
		"monthly_cost_lmt": cost,
		"nodes":            nodeItems,
		"users":            userItems,
		"notices":          noticeItems,
		"usage_nodes":      usageNodeItems,
		"preview": map[string]any{
			"total_lmt": previewSum,
			"charges":   preview,
		},
	})
}

func (a *App) handleAdminBillingUser(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireAdmin(w, r, ac) {
		return
	}
	ctx := r.Context()
	userID := r.PathValue("user_id")
	u, err := a.Store.GetUserByID(ctx, userID)
	if err != nil {
		a.writeError(w, r, errNotFound("USER_NOT_FOUND"))
		return
	}
	acc, _ := a.Store.GetBillingAccount(ctx, userID)
	if acc == nil {
		acc = &store.BillingAccount{UserID: userID}
	}
	txns, _ := a.Store.ListBillingTransactions(ctx, userID, 200)
	userNotices, _ := a.Store.ListBillingPaymentNoticesByUser(ctx, userID, 200)
	notices := make([]map[string]any, 0)
	for i := range userNotices {
		notices = append(notices, billingNoticeJSON(&userNotices[i]))
	}
	txItems := make([]map[string]any, 0, len(txns))
	for i := range txns {
		txItems = append(txItems, billingTxJSON(&txns[i]))
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id": u.ID, "login": u.Login, "role": u.Role, "status": u.Status,
		"billing_role": u.BillingRole, "balance_lmt": acc.BalanceLMT,
		"transactions": txItems, "notices": notices,
	})
}

func (a *App) handleAdminBillingSettings(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm         bool    `json:"confirm"`
		RequisitesText  *string `json:"requisites_text"`
		ProfileShareBPS *int    `json:"profile_share_bps"`
		ServerShareBPS  *int    `json:"server_share_bps"`
		TrafficShareBPS *int    `json:"traffic_share_bps"`
		MarkupBPS       *int    `json:"markup_bps"`
	}
	body, e := decodeJSONBody(r, &req, false)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	if req.RequisitesText != nil && utf8.RuneCountInString(*req.RequisitesText) > billingMaxRequisites {
		a.writeError(w, r, badRequest("requisites_text is too long"))
		return
	}
	for _, v := range []*int{req.ProfileShareBPS, req.ServerShareBPS, req.TrafficShareBPS} {
		if v != nil && (*v < 0 || *v > 10000) {
			a.writeError(w, r, badRequest("share must be between 0 and 10000 basis points"))
			return
		}
	}
	if req.MarkupBPS != nil && (*req.MarkupBPS < 0 || *req.MarkupBPS > 100000) {
		a.writeError(w, r, badRequest("markup_bps must be between 0 and 100000"))
		return
	}
	if !a.requireStepUp(w, r, ac, req.Confirm) {
		return
	}
	setNoStore(w)
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		ctx := r.Context()
		now := a.now()
		var out *store.BillingSettings
		err := a.Store.WithTx(ctx, func(tx store.Store) error {
			cur, err := tx.GetBillingSettings(ctx)
			if err != nil {
				return err
			}
			if req.RequisitesText != nil {
				cur.RequisitesText = *req.RequisitesText
			}
			if req.ProfileShareBPS != nil {
				cur.ProfileShareBPS = *req.ProfileShareBPS
			}
			if req.ServerShareBPS != nil {
				cur.ServerShareBPS = *req.ServerShareBPS
			}
			if req.TrafficShareBPS != nil {
				cur.TrafficShareBPS = *req.TrafficShareBPS
			}
			if req.MarkupBPS != nil {
				cur.MarkupBPS = *req.MarkupBPS
			}
			if cur.ProfileShareBPS+cur.ServerShareBPS+cur.TrafficShareBPS != 10000 {
				return errf(http.StatusBadRequest, "INVALID_FORMULA", "Сумма долей должна быть 100%")
			}
			cur.UpdatedAt = now
			cur.UpdatedBy = ac.User.ID
			if err := tx.UpdateBillingSettings(ctx, cur, now); err != nil {
				return err
			}
			out = cur
			return nil
		})
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			return 0, nil, "", errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		a.audit(ctx, r, ac, "admin.billing.settings_updated", "billing", "settings", "", "success", auditMeta{
			"profile_share_bps": out.ProfileShareBPS, "server_share_bps": out.ServerShareBPS,
			"traffic_share_bps": out.TrafficShareBPS, "markup_bps": out.MarkupBPS,
		})
		return http.StatusOK, billingSettingsJSON(out), "", nil
	})
}

func (a *App) billingApplyManualTransaction(w http.ResponseWriter, r *http.Request, kind string) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm   bool   `json:"confirm"`
		AmountLMT int64  `json:"amount_lmt"`
		Comment   string `json:"comment"`
	}
	body, e := decodeJSONBody(r, &req, false)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	if len(req.Comment) > 500 {
		a.writeError(w, r, badRequest("comment is too long"))
		return
	}
	if kind == "topup" && (req.AmountLMT < 1 || req.AmountLMT > billingMaxTopupLMT) {
		a.writeError(w, r, badRequest("amount_lmt must be between 1 and 10000000"))
		return
	}
	if kind == "adjustment" {
		if req.AmountLMT == 0 || req.AmountLMT < -billingMaxTopupLMT || req.AmountLMT > billingMaxTopupLMT {
			a.writeError(w, r, badRequest("amount_lmt must be non-zero and within limits"))
			return
		}
		if strings.TrimSpace(req.Comment) == "" {
			a.writeError(w, r, badRequest("comment is required for adjustment"))
			return
		}
	}
	if !a.requireStepUp(w, r, ac, req.Confirm) {
		return
	}
	userID := r.PathValue("user_id")
	setNoStore(w)
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		ctx := r.Context()
		now := a.now()
		u, err := a.Store.GetUserByID(ctx, userID)
		if err != nil {
			return 0, nil, "", errNotFound("USER_NOT_FOUND")
		}
		tx := &store.BillingTransaction{
			ID: newID(), UserID: userID, Kind: kind, AmountLMT: req.AmountLMT,
			Comment: req.Comment, ActorID: ac.User.ID, CreatedAt: now,
		}
		applied, balance, err := a.Store.ApplyBillingTransaction(ctx, tx, now)
		if err != nil || !applied {
			return 0, nil, "", errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		a.audit(ctx, r, ac, "admin.billing."+kind, "user", userID, "", "success", auditMeta{"amount_lmt": req.AmountLMT, "transaction_id": tx.ID})
		return http.StatusOK, map[string]any{
			"user_id": userID, "login": u.Login, "balance_lmt": balance,
			"transaction": billingTxJSON(tx),
		}, "", nil
	})
}

func (a *App) handleAdminBillingTopup(w http.ResponseWriter, r *http.Request) {
	a.billingApplyManualTransaction(w, r, "topup")
}

func (a *App) handleAdminBillingAdjust(w http.ResponseWriter, r *http.Request) {
	a.billingApplyManualTransaction(w, r, "adjustment")
}

func (a *App) handleAdminBillingNoticeConfirm(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool `json:"confirm"`
	}
	body, e := decodeJSONBody(r, &req, false)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	if !a.requireStepUp(w, r, ac, req.Confirm) {
		return
	}
	noticeID := r.PathValue("notice_id")
	setNoStore(w)
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		ctx := r.Context()
		now := a.now()
		var notice *store.BillingPaymentNotice
		var user *store.User
		var tx *store.BillingTransaction
		var balance int64
		err := a.Store.WithTx(ctx, func(st store.Store) error {
			n, err := st.GetBillingPaymentNotice(ctx, noticeID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return errNotFound("NOTICE_NOT_FOUND")
				}
				return err
			}
			if n.Status != "new" {
				return errf(http.StatusConflict, "NOTICE_ALREADY_RESOLVED", "Сообщение уже обработано")
			}
			u, err := st.GetUserByID(ctx, n.UserID)
			if err != nil {
				return errNotFound("USER_NOT_FOUND")
			}
			t := &store.BillingTransaction{
				ID: newID(), UserID: n.UserID, Kind: "topup", AmountLMT: n.AmountLMT,
				Comment: "Пополнение по сообщению пользователя", ActorID: ac.User.ID, CreatedAt: now,
			}
			applied, bal, err := st.ApplyBillingTransaction(ctx, t, now)
			if err != nil || !applied {
				return errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
			}
			ok, err := st.ResolveBillingPaymentNotice(ctx, n.ID, "done", ac.User.ID, t.ID, now)
			if err != nil || !ok {
				return errf(http.StatusConflict, "NOTICE_ALREADY_RESOLVED", "Сообщение уже обработано")
			}
			n.Status = "done"
			n.ResolvedAt = &now
			n.ResolvedBy = ac.User.ID
			n.TransactionID = t.ID
			notice, user, tx, balance = n, u, t, bal
			return nil
		})
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			return 0, nil, "", errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		a.audit(ctx, r, ac, "admin.billing.notice_confirmed", "user", notice.UserID, "", "success", auditMeta{"notice_id": notice.ID, "amount_lmt": notice.AmountLMT, "transaction_id": tx.ID})
		if user.TelegramUserID != nil {
			if tgID, err := parseTelegramID(*user.TelegramUserID); err == nil {
				_ = a.Notifier.SendBillingMessage(ctx, tgID, fmt.Sprintf("Баланс «Лимит» пополнен на %d Ł. Текущий баланс: %d Ł.", notice.AmountLMT, balance))
			}
		}
		return http.StatusOK, map[string]any{
			"notice":      billingNoticeJSON(notice),
			"balance_lmt": balance,
			"transaction": billingTxJSON(tx),
		}, "", nil
	})
}

func (a *App) handleAdminBillingNoticeDismiss(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool `json:"confirm"`
	}
	body, e := decodeJSONBody(r, &req, false)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	if !a.requireStepUp(w, r, ac, req.Confirm) {
		return
	}
	noticeID := r.PathValue("notice_id")
	setNoStore(w)
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		ctx := r.Context()
		now := a.now()
		ok, err := a.Store.ResolveBillingPaymentNotice(ctx, noticeID, "dismissed", ac.User.ID, "", now)
		if err != nil {
			return 0, nil, "", errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		if !ok {
			if _, getErr := a.Store.GetBillingPaymentNotice(ctx, noticeID); getErr != nil {
				return 0, nil, "", errNotFound("NOTICE_NOT_FOUND")
			}
			return 0, nil, "", errf(http.StatusConflict, "NOTICE_ALREADY_RESOLVED", "Сообщение уже обработано")
		}
		n, _ := a.Store.GetBillingPaymentNotice(ctx, noticeID)
		a.audit(ctx, r, ac, "admin.billing.notice_dismissed", "user", n.UserID, "", "success", auditMeta{"notice_id": noticeID})
		return http.StatusOK, map[string]any{"notice": billingNoticeJSON(n)}, "", nil
	})
}
