package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"avari-control-plane/internal/config"
	"avari-control-plane/internal/fakegate"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

func TestTCPPortsForTargetTriState(t *testing.T) {
	cfgPorts := []int{28443}
	empty := []int{}
	list := []int{443, 8443}
	if got := tcpPortsForTarget(cfgPorts, nil, nil); len(got) != 1 || got[0] != 28443 {
		t.Fatalf("omitted ports = %v, want global [28443]", got)
	}
	if got := tcpPortsForTarget([]int{}, nil, nil); len(got) != 1 || got[0] != 28443 {
		t.Fatalf("empty global fallback = %v, want [28443]", got)
	}
	if got := tcpPortsForTarget(cfgPorts, &empty, nil); len(got) != 0 {
		t.Fatalf("explicit empty ports = %v, want []", got)
	}
	if got := tcpPortsForTarget(cfgPorts, &list, nil); len(got) != 2 || got[0] != 443 || got[1] != 8443 {
		t.Fatalf("explicit list ports = %v, want [443 8443]", got)
	}
	if got := tcpPortsForTarget(cfgPorts, &list, []int{443}); len(got) != 1 || got[0] != 8443 {
		t.Fatalf("skip ports = %v, want [8443]", got)
	}
	if got := tcpPortsForTarget(cfgPorts, &empty, []int{28443}); len(got) != 0 {
		t.Fatalf("explicit empty with skip = %v, want []", got)
	}
}

