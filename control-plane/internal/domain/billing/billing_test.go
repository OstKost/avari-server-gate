package billing

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/fakegate"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
	"avari-control-plane/internal/testutil/domaintest"
)

type billingTestEnv struct {
	env   *domaintest.Env
	guard *domaintest.FakeGuard
	svc   *Service
	http  http.Handler
	user  *store.User
	admin *store.User
}

func newBillingTestEnv(t *testing.T) *billingTestEnv {
	t.Helper()
	env := domaintest.NewEnv(t)
	user := env.SeedUser(t, "pay_user", "Password1", "user", "active", "666000111")
	user.BillingRole = "standard"
	if err := env.Store.UpdateUser(context.Background(), user, user.Revision); err != nil {
		t.Fatal(err)
	}
	admin := env.SeedUser(t, "pay_admin", "Password1", "admin", "active", "")
	guard := &domaintest.FakeGuard{Auth: &shared.AuthContext{User: user}}
	svc := New(env.Runtime, guard)
	rt := env.NewRouter(nil)
	svc.Register(rt)
	return &billingTestEnv{env: env, guard: guard, svc: svc, http: rt.Handler(), user: user, admin: admin}
}

func (e *billingTestEnv) asUser()  { e.guard.Auth = &shared.AuthContext{User: e.user} }
func (e *billingTestEnv) asAdmin() { e.guard.Auth = &shared.AuthContext{User: e.admin} }

func TestBillingPureHelpers(t *testing.T) {
	when := time.Date(2026, 1, 31, 23, 30, 0, 0, time.UTC)
	if PeriodFor(when) != "2026-02" || DateFor(when) != "2026-02-01" {
		t.Fatalf("MSK conversion failed: %s %s", PeriodFor(when), DateFor(when))
	}
	if DaysInMonth("2024-02") != 29 || DaysInMonth("bad") != 30 {
		t.Fatal("DaysInMonth failed")
	}
	if PrevPeriod("2026-01") != "2025-12" || PrevPeriod("bad") != "bad" {
		t.Fatal("PrevPeriod failed")
	}
	if s, e := PeriodRange("2026-01"); s != "2026-01-01" || e != "2026-02-01" {
		t.Fatalf("PeriodRange = %s %s", s, e)
	}
	if s, e := PeriodRange("bad"); s != "bad-01" || e != "bad-31" {
		t.Fatalf("invalid PeriodRange = %s %s", s, e)
	}
	if !ValidRole("standard") || !ValidRole("premium") || !ValidRole("exclusive") || ValidRole("other") {
		t.Fatal("ValidRole failed")
	}
	if MaxInt(1, 2) != 2 || MaxInt(3, 2) != 3 {
		t.Fatal("MaxInt failed")
	}
	u := &store.User{Role: "user", Status: "active", BillingRole: "standard"}
	if !IsPayer(u) || IsPayer(&store.User{Role: "admin", Status: "active", BillingRole: "standard"}) {
		t.Fatal("IsPayer failed")
	}
	if PayerIDs([]store.User{*u, {ID: "a", Role: "admin", Status: "active"}}) == nil {
		t.Fatal("PayerIDs failed")
	}
	plan := &store.BillingPlan{MonthlyAmountLMT: 100, DaysInMonth: 30}
	if PlanDailyAmount(plan, 1) != 4 || PlanDailyAmount(plan, 30) != 3 || PlanDailyAmount(nil, 1) != 0 || PlanDailyAmount(plan, 0) != 0 {
		t.Fatal("PlanDailyAmount failed")
	}
	if SettingsJSON(&store.BillingSettings{ProfileShareBPS: 1})["symbol"] != Symbol || NoticeJSON(&store.BillingPaymentNotice{ID: "n"})["id"] != "n" || TxJSON(&store.BillingTransaction{ID: "t"})["id"] != "t" {
		t.Fatal("billing JSON helpers failed")
	}
	if PeriodFor(time.Time{}) == "" || DateFor(time.Time{}) == "" {
		t.Fatal("period helpers empty")
	}
	_ = httpapi.ErrF(400, "X", "x")
}

