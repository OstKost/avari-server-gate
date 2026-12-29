package billing

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

func (s *Service) handleGetMyBilling(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireActive(w, r, ac) {
		return
	}
	httpapi.SetNoStore(w)
	view, err := s.UserView(r.Context(), ac.User, s.Now())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, view)
}

func (s *Service) handleGetMyBillingExplanation(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireActive(w, r, ac) {
		return
	}
	httpapi.SetNoStore(w)
	view, err := s.UserView(r.Context(), ac.User, s.Now())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"currency":       view["currency"],
		"symbol":         view["symbol"],
		"current_period": view["current_period"],
		"explanation":    view["explanation"],
		"estimate":       view["estimate"],
	})
}

func (s *Service) handleCreateMyBillingPaymentNotice(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireActive(w, r, ac) {
		return
	}
	if ok, retry := s.AllowRate("billing-notice:user:"+ac.User.ID, 10, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		AmountLMT int64 `json:"amount_lmt"`
	}
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if req.AmountLMT < 1 || req.AmountLMT > MaxTopupLMT {
		httpapi.WriteError(w, r, httpapi.BadRequest("amount_lmt must be between 1 and 10000000"))
		return
	}
	httpapi.SetNoStore(w)
	s.RunIdempotent(w, r, ac, body, false, func() (int, any, string, *httpapi.Error) {
		now := s.Now()
		notice := &store.BillingPaymentNotice{
			ID: shared.NewID(), UserID: ac.User.ID, Login: ac.User.Login,
			AmountLMT: req.AmountLMT, Status: "new", CreatedAt: now,
		}
		if err := s.DB().CreateBillingPaymentNotice(r.Context(), notice); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return 0, nil, "", httpapi.ErrF(http.StatusConflict, "PAYMENT_NOTICE_PENDING", "Уже есть отправленное сообщение о пополнении")
			}
			return 0, nil, "", httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		s.Audit(r.Context(), r, ac, "billing.payment_notice_created", "user", ac.User.ID, "", "success", shared.AuditMeta{"notice_id": notice.ID, "amount_lmt": notice.AmountLMT})
		return http.StatusCreated, map[string]any{"notice": NoticeJSON(notice)}, "", nil
	})
}

// --- Admin billing ---

func (s *Service) handleAdminBillingOverview(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	ctx := r.Context()
	now := s.Now()
	period := PeriodFor(now)
	settings, err := s.DB().GetBillingSettings(ctx)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	nodes, _ := s.DB().ListBillingNodes(ctx)
	users, _ := s.DB().ListBillingUserAccounts(ctx, period)
	notices, _ := s.DB().ListBillingPaymentNotices(ctx, "", 100)
	usageNodes, _ := s.DB().ListUsageNodeStatuses(ctx)
	cost, _ := s.CommonCost(ctx, s.DB())
	var preview []map[string]any
	var previewSum int64
	if charges, _, cerr := s.calculateCharges(ctx, s.DB(), period+"-01", period+"-31", 0); cerr == nil {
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
		noticeItems = append(noticeItems, NoticeJSON(&notices[i]))
	}
	usageNodeItems := make([]map[string]any, 0, len(usageNodes))
	for _, n := range usageNodes {
		usageNodeItems = append(usageNodeItems, map[string]any{
			"node_id": n.NodeID, "last_success_at": shared.FmtTSP(n.LastSuccessAt),
			"last_error": n.LastError, "updated_at": shared.FmtTS(n.UpdatedAt),
		})
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"currency":         Currency,
		"symbol":           Symbol,
		"period":           period,
		"settings":         SettingsJSON(settings),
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

func (s *Service) handleAdminBillingUser(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	ctx := r.Context()
	userID := r.PathValue("user_id")
	u, err := s.DB().GetUserByID(ctx, userID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("USER_NOT_FOUND"))
		return
	}
	acc, _ := s.DB().GetBillingAccount(ctx, userID)
	if acc == nil {
		acc = &store.BillingAccount{UserID: userID}
	}
	txns, _ := s.DB().ListBillingTransactions(ctx, userID, 200)
	userNotices, _ := s.DB().ListBillingPaymentNoticesByUser(ctx, userID, 200)
	notices := make([]map[string]any, 0)
	for i := range userNotices {
		notices = append(notices, NoticeJSON(&userNotices[i]))
	}
	txItems := make([]map[string]any, 0, len(txns))
	for i := range txns {
		txItems = append(txItems, TxJSON(&txns[i]))
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"user_id": u.ID, "login": u.Login, "role": u.Role, "status": u.Status,
		"billing_role": u.BillingRole, "balance_lmt": acc.BalanceLMT,
		"transactions": txItems, "notices": notices,
	})
}

