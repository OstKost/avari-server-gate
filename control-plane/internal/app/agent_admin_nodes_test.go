package app

import (
	"net/http"
	"strings"
	"testing"
)

func TestAgentAdminNodesOmitsIPWhileCPAdminKeepsIP(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	node := env.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	node.IP = "192.0.2.10"
	node.UpdatedAt = env.now
	if err := env.st.UpdateNode(t.Context(), node, node.Revision); err != nil {
		t.Fatalf("set node IP: %v", err)
	}
	admin := env.adminSession("root", "Password1")
	_, rawAdmin := env.createMCPToken(admin.Access, "admin-agent")

	// CP admin API keeps the configured documentation IP.
	for _, path := range []string{"/v1/admin/nodes", "/v1/admin/nodes/" + node.ID} {
		rec := env.request("GET", path, nil, admin.Access, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		body := decodeBody(t, rec)
		var item map[string]any
		if path == "/v1/admin/nodes" {
			items := body["items"].([]any)
			if len(items) != 1 {
				t.Fatalf("GET %s items = %+v", path, items)
			}
			item = items[0].(map[string]any)
		} else {
			item = body
		}
		if item["ip"] != "192.0.2.10" {
			t.Fatalf("GET %s ip = %#v, want 192.0.2.10", path, item["ip"])
		}
	}

	// MCP agent admin API must not expose the ip key or its value.
	rec := env.request("GET", "/agent/v1/admin/nodes", nil, rawAdmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /agent/v1/admin/nodes: %d %s", rec.Code, rec.Body.String())
	}
	items := decodeBody(t, rec)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("agent nodes items = %+v", items)
	}
	item := items[0].(map[string]any)
	if _, ok := item["ip"]; ok {
		t.Fatalf("agent nodes must omit ip key entirely: %+v", item)
	}
	if strings.Contains(rec.Body.String(), "192.0.2.10") {
		t.Fatalf("agent nodes leaked node IP: %s", rec.Body.String())
	}
	if item["node_id"] != node.ID || item["slug"] != "bree" {
		t.Fatalf("agent nodes lost identity fields: %+v", item)
	}
}