func TestNetworkProberPerNodePortsAndExternalRequest(t *testing.T) {
	portA := openLocalTCPPort(t)
	portB := openLocalTCPPort(t)
	newSensor := func(requests *[]externalProbeRequest) *httptest.Server {
		return outcomeSensor(t, "ok", requests)
	}

	t.Run("explicit list overrides global and propagates to sensor", func(t *testing.T) {
		var reqs []externalProbeRequest
		sensor := newSensor(&reqs)
		defer sensor.Close()
		explicit := []int{portA}
		prober := &NetworkDiagnosticProber{Cfg: config.DiagnosticsConfig{
			TimeoutMS: 300, TCPPorts: []int{portB},
			ExternalProbes: []config.ExternalProbeConfig{{ID: "global", VantageKind: "global", URL: sensor.URL, TimeoutMS: 500}},
		}}
		checks, err := prober.Probe(context.Background(), DiagnosticTarget{
			NodeID: "n1", Slug: "bree", IP: "127.0.0.1", ProbeTCPPorts: &explicit,
		})
		if err != nil {
			t.Fatal(err)
		}
		if hasTCPPortCheck(checks, portB) || !hasTCPPortCheck(checks, portA) {
			t.Fatalf("checks = %+v, want only per-node port %d", checks, portA)
		}
		if len(reqs) != 1 || len(reqs[0].Ports) != 1 || reqs[0].Ports[0] != portA {
			t.Fatalf("external request ports = %+v, want [%d]", reqs, portA)
		}
	})

	t.Run("explicit empty disables tcp probes and sensors", func(t *testing.T) {
		var reqs []externalProbeRequest
		sensor := newSensor(&reqs)
		defer sensor.Close()
		empty := []int{}
		prober := &NetworkDiagnosticProber{Cfg: config.DiagnosticsConfig{
			TimeoutMS: 300, TCPPorts: []int{portA},
			ExternalProbes: []config.ExternalProbeConfig{{ID: "global", VantageKind: "global", URL: sensor.URL, TimeoutMS: 500}},
		}}
		checks, err := prober.Probe(context.Background(), DiagnosticTarget{
			NodeID: "n2", Slug: "rivendell", IP: "127.0.0.1", ProbeTCPPorts: &empty,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(checks) != 0 || len(reqs) != 0 {
			t.Fatalf("checks=%+v sensorReqs=%+v, want none", checks, reqs)
		}
	})

	t.Run("omitted falls back to global", func(t *testing.T) {
		var reqs []externalProbeRequest
		sensor := newSensor(&reqs)
		defer sensor.Close()
		prober := &NetworkDiagnosticProber{Cfg: config.DiagnosticsConfig{
			TimeoutMS: 300, TCPPorts: []int{portA},
			ExternalProbes: []config.ExternalProbeConfig{{ID: "global", VantageKind: "global", URL: sensor.URL, TimeoutMS: 500}},
		}}
		checks, err := prober.Probe(context.Background(), DiagnosticTarget{
			NodeID: "n3", Slug: "mirkwood", IP: "127.0.0.1",
		})
		if err != nil {
			t.Fatal(err)
		}
		if !hasTCPPortCheck(checks, portA) {
			t.Fatalf("checks = %+v, want global port %d", checks, portA)
		}
		if len(reqs) != 1 || len(reqs[0].Ports) != 1 || reqs[0].Ports[0] != portA {
			t.Fatalf("external request ports = %+v, want [%d]", reqs, portA)
		}
	})
}

func TestRunDiagnosticsUsesPerNodePortsAndEmptyList(t *testing.T) {
	e := newEnv(t)
	openPort := openLocalTCPPort(t)
	bree := e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("mieru", 500))
	riven := e.addNode("rivendell", "Rivendell", "RO", false, "healthy", capDirect("hy2", 500))
	setDiagnosticNodeIP(t, e, "bree", "127.0.0.1")
	setDiagnosticNodeIP(t, e, "rivendell", "127.0.0.1")
	list := []int{openPort}
	empty := []int{}
	for _, tc := range []struct {
		id    string
		ports *[]int
	}{
		{bree.ID, &list},
		{riven.ID, &empty},
	} {
		n, err := e.st.GetNode(context.Background(), tc.id)
		if err != nil {
			t.Fatal(err)
		}
		n.ProbeTCPPorts = tc.ports
		if err := e.st.UpdateNode(context.Background(), n, n.Revision); err != nil {
			t.Fatal(err)
		}
	}
	e.cfg.Diagnostics.TimeoutMS = 300
	e.cfg.Diagnostics.TCPPorts = []int{portAForTest(t)} // global differs from per-node
	e.app.DiagnosticProber = NewDefaultDiagnosticProber(e.cfg.Diagnostics)

	if _, err := e.app.RunDiagnosticsOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	breeDiag, err := e.st.GetNodeDiagnostic(context.Background(), bree.ID)
	if err != nil {
		t.Fatal(err)
	}
	breeChecks := decodeProbeChecks(breeDiag.ResultsJSON)
	if !hasTCPPortCheck(breeChecks, openPort) {
		t.Fatalf("bree per-node port %d not probed: %+v", openPort, breeChecks)
	}
	rivenDiag, err := e.st.GetNodeDiagnostic(context.Background(), riven.ID)
	if err != nil {
		t.Fatal(err)
	}
	rivenChecks := decodeProbeChecks(rivenDiag.ResultsJSON)
	for _, c := range rivenChecks {
		if c.Layer == "tcp" {
			t.Fatalf("rivendell explicit [] must not probe tcp: %+v", c)
		}
	}
	if rivenDiag.Verdict != "available" || rivenDiag.BlockType != "none" {
		t.Fatalf("rivendell diagnosis = %s/%s (%s), want available/none", rivenDiag.Verdict, rivenDiag.BlockType, rivenDiag.Summary)
	}
}

func portAForTest(t *testing.T) int {
	t.Helper()
	return closedLocalTCPPort(t)
}

func TestDiagnosticsIdleMieruWithPerNodePorts(t *testing.T) {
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
	bree := e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("mieru", 500))
	setDiagnosticNodeIP(t, e, "bree", "127.0.0.1")
	ports := []int{skippedPort, openPort}
	n, _ := e.st.GetNode(context.Background(), bree.ID)
	n.ProbeTCPPorts = &ports
	if err := e.st.UpdateNode(context.Background(), n, n.Revision); err != nil {
		t.Fatal(err)
	}
	e.cfg.Diagnostics.TimeoutMS = 300
	e.cfg.Diagnostics.TCPPorts = []int{closedLocalTCPPort(t)} // global unrelated
	e.cfg.Diagnostics.ExternalProbes = []config.ExternalProbeConfig{{ID: "global", VantageKind: "global", URL: sensor.URL, TimeoutMS: 500}}
	e.app.DiagnosticProber = NewDefaultDiagnosticProber(e.cfg.Diagnostics)
	if _, err := e.app.RunDiagnosticsOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	diag, err := e.st.GetNodeDiagnostic(context.Background(), bree.ID)
	if err != nil {
		t.Fatal(err)
	}
	checks := decodeProbeChecks(diag.ResultsJSON)
	if hasTCPPortCheck(checks, skippedPort) {
		t.Fatalf("idle Mieru port %d must be skipped: %+v", skippedPort, checks)
	}
	if !hasTCPPortCheck(checks, openPort) {
		t.Fatalf("other per-node port %d must be probed: %+v", openPort, checks)
	}
	if len(sensorReqs) != 1 || len(sensorReqs[0].Ports) != 1 || sensorReqs[0].Ports[0] != openPort {
		t.Fatalf("external sensor ports = %+v, want [%d]", sensorReqs, openPort)
	}
}

