package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"avari-server-gate/internal/gateclient"
	"avari-server-gate/internal/service"
)

type httpCascadeActuator struct {
	mu       sync.Mutex
	routes   map[service.CascadeProtocol]string
	calls    int
	applyErr error
}

func newHTTPCascadeActuator() *httpCascadeActuator {
	return &httpCascadeActuator{routes: make(map[service.CascadeProtocol]string)}
}

func (a *httpCascadeActuator) ApplyCascadeRoute(_ context.Context, protocol service.CascadeProtocol, target string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	if a.applyErr != nil {
		return a.applyErr
	}
	a.routes[protocol] = target
	return nil
}

func (a *httpCascadeActuator) ObserveCascadeRoute(_ context.Context, protocol service.CascadeProtocol) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.routes[protocol], nil
}

func (a *httpCascadeActuator) route(protocol service.CascadeProtocol) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.routes[protocol]
}

type httpCascadeProbe struct {
	mu       sync.Mutex
	failures map[string]bool
	calls    int
}

func (p *httpCascadeProbe) ProbeCascadeExit(_ context.Context, _ service.CascadeProtocol, exit service.CascadeExit) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.failures[exit.ID] {
		return errors.New("synthetic probe failure")
	}
	return nil
}

func setupCascadeHTTPServer(t *testing.T) (*gateclient.ClientWithResponses, *service.CascadeController, *httpCascadeActuator, *httpCascadeProbe, string) {
	t.Helper()
	srv, old, token := setupTestServer(t)
	store := service.NewCascadeStore(filepath.Join(t.TempDir(), "cascades.json"))
	actuator := newHTTPCascadeActuator()
	probe := &httpCascadeProbe{failures: map[string]bool{}}
	ctrl := service.NewCascadeController(store, actuator)
	ctrl.SetProbe(probe)
	srv.adminSvc.SetCascadeController(ctrl)
	client, err := gateclient.NewClientWithResponses(old.BaseURL, gateclient.WithRequestEditorFn(func(ctx context.Context, r *http.Request) error {
		r.Header.Set("Authorization", "Bearer "+token)
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	return client, ctrl, actuator, probe, token
}

func TestHTTP_CascadeLifecycle(t *testing.T) {
	client, ctrl, actuator, probe, token := setupCascadeHTTPServer(t)
	ctx := context.Background()

	list, err := client.ListCascadesWithResponse(ctx)
	if err != nil || list.StatusCode() != 200 || list.JSON200 == nil || list.JSON200.Generation != 0 || len(list.JSON200.Cascades) != 0 {
		t.Fatalf("empty list = %+v, %v", list, err)
	}
	if list.HTTPResponse.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("cascade response missing no-store: %q", list.HTTPResponse.Header.Get("Cache-Control"))
	}
	if got, err := client.GetCascadeWithResponse(ctx, "mieru"); err != nil || got.StatusCode() != 404 {
		t.Fatalf("missing cascade get = %+v, %v", got, err)
	}
	if got, err := client.GetCascadeWithResponse(ctx, "vless"); err != nil || got.StatusCode() != 400 {
		t.Fatalf("unsupported protocol get = %+v, %v", got, err)
	}

	policy := gateclient.CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: 30}
	split := gateclient.CascadeSplitPolicy{
		Version:       1,
		DefaultAction: gateclient.CascadeSplitPolicyDefaultActionCascade,
		Rules: []gateclient.CascadeSplitRule{{
			Id:           "direct-example",
			DomainSuffix: strPtr("example.com"),
			Action:       gateclient.CascadeSplitRuleActionDirect,
		}},
	}
	body := gateclient.CascadeApplyRequest{
		OperationId:  "http-create-0001",
		Version:      1,
		HealthPolicy: &policy,
		SplitPolicy:  &split,
		Exits: []gateclient.CascadeExit{
			{Id: "bree", Endpoint: "bree.example.net:28621", Priority: 2, Enabled: true},
			{Id: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
		},
	}
	applied, err := client.ApplyCascadeWithResponse(ctx, "mieru", body)
	if err != nil || applied.StatusCode() != 200 || applied.JSON200 == nil {
		t.Fatalf("apply cascade = %+v, %v", applied, err)
	}
	if applied.JSON200.Version != 1 || applied.JSON200.Phase != gateclient.CascadePhase("configured") || len(applied.JSON200.Exits) != 2 {
		t.Fatalf("applied cascade = %+v", applied.JSON200)
	}
	if actuator.calls != 0 {
		t.Fatalf("applying desired state touched actuator %d times", actuator.calls)
	}
	repeated, err := client.ApplyCascadeWithResponse(ctx, "mieru", body)
	if err != nil || repeated.StatusCode() != 200 || repeated.JSON200 == nil {
		t.Fatalf("repeat apply = %+v, %v", repeated, err)
	}
	list, _ = client.ListCascadesWithResponse(ctx)
	if list.JSON200.Generation != 1 {
		t.Fatalf("idempotent HTTP apply changed generation to %d", list.JSON200.Generation)
	}
	conflictBody := body
	conflictBody.Version = 2
	if got, err := client.ApplyCascadeWithResponse(ctx, "mieru", conflictBody); err != nil || got.StatusCode() != 409 {
		t.Fatalf("operation conflict = %+v, %v", got, err)
	}
	staleBody := body
	staleBody.OperationId = "http-other-0002"
	staleBody.Exits = []gateclient.CascadeExit{{Id: "bree", Endpoint: "bree.example.net:28621", Priority: 1, Enabled: true}}
	if got, err := client.ApplyCascadeWithResponse(ctx, "mieru", staleBody); err != nil || got.StatusCode() != 409 {
		t.Fatalf("same version different content = %+v, %v", got, err)
	}

	// Manual switch requires healthy target unless force is explicit.
	sw, err := client.SwitchCascadeWithResponse(ctx, "mieru", gateclient.CascadeSwitchRequest{OperationId: "http-switch-0001", Version: 1, TargetExit: "narsil"})
	if err != nil || sw.StatusCode() != 409 || actuator.route(service.CascadeProtocolMieru) != "" {
		t.Fatalf("unhealthy switch = %+v, %v route=%q", sw, err, actuator.route(service.CascadeProtocolMieru))
	}
	if _, err := ctrl.RecordHealth(service.CascadeProtocolMieru, "narsil", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	sw, err = client.SwitchCascadeWithResponse(ctx, "mieru", gateclient.CascadeSwitchRequest{OperationId: "http-switch-0001", Version: 1, TargetExit: "narsil"})
	if err != nil || sw.StatusCode() != 200 || sw.JSON200 == nil || sw.JSON200.Phase != gateclient.CascadePhase("active") || sw.JSON200.ActiveExit == nil || *sw.JSON200.ActiveExit != "narsil" {
		t.Fatalf("healthy switch = %+v, %v", sw, err)
	}
	if actuator.route(service.CascadeProtocolMieru) != "narsil" {
		t.Fatalf("actuator route = %q", actuator.route(service.CascadeProtocolMieru))
	}
	callsAfterSwitch := actuator.calls
	replayed, err := client.SwitchCascadeWithResponse(ctx, "mieru", gateclient.CascadeSwitchRequest{OperationId: "http-switch-0001", Version: 1, TargetExit: "narsil"})
	if err != nil || replayed.StatusCode() != 200 || actuator.calls != callsAfterSwitch {
		t.Fatalf("idempotent switch replay = %+v, %v calls=%d/%d", replayed, err, callsAfterSwitch, actuator.calls)
	}
	if conflict, err := client.SwitchCascadeWithResponse(ctx, "mieru", gateclient.CascadeSwitchRequest{OperationId: "http-switch-0001", Version: 1, TargetExit: "bree"}); err != nil || conflict.StatusCode() != 409 {
		t.Fatalf("switch operation conflict = %+v, %v", conflict, err)
	}
	if stale, err := client.SwitchCascadeWithResponse(ctx, "mieru", gateclient.CascadeSwitchRequest{OperationId: "http-switch-0002", Version: 2, TargetExit: "narsil"}); err != nil || stale.StatusCode() != 409 {
		t.Fatalf("switch stale version = %+v, %v", stale, err)
	}

	// Force allows an unhealthy enabled exit and still confirms via observe.
	probe.failures["narsil"] = true
	probe.failures["bree"] = false
	refresh, err := client.RefreshCascadeWithResponse(ctx, "mieru", gateclient.CascadeOperationRequest{OperationId: "http-refresh-0001", Version: 1})
	if err != nil || refresh.StatusCode() != 200 || refresh.JSON200 == nil || refresh.JSON200.ActiveExit == nil || *refresh.JSON200.ActiveExit != "bree" {
		t.Fatalf("refresh/failover = %+v, %v", refresh, err)
	}
	if probe.calls != 2 || actuator.route(service.CascadeProtocolMieru) != "bree" {
		t.Fatalf("probe calls=%d route=%q", probe.calls, actuator.route(service.CascadeProtocolMieru))
	}

	blocked, err := client.BlockCascadeWithResponse(ctx, "mieru", gateclient.CascadeOperationRequest{OperationId: "http-block-0001", Version: 1})
	if err != nil || blocked.StatusCode() != 200 || blocked.JSON200 == nil || blocked.JSON200.Phase != gateclient.CascadePhase("unavailable") {
		t.Fatalf("block cascade = %+v, %v", blocked, err)
	}
	if actuator.route(service.CascadeProtocolMieru) != "" {
		t.Fatalf("block route = %q", actuator.route(service.CascadeProtocolMieru))
	}

	// Unknown fields, including secret-looking fields, are rejected by strict decoding.
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimSuffix(client.ClientInterface.(*gateclient.Client).Server, "/")+"/cascades/awg", strings.NewReader(`{"operation_id":"op-1","version":1,"exits":[],"password":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("unknown secret field accepted: status %d", resp.StatusCode)
	}

	// Capability is advertised separately from Direct capabilities.
	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(client.ClientInterface.(*gateclient.Client).Server, "/")+"/capabilities", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(bodyBytes), `"cascade":1`) {
		t.Fatalf("capabilities missing cascade: %d %s", resp.StatusCode, bodyBytes)
	}
}

func strPtr(value string) *string { return &value }

func TestHTTP_CascadeFailureDoesNotLeakActuatorDetails(t *testing.T) {
	client, ctrl, actuator, _, token := setupCascadeHTTPServer(t)
	ctx := context.Background()
	policy := &service.CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: 30}
	exits := []service.CascadeExit{{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true}}
	if _, err := ctrl.ApplyCascade("secret-leak-0001", service.CascadeProtocolMieru, service.CascadeApplySpec{Version: 1, Exits: exits, HealthPolicy: policy}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.RecordHealth(service.CascadeProtocolMieru, "narsil", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	actuator.applyErr = errors.New("PRIVATE-SECRET-SENTINEL in command output")
	sw, err := client.SwitchCascadeWithResponse(ctx, "mieru", gateclient.CascadeSwitchRequest{OperationId: "secret-leak-0002", Version: 1, TargetExit: "narsil"})
	if err != nil {
		t.Fatal(err)
	}
	if sw.StatusCode() != 500 {
		t.Fatalf("failed actuation status = %d body=%s", sw.StatusCode(), sw.Body)
	}
	if sw.HTTPResponse.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("failure response missing no-store: %q", sw.HTTPResponse.Header.Get("Cache-Control"))
	}
	if strings.Contains(string(sw.Body), "PRIVATE-SECRET-SENTINEL") {
		t.Fatalf("actuator error leaked through HTTP: %s", sw.Body)
	}
	state, err := ctrl.List()
	if err != nil {
		t.Fatal(err)
	}
	stateJSON, _ := json.Marshal(state)
	if strings.Contains(string(stateJSON), "PRIVATE-SECRET-SENTINEL") {
		t.Fatalf("actuator error leaked into state: %s", stateJSON)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(client.ClientInterface.(*gateclient.Client).Server, "/")+"/cascades/mieru", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || strings.Contains(string(body), "PRIVATE-SECRET-SENTINEL") {
		t.Fatalf("GET cascade leaked actuator details: status=%d body=%s", resp.StatusCode, body)
	}
}
