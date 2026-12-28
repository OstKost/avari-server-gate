package app

import (
	"errors"
	"net/http"
	"strconv"

	"avari-control-plane/internal/store"
)

func notificationItem(id, kind, tone, title, body, href string) map[string]any {
	return map[string]any{
		"id":    id,
		"kind":  kind,
		"tone":  tone,
		"title": title,
		"body":  body,
		"href":  href,
	}
}

// handleGetMyNotifications отдаёт активные события кабинета, собранные из
// существующих данных: биллинг, ожидающие заявки MCP и недоступные профили.
func (a *App) handleGetMyNotifications(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireActive(w, r, ac) {
		return
	}
	ctx := r.Context()
	now := a.now()
	items := []map[string]any{}

	acc, accErr := a.Store.GetBillingAccount(ctx, ac.User.ID)
	if errors.Is(accErr, store.ErrNotFound) {
		acc = &store.BillingAccount{UserID: ac.User.ID}
		accErr = nil
	}
	if accErr == nil {
		period := billingPeriodFor(now)
		low := false
		if plan, perr := a.Store.GetBillingPlan(ctx, ac.User.ID, period); perr == nil && plan != nil {
			daily := planDailyAmount(plan, now.In(billingMSK).Day())
			if daily == 0 {
				daily = plan.MonthlyAmountLMT / int64(maxInt(1, plan.DaysInMonth))
			}
			low = acc.BalanceLMT <= 0 || (daily > 0 && acc.BalanceLMT/daily <= 7)
		}
		if low {
			body := "Пополните баланс, чтобы ежедневное списание продолжало работать."
			if acc.BalanceLMT <= 0 {
				body = "Баланс исчерпан или отрицательный — пополните кошелёк."
			}
			items = append(items, notificationItem(
				"billing_low_balance", "billing", "warning",
				"Пора пополнить баланс", body, "/app#billing",
			))
		}
	}
	if notices, err := a.Store.ListBillingPaymentNoticesByUser(ctx, ac.User.ID, 100); err == nil {
		for i := range notices {
			if notices[i].Status == "new" {
				items = append(items, notificationItem(
					"billing_notice_pending", "billing", "info",
					"Сообщение о пополнении отправлено",
					"Администратор проверит перевод и пополнит баланс.",
					"/app#billing",
				))
				break
			}
		}
	}

	_ = a.Store.ExpireOverdueMCPActions(ctx, ac.User.ID, now)
	if pending, err := a.Store.CountPendingMCPActions(ctx, ac.User.ID, now); err == nil && pending > 0 {
		items = append(items, notificationItem(
			"mcp_actions_pending", "mcp", "warning",
			"Заявки AI-агентов ждут решения",
			pluralizeCount(pending, "заявка ждёт", "заявки ждут", "заявок ждут")+" вашего подтверждения.",
			"/app/agents",
		))
	}

	if profiles, _, err := a.Store.ListProfiles(ctx, store.ProfileFilter{
		UserID: ac.User.ID, Status: "unavailable", Limit: 100,
	}); err == nil && len(profiles) > 0 {
		items = append(items, notificationItem(
			"profiles_unavailable", "profile", "danger",
			"Есть недоступные ключи",
			pluralizeCount(len(profiles), "ключ сейчас недоступен", "ключа сейчас недоступны", "ключей сейчас недоступны")+".",
			"/app#keys",
		))
	}

	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
}

// handleGetAdminNotifications отдаёт счётчики для навигации и активные
// события админ-контура, собранные из существующих очередей и статусов.
func (a *App) handleGetAdminNotifications(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	ctx := r.Context()
	items := []map[string]any{}

	pendingRegs, _ := a.Store.CountPendingRegistrations(ctx)
	pendingOps, _ := a.Store.CountPendingOperations(ctx)

	newNotices := 0
	if notices, err := a.Store.ListBillingPaymentNotices(ctx, "new", 100); err == nil {
		for i := range notices {
			if notices[i].Status == "new" {
				newNotices++
			}
		}
	}

	problemNodes := 0
	if nodes, err := a.Store.ListNodesWithCapabilities(ctx); err == nil {
		nodes = a.effectiveNodeList(ctx, nodes)
		for i := range nodes {
			if !nodes[i].Node.Enabled {
				continue
			}
			if nodes[i].Node.Health == "unhealthy" || nodes[i].Node.Health == "degraded" {
				problemNodes++
			}
		}
	}

	if pendingRegs > 0 {
		items = append(items, notificationItem(
			"admin_registrations_pending", "registration", "warning",
			"Заявки ждут решения",
			pluralizeCount(pendingRegs, "новая заявка ждёт", "новые заявки ждут", "новых заявок ждут")+" подтверждения.",
			"/admin/registrations",
		))
	}
	if pendingOps > 0 {
		items = append(items, notificationItem(
			"admin_operations_pending", "operation", "info",
			"Операции в работе",
			pluralizeCount(pendingOps, "операция ожидает", "операции ожидают", "операций ожидают")+" применения.",
			"/admin/operations",
		))
	}
	if newNotices > 0 {
		items = append(items, notificationItem(
			"admin_billing_notices", "billing", "warning",
			"Новые сообщения о пополнении",
			pluralizeCount(newNotices, "сообщение ждёт", "сообщения ждут", "сообщений ждут")+" проверки.",
			"/admin/billing",
		))
	}
	if problemNodes > 0 {
		items = append(items, notificationItem(
			"admin_nodes_problem", "node", "danger",
			"Проблемные узлы",
			pluralizeCount(problemNodes, "узел недоступен или деградирован", "узла недоступны или деградированы", "узлов недоступны или деградированы")+".",
			"/admin/nodes",
		))
	}

	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": len(items),
		"counters": map[string]any{
			"pending_registrations": pendingRegs,
			"pending_operations":    pendingOps,
			"new_billing_notices":   newNotices,
			"problem_nodes":         problemNodes,
		},
	})
}

func pluralizeCount(n int, one, few, many string) string {
	word := many
	n100 := n % 100
	if n100 < 11 || n100 > 14 {
		switch n % 10 {
		case 1:
			word = one
		case 2, 3, 4:
			word = few
		default:
			word = many
		}
	}
	return strconv.Itoa(n) + " " + word
}
