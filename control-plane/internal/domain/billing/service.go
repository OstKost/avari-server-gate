package billing

import (
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
)

// Service owns billing accounts, daily plans, usage polling and the user/admin
// billing HTTP handlers.
type Service struct {
	*shared.Runtime
	Guard shared.AuthGuard
}

func New(runtime *shared.Runtime, guard shared.AuthGuard) *Service {
	return &Service{Runtime: runtime, Guard: guard}
}

func (s *Service) Register(rt *httpapi.Router) {
	rt.HandleFunc("GET /v1/me/billing", s.handleGetMyBilling)
	rt.HandleFunc("GET /v1/me/billing/explanation", s.handleGetMyBillingExplanation)
	rt.HandleFunc("POST /v1/me/billing/payment-notices", s.handleCreateMyBillingPaymentNotice)
	rt.HandleFunc("GET /v1/me/usage", s.handleGetMyUsage)
	rt.HandleFunc("GET /v1/admin/billing/overview", s.handleAdminBillingOverview)
	rt.HandleFunc("GET /v1/admin/billing/users/{user_id}", s.handleAdminBillingUser)
	rt.HandleFunc("PUT /v1/admin/billing/settings", s.handleAdminBillingSettings)
	rt.HandleFunc("POST /v1/admin/billing/users/{user_id}/topup", s.handleAdminBillingTopup)
	rt.HandleFunc("POST /v1/admin/billing/users/{user_id}/adjust", s.handleAdminBillingAdjust)
	rt.HandleFunc("POST /v1/admin/billing/notices/{notice_id}/confirm", s.handleAdminBillingNoticeConfirm)
	rt.HandleFunc("POST /v1/admin/billing/notices/{notice_id}/dismiss", s.handleAdminBillingNoticeDismiss)
}
