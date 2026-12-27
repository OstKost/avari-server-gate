package app

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/config"
	"avari-control-plane/internal/fakegate"
	"avari-control-plane/internal/store"
)

type fakeDiagnosticProber struct {
	checks []ProbeCheck
	calls  int
	err    error
}

func (f *fakeDiagnosticProber) Probe(_ context.Context, _ DiagnosticTarget) ([]ProbeCheck, error) {
	f.calls++
	return append([]ProbeCheck(nil), f.checks...), f.err
}

func probe(vantageKind, layer, outcome string) ProbeCheck {
	return ProbeCheck{
		Vantage: "test-" + vantageKind, VantageKind: vantageKind, Layer: layer,
		Target: "192.0.2.10:8443", Outcome: outcome, CheckedAt: time.Unix(1_800_000_000, 0).UTC(),
	}
}

func TestClassifyNodeDiagnostic(t *testing.T) {
	cases := []struct {
		name        string
		gateHealthy bool
		checks      []ProbeCheck
		verdict     string
		blockType   string
	}{
		{
			name:        "available",
			gateHealthy: true,
			checks: []ProbeCheck{
				probe("control", "tcp", "ok"),
				probe("global", "tcp", "ok"),
				probe("ru", "tcp", "ok"),
			},
			verdict: "available", blockType: "none",
		},
		{
			name:        "ip blocked from all vantage points",
			gateHealthy: false,
			checks: []ProbeCheck{
				probe("control", "tcp", "timeout"),
				probe("global", "tcp", "refused"),
				probe("ru", "tcp", "timeout"),
			},
			verdict: "blocked", blockType: "ip",
		},
		{
			name:        "dpi blocks tls after tcp connect",
			gateHealthy: true,
			checks: []ProbeCheck{
				probe("control", "tcp", "ok"),
				probe("control", "tls", "reset"),
				probe("global", "tcp", "ok"),
				probe("global", "tls", "reset"),
			},
			verdict: "degraded", blockType: "dpi",
		},
		{
			name:        "tspu blocks tcp from ru only",
			gateHealthy: true,
			checks: []ProbeCheck{
				probe("ru", "tcp", "timeout"),
				probe("global", "tcp", "ok"),
			},
			verdict: "degraded", blockType: "tspu",
		},
		{
			name:        "tspu blocks protocol from ru while global ok",
			gateHealthy: true,
			checks: []ProbeCheck{
				probe("ru", "tcp", "ok"),
				probe("ru", "tls", "blocked"),
				probe("global", "tcp", "ok"),
				probe("global", "tls", "ok"),
			},
			verdict: "degraded", blockType: "tspu",
		},
		{
			name:        "service unavailable while network reachable",
			gateHealthy: false,
			checks: []ProbeCheck{
				probe("control", "tcp", "ok"),
				probe("global", "tcp", "ok"),
			},
			verdict: "degraded", blockType: "service",
		},
		{
			name:        "gate reachable but client port closed everywhere",
			gateHealthy: true,
			checks: []ProbeCheck{
				probe("control", "tcp", "refused"),
				probe("global", "tcp", "refused"),
			},
			verdict: "degraded", blockType: "service",
		},
		{
			name:        "gate ok but client port refused from all vantage points",
			gateHealthy: true,
			checks: []ProbeCheck{
				probe("control", "tcp", "refused"),
				probe("global", "tcp", "refused"),
				probe("ru", "tcp", "refused"),
			},
			verdict: "degraded", blockType: "service",
		},
		{
			name:        "mixed ok and refused ports with healthy gate is partial",
			gateHealthy: true,
			checks: []ProbeCheck{
				{Target: "192.0.2.10:8443", VantageKind: "control", Layer: "tcp", Outcome: "ok"},
				{Target: "192.0.2.10:28443", VantageKind: "control", Layer: "tcp", Outcome: "refused"},
				{Target: "192.0.2.10:8443", VantageKind: "global", Layer: "tcp", Outcome: "ok"},
				{Target: "192.0.2.10:28443", VantageKind: "global", Layer: "tcp", Outcome: "refused"},
			},
			verdict: "degraded", blockType: "service",
		},
		{
			name:        "global sees node while ru and control timeout and gate is down",
			gateHealthy: false,
			checks: []ProbeCheck{
				probe("control", "tcp", "timeout"),
				probe("global", "tcp", "ok"),
				probe("ru", "tcp", "timeout"),
			},
			verdict: "degraded", blockType: "tspu",
		},
		{
			name:        "control timeout only while global and ru ok and gate ok",
			gateHealthy: true,
			checks: []ProbeCheck{
				probe("control", "tcp", "timeout"),
				probe("global", "tcp", "ok"),
				probe("ru", "tcp", "ok"),
			},
			verdict: "degraded", blockType: "unknown",
		},
		{
			name:        "all probes fail and gate down is full block",
			gateHealthy: false,
			checks: []ProbeCheck{
				probe("control", "tcp", "timeout"),
				probe("global", "tcp", "refused"),
				probe("ru", "tcp", "timeout"),
			},
			verdict: "blocked", blockType: "ip",
		},
		{
			name:        "gate down but all probes ok is partial",
			gateHealthy: false,
			checks: []ProbeCheck{
				probe("control", "tcp", "ok"),
				probe("global", "tcp", "ok"),
			},
			verdict: "degraded", blockType: "service",
		},
		{
			name:        "partial failure without clear type",
			gateHealthy: true,
			checks: []ProbeCheck{
				probe("control", "tcp", "timeout"),
				probe("global", "tcp", "ok"),
			},
			verdict: "degraded", blockType: "unknown",
		},
		{
			name:        "single control timeout is not ip block",
			gateHealthy: true,
			checks: []ProbeCheck{
				probe("control", "tcp", "timeout"),
			},
			verdict: "degraded", blockType: "unknown",
		},
		{
			name:        "single control refused is not service block",
			gateHealthy: true,
			checks: []ProbeCheck{
				probe("control", "tcp", "refused"),
			},
			verdict: "degraded", blockType: "unknown",
		},
		{
			name:        "no probes and gate unhealthy",
			gateHealthy: false,
			checks:      nil,
			verdict:     "blocked", blockType: "service",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			verdict, blockType, confidence, summary := ClassifyNodeDiagnostic(tc.gateHealthy, tc.checks)
			if verdict != tc.verdict || blockType != tc.blockType {
				t.Fatalf("got %s/%s (%s), want %s/%s (%q)", verdict, blockType, confidence, tc.verdict, tc.blockType, summary)
			}
			if summary == "" || confidence == "" {
				t.Fatalf("expected confidence and summary, got %q/%q", confidence, summary)
			}
		})
	}
}