func TestUserBillingAndUsageEndpoints(t *testing.T) {
	e := newBillingTestEnv(t)
	e.asUser()

	rec := domaintest.Request(e.http, "GET", "/v1/me/billing", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["currency"] != Currency {
		t.Fatalf("billing view failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/me/billing/explanation", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["explanation"] == nil {
		t.Fatalf("explanation failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/me/billing/payment-notices", map[string]any{"amount_lmt": 0}, nil)
	if rec.Code != 400 {
		t.Fatalf("invalid notice amount status = %d", rec.Code)
	}
	headers := map[string]string{"Idempotency-Key": "notice-key-12345"}
	rec = domaintest.Request(e.http, "POST", "/v1/me/billing/payment-notices", map[string]any{"amount_lmt": 500}, headers)
	if rec.Code != 201 {
		t.Fatalf("create notice status = %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/me/billing/payment-notices", map[string]any{"amount_lmt": 500}, headers)
	if rec.Code != 201 {
		t.Fatalf("replay notice status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/me/billing/payment-notices", map[string]any{"amount_lmt": 500}, nil)
	if rec.Code != 409 {
		t.Fatalf("pending notice conflict status = %d", rec.Code)
	}
	// Usage endpoint with and without profiles.
	rec = domaintest.Request(e.http, "GET", "/v1/me/usage", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["period"] == nil {
		t.Fatalf("usage endpoint failed: %d %s", rec.Code, rec.Body.String())
	}
	now := e.env.Clock.Now()
	node := &store.Node{ID: "node1", Slug: "node1", DisplayName: "Node1", Enabled: true, Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.InsertNode(context.Background(), node, nil); err != nil {
		t.Fatal(err)
	}
	profile := &store.Profile{ID: "p1", UserID: e.user.ID, Protocol: "awg", Route: "direct", NodeID: node.ID, CredentialID: "c1", Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.CreateProfileBundle(context.Background(), profile, &store.Credential{CredentialID: "c1", NodeID: node.ID, ProfileID: &profile.ID, Protocol: "awg", Route: "direct", SpecJSON: "{}", State: "active", CreatedAt: now, UpdatedAt: now}, &store.Operation{ID: "op1", Type: "create_profile", State: "applied", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/me/usage", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("usage with profile failed: %d %s", rec.Code, rec.Body.String())
	}
	// Inactive denied.
	e.guard.Auth.User.Status = "pending_approval"
	rec = domaintest.Request(e.http, "GET", "/v1/me/billing", nil, nil)
	if rec.Code != 403 {
		t.Fatalf("inactive billing status = %d", rec.Code)
	}
}

func TestAdminBillingHandlers(t *testing.T) {
	e := newBillingTestEnv(t)
	// Create a pending notice via user first.
	e.asUser()
	rec := domaintest.Request(e.http, "POST", "/v1/me/billing/payment-notices", map[string]any{"amount_lmt": 300}, nil)
	if rec.Code != 201 {
		t.Fatalf("notice setup failed: %d %s", rec.Code, rec.Body.String())
	}
	noticeID := domaintest.Decode(t, rec)["notice"].(map[string]any)["id"].(string)
	e.asAdmin()

	rec = domaintest.Request(e.http, "GET", "/v1/admin/billing/overview", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["users"] == nil {
		t.Fatalf("overview failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/billing/users/"+e.user.ID, nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["notices"] == nil {
		t.Fatalf("admin user billing failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/billing/users/missing", nil, nil)
	if rec.Code != 404 {
		t.Fatalf("missing user billing status = %d", rec.Code)
	}
	// Settings validations.
	rec = domaintest.Request(e.http, "PUT", "/v1/admin/billing/settings", map[string]any{"confirm": true, "profile_share_bps": 99999}, nil)
	if rec.Code != 400 {
		t.Fatalf("invalid share status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PUT", "/v1/admin/billing/settings", map[string]any{"confirm": false, "profile_share_bps": 100, "server_share_bps": 100, "traffic_share_bps": 100}, nil)
	if rec.Code != 403 {
		t.Fatalf("missing step-up status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PUT", "/v1/admin/billing/settings", map[string]any{"confirm": true, "profile_share_bps": 100, "server_share_bps": 100, "traffic_share_bps": 100}, map[string]string{"Idempotency-Key": "settings-key-1"})
	if rec.Code != 400 {
		t.Fatalf("invalid formula sum status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PUT", "/v1/admin/billing/settings", map[string]any{"confirm": true, "profile_share_bps": 5000, "server_share_bps": 3000, "traffic_share_bps": 2000, "markup_bps": 1000, "requisites_text": "SBUP"}, map[string]string{"Idempotency-Key": "settings-key-2"})
	if rec.Code != 200 || domaintest.Decode(t, rec)["markup_bps"].(float64) != 1000 {
		t.Fatalf("settings update failed: %d %s", rec.Code, rec.Body.String())
	}
	// Manual topup/adjust.
	rec = domaintest.Request(e.http, "POST", "/v1/admin/billing/users/"+e.user.ID+"/topup", map[string]any{"confirm": true, "amount_lmt": 0}, nil)
	if rec.Code != 400 {
		t.Fatalf("topup zero status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/billing/users/"+e.user.ID+"/topup", map[string]any{"confirm": true, "amount_lmt": 500, "comment": "cash"}, map[string]string{"Idempotency-Key": "topup-key-1"})
	if rec.Code != 200 || domaintest.Decode(t, rec)["balance_lmt"].(float64) != 500 {
		t.Fatalf("topup failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/billing/users/"+e.user.ID+"/adjust", map[string]any{"confirm": true, "amount_lmt": -50, "comment": ""}, nil)
	if rec.Code != 400 {
		t.Fatalf("adjust without comment status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/billing/users/"+e.user.ID+"/adjust", map[string]any{"confirm": true, "amount_lmt": -50, "comment": "fix"}, map[string]string{"Idempotency-Key": "adjust-key-1"})
	if rec.Code != 200 {
		t.Fatalf("adjust failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/billing/users/missing/topup", map[string]any{"confirm": true, "amount_lmt": 10}, map[string]string{"Idempotency-Key": "topup-key-2"})
	if rec.Code != 404 {
		t.Fatalf("topup missing user status = %d", rec.Code)
	}
	// Notice confirm then duplicate confirm conflict; dismiss another.
	rec = domaintest.Request(e.http, "POST", "/v1/admin/billing/notices/"+noticeID+"/confirm", map[string]any{"confirm": true}, map[string]string{"Idempotency-Key": "confirm-key-1"})
	if rec.Code != 200 || domaintest.Decode(t, rec)["notice"] == nil {
		t.Fatalf("confirm notice failed: %d %s", rec.Code, rec.Body.String())
	}
	if len(e.env.Notifier.BillingMessages) == 0 {
		t.Fatal("billing confirmation notification expected")
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/billing/notices/"+noticeID+"/confirm", map[string]any{"confirm": true}, map[string]string{"Idempotency-Key": "confirm-key-2"})
	if rec.Code != 409 {
		t.Fatalf("double confirm status = %d", rec.Code)
	}
	e.asUser()
	rec = domaintest.Request(e.http, "POST", "/v1/me/billing/payment-notices", map[string]any{"amount_lmt": 100}, nil)
	if rec.Code != 201 {
		t.Fatalf("second notice failed: %d", rec.Code)
	}
	secondID := domaintest.Decode(t, rec)["notice"].(map[string]any)["id"].(string)
	e.asAdmin()
	rec = domaintest.Request(e.http, "POST", "/v1/admin/billing/notices/"+secondID+"/dismiss", map[string]any{"confirm": true}, map[string]string{"Idempotency-Key": "dismiss-key-1"})
	if rec.Code != 200 {
		t.Fatalf("dismiss notice failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/billing/notices/missing/dismiss", map[string]any{"confirm": true}, map[string]string{"Idempotency-Key": "dismiss-key-2"})
	if rec.Code != 404 {
		t.Fatalf("dismiss missing notice status = %d", rec.Code)
	}
	// Non-admin forbidden.
	e.asUser()
	rec = domaintest.Request(e.http, "GET", "/v1/admin/billing/overview", nil, nil)
	if rec.Code != 403 {
		t.Fatalf("non-admin overview status = %d", rec.Code)
	}
}

func TestBillingRunOnceDailyAndEstimates(t *testing.T) {
	e := newBillingTestEnv(t)
	ctx := context.Background()
	base := time.Date(2026, 2, 1, 6, 0, 0, 0, time.UTC)
	e.env.Clock.Advance(base.Sub(e.env.Clock.Now()))
	now := e.env.Clock.Now()
	settings, err := e.env.Store.GetBillingSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.RequisitesText = "SBUP"
	settings.ProfileShareBPS = 3750
	settings.ServerShareBPS = 3750
	settings.TrafficShareBPS = 2500
	settings.MarkupBPS = 5000
	settings.UpdatedBy = e.admin.ID
	if err := e.env.Store.UpdateBillingSettings(ctx, settings, now); err != nil {
		t.Fatal(err)
	}
	// Existing fixture user is made exclusive so only the two new payers matter.
	e.user.BillingRole = "exclusive"
	if err := e.env.Store.UpdateUser(ctx, e.user, e.user.Revision); err != nil {
		t.Fatal(err)
	}
	// Payer users (standard/premium) plus exclusive excluded.
	alice := e.env.SeedUser(t, "billing_alice", "Password1", "user", "active", "777000111")
	bob := e.env.SeedUser(t, "billing_bob", "Password1", "user", "active", "666000112")
	bob.BillingRole = "premium"
	if err := e.env.Store.UpdateUser(ctx, bob, bob.Revision); err != nil {
		t.Fatal(err)
	}
	excl := e.env.SeedUser(t, "billing_excl", "Password1", "user", "active", "")
	excl.BillingRole = "exclusive"
	if err := e.env.Store.UpdateUser(ctx, excl, excl.Revision); err != nil {
		t.Fatal(err)
	}
	node := &store.Node{ID: "bill-node", Slug: "bill-node", DisplayName: "Bree", Country: "NL", Enabled: true, Health: "healthy", Revision: 1, TokenVersion: 1, MonthlyCostLMT: 3000, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.InsertNode(ctx, node, []store.NodeCapability{{NodeID: node.ID, Protocol: "awg", Direct: true, MaxCredentials: 100}}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		user, profile string
		bytes         int64
	}{{alice.ID, "p1", 100}, {alice.ID, "p2", 100}, {bob.ID, "p3", 200}, {excl.ID, "p4", 999}} {
		if err := e.env.Store.AddUsageDaily(ctx, "2026-01-15", row.profile, row.user, node.ID, "awg", "direct", row.bytes, 0, now); err != nil {
			t.Fatal(err)
		}
	}
	res, err := e.svc.RunBillingOnce(ctx, now)
	if err != nil || res.PlansCreated != 2 || res.ChargesApplied != 2 {
		t.Fatalf("first billing run = %+v err=%v", res, err)
	}
	if _, err := e.env.Store.GetBillingPlan(ctx, excl.ID, "2026-02"); err == nil {
		t.Fatal("exclusive user must not receive a plan")
	}
	// Repeat tick idempotent and next day charges again.
	res, err = e.svc.RunBillingOnce(ctx, now)
	if err != nil || res.ChargesApplied != 0 {
		t.Fatalf("repeat billing run = %+v err=%v", res, err)
	}
	next := now.Add(24 * time.Hour)
	res, err = e.svc.RunBillingOnce(ctx, next)
	if err != nil || res.ChargesApplied != 2 {
		t.Fatalf("second day billing run = %+v err=%v", res, err)
	}
	// Low balance notification is sent to linked payer and persisted.
	if len(e.env.Notifier.BillingMessages) == 0 {
		t.Fatal("low balance notification expected")
	}
	// 20th generates estimates.
	if err := e.env.Store.AddUsageDaily(ctx, "2026-02-10", "p1", alice.ID, node.ID, "awg", "direct", 1000, 0, next); err != nil {
		t.Fatal(err)
	}
	if err := e.env.Store.AddUsageDaily(ctx, "2026-02-10", "p3", bob.ID, node.ID, "awg", "direct", 2000, 0, next); err != nil {
		t.Fatal(err)
	}
	day20 := time.Date(2026, 2, 20, 12, 0, 0, 0, time.UTC)
	e.env.Clock.Advance(day20.Sub(e.env.Clock.Now()))
	res, err = e.svc.RunBillingOnce(ctx, day20)
	if err != nil || res.EstimatesCreated != 2 {
		t.Fatalf("estimate billing run = %+v err=%v", res, err)
	}
	// Billing user view exposes estimate but not formula.
	e.asUser()
	rec := domaintest.Request(e.http, "GET", "/v1/me/billing", nil, nil)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "markup") {
		t.Fatalf("billing view leak: %d %s", rec.Code, rec.Body.String())
	}
	_ = alice
	_ = next
}

func TestBillingUsagePollAndIngest(t *testing.T) {
	e := newBillingTestEnv(t)
	ctx := context.Background()
	now := e.env.Clock.Now()
	fake, srv := domaintest.StartFakeGate(t)
	e.env.Runtime.Deps.Gate = gate.NewClient(&gate.HTTPTransport{MaxBytes: 1 << 20}, gate.Options{RequestTimeout: time.Second, MaxConcurrency: 10}, nil)
	node := &store.Node{ID: shared.NewID(), Slug: "usage-node", DisplayName: "Usage", Country: "NL", Enabled: true, Health: "healthy", GateURL: srv.URL, GateExitID: "usage-node", Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	seeded, err := e.env.Runtime.SeedNode(ctx, node, "EXAMPLE_TOKEN", []store.NodeCapability{{NodeID: node.ID, Protocol: "awg", Direct: true, MaxCredentials: 10}})
	if err != nil {
		t.Fatal(err)
	}
	profile := &store.Profile{ID: "pc1", UserID: e.user.ID, Protocol: "awg", Route: "direct", NodeID: seeded.ID, CredentialID: "cred-usage", Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.CreateProfileBundle(ctx, profile, &store.Credential{CredentialID: "cred-usage", NodeID: seeded.ID, ProfileID: &profile.ID, Protocol: "awg", Route: "direct", SpecJSON: "{}", State: "active", CreatedAt: now, UpdatedAt: now}, &store.Operation{ID: "op-usage", Type: "create_profile", State: "applied", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	fake.UsageGeneration = "gen-1"
	fake.UsageCapturedAt = now.Format(time.RFC3339Nano)
	fake.UsageEntries = []fakegate.UsageEntry{{CredentialID: "cred-usage", Protocol: "awg", Route: "direct", RxBytes: 100, TxBytes: 50}}
	polled, err := e.svc.PollUsageOnce(ctx, now)
	if err != nil || polled != 1 {
		t.Fatalf("PollUsageOnce = %d err=%v", polled, err)
	}
	rows, err := e.env.Store.UsageProfileTotalsForUser(ctx, e.user.ID, DateFor(now), DateFor(now))
	if err != nil || len(rows) == 0 || rows[0].Bytes != 150 {
		t.Fatalf("usage totals = %+v err=%v", rows, err)
	}
	// Same generation delta update and counter reset.
	fake.UsageEntries = []fakegate.UsageEntry{{CredentialID: "cred-usage", Protocol: "awg", Route: "direct", RxBytes: 150, TxBytes: 50}}
	if polled, err := e.svc.PollUsageOnce(ctx, now); err != nil || polled != 1 {
		t.Fatalf("second PollUsageOnce = %d err=%v", polled, err)
	}
	// Unhealthy node is skipped; ingest rejects negative bytes; missing token marks status.
	if err := e.env.Store.UpdateNodeHealth(ctx, seeded.ID, "unhealthy", false, now, "x"); err != nil {
		t.Fatal(err)
	}
	if polled, err := e.svc.PollUsageOnce(ctx, now); err != nil || polled != 0 {
		t.Fatalf("unhealthy poll = %d err=%v", polled, err)
	}
	if err := e.svc.ingestUsageSnapshot(ctx, seeded.ID, nil, now); err != nil {
		t.Fatalf("nil snapshot should be no-op: %v", err)
	}
	snap := &gate.UsageSnapshot{Generation: "gen-2", CapturedAt: now.Format(time.RFC3339Nano), Entries: []gate.UsageEntry{{CredentialID: "cred-usage", RxBytes: -1, TxBytes: 5}, {CredentialID: "missing", RxBytes: 5, TxBytes: 5}, {CredentialID: "cred-usage", RxBytes: 5, TxBytes: 5}}}
	if err := e.svc.ingestUsageSnapshot(ctx, seeded.ID, snap, now); err != nil {
		t.Fatalf("ingest negative/missing entries failed: %v", err)
	}
	// Missing gate token marks node usage status failed.
	noToken := &store.Node{ID: shared.NewID(), Slug: "no-token-usage", DisplayName: "NoToken", Country: "NL", Enabled: true, Health: "healthy", Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.InsertNode(ctx, noToken, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PollUsageOnce(ctx, now); err != nil {
		t.Fatal(err)
	}
	// Error from Gate marks usage status unavailable.
	e.env.Store.UpdateNodeHealth(ctx, seeded.ID, "healthy", true, now, "")
	fake.UsageEntries = nil
	fake.UsageGeneration = "gen-3"
	if polled, err := e.svc.PollUsageOnce(ctx, now); err != nil || polled != 1 {
		t.Fatalf("empty snapshot poll = %d err=%v", polled, err)
	}
}

func TestBillingAuditActionStrings(t *testing.T) {
	e := newBillingTestEnv(t)
	ctx := context.Background()
	e.asUser()
	headers := map[string]string{"Idempotency-Key": "audit-notice-key-1"}
	rec := domaintest.Request(e.http, "POST", "/v1/me/billing/payment-notices", map[string]any{"amount_lmt": 100}, headers)
	if rec.Code != 201 {
		t.Fatalf("create notice failed: %d %s", rec.Code, rec.Body.String())
	}
	noticeID := domaintest.Decode(t, rec)["notice"].(map[string]any)["id"].(string)
	e.asAdmin()
	rec = domaintest.Request(e.http, "PUT", "/v1/admin/billing/settings", map[string]any{
		"confirm": true, "profile_share_bps": 5000, "server_share_bps": 3000, "traffic_share_bps": 2000, "markup_bps": 1000,
	}, map[string]string{"Idempotency-Key": "audit-settings-key-1"})
	if rec.Code != 200 {
		t.Fatalf("settings update failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/billing/users/"+e.user.ID+"/topup", map[string]any{"confirm": true, "amount_lmt": 100, "comment": "cash"}, map[string]string{"Idempotency-Key": "audit-topup-key-1"})
	if rec.Code != 200 {
		t.Fatalf("topup failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/billing/users/"+e.user.ID+"/adjust", map[string]any{"confirm": true, "amount_lmt": -10, "comment": "fix"}, map[string]string{"Idempotency-Key": "audit-adjust-key-1"})
	if rec.Code != 200 {
		t.Fatalf("adjust failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/billing/notices/"+noticeID+"/confirm", map[string]any{"confirm": true}, map[string]string{"Idempotency-Key": "audit-confirm-key-1"})
	if rec.Code != 200 {
		t.Fatalf("confirm notice failed: %d %s", rec.Code, rec.Body.String())
	}
	e.asUser()
	rec = domaintest.Request(e.http, "POST", "/v1/me/billing/payment-notices", map[string]any{"amount_lmt": 50}, map[string]string{"Idempotency-Key": "audit-notice-key-2"})
	if rec.Code != 201 {
		t.Fatalf("create second notice failed: %d %s", rec.Code, rec.Body.String())
	}
	secondID := domaintest.Decode(t, rec)["notice"].(map[string]any)["id"].(string)
	e.asAdmin()
	rec = domaintest.Request(e.http, "POST", "/v1/admin/billing/notices/"+secondID+"/dismiss", map[string]any{"confirm": true}, map[string]string{"Idempotency-Key": "audit-dismiss-key-1"})
	if rec.Code != 200 {
		t.Fatalf("dismiss notice failed: %d %s", rec.Code, rec.Body.String())
	}
	events, _, err := e.env.Store.ListAudit(ctx, store.AuditFilter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, ev := range events {
		got[ev.Action] = true
		if strings.Contains(ev.Action, "billingcalc") {
			t.Fatalf("audit action drifted to %q", ev.Action)
		}
	}
	for _, want := range []string{
		"billing.payment_notice_created",
		"admin.billing.settings_updated",
		"admin.billing.topup",
		"admin.billing.adjustment",
		"admin.billing.notice_confirmed",
		"admin.billing.notice_dismissed",
	} {
		if !got[want] {
			t.Fatalf("missing audit action %q in %v", want, got)
		}
	}
}
