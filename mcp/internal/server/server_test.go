package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"avari-mcp/internal/cpclient"
)

type fakeCP struct {
	lastMethod string
	lastPath   string
	lastBearer string
	lastIn     any
	lastQuery  string
	meErr      error
	meBody     string
	doStatus   int
	doCode     string
	doBody     string
	responses  map[string]string
}

func (f *fakeCP) GetMe(ctx context.Context, bearer string) ([]byte, error) {
	f.lastBearer = bearer
	if f.meErr != nil {
		return nil, f.meErr
	}
	if f.meBody != "" {
		return []byte(f.meBody), nil
	}
	return []byte(`{"user_id":"u1","login":"demo","role":"user"}`), nil
}

func (f *fakeCP) Do(ctx context.Context, method, path, bearer string, in any) ([]byte, error) {
	f.lastMethod, f.lastPath, f.lastBearer, f.lastIn = method, path, bearer, in
	if f.responses != nil {
		if body, ok := f.responses[path]; ok {
			return []byte(body), nil
		}
	}
	if f.doStatus == 401 {
		return nil, cpclient.ErrUnauthenticated
	}
	if f.doStatus != 0 {
		return nil, &cpclient.APIError{Status: f.doStatus, Code: f.doCode, Message: f.doBody}
	}
	if f.doBody != "" {
		return []byte(f.doBody), nil
	}
	return []byte(`{"items":[]}`), nil
}

func newTestServer(cp *fakeCP) *Server {
	return New(Options{CP: cp})
}

func post(t *testing.T, s *Server, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer avm_abcdefghijklmnopqrstuvwxyz0123456789")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("invalid json %q: %v", rec.Body.String(), err)
	}
	return m
}

func TestInitializeListAndPing(t *testing.T) {
	cp := &fakeCP{}
	s := newTestServer(cp)
	rec := post(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("initialize: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing no-store")
	}
	if cp.lastBearer != "avm_abcdefghijklmnopqrstuvwxyz0123456789" {
		t.Fatalf("bearer not forwarded")
	}
	res := decode(t, rec)["result"].(map[string]any)
	if res["protocolVersion"] != "2025-03-26" {
		t.Fatalf("protocol negotiation: %v", res)
	}
	if _, ok := res["capabilities"].(map[string]any)["tools"]; !ok {
		t.Fatalf("no tools capability")
	}

	rec = post(t, s, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
		t.Fatalf("notification: %d %q", rec.Code, rec.Body.String())
	}

	rec = post(t, s, `{"jsonrpc":"2.0","id":"p","method":"ping"}`, nil)
	if rec.Code != http.StatusOK || decode(t, rec)["result"] == nil {
		t.Fatalf("ping: %d %s", rec.Code, rec.Body.String())
	}

	rec = post(t, s, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, nil)
	body := decode(t, rec)
	toolsList := body["result"].(map[string]any)["tools"].([]any)
	if len(toolsList) != 9 {
		t.Fatalf("expected 9 user tools, got %d", len(toolsList))
	}
	names := map[string]bool{}
	for _, item := range toolsList {
		names[item.(map[string]any)["name"].(string)] = true
	}
	for _, name := range []string{"get_me", "list_profiles", "get_availability", "get_operation", "prepare_create_profile", "get_action", "prepare_rotate_profile", "prepare_revoke_profile", "prepare_export_profile"} {
		if !names[name] {
			t.Fatalf("missing tool %s", name)
		}
	}
	if names["admin_get_metrics"] {
		t.Fatalf("admin tools must be hidden from user role")
	}
	// initialize advertises resources capability.
	if _, ok := res["capabilities"].(map[string]any)["resources"]; !ok {
		t.Fatalf("no resources capability")
	}
}

