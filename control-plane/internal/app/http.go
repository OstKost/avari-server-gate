package app

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (a *App) Handler() http.Handler { return a.handler }

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", a.handleHealthz)
	mux.HandleFunc("GET /readyz", a.handleReadyz)
	mux.HandleFunc("GET /v1/public/topology", a.handlePublicTopology)

	mux.HandleFunc("POST /v1/auth/register", a.handleRegister)
	mux.HandleFunc("POST /v1/auth/login", a.handleLogin)
	mux.HandleFunc("POST /v1/auth/refresh", a.handleRefresh)
	mux.HandleFunc("POST /v1/auth/logout", a.handleLogout)
	mux.HandleFunc("POST /v1/auth/step-up", a.handleStepUp)
	mux.HandleFunc("POST /v1/auth/step-up/otp", a.handleStepUpOtpRequest)
	mux.HandleFunc("GET /v1/auth/step-up/otp/{challenge_id}", a.handleStepUpOtpStatus)
	mux.HandleFunc("DELETE /v1/auth/step-up/otp/{challenge_id}", a.handleStepUpOtpCancel)
	mux.HandleFunc("POST /v1/auth/passkey/login/options", a.handlePasskeyLoginOptions)
	mux.HandleFunc("POST /v1/auth/passkey/login/verify", a.handlePasskeyLoginVerify)
	mux.HandleFunc("POST /v1/auth/passkey/register/options", a.handlePasskeyRegisterOptions)
	mux.HandleFunc("POST /v1/auth/passkey/register/verify", a.handlePasskeyRegisterVerify)
	mux.HandleFunc("POST /v1/auth/telegram/initdata", a.handleTelegramInitData)
	mux.HandleFunc("POST /v1/auth/telegram/link", a.handleTelegramLink)
	mux.HandleFunc("POST /v1/auth/telegram/bot/start", a.handleTelegramBotLoginStart)
	mux.HandleFunc("POST /v1/auth/telegram/bot/exchange", a.handleTelegramBotLoginExchange)
	mux.HandleFunc("POST /v1/auth/password/forgot", a.handlePasswordForgot)
	mux.HandleFunc("POST /v1/auth/password/reset", a.handlePasswordReset)

	// Bot API: authenticated by a key derived from the Bot Token plus the
	// Telegram user ID; admin routes additionally enforce allowed_user_ids.
	mux.HandleFunc("GET /v1/bot/admin/status", a.handleBotAdminStatus)
	mux.HandleFunc("GET /v1/bot/admin/registrations", a.handleBotAdminListRegistrations)
	mux.HandleFunc("POST /v1/bot/admin/registrations/{registration_id}/approve", a.handleBotAdminApproveRegistration)
	mux.HandleFunc("POST /v1/bot/admin/registrations/{registration_id}/reject", a.handleBotAdminRejectRegistration)
	mux.HandleFunc("POST /v1/bot/admin/notifications/claim", a.handleBotAdminNotificationClaim)
	mux.HandleFunc("POST /v1/bot/admin/notifications/{notification_id}/sent", a.handleBotAdminNotificationSent)
	mux.HandleFunc("POST /v1/bot/admin/notifications/{notification_id}/failed", a.handleBotAdminNotificationFailed)
	mux.HandleFunc("POST /v1/bot/availability/notifications/claim", a.handleBotAvailabilityNotificationClaim)
	mux.HandleFunc("POST /v1/bot/availability/notifications/{notification_id}/sent", a.handleBotAvailabilityNotificationSent)
	mux.HandleFunc("POST /v1/bot/availability/notifications/{notification_id}/failed", a.handleBotAvailabilityNotificationFailed)
	mux.HandleFunc("POST /v1/bot/availability/feedback", a.handleBotAvailabilityFeedback)
	mux.HandleFunc("POST /v1/bot/admin/users/{user_id}/reset-code", a.handleBotAdminIssueResetCode)
	mux.HandleFunc("POST /v1/bot/telegram/link/claim", a.handleBotTelegramLinkClaim)
	mux.HandleFunc("POST /v1/bot/telegram/login/claim", a.handleBotTelegramLoginClaim)
	mux.HandleFunc("POST /v1/bot/telegram/login/cancel", a.handleBotTelegramLoginCancel)
	mux.HandleFunc("POST /v1/bot/recovery/claim", a.handleBotRecoveryClaim)
	mux.HandleFunc("POST /v1/bot/recovery/{notification_id}/sent", a.handleBotRecoverySent)
	mux.HandleFunc("POST /v1/bot/recovery/{notification_id}/failed", a.handleBotRecoveryFailed)
	mux.HandleFunc("POST /v1/bot/mcp/confirmations/claim", a.handleBotMCPConfirmationClaim)
	mux.HandleFunc("POST /v1/bot/mcp/confirmations/decision", a.handleBotMCPConfirmationDecision)
	mux.HandleFunc("POST /v1/bot/step-up/claim", a.handleBotStepUpClaim)
	mux.HandleFunc("POST /v1/bot/step-up/confirm", a.handleBotStepUpConfirm)
	mux.HandleFunc("POST /v1/bot/step-up/{notification_id}/sent", a.handleBotStepUpSent)
	mux.HandleFunc("POST /v1/bot/step-up/{notification_id}/failed", a.handleBotStepUpFailed)
	mux.HandleFunc("POST /v1/bot/message-actions/claim", a.handleBotMessageActionClaim)
	mux.HandleFunc("POST /v1/bot/message-actions/{action_id}/done", a.handleBotMessageActionDone)
	mux.HandleFunc("POST /v1/bot/message-actions/{action_id}/failed", a.handleBotMessageActionFailed)

	mux.HandleFunc("GET /v1/me", a.handleGetMe)
	mux.HandleFunc("GET /v1/me/notifications", a.handleGetMyNotifications)
	mux.HandleFunc("GET /v1/me/availability-notifications", a.handleGetMyAvailabilityNotifications)
	mux.HandleFunc("PATCH /v1/me/availability-notifications", a.handleUpdateMyAvailabilityNotifications)
	mux.HandleFunc("GET /v1/me/usage", a.handleGetMyUsage)
	mux.HandleFunc("GET /v1/me/registration", a.handleGetMyRegistration)
	mux.HandleFunc("GET /v1/me/billing", a.handleGetMyBilling)
	mux.HandleFunc("GET /v1/me/billing/explanation", a.handleGetMyBillingExplanation)
	mux.HandleFunc("POST /v1/me/billing/payment-notices", a.handleCreateMyBillingPaymentNotice)
	mux.HandleFunc("POST /v1/me/visits", a.handleMarkMyVisit)
	mux.HandleFunc("GET /v1/me/passkeys", a.handleListMyPasskeys)
	mux.HandleFunc("DELETE /v1/me/passkeys/{passkey_id}", a.handleDeleteMyPasskey)
	mux.HandleFunc("POST /v1/me/telegram/link-code", a.handleCreateTelegramLinkCode)
	mux.HandleFunc("POST /v1/me/telegram/link-token", a.handleCreateTelegramDeepLinkToken)
	mux.HandleFunc("DELETE /v1/me/telegram", a.handleUnlinkTelegram)

	mux.HandleFunc("GET /v1/availability", a.handleAvailability)
	mux.HandleFunc("GET /v1/availability/history", a.handleAvailabilityHistory)
	mux.HandleFunc("GET /v1/profiles", a.handleListProfiles)
	mux.HandleFunc("POST /v1/profiles", a.handleCreateProfile)
	mux.HandleFunc("GET /v1/profiles/{profile_id}", a.handleGetProfile)
	mux.HandleFunc("POST /v1/profiles/{profile_id}/rotate", a.handleRotateProfile)
	mux.HandleFunc("POST /v1/profiles/{profile_id}/revoke", a.handleRevokeProfile)
	mux.HandleFunc("POST /v1/profiles/{profile_id}/secret", a.handleProfileSecret)
	mux.HandleFunc("GET /v1/operations/{operation_id}", a.handleGetOperation)

	// MCP agent access: Web cabinet management and loopback-only agent API.
	mux.HandleFunc("GET /v1/me/mcp/tokens", a.handleListMCPTokens)
	mux.HandleFunc("POST /v1/me/mcp/tokens", a.handleCreateMCPToken)
	mux.HandleFunc("DELETE /v1/me/mcp/tokens/{token_id}", a.handleRevokeMCPToken)
	mux.HandleFunc("GET /v1/me/mcp/actions", a.handleListMCPActions)
	mux.HandleFunc("POST /v1/me/mcp/actions/{action_id}/approve", a.handleApproveMCPAction)
	mux.HandleFunc("POST /v1/me/mcp/actions/{action_id}/reject", a.handleRejectMCPAction)

	mux.HandleFunc("GET /agent/v1/me", a.handleAgentMe)
	mux.HandleFunc("GET /agent/v1/profiles", a.handleAgentListProfiles)
	mux.HandleFunc("GET /agent/v1/availability", a.handleAgentAvailability)
	mux.HandleFunc("GET /agent/v1/operations/{operation_id}", a.handleAgentGetOperation)
	mux.HandleFunc("POST /agent/v1/actions/create-profile", a.handleAgentCreateProfileAction)
	mux.HandleFunc("POST /agent/v1/actions/rotate-profile", a.handleAgentProfileAction("prepare_rotate_profile"))
	mux.HandleFunc("POST /agent/v1/actions/revoke-profile", a.handleAgentProfileAction("prepare_revoke_profile"))
	mux.HandleFunc("POST /agent/v1/actions/export-profile", a.handleAgentProfileAction("prepare_export_profile"))
	mux.HandleFunc("GET /agent/v1/actions/{action_id}", a.handleAgentGetAction)
	mux.HandleFunc("GET /agent/v1/exports", a.handleAgentListExports)
	mux.HandleFunc("GET /agent/v1/exports/{artifact_id}", a.handleAgentConsumeExport)
	mux.HandleFunc("GET /agent/v1/admin/overview", a.handleAgentAdminOverview)
	mux.HandleFunc("GET /agent/v1/admin/users", a.handleAgentAdminUsers)
	mux.HandleFunc("GET /agent/v1/admin/nodes", a.handleAgentAdminNodes)
	mux.HandleFunc("GET /agent/v1/admin/operations", a.handleAgentAdminOperations)

	mux.HandleFunc("GET /v1/admin/notifications", a.handleGetAdminNotifications)
	mux.HandleFunc("GET /v1/admin/registrations", a.handleAdminListRegistrations)
	mux.HandleFunc("POST /v1/admin/registrations/{registration_id}/approve", a.handleAdminApproveRegistration)
	mux.HandleFunc("POST /v1/admin/registrations/{registration_id}/bootstrap", a.handleAdminBootstrapRegistration)
	mux.HandleFunc("POST /v1/admin/registrations/{registration_id}/reject", a.handleAdminRejectRegistration)
	mux.HandleFunc("GET /v1/admin/users", a.handleAdminListUsers)
	mux.HandleFunc("GET /v1/admin/users/{user_id}", a.handleAdminGetUser)
	mux.HandleFunc("PATCH /v1/admin/users/{user_id}", a.handleAdminUpdateUser)
	mux.HandleFunc("POST /v1/admin/users/{user_id}/reset-code", a.handleAdminIssueRecoveryCode)
	mux.HandleFunc("POST /v1/admin/users/{user_id}/revoke-sessions", a.handleAdminRevokeUserSessions)
	mux.HandleFunc("GET /v1/admin/profiles", a.handleAdminListProfiles)
	mux.HandleFunc("GET /v1/admin/nodes", a.handleAdminListNodes)
	mux.HandleFunc("GET /v1/admin/nodes/{node_id}", a.handleAdminGetNode)
	mux.HandleFunc("PATCH /v1/admin/nodes/{node_id}", a.handleAdminUpdateNode)
	mux.HandleFunc("PUT /v1/admin/nodes/{node_id}/capabilities", a.handleAdminPutCapabilities)
	mux.HandleFunc("GET /v1/admin/nodes/{node_id}/diagnostics", a.handleAdminGetNodeDiagnostics)
	mux.HandleFunc("POST /v1/admin/nodes/{node_id}/diagnostics/recheck", a.handleAdminRecheckNodeDiagnostics)
	mux.HandleFunc("GET /v1/admin/diagnostics", a.handleAdminGetDiagnosticsStatus)
	mux.HandleFunc("GET /v1/admin/cascades", a.handleAdminGetCascades)
	mux.HandleFunc("POST /v1/admin/cascades/{protocol}/switch", a.handleAdminSwitchCascade)
	mux.HandleFunc("GET /v1/admin/operations", a.handleAdminListOperations)
	mux.HandleFunc("GET /v1/admin/audit", a.handleAdminListAudit)
	mux.HandleFunc("GET /v1/admin/billing/overview", a.handleAdminBillingOverview)
	mux.HandleFunc("GET /v1/admin/billing/users/{user_id}", a.handleAdminBillingUser)
	mux.HandleFunc("PUT /v1/admin/billing/settings", a.handleAdminBillingSettings)
	mux.HandleFunc("POST /v1/admin/billing/users/{user_id}/topup", a.handleAdminBillingTopup)
	mux.HandleFunc("POST /v1/admin/billing/users/{user_id}/adjust", a.handleAdminBillingAdjust)
	mux.HandleFunc("POST /v1/admin/billing/notices/{notice_id}/confirm", a.handleAdminBillingNoticeConfirm)
	mux.HandleFunc("POST /v1/admin/billing/notices/{notice_id}/dismiss", a.handleAdminBillingNoticeDismiss)
	mux.HandleFunc("GET /v1/admin/mcp/overview", a.handleAdminMCPOverview)
	mux.HandleFunc("POST /v1/admin/mcp/tokens/{token_id}/revoke", a.handleAdminRevokeMCPToken)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		a.writeError(w, r, errNotFound("NOT_FOUND"))
	})
	return a.middleware(mux)
}

