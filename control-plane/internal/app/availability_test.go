package app

import (
	"context"
	"strings"
	"testing"

	"avari-control-plane/internal/store"
)

func (e *testEnv) availability(token, protocol string) map[string]any {
	e.t.Helper()
	rec := e.request("GET", "/v1/availability", nil, token, nil)
	if rec.Code != 200 {
		e.t.Fatalf("availability: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(e.t, rec)
	for _, p := range m["protocols"].([]any) {
		pm := p.(map[string]any)
		if pm["protocol"] == protocol {
			return pm
		}
	}
	e.t.Fatalf("protocol %s not found", protocol)
	return nil
}

func (e *testEnv) setNodeHealth(slug, health string) {
	e.t.Helper()
	n := e.mustNodeBySlug(slug)
	if err := e.st.UpdateNodeHealth(context.Background(), n.ID, health, health == "healthy", e.now, ""); err != nil {
		e.t.Fatal(err)
	}
}

func setupAvailabilityEnv(t *testing.T) (*testEnv, session, session) {
	t.Helper()
	e := newEnv(t)
	e.addNode("rivendell", "Rivendell", "DE", false, "healthy",
		capEntry("mieru", 500), capEntry("hy2", 500), capEntry("awg", 100))
	e.addNode("bree", "Bree", "NL", false, "healthy",
		store.NodeCapability{Protocol: "mieru", Direct: true, CascadeExit: true, SplitEnabled: true, MaxCredentials: 500, CapacityWarningPercent: 80},
		store.NodeCapability{Protocol: "hy2", Direct: true, CascadeExit: true, SplitEnabled: true, MaxCredentials: 500, CapacityWarningPercent: 80},
		store.NodeCapability{Protocol: "awg", Direct: true, CascadeExit: true, SplitEnabled: true, MaxCredentials: 100, CapacityWarningPercent: 80})
	e.addNode("isengard", "Isengard", "GB", false, "healthy",
		capExit("mieru"), capExit("hy2"), capExit("awg"))
	e.addNode("narsil", "Narsil", "US", false, "healthy",
		capDirect("mieru", 500), capDirect("hy2", 500), capDirect("awg", 100))
	e.addNode("mithlond", "Mithlond", "GB", true, "healthy",
		capDirect("mieru", 500), capDirect("hy2", 500), capDirect("awg", 100))
	for _, p := range []string{"mieru", "hy2", "awg"} {
		e.fake.SetCascade(p, "bree", []string{"bree", "isengard"}, 5, map[string]string{"bree": "healthy", "isengard": "healthy"})
	}
	if _, err := e.app.HealthCheckOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	user := e.userSession("availuser", "EXAMPLE_ONLY_Password_123")
	admin := e.adminSession("availadmin", "EXAMPLE_ONLY_AdminPassword_123")
	return e, user, admin
}

func TestPublicTopologySanitized(t *testing.T) {
	e, _, _ := setupAvailabilityEnv(t)
	rec := e.request("GET", "/v1/public/topology", nil, "", nil)
	if rec.Code != 200 {
		t.Fatalf("public topology: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(t, rec)
	if m["role"] != "user" {
		t.Fatalf("public topology role = %v", m["role"])
	}
	if rec.Header().Get("Cache-Control") == "" {
		t.Fatal("public topology must set Cache-Control")
	}
	for _, p := range m["protocols"].([]any) {
		pm := p.(map[string]any)
		for _, n := range pm["direct"].(map[string]any)["nodes"].([]any) {
			if n.(map[string]any)["display_name"] == "Mithlond" {
				t.Fatal("Mithlond leaked to public topology")
			}
		}
		cascade := pm["cascade"].(map[string]any)
		for _, n := range cascade["entry_nodes"].([]any) {
			if n.(map[string]any)["display_name"] == "Mithlond" {
				t.Fatal("Mithlond leaked to public entry_nodes")
			}
		}
		for _, n := range cascade["exit_pool"].(map[string]any)["exits"].([]any) {
			if n.(map[string]any)["display_name"] == "Mithlond" {
				t.Fatal("Mithlond leaked to public exit_pool")
			}
		}
	}
}

func TestAvailabilityScenariosAndMithlond(t *testing.T) {
	e, user, admin := setupAvailabilityEnv(t)

	// Полный снимок для user: оба Exit здоровы, Mithlond исключён
	awg := e.availability(user.Access, "awg")
	direct := awg["direct"].(map[string]any)
	cascade := awg["cascade"].(map[string]any)
	if direct["available"] != true {
		t.Fatalf("direct unavailable: %+v", direct)
	}
	directNodes := direct["nodes"].([]any)
	names := map[string]bool{}
	for _, n := range directNodes {
		nm := n.(map[string]any)
		names[nm["display_name"].(string)] = true
		if nm["display_name"] == "Mithlond" {
			t.Fatal("Mithlond leaked to role=user availability")
		}
	}
	if !names["Narsil"] || !names["Bree"] {
		t.Fatalf("direct nodes missing: %+v", names)
	}
	if cascade["available"] != true || cascade["degraded"] != false || cascade["gate_state"] != "known" {
		t.Fatalf("expected healthy cascade: %+v", cascade)
	}
	if cascade["split_enabled"] != true {
		t.Fatalf("split_enabled expected true: %+v", cascade)
	}
	pool := cascade["exit_pool"].(map[string]any)
	if pool["healthy_count"].(float64) != 2 || pool["degraded"] != false {
		t.Fatalf("unexpected exit pool: %+v", pool)
	}
	active := cascade["active_exit"].(map[string]any)
	if active["display_name"] != "Bree" || active["country"] != "NL" || active["source"] != "gate_failover" {
		t.Fatalf("unexpected active exit: %+v", active)
	}
	// admin видит Mithlond
	adminAwg := e.availability(admin.Access, "awg")
	foundMith := false
	for _, n := range adminAwg["direct"].(map[string]any)["nodes"].([]any) {
		if n.(map[string]any)["display_name"] == "Mithlond" {
			foundMith = true
		}
	}
	if !foundMith {
		t.Fatal("admin availability must include Mithlond")
	}

	// 1 здоровый Exit → degraded warning
	e.setNodeHealth("isengard", "unhealthy")
	awg = e.availability(user.Access, "awg")
	cascade = awg["cascade"].(map[string]any)
	if cascade["available"] != true || cascade["degraded"] != true {
		t.Fatalf("single exit cascade: %+v", cascade)
	}
	if cascade["reason"].(map[string]any)["code"] != "SINGLE_EXIT_NO_RESERVE" {
		t.Fatalf("single exit reason: %+v", cascade["reason"])
	}
	pool = cascade["exit_pool"].(map[string]any)
	if pool["healthy_count"].(float64) != 1 || pool["warning"].(map[string]any)["code"] != "SINGLE_EXIT_NO_RESERVE" {
		t.Fatalf("single exit pool: %+v", pool)
	}

	// 0 здоровых Exit → fail-closed (cascade unavailable), direct доступен
	e.setNodeHealth("bree", "unhealthy")
	awg = e.availability(user.Access, "awg")
	cascade = awg["cascade"].(map[string]any)
	if cascade["available"] != false || cascade["reason"].(map[string]any)["code"] != "NO_HEALTHY_EXIT" {
		t.Fatalf("zero exit cascade: %+v", cascade)
	}
	if awg["direct"].(map[string]any)["available"] != true {
		t.Fatal("direct must stay available without exits")
	}

	// нет Entry (Rivendell unhealthy) → cascade unavailable NO_CASCADE_ENTRY, direct доступен
	e.setNodeHealth("bree", "healthy")
	e.setNodeHealth("isengard", "healthy")
	e.setNodeHealth("rivendell", "unhealthy")
	awg = e.availability(user.Access, "awg")
	cascade = awg["cascade"].(map[string]any)
	if cascade["available"] != false || cascade["gate_state"] != "known" ||
		cascade["reason"].(map[string]any)["code"] != "NO_CASCADE_ENTRY" {
		t.Fatalf("no entry cascade: %+v", cascade)
	}
	if awg["direct"].(map[string]any)["available"] != true {
		t.Fatal("direct must stay available without entry")
	}
	// создание cascade при отсутствии Entry → 409 CASCADE_UNAVAILABLE
	rec := e.createProfile(user, "awg", "cascade", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "CASCADE_UNAVAILABLE" {
		t.Fatalf("cascade create without entry: %d %s", rec.Code, rec.Body.String())
	}

	// нет Exit (Entry здоров, оба Exit нет) → cascade unavailable NO_HEALTHY_EXIT
	e.setNodeHealth("rivendell", "healthy")
	e.setNodeHealth("bree", "unhealthy")
	e.setNodeHealth("isengard", "unhealthy")
	awg = e.availability(user.Access, "awg")
	cascade = awg["cascade"].(map[string]any)
	if cascade["available"] != false || cascade["reason"].(map[string]any)["code"] != "NO_HEALTHY_EXIT" {
		t.Fatalf("no exit cascade: %+v", cascade)
	}
	rec = e.createProfile(user, "awg", "cascade", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "CASCADE_UNAVAILABLE" {
		t.Fatalf("cascade create without exit: %d %s", rec.Code, rec.Body.String())
	}
	// нет обоих (Entry + Exit) → CASCADE_UNAVAILABLE
	e.setNodeHealth("rivendell", "unhealthy")
	rec = e.createProfile(user, "awg", "cascade", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "CASCADE_UNAVAILABLE" {
		t.Fatalf("cascade create without both: %d %s", rec.Code, rec.Body.String())
	}
	// direct-ключ при этом создаётся (direct-first)
	e.setNodeHealth("bree", "healthy")
	e.setNodeHealth("isengard", "healthy")
	rec = e.createProfile(user, "awg", "direct", nil)
	if rec.Code != 202 {
		t.Fatalf("direct create during cascade outage: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()
}

func TestCascadeAutonomousFailoverAndManualSwitch(t *testing.T) {
	e, user, admin := setupAvailabilityEnv(t)
	ctx := context.Background()
	// cascade-профиль (клиентский профиль не должен меняться при switch/failover)
	rec := e.createProfile(user, "awg", "cascade", nil)
	if rec.Code != 202 {
		t.Fatalf("cascade create: %d %s", rec.Code, rec.Body.String())
	}
	profileID := decodeBody(t, rec)["profile"].(map[string]any)["profile_id"].(string)
	e.processOnce()
	p := e.getProfileAs(user.Access, profileID)
	if p["status"] != "active" || p["node"].(map[string]any)["display_name"] != "Rivendell" {
		t.Fatalf("unexpected cascade profile: %+v", p)
	}
	credID := p["credential_id"].(string)
	rec = e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, user.Access, nil)
	payloadBefore := decodeBody(t, rec)["payload"].(string)

	// Автономный failover Gate: активный Exit сменился на Isengard
	e.fake.SetCascade("awg", "isengard", []string{"bree", "isengard"}, 6, map[string]string{"bree": "healthy", "isengard": "healthy"})
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	awg := e.availability(user.Access, "awg")
	active := awg["cascade"].(map[string]any)["active_exit"].(map[string]any)
	if active["display_name"] != "Isengard" {
		t.Fatalf("CP did not observe failover: %+v", active)
	}
	if !hasString(e.auditActions(), "cascade.failover_observed") {
		t.Fatalf("missing failover audit: %v", e.auditActions())
	}
	// клиентский профиль и секрет не изменились
	p2 := e.getProfileAs(user.Access, profileID)
	if p2["credential_id"] != credID || p2["node"].(map[string]any)["display_name"] != "Rivendell" {
		t.Fatalf("profile changed after failover: %+v", p2)
	}
	rec = e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, user.Access, nil)
	if decodeBody(t, rec)["payload"].(string) != payloadBefore {
		t.Fatal("client secret changed after failover")
	}
	// exit_pool отметил активный Isengard
	pool := awg["cascade"].(map[string]any)["exit_pool"].(map[string]any)
	activeFlags := map[string]bool{}
	for _, ex := range pool["exits"].([]any) {
		em := ex.(map[string]any)
		activeFlags[em["display_name"].(string)] = em["active"].(bool)
	}
	if !activeFlags["Isengard"] || activeFlags["Bree"] {
		t.Fatalf("active exit flags wrong: %+v", activeFlags)
	}

	// Ручной switch: требуется step-up + confirm + expected_revision
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	rec = e.request("GET", "/v1/admin/cascades", nil, admin.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("admin cascades: %d %s", rec.Code, rec.Body.String())
	}
	cm := decodeBody(t, rec)
	var awgView map[string]any
	for _, x := range cm["protocols"].([]any) {
		xm := x.(map[string]any)
		if xm["protocol"] == "awg" {
			awgView = xm
		}
	}
	if awgView["gate_state"] != "known" || awgView["revision"].(float64) != 6 {
		t.Fatalf("unexpected cascade view: %+v", awgView)
	}
	if awgView["failover_policy"].(map[string]any)["owner"] != "gate" {
		t.Fatalf("failover policy owner: %+v", awgView["failover_policy"])
	}
	breeNode := e.mustNodeBySlug("bree")
	isengardNode := e.mustNodeBySlug("isengard")
	mithNode := e.mustNodeBySlug("mithlond")
	switchPath := "/v1/admin/cascades/awg/switch"
	// пользователь не может switch
	rec = e.request("POST", switchPath, map[string]any{"confirm": true, "expected_revision": 6, "target_exit_node_id": breeNode.ID}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "ADMIN_ONLY" {
		t.Fatalf("user switch: %d %s", rec.Code, rec.Body.String())
	}
	// неверная revision
	rec = e.request("POST", switchPath, map[string]any{"confirm": true, "expected_revision": 1, "target_exit_node_id": breeNode.ID}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "REVISION_CONFLICT" {
		t.Fatalf("stale switch: %d %s", rec.Code, rec.Body.String())
	}
	// цель не Exit
	rec = e.request("POST", switchPath, map[string]any{"confirm": true, "expected_revision": 6, "target_exit_node_id": mithNode.ID}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "NO_ELIGIBLE_NODE" {
		t.Fatalf("switch to non-exit: %d %s", rec.Code, rec.Body.String())
	}
	// цель — нездоровый Exit (egress unhealthy в снимке Gate)
	e.fake.SetCascade("awg", "isengard", []string{"bree", "isengard"}, 6, map[string]string{"bree": "unhealthy", "isengard": "healthy"})
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	rec = e.request("POST", switchPath, map[string]any{"confirm": true, "expected_revision": 6, "target_exit_node_id": breeNode.ID}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "NO_ELIGIBLE_NODE" {
		t.Fatalf("switch to unhealthy egress: %d %s", rec.Code, rec.Body.String())
	}
	// возвращаем здоровье и переключаем на Bree
	e.fake.SetCascade("awg", "isengard", []string{"bree", "isengard"}, 6, map[string]string{"bree": "healthy", "isengard": "healthy"})
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	rec = e.request("POST", switchPath, map[string]any{"confirm": true, "expected_revision": 6, "target_exit_node_id": breeNode.ID, "reason": "manual test"}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("manual switch: %d %s", rec.Code, rec.Body.String())
	}
	sw := decodeBody(t, rec)
	if sw["protocol"] != "awg" || sw["operation_id"] == "" || sw["accepted_at"] == "" {
		t.Fatalf("unexpected switch response: %+v", sw)
	}
	if _, has := sw["status"]; has {
		t.Fatalf("CascadeSwitchResponse must not include status: %+v", sw)
	}
	e.processOnce()
	active = e.availability(user.Access, "awg")["cascade"].(map[string]any)["active_exit"].(map[string]any)
	if active["display_name"] != "Bree" || active["source"] != "manual" {
		t.Fatalf("switch not applied: %+v", active)
	}
	if !hasString(e.auditActions(), "cascade.switched") {
		t.Fatalf("missing switch audit: %v", e.auditActions())
	}
	// профиль и его секрет не изменились
	p3 := e.getProfileAs(user.Access, profileID)
	if p3["credential_id"] != credID {
		t.Fatal("profile credential changed after manual switch")
	}
	rec = e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, user.Access, nil)
	if decodeBody(t, rec)["payload"].(string) != payloadBefore {
		t.Fatal("secret changed after manual switch")
	}
	// разошедшиеся протоколы: hy2 остаётся на Bree, awg тоже Bree; переключим hy2 на Isengard
	hy2Rev := int64(0)
	for _, x := range decodeBody(t, e.request("GET", "/v1/admin/cascades", nil, admin.Access, nil))["protocols"].([]any) {
		if x.(map[string]any)["protocol"] == "hy2" {
			hy2Rev = int64(x.(map[string]any)["revision"].(float64))
		}
	}
	rec = e.request("POST", "/v1/admin/cascades/hy2/switch", map[string]any{"confirm": true, "expected_revision": hy2Rev, "target_exit_node_id": isengardNode.ID}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("hy2 switch: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()
	awgAct := e.availability(user.Access, "awg")["cascade"].(map[string]any)["active_exit"].(map[string]any)
	hy2Act := e.availability(user.Access, "hy2")["cascade"].(map[string]any)["active_exit"].(map[string]any)
	if awgAct["display_name"] != "Bree" || hy2Act["display_name"] != "Isengard" {
		t.Fatalf("per-protocol active exit mismatch: awg=%v hy2=%v", awgAct["display_name"], hy2Act["display_name"])
	}

	// Gate недоступен → gate_state=unknown, GATE_UNREACHABLE, active_exit null
	e.fake.SetFail(true, 503)
	for i := 0; i < e.cfg.Gate.HealthFailureThreshold; i++ {
		if _, err := e.app.HealthCheckOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	awg = e.availability(user.Access, "awg")
	cascade := awg["cascade"].(map[string]any)
	if cascade["gate_state"] != "unknown" || cascade["available"] != false ||
		cascade["reason"].(map[string]any)["code"] != "GATE_UNREACHABLE" || cascade["active_exit"] != nil {
		t.Fatalf("gate unreachable cascade: %+v", cascade)
	}
	if cascade["exit_pool"].(map[string]any)["observed_at"] != nil {
		t.Fatalf("observed_at must be null when gate unknown: %+v", cascade["exit_pool"])
	}
	rec = e.request("GET", "/v1/admin/cascades", nil, admin.Access, nil)
	body := rec.Body.String()
	if !strings.Contains(body, `"gate_state":"unknown"`) || !strings.Contains(body, `"active_exit":null`) {
		t.Fatalf("admin cascade unknown view: %s", body)
	}
	rec = e.request("POST", switchPath, map[string]any{"confirm": true, "expected_revision": 7, "target_exit_node_id": breeNode.ID}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 503 || errCode(decodeBody(t, rec)) != "NODE_UNAVAILABLE" {
		t.Fatalf("switch while gate unknown: %d %s", rec.Code, rec.Body.String())
	}
	// восстановление
	e.fake.SetFail(false, 0)
	// После серии сбоев breaker открыт; в тесте эмулируем истёкший cooldown.
	if nodes, err := e.st.ListNodesWithCapabilities(ctx); err == nil {
		for i := range nodes {
			e.app.Gate.ResetNode(nodes[i].Node.ID)
		}
	}
	for i := 0; i < e.cfg.Gate.HealthSuccessThreshold; i++ {
		if _, err := e.app.HealthCheckOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if e.availability(user.Access, "awg")["cascade"].(map[string]any)["gate_state"] != "known" {
		t.Fatal("cascade state not restored")
	}
}

func TestAvailabilityHistory(t *testing.T) {
	e, user, admin := setupAvailabilityEnv(t)
	ctx := context.Background()
	slot := e.now.Truncate(quarter).Unix()
	for _, s := range []int64{slot - 30*86400, slot - 7*86400, slot - 86400, slot, slot} {
		if err := e.app.recordAvailability(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	for days, count := range map[string]int{"1": 1, "7": 2, "30": 3} {
		rec := e.request("GET", "/v1/availability/history?days="+days, nil, user.Access, nil)
		if rec.Code != 200 || len(decodeBody(t, rec)["items"].([]any)) != count {
			t.Fatalf("days=%s: %s", days, rec.Body.String())
		}
	}
	if rec := e.request("GET", "/v1/availability/history?days=31", nil, user.Access, nil); rec.Code != 400 {
		t.Fatalf("invalid period: %d", rec.Code)
	}
	for token, want := range map[string]float64{user.Access: 4, admin.Access: 5} {
		rec := e.request("GET", "/v1/availability/history", nil, token, nil)
		if rec.Code != 200 {
			t.Fatal(rec.Body.String())
		}
		items := decodeBody(t, rec)["items"].([]any)
		if len(items) != 1 || items[0].(map[string]any)["healthy"] != want {
			t.Fatalf("expected %v healthy: %v", want, items)
		}
	}
}