func TestEffectiveHealthOnlyExposesFinalResult(t *testing.T) {
	node := store.Node{Health: "healthy"}
	if got := effectiveHealthFor(node, &store.NodeDiagnostic{Verdict: "blocked", BlockType: "tspu"}); got != "unhealthy" {
		t.Fatalf("blocked node effective health = %q, want unhealthy", got)
	}
	if got := effectiveHealthFor(node, &store.NodeDiagnostic{Verdict: "degraded", BlockType: "unknown"}); got != "degraded" {
		t.Fatalf("partial node effective health = %q, want degraded", got)
	}
	if got := effectiveHealthFor(store.Node{Health: "unhealthy"}, &store.NodeDiagnostic{Verdict: "degraded", BlockType: "tspu"}); got != "degraded" {
		t.Fatalf("partial node with unreachable gate = %q, want degraded", got)
	}
	if got := effectiveHealthFor(store.Node{Health: "unknown"}, &store.NodeDiagnostic{Verdict: "available"}); got != "healthy" {
		t.Fatalf("available diagnosis should resolve unknown to healthy, got %q", got)
	}
}

func TestPartialNodeAvailabilityAndPublicTopology(t *testing.T) {
	e, user, admin := setupAvailabilityEnv(t)
	ctx := context.Background()
	bree := e.mustNodeBySlug("bree")
	checks := []ProbeCheck{
		{Vantage: "control", VantageKind: "control", Layer: "tcp", Target: "192.0.2.10:28443", Outcome: "refused", CheckedAt: e.now},
		{Vantage: "global-rivendell", VantageKind: "global", Layer: "tcp", Target: "192.0.2.10:28443", Outcome: "refused", CheckedAt: e.now},
		{Vantage: "control", VantageKind: "control", Layer: "gate", Target: "bree.example.invalid", Outcome: "ok", CheckedAt: e.now},
	}
	rawChecks, _ := json.Marshal(checks)
	if err := e.st.UpsertNodeDiagnostic(ctx, &store.NodeDiagnostic{
		NodeID: bree.ID, Verdict: "degraded", BlockType: "service",
		Summary:    "Gate доступен, но клиентские порты не отвечают — узел частично доступен",
		Confidence: "medium", CheckedAt: e.now, ResultsJSON: string(rawChecks), UpdatedAt: e.now,
	}); err != nil {
		t.Fatal(err)
	}

	awg := e.availability(user.Access, "awg")
	direct := awg["direct"].(map[string]any)
	if direct["available"] != true || direct["degraded"] != true {
		t.Fatalf("partial direct availability = %+v, want available+degraded", direct)
	}
	foundBree := false
	for _, raw := range direct["nodes"].([]any) {
		n := raw.(map[string]any)
		if n["display_name"] == "Bree" {
			foundBree = true
			if n["health"] != "degraded" {
				t.Fatalf("Bree user health = %v, want degraded", n["health"])
			}
		}
	}
	if !foundBree {
		t.Fatal("Bree missing from direct nodes")
	}
	for _, raw := range awg["cascade"].(map[string]any)["exit_pool"].(map[string]any)["exits"].([]any) {
		n := raw.(map[string]any)
		if n["display_name"] == "Bree" && n["node_health"] != "degraded" {
			t.Fatalf("Bree cascade exit health = %v, want degraded", n["node_health"])
		}
	}
	// Частичный узел остаётся в пуле и не роняет доступность каскада.
	if awg["cascade"].(map[string]any)["available"] != true {
		t.Fatalf("cascade should remain available with partial exit: %+v", awg["cascade"])
	}

	rec := e.request("GET", "/v1/admin/nodes", nil, admin.Access, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin nodes: %d %s", rec.Code, rec.Body.String())
	}
	for _, raw := range decodeBody(t, rec)["items"].([]any) {
		n := raw.(map[string]any)
		if n["node_id"] == bree.ID {
			d := n["diagnostics"].(map[string]any)
			if d["verdict"] != "degraded" || d["effective_health"] != "degraded" {
				t.Fatalf("admin partial diagnostics: %+v", d)
			}
			if n["health"].(map[string]any)["state"] != "healthy" {
				t.Fatalf("raw gate health changed: %+v", n["health"])
			}
		}
	}

	rec = e.request("GET", "/v1/public/topology", nil, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("public topology: %d %s", rec.Code, rec.Body.String())
	}
	rawPublic := rec.Body.String()
	if !strings.Contains(rawPublic, `"health":"degraded"`) {
		t.Fatalf("public topology should expose degraded status: %s", rawPublic)
	}
	for _, forbidden := range []string{"block_type", "diagnostics", "service", "vantage"} {
		if strings.Contains(strings.ToLower(rawPublic), strings.ToLower(forbidden)) {
			t.Fatalf("public topology leaked %q: %s", forbidden, rawPublic)
		}
	}
}

