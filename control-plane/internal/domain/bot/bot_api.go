package bot

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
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
	Actor          *shared.AuthContext
}

// DeriveBotAPIKey returns the shared key used by the Telegram bot when it
// calls /v1/bot/*. It is derived from the Bot Token so no extra secret file is
// required; the token itself is never sent to CP in the bot API header.
func DeriveBotAPIKey(botToken string) string {
	mac := hmac.New(sha256.New, []byte(botToken))
	_, _ = mac.Write([]byte(botAPIKeyDeriveLabel))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Service) authenticateBotAPIKey(w http.ResponseWriter, r *http.Request) bool {
	if s.Cfg.TelegramBotToken == "" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "BOT_API_DISABLED", "Telegram bot API is not configured"))
		return false
	}
	provided := strings.TrimSpace(r.Header.Get(botAPIKeyHeader))
	expected := DeriveBotAPIKey(s.Cfg.TelegramBotToken)
	if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid bot API credentials"))
		return false
	}
	return true
}

func (s *Service) authenticateBotRequest(w http.ResponseWriter, r *http.Request) (*botCaller, bool) {
	if !s.authenticateBotAPIKey(w, r) {
		return nil, false
	}
	rawTG := strings.TrimSpace(r.Header.Get(telegramUserIDHeader))
	if !digitsRe.MatchString(rawTG) {
		httpapi.WriteError(w, r, httpapi.BadRequest("X-Telegram-User-Id must be numeric"))
		return nil, false
	}
	tgID, err := strconv.ParseInt(rawTG, 10, 64)
	if err != nil || tgID <= 0 {
		httpapi.WriteError(w, r, httpapi.BadRequest("X-Telegram-User-Id is invalid"))
		return nil, false
	}
	return &botCaller{TelegramUserID: tgID}, true
}

// requireBotAdmin authenticates the bot request and checks the Telegram user
// ID against telegram_bot.allowed_user_ids. Admin bot actions do not require a
// CP web session: the bot API key proves the caller is the trusted bot, and
// the allowlist bounds which Telegram accounts may act as administrators.
func (s *Service) requireBotAdmin(w http.ResponseWriter, r *http.Request) (*botCaller, bool) {
	caller, ok := s.authenticateBotRequest(w, r)
	if !ok {
		return nil, false
	}
	if !s.Cfg.TelegramBotAdminAllowed(caller.TelegramUserID) {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "BOT_ADMIN_FORBIDDEN", "Telegram user is not allowed for bot admin commands"))
		return nil, false
	}
	if ok, retry := s.AllowRate("bot:admin:"+strconv.FormatInt(caller.TelegramUserID, 10), 120, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return nil, false
	}
	actorID := "telegram:" + strconv.FormatInt(caller.TelegramUserID, 10)
	caller.Actor = &shared.AuthContext{User: &store.User{
		ID:     actorID,
		Login:  actorID,
		Role:   "admin",
		Status: "active",
	}}
	return caller, true
}

func (s *Service) handleBotAdminStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireBotAdmin(w, r); !ok {
		return
	}
	ctx := r.Context()
	pending, err := s.DB().CountPendingRegistrations(ctx)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	nodes, err := s.DB().ListNodes(ctx)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	counts := map[string]int{"healthy": 0, "unhealthy": 0, "unknown": 0}
	if s.Cfg.Diagnostics.HealthMatrixCutover {
		counts["degraded"] = 0
		wrapped := make([]store.NodeWithCapabilities, len(nodes))
		for i, n := range nodes {
			wrapped[i].Node = n
		}
		for i, n := range s.PresentationNodes(ctx, wrapped) {
			nodes[i] = n.Node
		}
	}
	for i := range nodes {
		health := nodes[i].Health
		if _, ok := counts[health]; !ok {
			health = "unknown"
		}
		counts[health]++
	}
	counts["total"] = len(nodes)
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"status":                "ok",
		"checked_at":            shared.FmtTS(s.Now()),
		"pending_registrations": pending,
		"nodes":                 counts,
	})
}

func (s *Service) handleBotAdminListRegistrations(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireBotAdmin(w, r); !ok {
		return
	}
	ctx := r.Context()
	items, _, err := s.DB().ListRegistrations(ctx, "pending", "", "", botAdminRequestsLimit)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	total, err := s.DB().CountPendingRegistrations(ctx)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, shared.RegistrationJSON(&items[i]))
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"items":         out,
		"pending_total": total,
	})
}

func (s *Service) handleBotAdminApproveRegistration(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireBotAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		Note     string   `json:"note"`
		GroupIDs []string `json:"group_ids"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, true); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if len(req.Note) > 500 {
		httpapi.WriteError(w, r, httpapi.BadRequest("note too long"))
		return
	}
	regID := r.PathValue("registration_id")
	status, resp, _, ae := s.Admin.ApproveRegistration(r.Context(), r, caller.Actor, regID, req.Note, req.GroupIDs)
	if ae != nil {
		httpapi.WriteError(w, r, ae)
		return
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, status, resp)
}

func (s *Service) handleBotAdminRejectRegistration(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireBotAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" || len(reason) > 500 {
		httpapi.WriteError(w, r, httpapi.BadRequest("reason must contain 1..500 bytes"))
		return
	}
	regID := r.PathValue("registration_id")
	status, resp, _, ae := s.Admin.RejectRegistration(r.Context(), r, caller.Actor, regID, reason)
	if ae != nil {
		httpapi.WriteError(w, r, ae)
		return
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, status, map[string]any{"registration": resp})
}

func (s *Service) handleBotAdminListGroups(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireBotAdmin(w, r); !ok {
		return
	}
	groups, err := s.DB().ListAccessGroups(r.Context())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	items := make([]map[string]any, 0, len(groups))
	for i := range groups {
		items = append(items, map[string]any{
			"group_id": groups[i].ID, "name": groups[i].Name,
			"node_count": len(groups[i].NodeIDs), "member_count": len(groups[i].UserIDs),
		})
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}
