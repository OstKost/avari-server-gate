package auth

import (
	"context"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

// Service owns identity, sessions, passkeys, step-up, password recovery and
// account endpoints, and implements shared.AuthGuard.
type Service struct {
	*shared.Runtime
	Admin    shared.AdminNotifier
	Recovery shared.RecoveryEnqueuer
}

func New(runtime *shared.Runtime) *Service {
	return &Service{Runtime: runtime}
}

func (s *Service) enqueueAdminNotification(ctx context.Context, in shared.AdminNotificationInput) bool {
	if s.Admin == nil {
		return false
	}
	return s.Admin.EnqueueAdminNotification(ctx, in)
}

func (s *Service) enqueueTelegramRecovery(ctx context.Context, user *store.User, tgID int64, now time.Time) bool {
	if s.Recovery == nil {
		return false
	}
	return s.Recovery.EnqueueTelegramRecovery(ctx, user, tgID, now)
}

func (s *Service) Register(rt *httpapi.Router) {
	rt.HandleFunc("POST /v1/auth/register", s.handleRegister)
	rt.HandleFunc("POST /v1/auth/login", s.handleLogin)
	rt.HandleFunc("POST /v1/auth/refresh", s.handleRefresh)
	rt.HandleFunc("POST /v1/auth/logout", s.handleLogout)
	rt.HandleFunc("POST /v1/auth/step-up", s.handleStepUp)
	rt.HandleFunc("POST /v1/auth/step-up/otp", s.handleStepUpOtpRequest)
	rt.HandleFunc("GET /v1/auth/step-up/otp/{challenge_id}", s.handleStepUpOtpStatus)
	rt.HandleFunc("DELETE /v1/auth/step-up/otp/{challenge_id}", s.handleStepUpOtpCancel)
	rt.HandleFunc("POST /v1/auth/passkey/login/options", s.handlePasskeyLoginOptions)
	rt.HandleFunc("POST /v1/auth/passkey/login/verify", s.handlePasskeyLoginVerify)
	rt.HandleFunc("POST /v1/auth/passkey/register/options", s.handlePasskeyRegisterOptions)
	rt.HandleFunc("POST /v1/auth/passkey/register/verify", s.handlePasskeyRegisterVerify)
	rt.HandleFunc("POST /v1/auth/telegram/initdata", s.handleTelegramInitData)
	rt.HandleFunc("POST /v1/auth/telegram/link", s.handleTelegramLink)
	rt.HandleFunc("POST /v1/auth/telegram/bot/start", s.handleTelegramBotLoginStart)
	rt.HandleFunc("POST /v1/auth/telegram/bot/exchange", s.handleTelegramBotLoginExchange)
	rt.HandleFunc("POST /v1/auth/password/forgot", s.handlePasswordForgot)
	rt.HandleFunc("POST /v1/auth/password/reset", s.handlePasswordReset)

	rt.HandleFunc("GET /v1/me", s.handleGetMe)
	rt.HandleFunc("GET /v1/me/registration", s.handleGetMyRegistration)
	rt.HandleFunc("POST /v1/me/visits", s.handleMarkMyVisit)
	rt.HandleFunc("GET /v1/me/passkeys", s.handleListMyPasskeys)
	rt.HandleFunc("DELETE /v1/me/passkeys/{passkey_id}", s.handleDeleteMyPasskey)
	rt.HandleFunc("POST /v1/me/telegram/link-code", s.handleCreateTelegramLinkCode)
	rt.HandleFunc("POST /v1/me/telegram/link-token", s.handleCreateTelegramDeepLinkToken)
	rt.HandleFunc("DELETE /v1/me/telegram", s.handleUnlinkTelegram)
}
