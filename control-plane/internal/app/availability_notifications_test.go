package app

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/store"
)

func (e *testEnv) seedNotificationProfile(userID, nodeID, protocol, route, status string) *store.Profile {
	e.t.Helper()
	p := &store.Profile{
		ID: newID(), UserID: userID, TechnicalName: "t" + strings.ReplaceAll(newID(), "-", "")[:12],
		Protocol: protocol, Route: route, NodeID: nodeID, CredentialID: newID(), Status: status,
		Revision: 1, CreatedAt: e.now, UpdatedAt: e.now,
	}
	if err := e.st.CreateProfileBundle(context.Background(), p, nil, nil); err != nil {
		e.t.Fatalf("seed notification profile: %v", err)
	}
	return p
}

func claimUserAvailabilityNotification(t *testing.T, e *testEnv) (map[string]any, string, string) {
	t.Helper()
	rec := e.request("POST", "/v1/bot/availability/notifications/claim", nil, "", adminServiceHeaders(e))
	if rec.Code != http.StatusOK {
		t.Fatalf("claim user availability notification: %d %s", rec.Code, rec.Body.String())
	}
	item, _ := decodeBody(t, rec)["item"].(map[string]any)
	if item == nil {
		return nil, "", ""
	}
	id, _ := item["id"].(string)
	tg, _ := item["telegram_user_id"].(string)
	return item, id, tg
}

func ackUserAvailabilityNotification(t *testing.T, e *testEnv, id string) {
	t.Helper()
	rec := e.request("POST", "/v1/bot/availability/notifications/"+id+"/sent", nil, "", adminServiceHeaders(e))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("ack user availability notification: %d %s", rec.Code, rec.Body.String())
	}
}

