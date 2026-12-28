package app

import "testing"

func TestAdminNotificationsAndCounters(t *testing.T) {
	e := newEnv(t)
	e.addNode("bree", "Bree", "NL", false, "unhealthy", capDirect("awg", 100))
	admin := e.adminSession("admin", "EXAMPLE_ONLY_AdminPassword_123")
	e.register("waiting_user", "EXAMPLE_ONLY_Password_123")

	rec := e.request("GET", "/v1/admin/notifications", nil, admin.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("admin notifications: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(t, rec)
	counters := m["counters"].(map[string]any)
	if counters["pending_registrations"].(float64) != 1 {
		t.Fatalf("pending_registrations = %v", counters["pending_registrations"])
	}
	if counters["problem_nodes"].(float64) != 1 {
		t.Fatalf("problem_nodes = %v", counters["problem_nodes"])
	}
	items := m["items"].([]any)
	foundRegs, foundNodes := false, false
	for _, raw := range items {
		item := raw.(map[string]any)
		switch item["id"] {
		case "admin_registrations_pending":
			foundRegs = true
		case "admin_nodes_problem":
			foundNodes = true
		}
	}
	if !foundRegs || !foundNodes {
		t.Fatalf("expected registration and node notifications: %+v", items)
	}
	if m["total"].(float64) != float64(len(items)) {
		t.Fatalf("total mismatch: %+v", m)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected no-store, got %q", rec.Header().Get("Cache-Control"))
	}

	user := e.userSession("plainuser", "EXAMPLE_ONLY_Password_123")
	rec = e.request("GET", "/v1/admin/notifications", nil, user.Access, nil)
	if rec.Code != 403 {
		t.Fatalf("user admin notifications: %d %s", rec.Code, rec.Body.String())
	}
}

func TestMyNotificationsEndpoint(t *testing.T) {
	e := newEnv(t)
	user := e.userSession("notifyuser", "EXAMPLE_ONLY_Password_123")

	rec := e.request("GET", "/v1/me/notifications", nil, user.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("my notifications: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(t, rec)
	if _, ok := m["items"].([]any); !ok {
		t.Fatalf("items must be array: %+v", m)
	}
	if m["total"].(float64) != float64(len(m["items"].([]any))) {
		t.Fatalf("total mismatch: %+v", m)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected no-store, got %q", rec.Header().Get("Cache-Control"))
	}
}

func TestAdminListQueryFilters(t *testing.T) {
	e := newEnv(t)
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	e.addNode("narsil", "Narsil", "US", false, "healthy", capDirect("awg", 100))
	admin := e.adminSession("admin", "EXAMPLE_ONLY_AdminPassword_123")
	e.seedUser("charlie", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	e.seedUser("alice", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	e.register("pending_bob", "EXAMPLE_ONLY_Password_123")

	rec := e.request("GET", "/v1/admin/users?q=charl", nil, admin.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("users q: %d %s", rec.Code, rec.Body.String())
	}
	users := decodeBody(t, rec)["items"].([]any)
	if len(users) != 1 || users[0].(map[string]any)["login"] != "charlie" {
		t.Fatalf("unexpected users q result: %+v", users)
	}

	rec = e.request("GET", "/v1/admin/registrations?q=bob", nil, admin.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("registrations q: %d %s", rec.Code, rec.Body.String())
	}
	regs := decodeBody(t, rec)["items"].([]any)
	if len(regs) != 1 || regs[0].(map[string]any)["login"] != "pending_bob" {
		t.Fatalf("unexpected registrations q result: %+v", regs)
	}

	rec = e.request("GET", "/v1/admin/nodes?q=nars", nil, admin.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("nodes q: %d %s", rec.Code, rec.Body.String())
	}
	nodes := decodeBody(t, rec)["items"].([]any)
	if len(nodes) != 1 || nodes[0].(map[string]any)["display_name"] != "Narsil" {
		t.Fatalf("unexpected nodes q result: %+v", nodes)
	}

	rec = e.request("GET", "/v1/admin/audit?q=auth.register", nil, admin.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("audit q: %d %s", rec.Code, rec.Body.String())
	}
	audit := decodeBody(t, rec)["items"].([]any)
	if len(audit) == 0 {
		t.Fatalf("expected audit result for auth.register")
	}
	for _, raw := range audit {
		ev := raw.(map[string]any)
		if ev["action"] != "auth.register" {
			t.Fatalf("unexpected audit q result: %+v", ev)
		}
	}
}
