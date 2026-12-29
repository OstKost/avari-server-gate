package http

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"avari-server-gate/internal/domain"
	"avari-server-gate/internal/service"
)

type httpCredentialRunner struct {
	mu     sync.Mutex
	failOn string
	live   map[string]bool
}

func (r *httpCredentialRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cmd := name + " " + strings.Join(args, " ")
	if r.failOn != "" && strings.Contains(cmd, r.failOn) {
		return "", fmt.Errorf("synthetic failure")
	}
	if name == "awg" && len(args) >= 3 && args[0] == "set" && args[2] == "peer" {
		pub := args[3]
		removed := false
		for _, a := range args[4:] {
			if a == "remove" {
				removed = true
			}
		}
		if r.live == nil {
			r.live = map[string]bool{}
		}
		if removed {
			delete(r.live, pub)
		} else {
			r.live[pub] = true
		}
	}
	return "", nil
}

func setupCredentialHTTPServer(t *testing.T) (*Server, string, string, *service.CredentialService, string) {
	t.Helper()
	return setupCredentialHTTPServerWithDomain(t, "node.example.test")
}

func setupCredentialHTTPServerWithDomain(t *testing.T, domainName string) (*Server, string, string, *service.CredentialService, string) {
	t.Helper()
	adminDir := t.TempDir()
	confPath := filepath.Join(adminDir, "server_config.json")
	initialAdmin := `{
    "portBindings": [{"port": 28443, "protocol": "TCP"}],
    "users": [{"name": "admin@test", "hashedPassword": "abcd"}],
    "loggingLevel": "INFO",
    "mtu": 1400
}`
	if err := os.WriteFile(confPath, []byte(initialAdmin), 0600); err != nil {
		t.Fatal(err)
	}
	cfgMgr := domain.NewConfigManager(confPath)
	ctrl := &mockMitaCtrl{installed: true, version: "3.38.0", systemdActive: true, proxyRunning: true}
	adminSvc := service.NewAdminService(cfgMgr, ctrl, service.NewInstallerService(ctrl), &service.LogsService{}, "1.0.0", "test")

	dir := t.TempDir()
	mitaPath := filepath.Join(dir, "server_config.json")
	if err := os.WriteFile(mitaPath, []byte(`{"portBindings":[{"port":28443,"protocol":"TCP"}],"users":[{"name":"bootstrap@node","password":"boot"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	hyDir := filepath.Join(dir, "hysteria")
	if err := os.MkdirAll(hyDir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"direct.yaml", "cascade-target.yaml", "service.yaml"} {
		if err := os.WriteFile(filepath.Join(hyDir, name), []byte("listen: :8443\ntls:\n  cert: /tmp/c\n  key: /tmp/k\nauth:\n  type: password\n  password: \"legacy-pass\"\n"), 0640); err != nil {
			t.Fatal(err)
		}
	}
	awgPath := filepath.Join(dir, "awg0.conf")
	awgKey := "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc="
	if err := os.WriteFile(awgPath, []byte("[Interface]\nPrivateKey = "+awgKey+"\nAddress = 10.66.66.1/24\nListenPort = 51820\nJc = 4\n\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := service.DefaultCredentialNodeConfig()
	cfg.Domain = domainName
	cfg.MieruDirectPath = mitaPath
	cfg.HysteriaDir = hyDir
	cfg.HysteriaCertPath = filepath.Join(dir, "cert.pem")
	cfg.HysteriaKeyPath = filepath.Join(dir, "key.pem")
	cfg.AWGConfigPath = awgPath
	svc := service.NewCredentialService(
		service.NewCredentialStore(filepath.Join(dir, "credentials.json")),
		service.NewSystemCredentialAdapters(cfg, &httpCredentialRunner{}),
	)
	token := "test-secret-token-1234567890abcdef"
	srv := NewServer(ServerConfig{
		Addr:          "127.0.0.1:0",
		TokenValue:    token,
		CredentialSvc: svc,
	}, adminSvc)
	ts := httptest.NewServer(srv.loggingAndLimitMiddleware(srv.authMiddleware(srv.mux)))
	t.Cleanup(ts.Close)
	return srv, ts.URL + "/v1", token, svc, dir
}

func httpCall(t *testing.T, baseURL, method, path, token, body string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, baseURL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, data
}

func decoupleJSON(t *testing.T, data []byte, out any) {
	t.Helper()
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatalf("invalid JSON %s: %v", data, err)
	}
}

func nestedErrorCode(t *testing.T, data []byte) string {
	t.Helper()
	var env struct {
		Error struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			RequestID string `json:"request_id"`
			Details   any    `json:"details"`
		} `json:"error"`
	}
	decoupleJSON(t, data, &env)
	if env.Error.RequestID == "" {
		t.Fatalf("error response missing request_id: %s", data)
	}
	return env.Error.Code
}

func TestHTTP_ServiceHysteriaTokenAuthNoLeakAndManagedIndependence(t *testing.T) {
	_, baseURL, apiToken, svc, dir := setupCredentialHTTPServer(t)
	serviceToken := "svc-hy2-bree-bootstrap-secret"
	servicePath := filepath.Join(dir, "service-hy2.json")
	raw, _ := json.Marshal([]map[string]string{{
		"name": "hy2-service-bree", "token": serviceToken, "username": "hy2-service-bree",
	}})
	if err := os.WriteFile(servicePath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	// Missing files are not startup errors.
	if err := svc.LoadServiceHysteriaTokensFile(filepath.Join(dir, "absent.json")); err != nil {
		t.Fatalf("absent service-hy2 file = %v", err)
	}
	if err := svc.LoadServiceHysteriaTokensFile(servicePath); err != nil {
		t.Fatalf("load service-hy2: %v", err)
	}
	var logBuf bytes.Buffer
	oldLogOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(oldLogOut)

	auth := httptest.NewServer(NewHysteriaAuthServer("", svc).Handler())
	defer auth.Close()
	authPost := func(tok string) (int, string) {
		resp, err := http.Post(auth.URL+"/api/v1/hysteria/auth", "application/json", strings.NewReader(fmt.Sprintf(`{"addr":"127.0.0.1:1234","auth":%q}`, tok)))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data)
	}
	authStatus, authBody := authPost(serviceToken)
	if authStatus != 200 || !strings.Contains(authBody, `"ok":true`) || !strings.Contains(authBody, `"id":"hy2-service-bree"`) {
		t.Fatalf("service token auth = %d %s", authStatus, authBody)
	}
	if authStatus, _ := authPost("wrong-service-token"); authStatus != 401 {
		t.Fatalf("wrong service token auth = %d", authStatus)
	}
	// Managed credential still works via the same endpoint.
	credID := "0192f0a0-7b3c-7d4e-8f60-000000000031"
	opID := "0192f0a0-7b3c-7d4e-8f60-000000000131"
	status, _, body := httpCall(t, baseURL, "POST", "/credentials", apiToken, fmt.Sprintf(
		`{"credential_id":%q,"operation_id":%q,"protocol":"hy2","route":"direct"}`, credID, opID))
	if status != 201 {
		t.Fatalf("create managed = %d %s", status, body)
	}
	status, _, secretBody := httpCall(t, baseURL, "POST", "/credentials/"+credID+"/secret", apiToken, ``)
	if status != 200 {
		t.Fatalf("managed secret = %d %s", status, secretBody)
	}
	var secret service.SecretResponse
	decoupleJSON(t, secretBody, &secret)
	managedToken := secret.Payload
	if idx := strings.Index(managedToken, "hy2://"); idx == 0 {
		managedToken = managedToken[len("hy2://"):]
	}
	if idx := strings.Index(managedToken, "@"); idx > 0 {
		managedToken = managedToken[:idx]
	}
	if authStatus, authBody := authPost(managedToken); authStatus != 200 || !strings.Contains(authBody, credID) {
		t.Fatalf("managed token auth = %d %s", authStatus, authBody)
	}
	// Service token never appears in credential API responses, state or logs.
	for _, path := range []string{"/credentials", "/credentials?kind=managed", "/credentials/" + credID, "/operations/" + opID} {
		status, _, body = httpCall(t, baseURL, "GET", path, apiToken, "")
		if status != 200 {
			t.Fatalf("GET %s = %d %s", path, status, body)
		}
		if strings.Contains(string(body), serviceToken) || strings.Contains(string(body), "hy2-service-bree") {
			t.Fatalf("GET %s leaked service token metadata: %s", path, body)
		}
	}
	stateRaw, err := os.ReadFile(filepath.Join(dir, "credentials.json"))
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if strings.Contains(string(stateRaw), serviceToken) || strings.Contains(string(stateRaw), "hy2-service-bree") {
		t.Fatalf("state leaked service token: %s", stateRaw)
	}
	// Revoking the managed credential does not affect the service token.
	status, _, body = httpCall(t, baseURL, "POST", "/credentials/"+credID+"/revoke", apiToken,
		`{"operation_id":"0192f0a0-7b3c-7d4e-8f60-000000000133","expected_revision":1}`)
	if status != 200 {
		t.Fatalf("revoke managed = %d %s", status, body)
	}
	if authStatus, _ := authPost(managedToken); authStatus != 401 {
		t.Fatalf("revoked managed token auth = %d", authStatus)
	}
	if authStatus, authBody := authPost(serviceToken); authStatus != 200 || !strings.Contains(authBody, "hy2-service-bree") {
		t.Fatalf("service token after managed revoke = %d %s", authStatus, authBody)
	}
	if strings.Contains(logBuf.String(), serviceToken) || strings.Contains(logBuf.String(), managedToken) {
		t.Fatalf("token leaked into logs: %s", logBuf.String())
	}
}

func TestHTTP_CredentialSecretRefusesMissingNodeDomain(t *testing.T) {
	_, baseURL, token, _, _ := setupCredentialHTTPServerWithDomain(t, "localhost")
	credID := "0192f0a0-7b3c-7d4e-8f60-0000000000d1"
	opID := "0192f0a0-7b3c-7d4e-8f60-0000000001d1"
	create := fmt.Sprintf(`{"credential_id":%q,"operation_id":%q,"protocol":"hy2","route":"direct","spec":{"username":"u-domain"}}`, credID, opID)
	status, _, body := httpCall(t, baseURL, "POST", "/credentials", token, create)
	if status != 201 {
		t.Fatalf("create = %d %s", status, body)
	}
	status, _, body = httpCall(t, baseURL, "POST", "/credentials/"+credID+"/secret", token, ``)
	if status != 409 {
		t.Fatalf("secret without node domain = %d %s", status, body)
	}
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	decoupleJSON(t, body, &env)
	if env.Error.Code != "NODE_DOMAIN_UNAVAILABLE" || !strings.Contains(env.Error.Message, "--node-domain") {
		t.Fatalf("missing-domain error = %+v (body %s)", env.Error, body)
	}
	if strings.Contains(string(body), "hy2://") || strings.Contains(string(body), "payload") {
		t.Fatalf("broken profile was returned: %s", body)
	}
}

func TestHTTP_CredentialAPIContractLifecycleAndHeaders(t *testing.T) {
	_, baseURL, token, svc, _ := setupCredentialHTTPServer(t)

	// Unauthenticated new endpoint uses nested error + WWW-Authenticate.
	status, headers, body := httpCall(t, baseURL, "POST", "/credentials", "", `{}`)
	if status != 401 || nestedErrorCode(t, body) != "UNAUTHENTICATED" || !strings.Contains(headers.Get("WWW-Authenticate"), `Bearer realm="avari-server-gate"`) {
		t.Fatalf("unauth = %d %v %s", status, headers, body)
	}
	// Existing legacy endpoint keeps flat error shape.
	status, _, body = httpCall(t, baseURL, "GET", "/status", "", "")
	if status != 401 {
		t.Fatalf("legacy unauth status = %d", status)
	}
	var flat map[string]any
	decoupleJSON(t, body, &flat)
	if flat["code"] == nil || flat["error"] != nil {
		t.Fatalf("legacy error shape changed: %s", body)
	}

	// Capabilities merge new and existing fields.
	status, _, body = httpCall(t, baseURL, "GET", "/capabilities", token, "")
	if status != 200 {
		t.Fatalf("capabilities status = %d", status)
	}
	var caps map[string]int
	decoupleJSON(t, body, &caps)
	for _, field := range []string{"credential_api", "hysteria_http_auth", "mieru_cascade", "awg_pools", "cascade", "awg_direct_clients", "vless_clients", "vless_empty_clients"} {
		if caps[field] < 1 {
			t.Fatalf("capability %s missing: %v", field, caps)
		}
	}

	credID := "0192f0a0-7b3c-7d4e-8f60-000000000011"
	opID := "0192f0a0-7b3c-7d4e-8f60-000000000101"
	createBody := fmt.Sprintf(`{"credential_id":%q,"operation_id":%q,"protocol":"hy2","route":"direct","label":"example","spec":{"username":"u-http"}}`, credID, opID)
	status, _, body = httpCall(t, baseURL, "POST", "/credentials", token, createBody)
	if status != 201 {
		t.Fatalf("create status = %d body=%s", status, body)
	}
	var created service.CredentialMutationResponse
	decoupleJSON(t, body, &created)
	if created.Credential.CredentialID != credID || created.Credential.Revision != 1 || created.Operation.State != service.CredentialOperationApplied {
		t.Fatalf("created = %+v", created)
	}
	if bytes.Contains(body, []byte("password")) || bytes.Contains(body, []byte(`"secret"`)) {
		t.Fatalf("create response leaked secret: %s", body)
	}
	// Replay returns 200.
	status, _, _ = httpCall(t, baseURL, "POST", "/credentials", token, createBody)
	if status != 200 {
		t.Fatalf("create replay status = %d", status)
	}

	// List and observe never include secrets.
	status, _, listBody := httpCall(t, baseURL, "GET", "/credentials?kind=managed&protocol=hy2&route=direct&state=active&limit=10", token, "")
	if status != 200 {
		t.Fatalf("list status = %d body=%s", status, listBody)
	}
	var listed service.CredentialListResponse
	decoupleJSON(t, listBody, &listed)
	if len(listed.Items) != 1 || listed.Items[0].CredentialID != credID || listed.NextCursor != nil {
		t.Fatalf("list = %+v", listed)
	}
	rawList, _ := json.Marshal(listed)
	if strings.Contains(string(rawList), "password") || strings.Contains(string(rawList), "private_key") || strings.Contains(string(rawList), "preshared") {
		t.Fatalf("list leaked secret: %s", rawList)
	}
	status, _, obsBody := httpCall(t, baseURL, "GET", "/credentials/"+credID, token, "")
	if status != 200 || strings.Contains(string(obsBody), "password") || strings.Contains(string(obsBody), `"secret"`) {
		t.Fatalf("observe = %d %s", status, obsBody)
	}
	status, _, opBody := httpCall(t, baseURL, "GET", "/operations/"+opID, token, "")
	if status != 200 {
		t.Fatalf("operation status = %d %s", status, opBody)
	}
	var op service.GateOperation
	decoupleJSON(t, opBody, &op)
	if op.State != service.CredentialOperationApplied {
		t.Fatalf("operation = %+v", op)
	}

	// Secret endpoint returns no-store headers and the requested format.
	var logBuf bytes.Buffer
	oldLogOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(oldLogOut)
	status, headers, secretBody := httpCall(t, baseURL, "POST", "/credentials/"+credID+"/secret", token, ``)
	if status != 200 {
		t.Fatalf("secret status = %d %s", status, secretBody)
	}
	if headers.Get("Cache-Control") != "no-store" || headers.Get("Pragma") != "no-cache" || headers.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("secret headers = %v", headers)
	}
	var secret service.SecretResponse
	decoupleJSON(t, secretBody, &secret)
	if secret.Format != service.ProfileFormatHysteria2URI || !strings.Contains(secret.Payload, "hy2://") {
		t.Fatalf("secret = %+v", secret)
	}
	newToken := secret.Payload
	if idx := strings.Index(newToken, "hy2://"); idx == 0 {
		newToken = newToken[len("hy2://"):]
	}
	if tokenIdx := strings.Index(newToken, "@"); tokenIdx > 0 {
		newToken = newToken[:tokenIdx]
	}
	if newToken == "" {
		t.Fatal("empty hy2 token extracted")
	}
	// YAML format works; incompatible format returns 400 VALIDATION_ERROR.
	status, _, yamlBody := httpCall(t, baseURL, "POST", "/credentials/"+credID+"/secret", token, `{"format":"hysteria2_yaml"}`)
	if status != 200 || !strings.Contains(string(yamlBody), "text/yaml; charset=utf-8") {
		t.Fatalf("yaml secret = %d %s", status, yamlBody)
	}
	status, _, badFmt := httpCall(t, baseURL, "POST", "/credentials/"+credID+"/secret", token, `{"format":"awg_conf"}`)
	if status != 400 || nestedErrorCode(t, badFmt) != "VALIDATION_ERROR" {
		t.Fatalf("bad format = %d %s", status, badFmt)
	}

	// Hysteria loopback auth endpoint accepts active token, rejects wrong token.
	auth := httptest.NewServer(NewHysteriaAuthServer("", svc).Handler())
	defer auth.Close()
	authPost := func(tok string) (int, string) {
		resp, err := http.Post(auth.URL+"/api/v1/hysteria/auth", "application/json", strings.NewReader(fmt.Sprintf(`{"addr":"127.0.0.1:1234","auth":%q}`, tok)))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data)
	}
	if st, body := authPost(newToken); st != 200 || !strings.Contains(body, credID) {
		t.Fatalf("hy2 auth accept = %d %s", st, body)
	}
	if st, _ := authPost("wrong-token"); st != 401 {
		t.Fatalf("hy2 auth reject = %d", st)
	}

	// Optimistic revision conflicts and rotation.
	status, _, errBody := httpCall(t, baseURL, "POST", "/credentials/"+credID+"/rotate", token, fmt.Sprintf(`{"operation_id":%q,"expected_revision":2}`, "0192f0a0-7b3c-7d4e-8f60-000000000102"))
	if status != 409 || nestedErrorCode(t, errBody) != "REVISION_CONFLICT" {
		t.Fatalf("stale rotate = %d %s", status, errBody)
	}
	rotateBody := fmt.Sprintf(`{"operation_id":%q,"expected_revision":1}`, "0192f0a0-7b3c-7d4e-8f60-000000000103")
	status, _, body = httpCall(t, baseURL, "POST", "/credentials/"+credID+"/rotate", token, rotateBody)
	if status != 200 {
		t.Fatalf("rotate = %d %s", status, body)
	}
	var rotated service.CredentialMutationResponse
	decoupleJSON(t, body, &rotated)
	if rotated.Credential.Revision != 2 || rotated.Credential.SecretVersion != 2 {
		t.Fatalf("rotated = %+v", rotated)
	}
	if st, _ := authPost(newToken); st != 401 {
		t.Fatalf("old hy2 token still accepted after rotate: %d", st)
	}
	_, _, newSecretBody := httpCall(t, baseURL, "POST", "/credentials/"+credID+"/secret", token, ``)
	var newSecret service.SecretResponse
	decoupleJSON(t, newSecretBody, &newSecret)
	rotatedToken := newSecret.Payload
	if idx := strings.Index(rotatedToken, "hy2://"); idx == 0 {
		rotatedToken = rotatedToken[len("hy2://"):]
	}
	if idx := strings.Index(rotatedToken, "@"); idx > 0 {
		rotatedToken = rotatedToken[:idx]
	}
	if st, _ := authPost(rotatedToken); st != 200 {
		t.Fatalf("new hy2 token rejected after rotate: %d", st)
	}
	if logBuf.Len() > 0 && (strings.Contains(logBuf.String(), newToken) || strings.Contains(logBuf.String(), rotatedToken)) {
		t.Fatalf("secret leaked into logs: %s", logBuf.String())
	}

	// Revoke conflicts and success.
	status, _, errBody = httpCall(t, baseURL, "POST", "/credentials/"+credID+"/revoke", token, fmt.Sprintf(`{"operation_id":%q,"expected_revision":1}`, "0192f0a0-7b3c-7d4e-8f60-000000000104"))
	if status != 409 || nestedErrorCode(t, errBody) != "REVISION_CONFLICT" {
		t.Fatalf("stale revoke = %d %s", status, errBody)
	}
	revokeBody := fmt.Sprintf(`{"operation_id":%q,"expected_revision":2}`, "0192f0a0-7b3c-7d4e-8f60-000000000105")
	status, _, body = httpCall(t, baseURL, "POST", "/credentials/"+credID+"/revoke", token, revokeBody)
	if status != 200 {
		t.Fatalf("revoke = %d %s", status, body)
	}
	var revoked service.CredentialMutationResponse
	decoupleJSON(t, body, &revoked)
	if revoked.Credential.State != service.CredentialStateRevoked {
		t.Fatalf("revoked = %+v", revoked)
	}
	if st, _ := authPost(rotatedToken); st != 401 {
		t.Fatalf("hy2 token accepted after revoke: %d", st)
	}
	status, _, errBody = httpCall(t, baseURL, "POST", "/credentials/"+credID+"/secret", token, ``)
	if status != 409 || nestedErrorCode(t, errBody) != "SECRET_UNAVAILABLE" {
		t.Fatalf("revoked secret = %d %s", status, errBody)
	}

	// Error code mapping.
	status, _, errBody = httpCall(t, baseURL, "GET", "/credentials/0192f0a0-7b3c-7d4e-8f60-00000000ffff", token, "")
	if status != 404 || nestedErrorCode(t, errBody) != "CREDENTIAL_NOT_FOUND" {
		t.Fatalf("not found = %d %s", status, errBody)
	}
	status, _, errBody = httpCall(t, baseURL, "GET", "/operations/0192f0a0-7b3c-7d4e-8f60-00000000eeee", token, "")
	if status != 404 || nestedErrorCode(t, errBody) != "OPERATION_NOT_FOUND" {
		t.Fatalf("op not found = %d %s", status, errBody)
	}
	badProto := `{"credential_id":"0192f0a0-7b3c-7d4e-8f60-000000000021","operation_id":"0192f0a0-7b3c-7d4e-8f60-000000000111","protocol":"vless","route":"direct"}`
	status, _, errBody = httpCall(t, baseURL, "POST", "/credentials", token, badProto)
	if status != 422 || nestedErrorCode(t, errBody) != "PROTOCOL_NOT_SUPPORTED" {
		t.Fatalf("unsupported protocol = %d %s", status, errBody)
	}
	badSpec := `{"credential_id":"0192f0a0-7b3c-7d4e-8f60-000000000022","operation_id":"0192f0a0-7b3c-7d4e-8f60-000000000112","protocol":"awg","route":"direct","spec":{"client_ip":"10.66.66.200"}}`
	status, _, errBody = httpCall(t, baseURL, "POST", "/credentials", token, badSpec)
	if status != 400 || nestedErrorCode(t, errBody) != "INVALID_SPEC" {
		t.Fatalf("invalid spec = %d %s", status, errBody)
	}
	status, _, errBody = httpCall(t, baseURL, "POST", "/credentials", token, `{"credential_id":"bad","operation_id":"bad","protocol":"hy2","route":"direct"}`)
	if status != 400 || nestedErrorCode(t, errBody) != "VALIDATION_ERROR" {
		t.Fatalf("validation error = %d %s", status, errBody)
	}

	// Breakglass is visible as metadata only and cannot be mutated or exported.
	bgID := "0192f0a0-7b3c-7d4e-8f60-0000000000aa"
	if _, err := svc.SeedBreakglass(service.BreakglassSeed{
		CredentialID: bgID, Protocol: service.CredentialProtocolAWG, Route: service.CredentialRouteDirect,
		Spec:   service.CredentialSpec{Username: "breakglass", ClientIP: "10.66.66.11"},
		Secret: &service.BreakglassSecret{PrivateKey: "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc=", PresharedKey: "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc="},
	}); err != nil {
		t.Fatal(err)
	}
	status, _, body = httpCall(t, baseURL, "GET", "/credentials/"+bgID, token, "")
	if status != 200 || !strings.Contains(string(body), "breakglass") {
		t.Fatalf("breakglass observe = %d %s", status, body)
	}
	status, _, errBody = httpCall(t, baseURL, "POST", "/credentials/"+bgID+"/rotate", token, `{"operation_id":"0192f0a0-7b3c-7d4e-8f60-000000000121","expected_revision":1}`)
	if status != 409 || nestedErrorCode(t, errBody) != "CREDENTIAL_CONFLICT" {
		t.Fatalf("breakglass rotate = %d %s", status, errBody)
	}
	status, _, errBody = httpCall(t, baseURL, "POST", "/credentials/"+bgID+"/secret", token, ``)
	if status != 409 || nestedErrorCode(t, errBody) != "SECRET_UNAVAILABLE" {
		t.Fatalf("breakglass secret = %d %s", status, errBody)
	}
	// kind=managed list ignores breakglass.
	status, _, listBody = httpCall(t, baseURL, "GET", "/credentials?kind=managed", token, "")
	if status != 200 || strings.Contains(string(listBody), bgID) {
		t.Fatalf("managed list includes breakglass: %d %s", status, listBody)
	}

	// Loopback-only guard on Hysteria auth server.
	if err := NewHysteriaAuthServer("0.0.0.0:18081", svc).Start(); err == nil {
		t.Fatal("non-loopback Hysteria auth server was accepted")
	}

	_ = logBuf
}