func TestToolsCallForwardingAndErrors(t *testing.T) {
	cp := &fakeCP{doBody: `{"items":[{"profile_id":"p1"}]}`}
	s := newTestServer(cp)

	rec := post(t, s, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_profiles","arguments":{}}}`, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"p1"`) {
		t.Fatalf("list_profiles: %d %s", rec.Code, rec.Body.String())
	}
	if cp.lastMethod != http.MethodGet || cp.lastPath != "/agent/v1/profiles" {
		t.Fatalf("wrong upstream call: %s %s", cp.lastMethod, cp.lastPath)
	}

	// prepare forwards validated arguments and maps CP errors to tool errors.
	cp.doStatus, cp.doCode, cp.doBody = 409, "MCP_PENDING_LIMIT", "Too many pending MCP actions"
	rec = post(t, s, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"prepare_create_profile","arguments":{"protocol":"awg","route":"direct","label":"Дом","request_id":"r1"}}}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("prepare transport: %d", rec.Code)
	}
	res := decode(t, rec)["result"].(map[string]any)
	if res["isError"] != true {
		t.Fatalf("expected tool error: %v", res)
	}
	payload := res["structuredContent"].(map[string]any)["error"].(map[string]any)
	if payload["code"] != "mcp_pending_limit" {
		t.Fatalf("unexpected tool error: %v", payload)
	}
	if cp.lastMethod != http.MethodPost || cp.lastPath != "/agent/v1/actions/create-profile" {
		t.Fatalf("wrong upstream call: %s %s", cp.lastMethod, cp.lastPath)
	}
	in := cp.lastIn.(map[string]any)
	if in["label"] != "Дом" || in["request_id"] != "r1" || in["protocol"] != "awg" {
		t.Fatalf("wrong forwarded body: %v", in)
	}

	// Invalid arguments never reach CP.
	cp.lastPath = ""
	rec = post(t, s, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"prepare_create_profile","arguments":{"protocol":"vless","route":"direct","label":"X"}}}`, nil)
	if cp.lastPath != "" || !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Fatalf("invalid args should be rejected locally: %s", rec.Body.String())
	}
	rec = post(t, s, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"nope","arguments":{}}}`, nil)
	if !strings.Contains(rec.Body.String(), "unknown_tool") {
		t.Fatalf("unknown tool: %s", rec.Body.String())
	}
	// get_operation path escaping.
	cp.doStatus, cp.doBody = 0, `{"operation_id":"op1","status":"applied"}`
	rec = post(t, s, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"get_operation","arguments":{"operation_id":"op1"}}}`, nil)
	if rec.Code != http.StatusOK || cp.lastPath != "/agent/v1/operations/op1" || !strings.Contains(rec.Body.String(), "op1") {
		t.Fatalf("get_operation: %d %s path=%s", rec.Code, rec.Body.String(), cp.lastPath)
	}
	// get_action path.
	cp.doBody = `{"action_id":"a1","status":"pending"}`
	rec = post(t, s, `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"get_action","arguments":{"action_id":"a1"}}}`, nil)
	if rec.Code != http.StatusOK || cp.lastPath != "/agent/v1/actions/a1" {
		t.Fatalf("get_action: %d %s path=%s", rec.Code, rec.Body.String(), cp.lastPath)
	}
}

func TestAuthProtocolAndLimits(t *testing.T) {
	cp := &fakeCP{}
	s := newTestServer(cp)
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: %d", rec.Code)
	}

	cp.meErr = cpclient.ErrUnauthenticated
	rec = post(t, s, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "UNAUTHENTICATED") {
		t.Fatalf("rejected token: %d %s", rec.Code, rec.Body.String())
	}
	cp.meErr = nil

	// Tool call that hits 401 upstream becomes HTTP 401.
	cp.doStatus = 401
	rec = post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_me","arguments":{}}}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("upstream 401: %d %s", rec.Code, rec.Body.String())
	}
	cp.doStatus = 0

	// Origin forbidden, GET 405, bad media type 415.
	rec = post(t, s, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Origin": "https://evil.example"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("origin: %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer avm_abcdefghijklmnopqrstuvwxyz0123456789")
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" {
		t.Fatalf("GET: %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Authorization", "Bearer avm_abcdefghijklmnopqrstuvwxyz0123456789")
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("content-type: %d", rec.Code)
	}

	// Body limit -> 413.
	big := strings.Repeat("x", 4096)
	s2 := New(Options{CP: cp, MaxBody: 1024})
	rec = post(t, s2, `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"`+big+`"}}`, nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("body limit: %d", rec.Code)
	}
	// Oversized via raw reader (MaxBytesReader may already trip while reading).
	_ = io.Discard

	// Batch and malformed JSON.
	rec = post(t, s, `[]`, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "-32600") {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body.String())
	}
	rec = post(t, s, `{`, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "-32700") {
		t.Fatalf("parse: %d %s", rec.Code, rec.Body.String())
	}
	// Unknown method and unsupported protocol header.
	rec = post(t, s, `{"jsonrpc":"2.0","id":1,"method":"nope"}`, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "-32601") {
		t.Fatalf("unknown method: %d %s", rec.Code, rec.Body.String())
	}
	rec = post(t, s, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"MCP-Protocol-Version": "1999-01-01"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("protocol version: %d %s", rec.Code, rec.Body.String())
	}
	// CP unavailable -> 503 on auth check.
	cp.meErr = cpclient.ErrUnavailable
	rec = post(t, s, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("cp unavailable: %d", rec.Code)
	}
}

func TestHealthz(t *testing.T) {
	s := newTestServer(&fakeCP{})
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz: %d", rec.Code)
	}
}

func TestAdminToolsFilteredByRole(t *testing.T) {
	cp := &fakeCP{meBody: `{"user_id":"a1","login":"root","role":"admin"}`, doBody: `{"stats":{},"items":[]}`}
	s := newTestServer(cp)
	rec := post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	toolsList := decode(t, rec)["result"].(map[string]any)["tools"].([]any)
	if len(toolsList) != 13 {
		t.Fatalf("expected 13 admin tools, got %d", len(toolsList))
	}
	rec = post(t, s, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"admin_get_metrics","arguments":{}}}`, nil)
	if cp.lastPath != "/agent/v1/admin/overview" {
		t.Fatalf("admin metrics path = %q", cp.lastPath)
	}
	rec = post(t, s, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"admin_list_users","arguments":{"role":"user","status":"active","limit":10}}}`, nil)
	if cp.lastPath != "/agent/v1/admin/users?limit=10&role=user&status=active" {
		t.Fatalf("admin users path = %q", cp.lastPath)
	}
	rec = post(t, s, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"admin_list_nodes","arguments":{}}}`, nil)
	if cp.lastPath != "/agent/v1/admin/nodes" {
		t.Fatalf("admin nodes path = %q", cp.lastPath)
	}
	rec = post(t, s, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"admin_list_operations","arguments":{"status":"applied","user_id":"u1","type":"rotate_profile","limit":5}}}`, nil)
	if cp.lastPath != "/agent/v1/admin/operations?limit=5&status=applied&type=rotate_profile&user_id=u1" {
		t.Fatalf("admin ops path = %q", cp.lastPath)
	}

	// Non-admin role cannot even call admin tool (blocked before CP).
	cp2 := &fakeCP{}
	s2 := newTestServer(cp2)
	rec = post(t, s2, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"admin_get_metrics","arguments":{}}}`, nil)
	res := decode(t, rec)["result"].(map[string]any)
	if res["isError"] != true || cp2.lastPath != "" {
		t.Fatalf("user admin call must be forbidden locally: %v path=%q", res, cp2.lastPath)
	}
}

