package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/fakegate"
)

func (e *testEnv) setBillingRole(admin session, userID string, rev int64, role string) {
	e.t.Helper()
	rec := e.request("PATCH", "/v1/admin/users/"+userID, map[string]any{
		"confirm": true, "expected_revision": rev, "billing_role": role,
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		e.t.Fatalf("set billing role: %d %s", rec.Code, rec.Body.String())
	}
}

func TestBillingDailyPlanPaymentsAndPrivacy(t *testing.T) {
	e := newEnv(t)
	e.now = time.Date(2026, 2, 1, 6, 0, 0, 0, time.UTC)
	admin := e.adminSession("admin", "EXAMPLE_ADMIN_PASS_123")
	ua := e.seedUser("alice", "EXAMPLE_ALICE_PASS_123", "user", "active", "100000011")
	ub := e.seedUser("bob", "EXAMPLE_BOB_PASS_123", "user", "active", "")
	ux := e.seedUser("exclusive", "EXAMPLE_EXCL_PASS_123", "user", "active", "")
	e.setBillingRole(admin, ub.ID, 1, "premium")
	e.setBillingRole(admin, ux.ID, 1, "exclusive")

	common := e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	exclusive := e.addNode("entmoot", "Entmoot", "FI", false, "healthy", capDirect("awg", 100))
	rec := e.request("PATCH", "/v1/admin/nodes/"+common.ID, map[string]any{
		"confirm": true, "expected_revision": common.Revision, "monthly_cost_lmt": int64(3000),
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("node cost update: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("PATCH", "/v1/admin/nodes/"+exclusive.ID, map[string]any{
		"confirm": true, "expected_revision": exclusive.Revision, "monthly_cost_lmt": int64(1000), "billing_exclusive": true,
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("exclusive node update: %d %s", rec.Code, rec.Body.String())
	}

	// Admin configures requisites, formula and markup (validated sum=100%).
	rec = e.request("PUT", "/v1/admin/billing/settings", map[string]any{
		"confirm": true, "requisites_text": "СБП: +70000000000\nПолучатель: EXAMPLE",
		"profile_share_bps": 3750, "server_share_bps": 3750, "traffic_share_bps": 2500, "markup_bps": 5000,
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("settings update: %d %s", rec.Code, rec.Body.String())
	}
	// Invalid weights rejected.
	rec = e.request("PUT", "/v1/admin/billing/settings", map[string]any{
		"confirm": true, "profile_share_bps": 100, "server_share_bps": 100, "traffic_share_bps": 100,
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 400 {
		t.Fatalf("invalid formula status %d", rec.Code)
	}

	// Previous month usage (January 2026).
	ctx := context.Background()
	for day, args := range []struct {
		user, profile string
		bytes         int64
	}{
		{ua.ID, "p1", 100}, {ua.ID, "p1", 100}, {ua.ID, "p2", 100},
		{ub.ID, "p3", 200}, {ux.ID, "p4", 999},
	} {
		_ = day
		if err := e.st.AddUsageDaily(ctx, "2026-01-15", args.profile, args.user, common.ID, "awg", "direct", args.bytes, 0, e.now); err != nil {
			t.Fatal(err)
		}
	}

	// 1 февраля: снимок месячной суммы из января и первое дневное списание.
	res, err := e.app.RunBillingOnce(ctx, e.now)
	if err != nil {
		t.Fatal(err)
	}
	if res.PlansCreated != 2 {
		t.Fatalf("plans created = %d, want 2 (exclusive/admin excluded)", res.PlansCreated)
	}
	if res.ChargesApplied != 2 {
		t.Fatalf("charges applied = %d, want 2", res.ChargesApplied)
	}
	planA, err := e.st.GetBillingPlan(ctx, ua.ID, "2026-02")
	if err != nil || planA.MonthlyAmountLMT <= 0 {
		t.Fatalf("plan A: %+v %v", planA, err)
	}
	planB, _ := e.st.GetBillingPlan(ctx, ub.ID, "2026-02")
	if planA.MonthlyAmountLMT+planB.MonthlyAmountLMT < 4499 || planA.MonthlyAmountLMT+planB.MonthlyAmountLMT > 4502 {
		t.Fatalf("budget distribution off: %d + %d", planA.MonthlyAmountLMT, planB.MonthlyAmountLMT)
	}
	if _, err := e.st.GetBillingPlan(ctx, ux.ID, "2026-02"); err == nil {
		t.Fatal("exclusive user must not have a plan")
	}
	// Repeat same day: idempotent.
	res, err = e.app.RunBillingOnce(ctx, e.now)
	if err != nil || res.ChargesApplied != 0 {
		t.Fatalf("repeat tick: %+v %v", res, err)
	}
	// Next day applies second daily charge.
	e.now = e.now.Add(24 * time.Hour)
	res, err = e.app.RunBillingOnce(ctx, e.now)
	if err != nil || res.ChargesApplied != 2 {
		t.Fatalf("next day tick: %+v %v", res, err)
	}
	accA, _ := e.st.GetBillingAccount(ctx, ua.ID)
	if accA.BalanceLMT >= 0 || accA.BalanceLMT < -planA.MonthlyAmountLMT {
		t.Fatalf("unexpected balance %d after two days of %d", accA.BalanceLMT, planA.MonthlyAmountLMT)
	}

	// 20 февраля: estimate snapshot (informational).
	e.now = time.Date(2026, 2, 20, 12, 0, 0, 0, time.UTC)
	_ = e.st.AddUsageDaily(ctx, "2026-02-10", "p1", ua.ID, common.ID, "awg", "direct", 1000, 0, e.now)
	_ = e.st.AddUsageDaily(ctx, "2026-02-10", "p3", ub.ID, common.ID, "awg", "direct", 2000, 0, e.now)
	res, err = e.app.RunBillingOnce(ctx, e.now)
	if err != nil || res.EstimatesCreated != 2 {
		t.Fatalf("estimate tick: %+v %v", res, err)
	}
	if est, err := e.st.GetBillingEstimate(ctx, ua.ID, "2026-02"); err != nil || est.EstimatedMonthlyLMT <= 0 {
		t.Fatalf("estimate A: %+v %v", est, err)
	}

	// User API hides formula/cost/markup and shows requisites + estimate.
	alice := e.login("alice", "EXAMPLE_ALICE_PASS_123")
	rec = e.request("GET", "/v1/me/billing", nil, alice.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("my billing: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, forbidden := range []string{"markup", "profile_share", "server_share_bps", "traffic_share", "monthly_cost", "cost_lmt"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("user billing leaks %q: %s", forbidden, body)
		}
	}
	if !strings.Contains(body, "СБП: +70000000000") || !strings.Contains(body, "estimate") {
		t.Fatalf("my billing missing requisites/estimate: %s", body)
	}
	explanation := decodeBody(t, rec)["explanation"].(map[string]any)
	if explanation["traffic_bytes"].(float64) != 1000 {
		t.Fatalf("explanation traffic must stay actual month usage, got %v", explanation["traffic_bytes"])
	}

	// User sends one-tap payment notice; duplicate is rejected while pending.
	rec = e.request("POST", "/v1/me/billing/payment-notices", map[string]any{"amount_lmt": 500}, alice.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 201 {
		t.Fatalf("payment notice: %d %s", rec.Code, rec.Body.String())
	}
	notice := decodeBody(t, rec)["notice"].(map[string]any)
	noticeID := notice["id"].(string)
	rec = e.request("POST", "/v1/me/billing/payment-notices", map[string]any{"amount_lmt": 500}, alice.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 {
		t.Fatalf("second notice status %d", rec.Code)
	}

	// Admin session token expired at new time: log in again.
	admin = e.login("admin", "EXAMPLE_ADMIN_PASS_123")
	// Admin overview sees notice and formula.
	rec = e.request("GET", "/v1/admin/billing/overview", nil, admin.Access, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "markup_bps") {
		t.Fatalf("admin overview: %d %s", rec.Code, rec.Body.String())
	}
	// Confirm notice: balance increases.
	rec = e.request("POST", "/v1/admin/billing/notices/"+noticeID+"/confirm", map[string]any{"confirm": true}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("confirm notice: %d %s", rec.Code, rec.Body.String())
	}
	accA, _ = e.st.GetBillingAccount(ctx, ua.ID)
	before := accA.BalanceLMT
	// Idempotent repeat returns cached response; new key returns conflict.
	rec = e.request("POST", "/v1/admin/billing/notices/"+noticeID+"/confirm", map[string]any{"confirm": true}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 {
		t.Fatalf("second confirm status %d %s", rec.Code, rec.Body.String())
	}
	// Manual topup + adjustment.
	rec = e.request("POST", "/v1/admin/billing/users/"+ua.ID+"/topup", map[string]any{"confirm": true, "amount_lmt": 100, "comment": "manual"}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("manual topup: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/admin/billing/users/"+ua.ID+"/adjust", map[string]any{"confirm": true, "amount_lmt": -30, "comment": "исправление"}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("adjustment: %d %s", rec.Code, rec.Body.String())
	}
	accA, _ = e.st.GetBillingAccount(ctx, ua.ID)
	if accA.BalanceLMT != before+100-30 {
		t.Fatalf("balance after topup/adjust: got %d want %d", accA.BalanceLMT, before+100-30)
	}
	// Adjustment without comment rejected.
	rec = e.request("POST", "/v1/admin/billing/users/"+ua.ID+"/adjust", map[string]any{"confirm": true, "amount_lmt": -10}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 400 {
		t.Fatalf("adjustment without comment status %d", rec.Code)
	}
}

func TestBillingExclusiveNodeAvailability(t *testing.T) {
	e := newEnv(t)
	user := e.userSession("alice", "EXAMPLE_ALICE_PASS_123")
	excl := e.addNode("entmoot", "Entmoot", "FI", false, "healthy", capDirect("awg", 100))
	common := e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	en := *excl
	en.BillingExclusive = true
	en.Revision++
	if err := e.st.UpdateNode(context.Background(), &en, excl.Revision); err != nil {
		t.Fatal(err)
	}
	// Explicit create on exclusive node forbidden for standard user.
	rec := e.request("POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct", "node_id": excl.ID}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 403 {
		t.Fatalf("standard user exclusive node: %d %s", rec.Code, rec.Body.String())
	}
	// Make user exclusive: node becomes available.
	u, _ := e.st.GetUserByID(context.Background(), user.UserID)
	old := u.Revision
	u.BillingRole = "exclusive"
	u.Revision++
	if err := e.st.UpdateUser(context.Background(), u, old); err != nil {
		t.Fatal(err)
	}
	rec = e.request("POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct", "node_id": excl.ID}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("exclusive user node: %d %s", rec.Code, rec.Body.String())
	}
	_ = common
}

func TestUsagePollDeltaIdempotencyAndReset(t *testing.T) {
	e := newEnv(t)
	e.cfg.Billing.Enabled = true
	user := e.userSession("alice", "EXAMPLE_ALICE_PASS_123")
	node := e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	rec := e.request("POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct"}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("create profile: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(t, rec)
	profile := m["profile"].(map[string]any)
	credID := profile["credential_id"].(string)
	if profile["node"].(map[string]any)["node_id"] != node.ID {
		t.Fatalf("profile node mismatch")
	}
	now := time.Date(2026, 3, 5, 10, 0, 0, 0, time.UTC)
	day := billingDateFor(now)
	e.fake.UsageGeneration = "gen-1"
	e.fake.UsageCapturedAt = now.Format(time.RFC3339Nano)
	e.fake.UsageEntries = []fakegate.UsageEntry{{CredentialID: credID, Protocol: "awg", Route: "direct", RxBytes: 1000, TxBytes: 500}}
	if n, err := e.app.PollUsageOnce(context.Background(), now); err != nil || n != 1 {
		t.Fatalf("poll: %d %v", n, err)
	}
	totals, _ := e.st.UsageProfileTotals(context.Background(), day, day)
	if len(totals) != 1 || totals[0].Bytes != 1500 {
		t.Fatalf("after first poll: %+v", totals)
	}
	// Same values again: no growth.
	if _, err := e.app.PollUsageOnce(context.Background(), now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	totals, _ = e.st.UsageProfileTotals(context.Background(), day, day)
	if totals[0].Bytes != 1500 {
		t.Fatalf("idempotency broken: %+v", totals)
	}
	// Counter increased: only delta added.
	e.fake.UsageEntries[0].RxBytes = 1500
	e.fake.UsageEntries[0].TxBytes = 700
	if _, err := e.app.PollUsageOnce(context.Background(), now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	totals, _ = e.st.UsageProfileTotals(context.Background(), day, day)
	if totals[0].Bytes != 2200 {
		t.Fatalf("delta broken: %+v", totals)
	}
	// Counter reset lower within same generation: current value added as delta.
	e.fake.UsageEntries[0].RxBytes = 100
	e.fake.UsageEntries[0].TxBytes = 50
	if _, err := e.app.PollUsageOnce(context.Background(), now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	totals, _ = e.st.UsageProfileTotals(context.Background(), day, day)
	if totals[0].Bytes != 2350 {
		t.Fatalf("reset delta broken: %+v", totals)
	}
	// New generation: current value added on top.
	e.fake.UsageGeneration = "gen-2"
	e.fake.UsageEntries[0].RxBytes = 10
	e.fake.UsageEntries[0].TxBytes = 20
	if _, err := e.app.PollUsageOnce(context.Background(), now.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	totals, _ = e.st.UsageProfileTotals(context.Background(), day, day)
	if totals[0].Bytes != 2380 {
		t.Fatalf("generation reset broken: %+v", totals)
	}
}

func TestBillingLowBalanceNotification(t *testing.T) {
	e := newEnv(t)
	tg := "100000011"
	u := e.seedUser("alice", "EXAMPLE_ALICE_PASS_123", "user", "active", tg)
	common := e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	_ = common
	// cost 3000 -> budget 4500 for one payer -> 150/day in Feb (28 days)
	node := e.mustNodeBySlug("bree")
	oldRev := node.Revision
	node.MonthlyCostLMT = 3000
	node.Revision++
	if err := e.st.UpdateNode(context.Background(), node, oldRev); err != nil {
		t.Fatal(err)
	}
	e.now = time.Date(2026, 2, 1, 6, 0, 0, 0, time.UTC)
	if _, err := e.app.RunBillingOnce(context.Background(), e.now); err != nil {
		t.Fatal(err)
	}
	// Balance negative after first day -> notification sent once.
	if len(e.notifier.billingMessages) != 1 {
		t.Fatalf("expected 1 low balance message, got %d", len(e.notifier.billingMessages))
	}
	// Same week: no duplicate.
	e.now = e.now.Add(time.Hour)
	if _, err := e.app.RunBillingOnce(context.Background(), e.now); err != nil {
		t.Fatal(err)
	}
	if len(e.notifier.billingMessages) != 1 {
		t.Fatalf("duplicate low balance message: %d", len(e.notifier.billingMessages))
	}
	_, _ = u, common
}