func (s *Service) handleAdminBillingSettings(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireAdmin(w, r, ac) {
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
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if req.RequisitesText != nil && utf8.RuneCountInString(*req.RequisitesText) > MaxRequisites {
		httpapi.WriteError(w, r, httpapi.BadRequest("requisites_text is too long"))
		return
	}
	for _, v := range []*int{req.ProfileShareBPS, req.ServerShareBPS, req.TrafficShareBPS} {
		if v != nil && (*v < 0 || *v > 10000) {
			httpapi.WriteError(w, r, httpapi.BadRequest("share must be between 0 and 10000 basis points"))
			return
		}
	}
	if req.MarkupBPS != nil && (*req.MarkupBPS < 0 || *req.MarkupBPS > 100000) {
		httpapi.WriteError(w, r, httpapi.BadRequest("markup_bps must be between 0 and 100000"))
		return
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	httpapi.SetNoStore(w)
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		var out *store.BillingSettings
		err := s.DB().WithTx(ctx, func(tx store.Store) error {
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
				return httpapi.ErrF(http.StatusBadRequest, "INVALID_FORMULA", "Сумма долей должна быть 100%")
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
			var ae *httpapi.Error
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			return 0, nil, "", httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		s.Audit(ctx, r, ac, "admin.billing.settings_updated", "billing", "settings", "", "success", shared.AuditMeta{
			"profile_share_bps": out.ProfileShareBPS, "server_share_bps": out.ServerShareBPS,
			"traffic_share_bps": out.TrafficShareBPS, "markup_bps": out.MarkupBPS,
		})
		return http.StatusOK, SettingsJSON(out), "", nil
	})
}

func (s *Service) billingApplyManualTransaction(w http.ResponseWriter, r *http.Request, kind string) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm   bool   `json:"confirm"`
		AmountLMT int64  `json:"amount_lmt"`
		Comment   string `json:"comment"`
	}
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if len(req.Comment) > 500 {
		httpapi.WriteError(w, r, httpapi.BadRequest("comment is too long"))
		return
	}
	if kind == "topup" && (req.AmountLMT < 1 || req.AmountLMT > MaxTopupLMT) {
		httpapi.WriteError(w, r, httpapi.BadRequest("amount_lmt must be between 1 and 10000000"))
		return
	}
	if kind == "adjustment" {
		if req.AmountLMT == 0 || req.AmountLMT < -MaxTopupLMT || req.AmountLMT > MaxTopupLMT {
			httpapi.WriteError(w, r, httpapi.BadRequest("amount_lmt must be non-zero and within limits"))
			return
		}
		if strings.TrimSpace(req.Comment) == "" {
			httpapi.WriteError(w, r, httpapi.BadRequest("comment is required for adjustment"))
			return
		}
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	userID := r.PathValue("user_id")
	httpapi.SetNoStore(w)
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		u, err := s.DB().GetUserByID(ctx, userID)
		if err != nil {
			return 0, nil, "", httpapi.ErrNotFound("USER_NOT_FOUND")
		}
		tx := &store.BillingTransaction{
			ID: shared.NewID(), UserID: userID, Kind: kind, AmountLMT: req.AmountLMT,
			Comment: req.Comment, ActorID: ac.User.ID, CreatedAt: now,
		}
		applied, balance, err := s.DB().ApplyBillingTransaction(ctx, tx, now)
		if err != nil || !applied {
			return 0, nil, "", httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		s.Audit(ctx, r, ac, "admin.billing."+kind, "user", userID, "", "success", shared.AuditMeta{"amount_lmt": req.AmountLMT, "transaction_id": tx.ID})
		return http.StatusOK, map[string]any{
			"user_id": userID, "login": u.Login, "balance_lmt": balance,
			"transaction": TxJSON(tx),
		}, "", nil
	})
}

