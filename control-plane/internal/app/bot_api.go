package app

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"avari-control-plane/internal/store"
)

const (
	botAPIKeyHeader       = "X-Avari-Bot-Key"
	telegramUserIDHeader  = "X-Telegram-User-Id"
	botAPIKeyDeriveLabel  = "avari-control-plane:bot-api:v1"
	botAdminRequestsLimit = 10
)

type botCaller struct {
	TelegramUserID int64
	Actor          *authContext
}

// deriveBotAPIKey returns the shared key used by the Telegram bot when it
// calls /v1/bot/*. It is derived from the Bot Token so no extra secret file is
// required; the token itself is never sent to CP in the bot API header.
func deriveBotAPIKey(botToken string) string {
	mac := hmac.New(sha256.New, []byte(botToken))
	_, _ = mac.Write([]byte(botAPIKeyDeriveLabel))
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *App) authenticateBotAPIKey(w http.ResponseWriter, r *http.Request) bool {
	if a.Cfg.TelegramBotToken == "" {
		a.writeError(w, r, errf(http.StatusServiceUnavailable, "BOT_API_DISABLED", "Telegram bot API is not configured"))
		return false
	}
	provided := strings.TrimSpace(r.Header.Get(botAPIKeyHeader))
	expected := deriveBotAPIKey(a.Cfg.TelegramBotToken)
	if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		a.writeError(w, r, errf(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid bot API credentials"))
		return false
	}
	return true
}

func (a *App) authenticateBotRequest(w http.ResponseWriter, r *http.Request) (*botCaller, bool) {
	if !a.authenticateBotAPIKey(w, r) {
		return nil, false
	}
	rawTG := strings.TrimSpace(r.Header.Get(telegramUserIDHeader))
	if !digitsRe.MatchString(rawTG) {
		a.writeError(w, r, badRequest("X-Telegram-User-Id must be numeric"))
		return nil, false
	}
	tgID, err := strconv.ParseInt(rawTG, 10, 64)
	if err != nil || tgID <= 0 {
		a.writeError(w, r, badRequest("X-Telegram-User-Id is invalid"))
		return nil, false
	}
	return &botCaller{TelegramUserID: tgID}, true
}

// requireBotAdmin authenticates the bot request and checks the Telegram user
// ID against telegram_bot.allowed_user_ids. Admin bot actions do not require a
// CP web session: the bot API key proves the caller is the trusted bot, and
// the allowlist bounds which Telegram accounts may act as administrators.
func (a *App) requireBotAdmin(w http.ResponseWriter, r *http.Request) (*botCaller, bool) {
	caller, ok := a.authenticateBotRequest(w, r)
	if !ok {
		return nil, false
	}
	if !a.Cfg.TelegramBotAdminAllowed(caller.TelegramUserID) {
		a.writeError(w, r, errf(http.StatusForbidden, "BOT_ADMIN_FORBIDDEN", "Telegram user is not allowed for bot admin commands"))
		return nil, false
	}
	if ok, retry := a.allowRate("bot:admin:"+strconv.FormatInt(caller.TelegramUserID, 10), 120, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return nil, false
	}
	actorID := "telegram:" + strconv.FormatInt(caller.TelegramUserID, 10)
	caller.Actor = &authContext{User: &store.User{
		ID:     actorID,
		Login:  actorID,
		Role:   "admin",
		Status: "active",
	}}
	return caller, true
}

func (a *App) handleBotAdminStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireBotAdmin(w, r); !ok {
		return
	}
	ctx := r.Context()
	pending, err := a.Store.CountPendingRegistrations(ctx)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	nodes, err := a.Store.ListNodes(ctx)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	counts := map[string]int{"healthy": 0, "unhealthy": 0, "unknown": 0}
	for i := range nodes {
		health := nodes[i].Health
		if _, ok := counts[health]; !ok {
			health = "unknown"
		}
		counts[health]++
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":                "ok",
		"checked_at":            fmtTS(a.now()),
		"pending_registrations": pending,
		"nodes": map[string]any{
			"healthy":   counts["healthy"],
			"unhealthy": counts["unhealthy"],
			"unknown":   counts["unknown"],
			"total":     len(nodes),
		},
	})
}

func (a *App) handleBotAdminListRegistrations(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireBotAdmin(w, r); !ok {
		return
	}
	ctx := r.Context()
	items, _, err := a.Store.ListRegistrations(ctx, "pending", "", "", botAdminRequestsLimit)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	total, err := a.Store.CountPendingRegistrations(ctx)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, registrationJSON(&items[i]))
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"items":         out,
		"pending_total": total,
	})
}

func (a *App) handleBotAdminApproveRegistration(w http.ResponseWriter, r *http.Request) {
	caller, ok := a.requireBotAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	if _, e := decodeJSONBody(r, &req, true); e != nil {
		a.writeError(w, r, e)
		return
	}
	if len(req.Note) > 500 {
		a.writeError(w, r, badRequest("note too long"))
		return
	}
	regID := r.PathValue("registration_id")
	status, resp, _, ae := a.approveRegistration(r.Context(), r, caller.Actor, regID, req.Note)
	if ae != nil {
		a.writeError(w, r, ae)
		return
	}
	setNoStore(w)
	writeJSON(w, status, resp)
}

func (a *App) handleBotAdminRejectRegistration(w http.ResponseWriter, r *http.Request) {
	caller, ok := a.requireBotAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" || len(reason) > 500 {
		a.writeError(w, r, badRequest("reason must contain 1..500 bytes"))
		return
	}
	regID := r.PathValue("registration_id")
	status, resp, _, ae := a.rejectRegistration(r.Context(), r, caller.Actor, regID, reason)
	if ae != nil {
		a.writeError(w, r, ae)
		return
	}
	setNoStore(w)
	writeJSON(w, status, map[string]any{"registration": resp})
}