func triggerNodeOutage(t *testing.T, e *testEnv, node *store.Node, fail bool) {
	t.Helper()
	prober, ok := e.app.DiagnosticProber.(*fakeDiagnosticProber)
	if !ok {
		prober = &fakeDiagnosticProber{}
		e.app.DiagnosticProber = prober
	}
	ctx := context.Background()
	if fail {
		if err := e.st.UpdateNodeHealth(ctx, node.ID, "unhealthy", false, e.now, "timeout"); err != nil {
			t.Fatal(err)
		}
		prober.checks = []ProbeCheck{probe("ru", "tcp", "timeout"), probe("global", "tcp", "timeout"), probe("control", "tcp", "timeout")}
	} else {
		if err := e.st.UpdateNodeHealth(ctx, node.ID, "healthy", true, e.now, ""); err != nil {
			t.Fatal(err)
		}
		prober.checks = []ProbeCheck{probe("control", "tcp", "ok"), probe("global", "tcp", "ok")}
	}
	if _, err := e.app.RunDiagnosticsOnce(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestUserAvailabilityNotificationsAndFeedback(t *testing.T) {
	e := newEnv(t)
	e.cfg.TelegramBot.AllowedUserIDs = []int64{132058094}
	e.cfg.Diagnostics.NotifyCooldownMinutes = 60
	alpha := e.addNode("alpha", "Alpha", "DE", false, "healthy", capDirect("awg", 100))

	affected := e.seedUser("avail_affected", "EXAMPLE_Pass_123", "user", "active", "555000111")
	unaffected := e.seedUser("avail_unaffected", "EXAMPLE_Pass_123", "user", "active", "555000222")
	unlinked := e.seedUser("avail_unlinked", "EXAMPLE_Pass_123", "user", "active", "")
	suspended := e.seedUser("avail_suspended", "EXAMPLE_Pass_123", "user", "suspended", "555000333")
	optedOut := e.seedUser("avail_optout", "EXAMPLE_Pass_123", "user", "active", "555000444")
	if err := e.st.SetAvailabilityNotificationsEnabled(context.Background(), optedOut.ID, false, e.now); err != nil {
		t.Fatal(err)
	}
	_ = unlinked
	_ = suspended
	e.seedNotificationProfile(affected.ID, alpha.ID, "awg", "direct", "active")
	// Revoked-профиль не делает пользователя затронутым.
	e.seedNotificationProfile(unaffected.ID, alpha.ID, "awg", "direct", "revoked")

	triggerNodeOutage(t, e, alpha, true)

	items := make(map[string]map[string]any)
	for {
		item, id, _ := claimUserAvailabilityNotification(t, e)
		if item == nil {
			break
		}
		tg := item["telegram_user_id"].(string)
		items[tg] = item
		ackUserAvailabilityNotification(t, e, id)
	}
	if len(items) != 2 {
		t.Fatalf("outage notifications = %d (%v), want affected+unaffected linked active only", len(items), items)
	}
	if _, ok := items["555000333"]; ok {
		t.Fatal("suspended user received notification")
	}
	if _, ok := items["555000444"]; ok {
		t.Fatal("opted-out user received notification")
	}
	affectedItem := items["555000111"]
	unaffectedItem := items["555000222"]
	if affectedItem == nil || unaffectedItem == nil {
		t.Fatalf("missing notifications: %#v", items)
	}
	if affectedItem["kind"] != "node_unavailable" || affectedItem["affected_profiles"].(float64) != 1 {
		t.Fatalf("affected notification = %#v", affectedItem)
	}
	if unaffectedItem["affected_profiles"].(float64) != 0 {
		t.Fatalf("unaffected notification = %#v", unaffectedItem)
	}
	payload, _ := affectedItem["payload"].(map[string]any)
	if payload["display_name"] != "Alpha" || payload["country"] != "DE" {
		t.Fatalf("payload = %#v", payload)
	}
	if payload["reason"] != "Похоже на сетевую блокировку" {
		t.Fatalf("safe reason = %#v", payload["reason"])
	}
	for _, forbidden := range []string{"block_type", "summary", "slug", "node_id"} {
		if _, exists := payload[forbidden]; exists {
			t.Fatalf("user payload leaks %s: %#v", forbidden, payload)
		}
	}
	eventID, _ := affectedItem["event_id"].(string)
	if eventID == "" {
		t.Fatal("missing event_id")
	}

	// Голос незатронутого пользователя запрещён.
	headersUnaffected := map[string]string{
		botAPIKeyHeader:      deriveBotAPIKey(e.cfg.TelegramBotToken),
		telegramUserIDHeader: "555000222",
	}
	rec := e.request("POST", "/v1/bot/availability/feedback", map[string]any{
		"event_id": eventID, "kind": "node_unavailable", "vote": "works",
	}, "", headersUnaffected)
	if rec.Code != http.StatusForbidden || errCode(decodeBody(t, rec)) != "FEEDBACK_NOT_ALLOWED" {
		t.Fatalf("unaffected feedback: %d %s", rec.Code, rec.Body.String())
	}

	// Голос затронутого пользователя учитывается один раз и идемпотентен.
	headersAffected := map[string]string{
		botAPIKeyHeader:      deriveBotAPIKey(e.cfg.TelegramBotToken),
		telegramUserIDHeader: "555000111",
	}
	for i := 0; i < 2; i++ {
		rec = e.request("POST", "/v1/bot/availability/feedback", map[string]any{
			"event_id": eventID, "kind": "node_unavailable", "vote": "works",
		}, "", headersAffected)
		if rec.Code != http.StatusOK {
			t.Fatalf("affected feedback %d: %d %s", i, rec.Code, rec.Body.String())
		}
		body := decodeBody(t, rec)
		if body["recorded"] != true || body["works"].(float64) != 1 || body["not_works"].(float64) != 0 {
			t.Fatalf("feedback response %d: %#v", i, body)
		}
	}

	// Восстановление: статистика прошлого падения видна всем получателям.
	e.advance(10 * time.Minute)
	triggerNodeOutage(t, e, alpha, false)
	recoveryItems := make(map[string]map[string]any)
	for {
		item, id, _ := claimUserAvailabilityNotification(t, e)
		if item == nil {
			break
		}
		tg := item["telegram_user_id"].(string)
		recoveryItems[tg] = item
		ackUserAvailabilityNotification(t, e, id)
	}
	if len(recoveryItems) != 2 {
		t.Fatalf("recovery notifications = %d, want 2", len(recoveryItems))
	}
	recoveryAffected := recoveryItems["555000111"]
	recoveryUnaffected := recoveryItems["555000222"]
	if recoveryAffected == nil || recoveryAffected["kind"] != "node_recovered" || recoveryAffected["affected_profiles"].(float64) != 1 {
		t.Fatalf("recovery affected = %#v", recoveryAffected)
	}
	if recoveryUnaffected == nil || recoveryUnaffected["affected_profiles"].(float64) != 0 {
		t.Fatalf("recovery unaffected = %#v", recoveryUnaffected)
	}
	recoveryPayload, _ := recoveryAffected["payload"].(map[string]any)
	if recoveryPayload["stats_works"].(float64) != 1 || recoveryPayload["stats_not_works"].(float64) != 0 {
		t.Fatalf("recovery stats = %#v", recoveryPayload)
	}
	if recoveryPayload["reason"] != nil {
		t.Fatalf("recovery should not include outage reason: %#v", recoveryPayload)
	}

	// Статистика доступна в админской диагностике.
	admin := e.adminSession("diag_feedback_admin", "EXAMPLE_ONLY_AdminPassword_123")
	rec = e.request("GET", "/v1/admin/nodes/"+alpha.ID+"/diagnostics", nil, admin.Access, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin diagnostics: %d %s", rec.Code, rec.Body.String())
	}
	fb, _ := decodeBody(t, rec)["feedback"].(map[string]any)
	if fb["works"].(float64) != 1 || fb["not_works"].(float64) != 0 {
		t.Fatalf("admin diagnostics feedback = %#v", fb)
	}
}

func TestAvailabilityNotificationsPreferencesAndVisibility(t *testing.T) {
	e := newEnv(t)
	adminOnlyNode := e.addNode("mithlond", "Mithlond", "DE", true, "healthy", capDirect("awg", 100))
	user := e.seedUser("pref_user", "EXAMPLE_Pass_123", "user", "active", "666000111")
	admin := e.seedUser("pref_admin", "EXAMPLE_Pass_123", "admin", "active", "666000222")
	e.seedNotificationProfile(user.ID, adminOnlyNode.ID, "awg", "direct", "active")

	// Настройка по умолчанию включена; PATCH меняет её и пишет аудит.
	s := e.login("pref_user", "EXAMPLE_Pass_123")
	rec := e.request("GET", "/v1/me/availability-notifications", nil, s.Access, nil)
	if rec.Code != http.StatusOK || decodeBody(t, rec)["enabled"] != true {
		t.Fatalf("get prefs: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("PATCH", "/v1/me/availability-notifications", map[string]any{"enabled": false}, s.Access, nil)
	if rec.Code != http.StatusOK || decodeBody(t, rec)["enabled"] != false {
		t.Fatalf("patch prefs: %d %s", rec.Code, rec.Body.String())
	}
	if !hasString(e.auditActions(), "availability_notifications.updated") {
		t.Fatal("preference update not audited")
	}
	rec = e.request("PATCH", "/v1/me/availability-notifications", map[string]any{"enabled": true}, s.Access, nil)
	if rec.Code != http.StatusOK || decodeBody(t, rec)["enabled"] != true {
		t.Fatalf("patch prefs restore: %d %s", rec.Code, rec.Body.String())
	}

	triggerNodeOutage(t, e, adminOnlyNode, true)
	items := make(map[string]map[string]any)
	for {
		item, id, _ := claimUserAvailabilityNotification(t, e)
		if item == nil {
			break
		}
		tg := item["telegram_user_id"].(string)
		items[tg] = item
		ackUserAvailabilityNotification(t, e, id)
	}
	if _, ok := items["666000111"]; ok {
		t.Fatal("regular user received notification about admin-only node")
	}
	if items["666000222"] == nil {
		t.Fatalf("admin did not receive admin-only node notification: %#v", items)
	}
	_ = admin
}

func TestAvailabilityAffectedCountsIncludeCascadeExit(t *testing.T) {
	e := newEnv(t)
	entry := e.addNode("entry", "Entry", "DE", false, "healthy", capEntry("awg", 100))
	exit := e.addNode("exit", "Exit", "NL", false, "healthy", capExit("awg"))
	user := e.seedUser("cascade_user", "EXAMPLE_Pass_123", "user", "active", "777000111")
	e.seedNotificationProfile(user.ID, entry.ID, "awg", "cascade", "active")
	exitID := exit.ID
	if err := e.st.UpsertCascadeState(context.Background(), &store.CascadeState{
		Protocol: "awg", GateState: "known", ActiveExitNodeID: &exitID,
		ExitsJSON: "[]", ActiveSource: "gate_failover", SplitEnabled: true, UpdatedAt: e.now,
	}); err != nil {
		t.Fatal(err)
	}
	recipients := []store.AvailabilityRecipient{{UserID: user.ID, Login: user.Login, Role: "user", BillingRole: "standard", TelegramUserID: "777000111"}}
	counts := e.app.availabilityAffectedCounts(context.Background(), *exit, recipients)
	if counts[user.ID] != 1 {
		t.Fatalf("cascade exit affected counts = %#v, want user affected", counts)
	}
	counts = e.app.availabilityAffectedCounts(context.Background(), *entry, recipients)
	if counts[user.ID] != 1 {
		t.Fatalf("cascade entry affected counts = %#v, want user affected", counts)
	}
}