func (s *Service) handleAdminBillingTopup(w http.ResponseWriter, r *http.Request) {
	s.billingApplyManualTransaction(w, r, "topup")
}

func (s *Service) handleAdminBillingAdjust(w http.ResponseWriter, r *http.Request) {
	s.billingApplyManualTransaction(w, r, "adjustment")
}

func (s *Service) handleAdminBillingNoticeConfirm(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool `json:"confirm"`
	}
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	noticeID := r.PathValue("notice_id")
	httpapi.SetNoStore(w)
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		var notice *store.BillingPaymentNotice
		var user *store.User
		var tx *store.BillingTransaction
		var balance int64
		err := s.DB().WithTx(ctx, func(st store.Store) error {
			n, err := st.GetBillingPaymentNotice(ctx, noticeID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return httpapi.ErrNotFound("NOTICE_NOT_FOUND")
				}
				return err
			}
			if n.Status != "new" {
				return httpapi.ErrF(http.StatusConflict, "NOTICE_ALREADY_RESOLVED", "Сообщение уже обработано")
			}
			u, err := st.GetUserByID(ctx, n.UserID)
			if err != nil {
				return httpapi.ErrNotFound("USER_NOT_FOUND")
			}
			t := &store.BillingTransaction{
				ID: shared.NewID(), UserID: n.UserID, Kind: "topup", AmountLMT: n.AmountLMT,
				Comment: "Пополнение по сообщению пользователя", ActorID: ac.User.ID, CreatedAt: now,
			}
			applied, bal, err := st.ApplyBillingTransaction(ctx, t, now)
			if err != nil || !applied {
				return httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
			}
			ok, err := st.ResolveBillingPaymentNotice(ctx, n.ID, "done", ac.User.ID, t.ID, now)
			if err != nil || !ok {
				return httpapi.ErrF(http.StatusConflict, "NOTICE_ALREADY_RESOLVED", "Сообщение уже обработано")
			}
			n.Status = "done"
			n.ResolvedAt = &now
			n.ResolvedBy = ac.User.ID
			n.TransactionID = t.ID
			notice, user, tx, balance = n, u, t, bal
			return nil
		})
		if err != nil {
			var ae *httpapi.Error
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			return 0, nil, "", httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		s.Audit(ctx, r, ac, "admin.billing.notice_confirmed", "user", notice.UserID, "", "success", shared.AuditMeta{"notice_id": notice.ID, "amount_lmt": notice.AmountLMT, "transaction_id": tx.ID})
		if user.TelegramUserID != nil {
			if tgID, err := shared.ParseTelegramID(*user.TelegramUserID); err == nil {
				_ = s.Notifier.SendBillingMessage(ctx, tgID, fmt.Sprintf("Баланс «Лимит» пополнен на %d Ł. Текущий баланс: %d Ł.", notice.AmountLMT, balance))
			}
		}
		return http.StatusOK, map[string]any{
			"notice":      NoticeJSON(notice),
			"balance_lmt": balance,
			"transaction": TxJSON(tx),
		}, "", nil
	})
}

func (s *Service) handleAdminBillingNoticeDismiss(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool `json:"confirm"`
	}
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	noticeID := r.PathValue("notice_id")
	httpapi.SetNoStore(w)
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		ok, err := s.DB().ResolveBillingPaymentNotice(ctx, noticeID, "dismissed", ac.User.ID, "", now)
		if err != nil {
			return 0, nil, "", httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		if !ok {
			if _, getErr := s.DB().GetBillingPaymentNotice(ctx, noticeID); getErr != nil {
				return 0, nil, "", httpapi.ErrNotFound("NOTICE_NOT_FOUND")
			}
			return 0, nil, "", httpapi.ErrF(http.StatusConflict, "NOTICE_ALREADY_RESOLVED", "Сообщение уже обработано")
		}
		n, _ := s.DB().GetBillingPaymentNotice(ctx, noticeID)
		s.Audit(ctx, r, ac, "admin.billing.notice_dismissed", "user", n.UserID, "", "success", shared.AuditMeta{"notice_id": noticeID})
		return http.StatusOK, map[string]any{"notice": NoticeJSON(n)}, "", nil
	})
}