func TestAdminDiagnosticsRecheckAndUserFinalResult(t *testing.T) {
	e, user, admin := setupAvailabilityEnv(t)
	prober := &fakeDiagnosticProber{checks: []ProbeCheck{
		probe("ru", "tcp", "timeout"),
		probe("global", "tcp", "ok"),
		probe("control", "tcp", "ok"),
	}}
	e.app.DiagnosticProber = prober
	bree := e.mustNodeBySlug("bree")

	// Non-admin cannot read detailed diagnostics.
	rec := e.request("GET", "/v1/admin/nodes/"+bree.ID+"/diagnostics", nil, user.Access, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("user diagnostics status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	// Non-admin cannot trigger recheck.
	rec = e.request("POST", "/v1/admin/nodes/"+bree.ID+"/diagnostics/recheck", nil, user.Access, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("user recheck status = %d, want 403: %s", rec.Code, rec.Body.String())
	}

	// Before any probe the admin sees an explicit unknown snapshot.
	rec = e.request("GET", "/v1/admin/nodes/"+bree.ID+"/diagnostics", nil, admin.Access, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin diagnostics: %d %s", rec.Code, rec.Body.String())
	}
	initial := decodeBody(t, rec)
	if initial["diagnostic"].(map[string]any)["verdict"] != "unknown" {
		t.Fatalf("initial diagnostic: %+v", initial["diagnostic"])
	}
	if len(initial["history"].([]any)) != 0 {
		t.Fatalf("initial history should be empty: %+v", initial["history"])
	}

	// Manual recheck classifies RU-only failure as TSPU.
	rec = e.request("POST", "/v1/admin/nodes/"+bree.ID+"/diagnostics/recheck", nil, admin.Access, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin recheck: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	diag := body["diagnostic"].(map[string]any)
	if diag["verdict"] != "degraded" || diag["block_type"] != "tspu" || diag["effective_health"] != "degraded" {
		t.Fatalf("unexpected diagnostic: %+v", diag)
	}
	if len(diag["checks"].([]any)) != 4 { // 3 probe checks + synthetic gate check
		t.Fatalf("expected 4 checks, got %+v", diag["checks"])
	}
	if len(body["history"].([]any)) != 1 {
		t.Fatalf("expected history length 1: %+v", body["history"])
	}
	if prober.calls != 1 {
		t.Fatalf("prober calls = %d, want 1", prober.calls)
	}
	if !hasString(e.auditActions(), "node.diagnostics_changed") || !hasString(e.auditActions(), "node.diagnostics_recheck") {
		t.Fatalf("missing diagnostics audit actions: %v", e.auditActions())
	}

	// GET returns latest snapshot and history.
	rec = e.request("GET", "/v1/admin/nodes/"+bree.ID+"/diagnostics", nil, admin.Access, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get diagnostics: %d %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)
	if got["diagnostic"].(map[string]any)["block_type"] != "tspu" || len(got["history"].([]any)) != 1 {
		t.Fatalf("unexpected diagnostics detail: %+v", got)
	}

	// Admin node list exposes details.
	rec = e.request("GET", "/v1/admin/nodes", nil, admin.Access, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin nodes: %d %s", rec.Code, rec.Body.String())
	}
	nodes := decodeBody(t, rec)["items"].([]any)
	found := false
	for _, raw := range nodes {
		n := raw.(map[string]any)
		if n["node_id"] == bree.ID {
			found = true
			d := n["diagnostics"].(map[string]any)
			if d["block_type"] != "tspu" || d["effective_health"] != "degraded" {
				t.Fatalf("admin node diagnostics: %+v", d)
			}
			// Stored Gate health remains separate from final user result.
			if n["health"].(map[string]any)["state"] != "healthy" {
				t.Fatalf("gate health state changed: %+v", n["health"])
			}
		}
	}
	if !found {
		t.Fatal("bree not found in admin nodes")
	}

	// User availability returns only the final result, without block_type/probe details.
	rec = e.request("GET", "/v1/availability", nil, user.Access, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("availability: %d %s", rec.Code, rec.Body.String())
	}
	rawAvail := rec.Body.String()
	for _, forbidden := range []string{"block_type", "diagnostics", "tspu", "ProbeCheck", "vantage"} {
		if strings.Contains(strings.ToLower(rawAvail), strings.ToLower(forbidden)) {
			t.Fatalf("availability leaked %q: %s", forbidden, rawAvail)
		}
	}
	awg := e.availability(user.Access, "awg")
	foundBree := false
	for _, raw := range awg["direct"].(map[string]any)["nodes"].([]any) {
		n := raw.(map[string]any)
		if n["display_name"] == "Bree" {
			foundBree = true
			if n["health"] != "degraded" {
				t.Fatalf("user-facing Bree health = %v, want degraded", n["health"])
			}
			checked, _ := n["last_checked"].(string)
			if checked == "" {
				t.Fatalf("expected diagnostic checked_at in last_checked: %+v", n)
			}
		}
	}
	if !foundBree {
		t.Fatal("Bree missing from user direct availability")
	}

	// Public topology also exposes only the final status.
	rec = e.request("GET", "/v1/public/topology", nil, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("public topology: %d %s", rec.Code, rec.Body.String())
	}
	rawPublic := rec.Body.String()
	for _, forbidden := range []string{"block_type", "diagnostics", "tspu", "vantage"} {
		if strings.Contains(strings.ToLower(rawPublic), strings.ToLower(forbidden)) {
			t.Fatalf("public topology leaked %q: %s", forbidden, rawPublic)
		}
	}
	if !strings.Contains(rawPublic, `"health":"degraded"`) {
		t.Fatalf("public topology should show final degraded status: %s", rawPublic)
	}
}

func TestRunDiagnosticsOnceAuto(t *testing.T) {
	e := newEnv(t)
	e.addNode("alpha", "Alpha", "DE", false, "healthy", capDirect("awg", 100))
	e.addNode("beta", "Beta", "NL", false, "healthy", capDirect("awg", 100))
	prober := &fakeDiagnosticProber{checks: []ProbeCheck{
		probe("control", "tcp", "ok"),
		probe("global", "tcp", "ok"),
	}}
	e.app.DiagnosticProber = prober
	count, err := e.app.RunDiagnosticsOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 || prober.calls != 2 {
		t.Fatalf("count=%d calls=%d, want 2/2", count, prober.calls)
	}
	diags, err := e.st.ListNodeDiagnostics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(diags) != 2 {
		t.Fatalf("persisted diagnostics = %d, want 2", len(diags))
	}
	for _, d := range diags {
		if d.Verdict != "available" || d.BlockType != "none" {
			t.Fatalf("unexpected auto diagnostic: %+v", d)
		}
	}
}

func claimAdminNotificationIfAny(t *testing.T, e *testEnv) (map[string]any, string) {
	t.Helper()
	rec := e.request("POST", "/v1/bot/admin/notifications/claim", nil, "", adminServiceHeaders(e))
	if rec.Code != http.StatusOK {
		t.Fatalf("claim admin notification: %d %s", rec.Code, rec.Body.String())
	}
	item, _ := decodeBody(t, rec)["item"].(map[string]any)
	if item == nil {
		return nil, ""
	}
	id, _ := item["id"].(string)
	return item, id
}

func ackAdminNotification(t *testing.T, e *testEnv, id string) {
	t.Helper()
	rec := e.request("POST", "/v1/bot/admin/notifications/"+id+"/sent", nil, "", adminServiceHeaders(e))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("ack admin notification: %d %s", rec.Code, rec.Body.String())
	}
}

func TestNodeDiagnosticAdminNotificationsAndCooldown(t *testing.T) {
	e := newEnv(t)
	e.cfg.TelegramBot.AllowedUserIDs = []int64{132058094}
	e.cfg.Diagnostics.NotifyCooldownMinutes = 60
	e.addNode("alpha", "Alpha", "DE", false, "healthy", capDirect("awg", 100))
	prober := &fakeDiagnosticProber{}
	e.app.DiagnosticProber = prober
	ctx := context.Background()
	alpha := e.mustNodeBySlug("alpha")
	if err := e.st.UpdateNodeHealth(ctx, alpha.ID, "unhealthy", false, e.now, "timeout"); err != nil {
		t.Fatal(err)
	}
	failAll := []ProbeCheck{probe("ru", "tcp", "timeout"), probe("global", "tcp", "timeout"), probe("control", "tcp", "timeout")}

	// Первое полное падение (Gate + все пробы) → одно уведомление админу.
	prober.checks = failAll
	if _, err := e.app.RunDiagnosticsOnce(ctx); err != nil {
		t.Fatal(err)
	}
	item, id := claimAdminNotificationIfAny(t, e)
	if item == nil {
		t.Fatal("expected node_unavailable notification")
	}
	if item["kind"] != "node_unavailable" {
		t.Fatalf("kind = %v, want node_unavailable", item["kind"])
	}
	payload, _ := item["payload"].(map[string]any)
	if payload["display_name"] != "Alpha" || payload["slug"] != "alpha" || payload["block_type"] != "ip" {
		t.Fatalf("unexpected payload: %#v", payload)
	}
	ackAdminNotification(t, e, id)

	// Повторная проверка при том же down состоянии не спамит.
	prober.checks = failAll
	if _, err := e.app.RunDiagnosticsOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if item, _ := claimAdminNotificationIfAny(t, e); item != nil {
		t.Fatalf("unexpected repeated down notification: %#v", item)
	}

	// Восстановление в пределах cooldown всё равно уведомляет, т.к. об outage сообщили.
	e.advance(10 * time.Minute)
	if err := e.st.UpdateNodeHealth(ctx, alpha.ID, "healthy", true, e.now, ""); err != nil {
		t.Fatal(err)
	}
	prober.checks = []ProbeCheck{probe("control", "tcp", "ok"), probe("global", "tcp", "ok")}
	if _, err := e.app.RunDiagnosticsOnce(ctx); err != nil {
		t.Fatal(err)
	}
	recovery, recoveryID := claimAdminNotificationIfAny(t, e)
	if recovery == nil || recovery["kind"] != "node_recovered" {
		t.Fatalf("expected node_recovered notification, got %#v", recovery)
	}
	recoveryPayload, _ := recovery["payload"].(map[string]any)
	if recoveryPayload["display_name"] != "Alpha" {
		t.Fatalf("unexpected recovery payload: %#v", recoveryPayload)
	}
	ackAdminNotification(t, e, recoveryID)

	// Флаппинг: новое падение в пределах cooldown подавляется, состояние down фиксируется.
	e.advance(5 * time.Minute)
	if err := e.st.UpdateNodeHealth(ctx, alpha.ID, "unhealthy", false, e.now, "timeout"); err != nil {
		t.Fatal(err)
	}
	prober.checks = failAll
	if _, err := e.app.RunDiagnosticsOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if item, _ := claimAdminNotificationIfAny(t, e); item != nil {
		t.Fatalf("flapping down notification was not suppressed: %#v", item)
	}
	node := e.mustNodeBySlug("alpha")
	st, err := e.st.GetNodeDiagnosticNotifyState(ctx, node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != "down" || st.NotifiedDown {
		t.Fatalf("notify state after suppressed down = %+v, want down/not-notified", st)
	}

	// Если узел всё ещё down после cooldown — отложенное уведомление уходит один раз.
	e.advance(2 * time.Hour)
	prober.checks = failAll
	if _, err := e.app.RunDiagnosticsOnce(ctx); err != nil {
		t.Fatal(err)
	}
	delayed, delayedID := claimAdminNotificationIfAny(t, e)
	if delayed == nil || delayed["kind"] != "node_unavailable" {
		t.Fatalf("expected delayed node_unavailable notification, got %#v", delayed)
	}
	ackAdminNotification(t, e, delayedID)
	st, err = e.st.GetNodeDiagnosticNotifyState(ctx, node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != "down" || !st.NotifiedDown || st.LastNotifiedAt == nil {
		t.Fatalf("notify state after delayed down = %+v", st)
	}
	// Повторно не уведомляет.
	if _, err := e.app.RunDiagnosticsOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if item, _ := claimAdminNotificationIfAny(t, e); item != nil {
		t.Fatalf("unexpected second delayed notification: %#v", item)
	}

	// Ручной recheck не должен менять состояние уведомлений и слать сообщения.
	admin := e.adminSession("diag_admin", "EXAMPLE_ONLY_AdminPassword_123")
	prober.checks = []ProbeCheck{probe("control", "tcp", "ok"), probe("global", "tcp", "ok")}
	before, _ := e.st.GetNodeDiagnosticNotifyState(ctx, node.ID)
	rec := e.request("POST", "/v1/admin/nodes/"+node.ID+"/diagnostics/recheck", nil, admin.Access, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("manual recheck: %d %s", rec.Code, rec.Body.String())
	}
	if item, _ := claimAdminNotificationIfAny(t, e); item != nil {
		t.Fatalf("manual recheck generated notification: %#v", item)
	}
	after, err := e.st.GetNodeDiagnosticNotifyState(ctx, node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != before.State || after.NotifiedDown != before.NotifiedDown {
		t.Fatalf("manual recheck changed notify state: before=%+v after=%+v", before, after)
	}
}

func selfSignedTLSCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func listenerPort(t *testing.T, addr net.Addr) int {
	t.Helper()
	_, portText, err := net.SplitHostPort(addr.String())
	if err != nil {
		t.Fatal(err)
	}
	port := 0
	if _, err := fmt.Sscanf(portText, "%d", &port); err != nil {
		t.Fatal(err)
	}
	return port
}

func TestSingleControlFailureDoesNotNotify(t *testing.T) {
	e := newEnv(t)
	e.cfg.TelegramBot.AllowedUserIDs = []int64{132058094}
	e.addNode("solo", "Solo", "DE", false, "healthy", capDirect("awg", 100))
	e.app.DiagnosticProber = &fakeDiagnosticProber{checks: []ProbeCheck{probe("control", "tcp", "timeout")}}
	if _, err := e.app.RunDiagnosticsOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if item, _ := claimAdminNotificationIfAny(t, e); item != nil {
		t.Fatalf("single-point failure must not notify: %#v", item)
	}
	node := e.mustNodeBySlug("solo")
	diag, err := e.st.GetNodeDiagnostic(context.Background(), node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diag.Verdict != "degraded" || diag.BlockType != "unknown" || diag.Confidence != "low" {
		t.Fatalf("single-point diagnosis = %+v", diag)
	}
}

func TestAdminDiagnosticsStatusAndSensors(t *testing.T) {
	e, user, admin := setupAvailabilityEnv(t)
	e.cfg.Diagnostics.IntervalSeconds = 90
	e.cfg.Diagnostics.TimeoutMS = 1200
	tokenFile := filepath.Join(t.TempDir(), "ru.token")
	if err := os.WriteFile(tokenFile, []byte("EXAMPLE_RU_TOKEN_0123456789\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.cfg.Diagnostics.ExternalProbes = []config.ExternalProbeConfig{
		{ID: "ru-mts", VantageKind: "ru", URL: "https://user:pass@probe-ru.example.invalid/probe?token=SECRET123", TokenFile: tokenFile, TimeoutMS: 2000},
		{ID: "global-fra", VantageKind: "global", URL: "https://probe-global.example.invalid/probe"},
	}
	// ru-mts responds with a real probe check (node timeout); global-fra itself fails.
	prober := &fakeDiagnosticProber{checks: []ProbeCheck{
		{Vantage: "control", VantageKind: "control", Layer: "tcp", Target: "192.0.2.10:28443", Outcome: "ok", CheckedAt: e.now},
		{Vantage: "ru-mts", VantageKind: "ru", Layer: "tcp", Target: "192.0.2.10:28443", Outcome: "timeout", LatencyMS: 1500, CheckedAt: e.now},
		{Vantage: "global-fra", VantageKind: "global", Layer: "sensor", Target: "https://probe-global.example.invalid/probe", Outcome: "error", ErrorClass: "sensor_timeout", CheckedAt: e.now},
	}}
	e.app.DiagnosticProber = prober

	rec := e.request("GET", "/v1/admin/diagnostics", nil, user.Access, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("user diagnostics status = %d, want 403", rec.Code)
	}
	rec = e.request("GET", "/v1/admin/diagnostics", nil, admin.Access, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin diagnostics status = %d: %s", rec.Code, rec.Body.String())
	}
	initial := decodeBody(t, rec)
	if initial["enabled"] != true || initial["interval_seconds"].(float64) != 90 || initial["timeout_ms"].(float64) != 1200 {
		t.Fatalf("initial diagnostics config = %+v", initial)
	}
	if initial["control_point"].(map[string]any)["status"] != "unknown" {
		t.Fatalf("initial control point = %+v", initial["control_point"])
	}
	initialProbes := initial["external_probes"].([]any)
	if len(initialProbes) != 2 {
		t.Fatalf("external probes = %+v", initialProbes)
	}
	first := initialProbes[0].(map[string]any)
	if first["id"] != "ru-mts" || first["status"] != "unknown" || first["working"] != false {
		t.Fatalf("initial probe = %+v", first)
	}
	rawInitial := rec.Body.String()
	for _, forbidden := range []string{"token_file", "SECRET123", "EXAMPLE_RU_TOKEN", "user:pass"} {
		if strings.Contains(rawInitial, forbidden) {
			t.Fatalf("diagnostics status leaked %q: %s", forbidden, rawInitial)
		}
	}

	if _, err := e.app.RunDiagnosticsOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	rec = e.request("GET", "/v1/admin/diagnostics", nil, admin.Access, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin diagnostics status after run = %d: %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)
	cp := got["control_point"].(map[string]any)
	if cp["status"] != "ok" || cp["nodes_checked"].(float64) < 1 || cp["last_checked_at"] == nil {
		t.Fatalf("control point = %+v", cp)
	}
	probes := got["external_probes"].([]any)
	ru := probes[0].(map[string]any)
	if ru["status"] != "ok" || ru["working"] != true || ru["last_ok_at"] == nil || ru["error_class"] != nil {
		t.Fatalf("ru probe = %+v", ru)
	}
	if ru["url"] != "https://probe-ru.example.invalid/probe" || ru["host"] != "probe-ru.example.invalid" {
		t.Fatalf("sanitized url/host = %q / %q", ru["url"], ru["host"])
	}
	global := probes[1].(map[string]any)
	if global["status"] != "error" || global["working"] != false || global["error_class"] != "sensor_timeout" || global["last_ok_at"] != nil {
		t.Fatalf("global probe = %+v", global)
	}
	if got["nodes_with_diagnostics"].(float64) != 5 || got["total_nodes"].(float64) != 5 || got["last_run_at"] == nil {
		t.Fatalf("aggregate counters = %+v", got)
	}
	rawAfter := rec.Body.String()
	if strings.Contains(rawAfter, "token_file") || strings.Contains(rawAfter, "SECRET123") || strings.Contains(rawAfter, "EXAMPLE_RU_TOKEN") {
		t.Fatalf("diagnostics status leaked secret: %s", rawAfter)
	}

	// Recovery: the sensor starts answering again, so status becomes ok while
	// last_error_at still records the previous failure.
	e.advance(2 * time.Minute)
	prober.checks = []ProbeCheck{
		{Vantage: "control", VantageKind: "control", Layer: "tcp", Target: "192.0.2.10:28443", Outcome: "ok", CheckedAt: e.now},
		{Vantage: "ru-mts", VantageKind: "ru", Layer: "tcp", Target: "192.0.2.10:28443", Outcome: "ok", CheckedAt: e.now},
		{Vantage: "global-fra", VantageKind: "global", Layer: "tcp", Target: "192.0.2.10:28443", Outcome: "ok", CheckedAt: e.now},
	}
	if _, err := e.app.RunDiagnosticsOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	rec = e.request("GET", "/v1/admin/diagnostics", nil, admin.Access, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin diagnostics status after recovery = %d: %s", rec.Code, rec.Body.String())
	}
	recovered := decodeBody(t, rec)["external_probes"].([]any)[1].(map[string]any)
	if recovered["status"] != "ok" || recovered["working"] != true || recovered["error_class"] != nil || recovered["last_ok_at"] == nil || recovered["last_error_at"] == nil {
		t.Fatalf("recovered global probe = %+v", recovered)
	}
}

func TestExternalProbeFailureClass(t *testing.T) {
	sensor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer sensor.Close()
	prober := &NetworkDiagnosticProber{Cfg: config.DiagnosticsConfig{
		TimeoutMS: 200, TCPPorts: []int{1},
		ExternalProbes: []config.ExternalProbeConfig{{ID: "ru", VantageKind: "ru", URL: sensor.URL}},
	}}
	checks, err := prober.Probe(context.Background(), DiagnosticTarget{NodeID: "n1", Slug: "alpha", IP: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range checks {
		if c.Vantage == "ru" && c.Layer == "sensor" && c.Outcome == "error" {
			found = true
			if c.ErrorClass != "sensor_http_401" {
				t.Fatalf("error class = %q, want sensor_http_401", c.ErrorClass)
			}
		}
	}
	if !found {
		t.Fatalf("missing sensor failure check: %+v", checks)
	}
}

func TestExternalProbeResponseGetsGraceForSensorDialTimeout(t *testing.T) {
	var gotTimeoutMS int
	sensor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req externalProbeRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotTimeoutMS = req.TimeoutMS
		// Simulate a sensor spending its whole per-probe timeout on the TCP dial
		// before answering over TLS/HTTP.
		time.Sleep(250 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"checks":[{"layer":"tcp","target":"192.0.2.10:28443","outcome":"timeout","latency_ms":100,"checked_at":"2026-12-27T00:00:00Z"}]}`))
	}))
	defer sensor.Close()
	prober := &NetworkDiagnosticProber{Cfg: config.DiagnosticsConfig{
		TimeoutMS: 500, TCPPorts: []int{28443},
		ExternalProbes: []config.ExternalProbeConfig{{ID: "global", VantageKind: "global", URL: sensor.URL, TimeoutMS: 100}},
	}}
	checks, err := prober.Probe(context.Background(), DiagnosticTarget{NodeID: "n1", Slug: "alpha", IP: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if gotTimeoutMS != 100 {
		t.Fatalf("sensor timeout_ms = %d, want 100", gotTimeoutMS)
	}
	found := false
	for _, c := range checks {
		if c.Vantage == "global" {
			found = true
			if c.Layer != "tcp" || c.Outcome != "timeout" {
				t.Fatalf("expected real sensor check after grace, got %+v", c)
			}
		}
	}
	if !found {
		t.Fatalf("missing external check: %+v", checks)
	}
}

func TestNetworkProberRealTCPAndTLSOk(t *testing.T) {
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{selfSignedTLSCert(t)}})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				if tc, ok := c.(*tls.Conn); ok {
					_ = tc.Handshake()
				}
			}(conn)
		}
	}()
	port := listenerPort(t, ln.Addr())
	prober := &NetworkDiagnosticProber{Cfg: config.DiagnosticsConfig{
		TimeoutMS: 500, TCPPorts: []int{port},
		TLSProbes: []config.TLSProbeConfig{{Protocol: "hy2", Port: port}},
	}}
	checks, err := prober.Probe(context.Background(), DiagnosticTarget{
		NodeID: "n1", Slug: "local", IP: "127.0.0.1", Domain: "localhost",
		Capabilities: []store.NodeCapability{{Protocol: "hy2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range checks {
		if c.Outcome != "ok" {
			t.Fatalf("expected ok %s check, got %+v", c.Layer, c)
		}
	}
	if len(checks) != 2 {
		t.Fatalf("expected tcp+tls checks, got %+v", checks)
	}
	verdict, blockType, _, _ := ClassifyNodeDiagnostic(true, checks)
	if verdict != "available" || blockType != "none" {
		t.Fatalf("real probe classification = %s/%s, want available/none", verdict, blockType)
	}
}

func TestNetworkProberDetectsDPIResetAfterTLSConnect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			// TCP-соединение принимается, но TLS/протокол сразу сбрасывается — DPI.
			_ = conn.Close()
		}
	}()
	port := listenerPort(t, ln.Addr())
	prober := &NetworkDiagnosticProber{Cfg: config.DiagnosticsConfig{
		TimeoutMS: 500, TCPPorts: []int{port},
		TLSProbes: []config.TLSProbeConfig{{Protocol: "hy2", Port: port}},
	}}
	checks, err := prober.Probe(context.Background(), DiagnosticTarget{
		NodeID: "n1", Slug: "local", IP: "127.0.0.1", Domain: "localhost",
		Capabilities: []store.NodeCapability{{Protocol: "hy2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var tcpOK, tlsFailed bool
	for _, c := range checks {
		if c.Layer == "tcp" && c.Outcome == "ok" {
			tcpOK = true
		}
		if c.Layer == "tls" && c.Outcome != "ok" {
			tlsFailed = true
		}
	}
	if !tcpOK || !tlsFailed {
		t.Fatalf("expected tcp ok + tls failure, got %+v", checks)
	}
	verdict, blockType, _, _ := ClassifyNodeDiagnostic(true, checks)
	if verdict != "degraded" || blockType != "dpi" {
		t.Fatalf("classification = %s/%s, want degraded/dpi", verdict, blockType)
	}
}

func TestNetworkProberExternalSensorContract(t *testing.T) {
	var authHeader string
	var gotReq externalProbeRequest
	sensor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotReq)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"checks":[{"vantage":"spoofed","vantage_kind":"control","layer":"tcp","target":"192.0.2.10:28443","outcome":"ok","latency_ms":11,"checked_at":"2026-01-01T00:00:00Z"},{"layer":"sensor","outcome":"ok"}]}`))
	}))
	defer sensor.Close()
	tokenFile := filepath.Join(t.TempDir(), "sensor.token")
	if err := os.WriteFile(tokenFile, []byte("EXAMPLE_SENSOR_TOKEN\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prober := &NetworkDiagnosticProber{Cfg: config.DiagnosticsConfig{
		TimeoutMS: 120,
		TCPPorts:  []int{1},
		ExternalProbes: []config.ExternalProbeConfig{{
			ID: "ru-sensor", VantageKind: "ru", URL: sensor.URL, TokenFile: tokenFile, TimeoutMS: 500,
		}},
	}}
	checks, err := prober.Probe(context.Background(), DiagnosticTarget{
		NodeID: "node-1", Slug: "alpha", IP: "127.0.0.1", Domain: "alpha.example.invalid",
		Capabilities: []store.NodeCapability{{Protocol: "hy2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotReq.IP != "127.0.0.1" || gotReq.Slug != "alpha" || len(gotReq.Protocols) != 1 {
		t.Fatalf("sensor request = %+v", gotReq)
	}
	if authHeader != "Bearer EXAMPLE_SENSOR_TOKEN" {
		t.Fatalf("sensor auth header = %q", authHeader)
	}
	foundSensor := false
	for _, c := range checks {
		if c.Vantage == "ru-sensor" {
			foundSensor = true
			if c.VantageKind != "ru" {
				t.Fatalf("sensor vantage kind = %q, want ru", c.VantageKind)
			}
			if c.Layer == "tcp" && c.Outcome != "ok" {
				t.Fatalf("sensor tcp check = %+v", c)
			}
		}
	}
	if !foundSensor {
		t.Fatalf("missing external sensor checks: %+v", checks)
	}
}

func openLocalTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	return listenerPort(t, ln.Addr())
}

func closedLocalTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listenerPort(t, ln.Addr())
	_ = ln.Close()
	return port
}

func outcomeSensor(t *testing.T, outcome string, requests *[]externalProbeRequest) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req externalProbeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		*requests = append(*requests, req)
		checks := make([]map[string]any, 0, len(req.Ports))
		for _, port := range req.Ports {
			checks = append(checks, map[string]any{
				"layer": "tcp", "target": fmt.Sprintf("%s:%d", req.IP, port),
				"outcome": outcome, "latency_ms": 1,
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"checks": checks})
	}))
}

func setDiagnosticNodeIP(t *testing.T, e *testEnv, slug, ip string) {
	t.Helper()
	node := e.mustNodeBySlug(slug)
	node.IP = ip
	node.UpdatedAt = e.now
	if err := e.st.UpdateNode(context.Background(), node, node.Revision); err != nil {
		t.Fatal(err)
	}
}

func hasTCPPortCheck(checks []ProbeCheck, port int) bool {
	for _, c := range checks {
		if c.Layer != "tcp" {
			continue
		}
		if p, ok := portFromTarget(c.Target); ok && p == port {
			return true
		}
	}
	return false
}

func TestDiagnosticsIdleMieruSkipsControlAndExternalPort(t *testing.T) {
	e := newEnv(t)
	skippedPort := closedLocalTCPPort(t)
	openPort := openLocalTCPPort(t)
	var sensorReqs []externalProbeRequest
	sensor := outcomeSensor(t, "ok", &sensorReqs)
	defer sensor.Close()

	e.fake.MitaStatus = &fakegate.MitaStatus{
		Installed: true, SystemdActive: true, DaemonRunning: true,
		ProxyRunning: false, Port: skippedPort, UsersCount: 0,
	}
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("mieru", 500))
	setDiagnosticNodeIP(t, e, "bree", "127.0.0.1")
	e.cfg.Diagnostics.TimeoutMS = 300
	e.cfg.Diagnostics.TCPPorts = []int{skippedPort, openPort}
	e.cfg.Diagnostics.ExternalProbes = []config.ExternalProbeConfig{{
		ID: "global", VantageKind: "global", URL: sensor.URL, TimeoutMS: 500,
	}}
	e.app.DiagnosticProber = NewDefaultDiagnosticProber(e.cfg.Diagnostics)

	if _, err := e.app.RunDiagnosticsOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	node := e.mustNodeBySlug("bree")
	diag, err := e.st.GetNodeDiagnostic(context.Background(), node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diag.Verdict != "available" || diag.BlockType != "none" {
		t.Fatalf("idle Mieru diagnosis = %s/%s (%s), want available/none", diag.Verdict, diag.BlockType, diag.Summary)
	}
	checks := decodeProbeChecks(diag.ResultsJSON)
	if hasTCPPortCheck(checks, skippedPort) {
		t.Fatalf("skipped Mieru port %d must not appear in checks: %+v", skippedPort, checks)
	}
	if !hasTCPPortCheck(checks, openPort) {
		t.Fatalf("other configured port %d must still be probed: %+v", openPort, checks)
	}
	if len(sensorReqs) != 1 {
		t.Fatalf("external sensor requests = %d, want 1", len(sensorReqs))
	}
	if len(sensorReqs[0].Ports) != 1 || sensorReqs[0].Ports[0] != openPort {
		t.Fatalf("external sensor ports = %v, want [%d]", sensorReqs[0].Ports, openPort)
	}
}

func TestDiagnosticsIdleMieruDefaultPortSkipsExternalSensorCall(t *testing.T) {
	e := newEnv(t)
	var sensorReqs []externalProbeRequest
	sensor := outcomeSensor(t, "ok", &sensorReqs)
	defer sensor.Close()

	e.fake.MitaStatus = &fakegate.MitaStatus{
		Installed: true, SystemdActive: true, DaemonRunning: true,
		ProxyRunning: false, UsersCount: 0,
	}
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("mieru", 500))
	setDiagnosticNodeIP(t, e, "bree", "127.0.0.1")
	e.cfg.Diagnostics.TimeoutMS = 300
	e.cfg.Diagnostics.TCPPorts = []int{28443}
	e.cfg.Diagnostics.ExternalProbes = []config.ExternalProbeConfig{{
		ID: "global", VantageKind: "global", URL: sensor.URL, TimeoutMS: 500,
	}}
	e.app.DiagnosticProber = NewDefaultDiagnosticProber(e.cfg.Diagnostics)

	if _, err := e.app.RunDiagnosticsOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	node := e.mustNodeBySlug("bree")
	diag, err := e.st.GetNodeDiagnostic(context.Background(), node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diag.Verdict != "available" || diag.BlockType != "none" {
		t.Fatalf("default-port idle Mieru diagnosis = %s/%s, want available/none", diag.Verdict, diag.BlockType)
	}
	checks := decodeProbeChecks(diag.ResultsJSON)
	if hasTCPPortCheck(checks, 28443) {
		t.Fatalf("default Mieru port 28443 must not be probed: %+v", checks)
	}
	if len(sensorReqs) != 0 {
		t.Fatalf("external sensor must not be called when no TCP ports remain: %+v", sensorReqs)
	}
}

func TestDiagnosticsMieruWithUsersAndStoppedProxyStillFails(t *testing.T) {
	e := newEnv(t)
	port := closedLocalTCPPort(t)
	var sensorReqs []externalProbeRequest
	sensor := outcomeSensor(t, "refused", &sensorReqs)
	defer sensor.Close()

	e.fake.MitaStatus = &fakegate.MitaStatus{
		Installed: true, SystemdActive: true, DaemonRunning: true,
		ProxyRunning: false, Port: port, UsersCount: 2,
	}
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("mieru", 500))
	setDiagnosticNodeIP(t, e, "bree", "127.0.0.1")
	e.cfg.Diagnostics.TimeoutMS = 300
	e.cfg.Diagnostics.TCPPorts = []int{port}
	e.cfg.Diagnostics.ExternalProbes = []config.ExternalProbeConfig{{
		ID: "global", VantageKind: "global", URL: sensor.URL, TimeoutMS: 500,
	}}
	e.app.DiagnosticProber = NewDefaultDiagnosticProber(e.cfg.Diagnostics)

	if _, err := e.app.RunDiagnosticsOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	node := e.mustNodeBySlug("bree")
	diag, err := e.st.GetNodeDiagnostic(context.Background(), node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diag.Verdict != "degraded" || diag.BlockType != "service" {
		t.Fatalf("active Mieru with refused port = %s/%s (%s), want degraded/service", diag.Verdict, diag.BlockType, diag.Summary)
	}
	checks := decodeProbeChecks(diag.ResultsJSON)
	if !hasTCPPortCheck(checks, port) {
		t.Fatalf("active Mieru port %d must be probed: %+v", port, checks)
	}
	if len(sensorReqs) != 1 || len(sensorReqs[0].Ports) != 1 || sensorReqs[0].Ports[0] != port {
		t.Fatalf("external sensor ports = %+v, want [%d]", sensorReqs, port)
	}
}

func TestDiagnosticsMieruProxyRunningProbesPort(t *testing.T) {
	e := newEnv(t)
	port := openLocalTCPPort(t)
	var sensorReqs []externalProbeRequest
	sensor := outcomeSensor(t, "ok", &sensorReqs)
	defer sensor.Close()

	e.fake.MitaStatus = &fakegate.MitaStatus{
		Installed: true, SystemdActive: true, DaemonRunning: true,
		ProxyRunning: true, Port: port, UsersCount: 0,
	}
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("mieru", 500))
	setDiagnosticNodeIP(t, e, "bree", "127.0.0.1")
	e.cfg.Diagnostics.TimeoutMS = 300
	e.cfg.Diagnostics.TCPPorts = []int{port}
	e.cfg.Diagnostics.ExternalProbes = []config.ExternalProbeConfig{{
		ID: "global", VantageKind: "global", URL: sensor.URL, TimeoutMS: 500,
	}}
	e.app.DiagnosticProber = NewDefaultDiagnosticProber(e.cfg.Diagnostics)

	if _, err := e.app.RunDiagnosticsOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	node := e.mustNodeBySlug("bree")
	diag, err := e.st.GetNodeDiagnostic(context.Background(), node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diag.Verdict != "available" || diag.BlockType != "none" {
		t.Fatalf("running Mieru diagnosis = %s/%s, want available/none", diag.Verdict, diag.BlockType)
	}
	checks := decodeProbeChecks(diag.ResultsJSON)
	if !hasTCPPortCheck(checks, port) {
		t.Fatalf("running Mieru port %d must be probed: %+v", port, checks)
	}
	if len(sensorReqs) != 1 || len(sensorReqs[0].Ports) != 1 || sensorReqs[0].Ports[0] != port {
		t.Fatalf("external sensor ports = %+v, want [%d]", sensorReqs, port)
	}
}

func TestDiagnosticsMitaStatusErrorStillProbes(t *testing.T) {
	e := newEnv(t)
	port := closedLocalTCPPort(t)
	var sensorReqs []externalProbeRequest
	sensor := outcomeSensor(t, "refused", &sensorReqs)
	defer sensor.Close()

	e.fake.MitaStatus = &fakegate.MitaStatus{
		Installed: true, SystemdActive: true, DaemonRunning: true,
		ProxyRunning: false, Port: port, UsersCount: 0,
	}
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("mieru", 500))
	setDiagnosticNodeIP(t, e, "bree", "127.0.0.1")
	e.cfg.Diagnostics.TimeoutMS = 300
	e.cfg.Diagnostics.TCPPorts = []int{port}
	e.cfg.Diagnostics.ExternalProbes = []config.ExternalProbeConfig{{
		ID: "global", VantageKind: "global", URL: sensor.URL, TimeoutMS: 500,
	}}
	e.app.DiagnosticProber = NewDefaultDiagnosticProber(e.cfg.Diagnostics)
	e.fake.FailAll = true

	if _, err := e.app.RunDiagnosticsOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	node := e.mustNodeBySlug("bree")
	diag, err := e.st.GetNodeDiagnostic(context.Background(), node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diag.Verdict != "degraded" || diag.BlockType != "service" {
		t.Fatalf("status-error diagnosis = %s/%s (%s), want degraded/service", diag.Verdict, diag.BlockType, diag.Summary)
	}
	checks := decodeProbeChecks(diag.ResultsJSON)
	if !hasTCPPortCheck(checks, port) {
		t.Fatalf("status error must preserve probing of %d: %+v", port, checks)
	}
	if len(sensorReqs) != 1 || len(sensorReqs[0].Ports) != 1 || sensorReqs[0].Ports[0] != port {
		t.Fatalf("external sensor ports after status error = %+v, want [%d]", sensorReqs, port)
	}
}

func TestDiagnosticsIdleMieruKeepsOtherPortFailureClassification(t *testing.T) {
	e := newEnv(t)
	skippedPort := closedLocalTCPPort(t)
	failedPort := closedLocalTCPPort(t)
	var sensorReqs []externalProbeRequest
	sensor := outcomeSensor(t, "refused", &sensorReqs)
	defer sensor.Close()

	e.fake.MitaStatus = &fakegate.MitaStatus{
		Installed: true, SystemdActive: true, DaemonRunning: true,
		ProxyRunning: false, Port: skippedPort, UsersCount: 0,
	}
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("mieru", 500))
	setDiagnosticNodeIP(t, e, "bree", "127.0.0.1")
	e.cfg.Diagnostics.TimeoutMS = 300
	e.cfg.Diagnostics.TCPPorts = []int{skippedPort, failedPort}
	e.cfg.Diagnostics.ExternalProbes = []config.ExternalProbeConfig{{
		ID: "global", VantageKind: "global", URL: sensor.URL, TimeoutMS: 500,
	}}
	e.app.DiagnosticProber = NewDefaultDiagnosticProber(e.cfg.Diagnostics)

	if _, err := e.app.RunDiagnosticsOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	node := e.mustNodeBySlug("bree")
	diag, err := e.st.GetNodeDiagnostic(context.Background(), node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diag.Verdict != "degraded" || diag.BlockType != "service" {
		t.Fatalf("other port failure with idle Mieru = %s/%s (%s), want degraded/service", diag.Verdict, diag.BlockType, diag.Summary)
	}
	checks := decodeProbeChecks(diag.ResultsJSON)
	if hasTCPPortCheck(checks, skippedPort) {
		t.Fatalf("idle Mieru port %d must remain skipped: %+v", skippedPort, checks)
	}
	if !hasTCPPortCheck(checks, failedPort) {
		t.Fatalf("other port %d failure must still be reported: %+v", failedPort, checks)
	}
	if len(sensorReqs) != 1 || len(sensorReqs[0].Ports) != 1 || sensorReqs[0].Ports[0] != failedPort {
		t.Fatalf("external sensor ports = %+v, want [%d]", sensorReqs, failedPort)
	}
}