func (a *App) middleware(next http.Handler) http.Handler {
	allowed := map[string]bool{}
	for _, o := range a.Cfg.AllowedOrigins {
		allowed[strings.TrimRight(o, "/")] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := "req_" + newID()
		ctx := context.WithValue(r.Context(), ctxReqID, reqID)
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-Id", reqID)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		w.Header().Set("Vary", "Origin")

		origin := r.Header.Get("Origin")
		if origin != "" {
			o := strings.TrimRight(origin, "/")
			if allowed[o] {
				w.Header().Set("Access-Control-Allow-Origin", o)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key, X-CSRF-Token")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Max-Age", "600")
			} else {
				w.Header().Del("Access-Control-Allow-Origin")
				if strings.HasPrefix(r.URL.Path, "/v1/") {
					a.writeError(w, r, errf(http.StatusForbidden, "FORBIDDEN", "Origin is not allowed"))
					return
				}
			}
		}
		if r.Method == http.MethodOptions {
			if origin == "" || !allowed[strings.TrimRight(origin, "/")] {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if rec := recover(); rec != nil {
				a.Log.Error("panic in handler", "path", r.URL.Path, "request_id", reqID)
				if !sw.wrote {
					a.writeError(sw, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
				}
			}
			a.Log.Info("http request", "method", r.Method, "path", r.URL.Path, "status", sw.status, "duration_ms", time.Since(start).Milliseconds(), "request_id", reqID, "ip", clientIP(r))
		}()
		next.ServeHTTP(sw, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusWriter) WriteHeader(code int) {
	if !s.wrote {
		s.status = code
		s.wrote = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if !s.wrote {
		s.wrote = true
	}
	return s.ResponseWriter.Write(b)
}

func (a *App) originAllowed(origin string) bool {
	origin = strings.TrimRight(origin, "/")
	for _, o := range a.Cfg.AllowedOrigins {
		if strings.TrimRight(o, "/") == origin {
			return true
		}
	}
	return false
}

// checkCookieOrigin требует разрешённый Origin или Referer для cookie-эндпоинтов.
func (a *App) checkCookieOrigin(r *http.Request) *apiError {
	if origin := r.Header.Get("Origin"); origin != "" {
		if a.originAllowed(origin) {
			return nil
		}
		return errf(http.StatusForbidden, "FORBIDDEN", "Origin is not allowed")
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		u, err := url.Parse(ref)
		if err != nil {
			return errf(http.StatusForbidden, "FORBIDDEN", "Referer is not allowed")
		}
		origin := u.Scheme + "://" + u.Host
		if a.originAllowed(origin) {
			return nil
		}
	}
	return errf(http.StatusForbidden, "FORBIDDEN", "Origin or Referer required")
}

func (a *App) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "checked_at": fmtTS(a.now())})
}

func (a *App) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if _, err := a.Store.CountUsers(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "unavailable", "checked_at": fmtTS(a.now())})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "checked_at": fmtTS(a.now())})
}