func TestNewPrepareToolsForwarding(t *testing.T) {
	cp := &fakeCP{doBody: `{"action_id":"a1","status":"pending"}`}
	s := newTestServer(cp)
	cases := []struct {
		tool string
		args string
		path string
	}{
		{"prepare_rotate_profile", `{"profile_id":"p1","reason":"lost device","request_id":"r1"}`, "/agent/v1/actions/rotate-profile"},
		{"prepare_revoke_profile", `{"profile_id":"p1"}`, "/agent/v1/actions/revoke-profile"},
		{"prepare_export_profile", `{"profile_id":"p1"}`, "/agent/v1/actions/export-profile"},
	}
	for i, tc := range cases {
		rec := post(t, s, `{"jsonrpc":"2.0","id":`+string(rune('1'+i))+`,"method":"tools/call","params":{"name":"`+tc.tool+`","arguments":`+tc.args+`}}`, nil)
		if rec.Code != http.StatusOK || cp.lastMethod != http.MethodPost || cp.lastPath != tc.path {
			t.Fatalf("%s: code=%d path=%s body=%s", tc.tool, rec.Code, cp.lastPath, rec.Body.String())
		}
	}
}

func TestResourcesListAndRead(t *testing.T) {
	cp := &fakeCP{responses: map[string]string{
		"/agent/v1/exports":      `{"items":[{"artifact_id":"art1","profile_id":"p1","filename":"rv-awg-d-ph01.conf","content_type":"text/plain","size":42,"sha256":"abc","qr_available":true,"expires_at":"2026-12-26T12:00:00Z"}]}`,
		"/agent/v1/exports/art1": `{"artifact_id":"art1","profile_id":"p1","filename":"rv-awg-d-ph01.conf","content_type":"text/plain","format":"awg_conf","size":42,"sha256":"abc","qr_available":true,"expires_at":"2026-12-26T12:00:00Z","config_base64":"Y29uZmln","qr_png_base64":"cG5n"}`,
	}}
	s := newTestServer(cp)
	rec := post(t, s, `{"jsonrpc":"2.0","id":1,"method":"resources/list","params":{}}`, nil)
	res := decode(t, rec)["result"].(map[string]any)
	resources := res["resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("resources = %v", res)
	}
	item := resources[0].(map[string]any)
	if item["uri"] != "avari://exports/art1" || item["mimeType"] != "application/octet-stream" {
		t.Fatalf("unexpected resource: %v", item)
	}
	rec = post(t, s, `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"avari://exports/art1"}}`, nil)
	read := decode(t, rec)["result"].(map[string]any)["contents"].([]any)
	if len(read) != 2 {
		t.Fatalf("contents = %v", read)
	}
	first := read[0].(map[string]any)
	if first["uri"] != "avari://exports/art1" || first["mimeType"] != "application/octet-stream" || first["blob"] != "Y29uZmln" {
		t.Fatalf("unexpected config content: %v", first)
	}
	second := read[1].(map[string]any)
	if second["uri"] != "avari://exports/art1#qr" || second["mimeType"] != "image/png" || second["blob"] != "cG5n" {
		t.Fatalf("unexpected qr content: %v", second)
	}
	if _, leaked := first["text"]; leaked {
		t.Fatalf("config must only be base64 blob, not text")
	}
	// Invalid URI -> -32602; foreign/unknown CP 404 -> -32002.
	rec = post(t, s, `{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"avari://exports/../bad"}}`, nil)
	if !strings.Contains(rec.Body.String(), "-32602") {
		t.Fatalf("invalid uri: %s", rec.Body.String())
	}
	cp.doStatus = 404
	cp.doCode = "MCP_EXPORT_NOT_FOUND"
	cp.doBody = "Resource not found"
	rec = post(t, s, `{"jsonrpc":"2.0","id":4,"method":"resources/read","params":{"uri":"avari://exports/missing"}}`, nil)
	if !strings.Contains(rec.Body.String(), "-32002") {
		t.Fatalf("missing resource: %s", rec.Body.String())
	}
}