func TestAdminNodeProbeTCPPortsGetPatch(t *testing.T) {
	e := newEnv(t)
	node := e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	admin := e.adminSession("root", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	rec := e.request("GET", "/v1/admin/nodes/"+node.ID, nil, admin.Access, nil)
	if rec.Code != 200 || decodeBody(t, rec)["probe_tcp_ports"] != nil {
		t.Fatalf("default probe_tcp_ports = %d %s, want null", rec.Code, rec.Body.String())
	}
	// explicit empty list
	rec = e.request("PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{
		"confirm": true, "expected_revision": 1, "probe_tcp_ports": []int{},
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("patch empty ports: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	ports, ok := body["probe_tcp_ports"].([]any)
	if !ok || len(ports) != 0 {
		t.Fatalf("patched empty ports = %#v, want []", body["probe_tcp_ports"])
	}
	n, _ := e.st.GetNode(context.Background(), node.ID)
	if n.ProbeTCPPorts == nil || len(*n.ProbeTCPPorts) != 0 {
		t.Fatalf("stored empty ports = %+v", n.ProbeTCPPorts)
	}
	// list
	rec = e.request("PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{
		"confirm": true, "expected_revision": 2, "probe_tcp_ports": []int{28443, 8443},
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("patch list ports: %d %s", rec.Code, rec.Body.String())
	}
	ports = decodeBody(t, rec)["probe_tcp_ports"].([]any)
	if len(ports) != 2 || ports[0].(float64) != 28443 || ports[1].(float64) != 8443 {
		t.Fatalf("patched list = %#v", ports)
	}
	// invalid
	rec = e.request("PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{
		"confirm": true, "expected_revision": 3, "probe_tcp_ports": []int{0},
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 400 {
		t.Fatalf("invalid ports status = %d %s", rec.Code, rec.Body.String())
	}
	// null clears override back to global fallback
	rec = e.request("PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{
		"confirm": true, "expected_revision": 3, "probe_tcp_ports": nil,
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 || decodeBody(t, rec)["probe_tcp_ports"] != nil {
		t.Fatalf("clear ports = %d %s", rec.Code, rec.Body.String())
	}
	n, _ = e.st.GetNode(context.Background(), node.ID)
	if n.ProbeTCPPorts != nil {
		t.Fatalf("cleared ports stored = %+v, want nil", n.ProbeTCPPorts)
	}
}

type fakeProbeDialer struct {
	mu    sync.Mutex
	calls int
	dial  func(ctx context.Context, network, addr string) (net.Conn, error)
}

func (f *fakeProbeDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.dial != nil {
		return f.dial(ctx, network, addr)
	}
	return nil, errors.New("not configured")
}

func (f *fakeProbeDialer) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func timeoutDirectDialer() *fakeProbeDialer {
	return &fakeProbeDialer{dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return nil, context.DeadlineExceeded
	}}
}

func TestProbeFallbackSuccessAndVerdict(t *testing.T) {
	openPort := openLocalTCPPort(t)
	fd := &fakeProbeDialer{dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", openPort))
	}}
	prober := &NetworkDiagnosticProber{
		Cfg: config.DiagnosticsConfig{
			TimeoutMS: 80, TCPPorts: []int{openPort},
			ProbeFallback: config.ProbeFallbackConfig{Enabled: true, ID: "m1nas", VantageKind: "ru", TimeoutMS: 200},
		},
		DirectDialer:   timeoutDirectDialer(),
		FallbackDialer: fd,
	}
	checks, err := prober.Probe(context.Background(), DiagnosticTarget{
		NodeID: "n1", Slug: "rivendell", IP: "192.0.2.10",
	})
	if err != nil {
		t.Fatal(err)
	}
	var controlTimeout, m1nasOK bool
	for _, c := range checks {
		if c.VantageKind == "control" && c.Layer == "tcp" && c.Outcome == "timeout" {
			controlTimeout = true
		}
		if c.Vantage == "m1nas" && c.VantageKind == "ru" && c.Layer == "tcp" && c.Outcome == "ok" {
			m1nasOK = true
		}
	}
	if !controlTimeout || !m1nasOK || fd.Calls() != 1 {
		t.Fatalf("fallback checks = %+v calls=%d, want control timeout + m1nas ok", checks, fd.Calls())
	}
	verdict, blockType, _, summary := ClassifyNodeDiagnostic(true, checks)
	if verdict != "degraded" || blockType == "ip" || !strings.Contains(summary, "Moria") {
		t.Fatalf("verdict = %s/%s (%s), want degraded/non-ip with Moria path explanation", verdict, blockType, summary)
	}
	verdict, blockType, _, summary = ClassifyNodeDiagnostic(false, checks)
	if verdict != "degraded" || blockType == "ip" || !strings.Contains(summary, "Moria") {
		t.Fatalf("gate-down verdict = %s/%s (%s), want degraded/non-ip with Moria path explanation", verdict, blockType, summary)
	}
}

func TestProbeFallbackTimeoutAndBlockedVerdict(t *testing.T) {
	openPort := openLocalTCPPort(t)
	fd := &fakeProbeDialer{dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	prober := &NetworkDiagnosticProber{
		Cfg: config.DiagnosticsConfig{
			TimeoutMS: 50, TCPPorts: []int{openPort},
			ProbeFallback: config.ProbeFallbackConfig{Enabled: true, ID: "m1nas", VantageKind: "ru", TimeoutMS: 50},
		},
		DirectDialer:   timeoutDirectDialer(),
		FallbackDialer: fd,
	}
	checks, err := prober.Probe(context.Background(), DiagnosticTarget{
		NodeID: "n1", Slug: "bree", IP: "192.0.2.10",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 2 || checks[1].Vantage != "m1nas" || checks[1].Outcome != "timeout" {
		t.Fatalf("fallback timeout checks = %+v", checks)
	}
	verdict, blockType, confidence, _ := ClassifyNodeDiagnostic(false, checks)
	if verdict != "blocked" || blockType != "ip" || confidence != "high" {
		t.Fatalf("gate-down both-timeout verdict = %s/%s/%s, want blocked/ip/high", verdict, blockType, confidence)
	}
	verdict, blockType, _, _ = ClassifyNodeDiagnostic(true, checks)
	if verdict != "degraded" || blockType != "service" {
		t.Fatalf("gate-ok both-timeout verdict = %s/%s, want degraded/service", verdict, blockType)
	}
}

func TestProbeFallbackJumpUnavailableDoesNotBlameNode(t *testing.T) {
	openPort := closedLocalTCPPort(t)
	fd := &fakeProbeDialer{dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return nil, &gate.JumpError{Class: "connect_failed", Err: errors.New("unavailable")}
	}}
	prober := &NetworkDiagnosticProber{
		Cfg: config.DiagnosticsConfig{
			TimeoutMS: 200, TCPPorts: []int{openPort},
			ProbeFallback: config.ProbeFallbackConfig{Enabled: true, ID: "m1nas", VantageKind: "ru", TimeoutMS: 200},
		},
		DirectDialer:   timeoutDirectDialer(),
		FallbackDialer: fd,
	}
	_, err := prober.Probe(context.Background(), DiagnosticTarget{
		NodeID: "n1", Slug: "bree", IP: "192.0.2.10",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Direct timeout + jump error sensor check.
	fd2 := &fakeProbeDialer{dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return nil, &gate.JumpError{Class: "host_key_mismatch", Err: errors.New("pin")}
	}}
	prober.FallbackDialer = fd2
	checks, err := prober.Probe(context.Background(), DiagnosticTarget{
		NodeID: "n1", Slug: "bree", IP: "192.0.2.10",
	})
	if err != nil {
		t.Fatal(err)
	}
	var sensorErr bool
	for _, c := range checks {
		if c.Vantage == "m1nas" && c.Layer == "sensor" && c.Outcome == "error" && c.ErrorClass == "fallback_host_key_mismatch" {
			sensorErr = true
		}
	}
	if !sensorErr {
		t.Fatalf("missing fallback sensor error check: %+v", checks)
	}
	verdict, blockType, confidence, _ := ClassifyNodeDiagnostic(true, checks)
	if verdict != "degraded" || blockType != "unknown" || confidence != "low" {
		t.Fatalf("jump failure verdict = %s/%s/%s, want degraded/unknown/low", verdict, blockType, confidence)
	}
}

func TestProbeFallbackNotTriggeredOnOKOrRefusedAndMissingConfig(t *testing.T) {
	openPort := openLocalTCPPort(t)
	closedPort := closedLocalTCPPort(t)

	// OK: fallback не вызывается.
	fdOK := &fakeProbeDialer{}
	prober := &NetworkDiagnosticProber{
		Cfg: config.DiagnosticsConfig{
			TimeoutMS: 300, TCPPorts: []int{openPort},
			ProbeFallback: config.ProbeFallbackConfig{Enabled: true, ID: "m1nas", VantageKind: "ru", TimeoutMS: 200},
		},
		FallbackDialer: fdOK,
	}
	if _, err := prober.Probe(context.Background(), DiagnosticTarget{NodeID: "n1", Slug: "s", IP: "127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	if fdOK.Calls() != 0 {
		t.Fatalf("fallback called %d times on ok probe", fdOK.Calls())
	}

	// Refused: fallback не вызывается.
	fdRefused := &fakeProbeDialer{}
	prober.Cfg.TCPPorts = []int{closedPort}
	prober.FallbackDialer = fdRefused
	checks, err := prober.Probe(context.Background(), DiagnosticTarget{NodeID: "n1", Slug: "s", IP: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if fdRefused.Calls() != 0 || len(checks) != 1 || checks[0].Outcome != "refused" {
		t.Fatalf("refused checks=%+v calls=%d, want only control refused", checks, fdRefused.Calls())
	}

	// Нет настроенного fallback (конфиг отсутствует): только прямая проба.
	noFallback := &NetworkDiagnosticProber{
		Cfg: config.DiagnosticsConfig{
			TimeoutMS: 60, TCPPorts: []int{openPort},
			ProbeFallback: config.ProbeFallbackConfig{Enabled: true, ID: "m1nas", VantageKind: "ru", TimeoutMS: 60},
		},
	}
	checks, err = noFallback.Probe(context.Background(), DiagnosticTarget{NodeID: "n1", Slug: "s", IP: "192.0.2.10"})
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 1 || checks[0].VantageKind != "control" {
		t.Fatalf("missing-config checks = %+v, want only direct control probe", checks)
	}
	if newJumpDialer(config.SSHJumpConfig{}) != nil {
		t.Fatal("empty ssh_jump config must not create a dialer")
	}
}

func TestRunNodeDiagnosticsPersistsFallbackVantageAndVerdict(t *testing.T) {
	e := newEnv(t)
	openPort := openLocalTCPPort(t)
	e.addNode("alpha", "Alpha", "DE", false, "healthy", capDirect("hy2", 500))
	setDiagnosticNodeIP(t, e, "alpha", "192.0.2.10")
	e.cfg.Diagnostics.TimeoutMS = 60
	e.cfg.Diagnostics.TCPPorts = []int{openPort}
	e.cfg.Diagnostics.ProbeFallback = config.ProbeFallbackConfig{Enabled: true, ID: "m1nas", VantageKind: "ru", TimeoutMS: 200}
	fd := &fakeProbeDialer{dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", openPort))
	}}
	fallbackProber := NewDefaultDiagnosticProberWithFallback(e.cfg.Diagnostics, fd)
	fallbackProber.DirectDialer = timeoutDirectDialer()
	e.app.DiagnosticProber = fallbackProber
	node := e.mustNodeBySlug("alpha")
	diag, err := e.app.RunNodeDiagnostics(context.Background(), node.ID, "manual", false)
	if err != nil {
		t.Fatal(err)
	}
	if diag.Verdict != "degraded" || diag.BlockType == "ip" || !strings.Contains(diag.Summary, "Moria") {
		t.Fatalf("diagnosis = %+v, want degraded/non-ip Moria path", diag)
	}
	checks := decodeProbeChecks(diag.ResultsJSON)
	var sawFallback bool
	for _, c := range checks {
		if c.Vantage == "m1nas" && c.VantageKind == "ru" && c.Layer == "tcp" && c.Outcome == "ok" {
			sawFallback = true
		}
	}
	if !sawFallback {
		t.Fatalf("persisted checks missing fallback vantage: %+v", checks)
	}
}

func TestSeedNodeProbeTCPPortsTriState(t *testing.T) {
	e := newEnv(t)
	seed := func(ports *[]int) *store.Node {
		n, err := e.app.SeedNode(context.Background(), &store.Node{
			Slug: "seed-probe", DisplayName: "Seed Probe", Country: "DE", Enabled: true,
			ProbeTCPPorts: ports,
		}, "EXAMPLE_FAKE_GATE_TOKEN_seed", []store.NodeCapability{{Protocol: "mieru", Direct: true, MaxCredentials: 10}})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	n := seed(nil)
	if n.ProbeTCPPorts != nil {
		t.Fatalf("seed omitted ports = %+v, want nil", n.ProbeTCPPorts)
	}
	empty := []int{}
	n = seed(&empty)
	if n.ProbeTCPPorts == nil || len(*n.ProbeTCPPorts) != 0 {
		t.Fatalf("seed empty ports = %+v, want non-nil empty", n.ProbeTCPPorts)
	}
	stored, _ := e.st.GetNodeBySlug(context.Background(), "seed-probe")
	if stored.ProbeTCPPorts == nil || len(*stored.ProbeTCPPorts) != 0 {
		t.Fatalf("stored seed empty ports = %+v", stored.ProbeTCPPorts)
	}
	list := []int{28443, 8443, 28443}
	n = seed(&list)
	if n.ProbeTCPPorts == nil || len(*n.ProbeTCPPorts) != 2 || (*n.ProbeTCPPorts)[0] != 28443 || (*n.ProbeTCPPorts)[1] != 8443 {
		t.Fatalf("seed list ports = %+v, want deduped [28443 8443]", n.ProbeTCPPorts)
	}
	bad := []int{0}
	if _, err := e.app.SeedNode(context.Background(), &store.Node{Slug: "seed-bad", Enabled: true, ProbeTCPPorts: &bad}, "", nil); err == nil {
		t.Fatal("expected validation error for port 0")
	}
}
