package app

import (
	"context"
	"fmt"
	"testing"

	"avari-control-plane/internal/gate"
)

func setNodeGateURL(t *testing.T, e *testEnv, nodeID, gateURL string) {
	t.Helper()
	n, err := e.st.GetNode(context.Background(), nodeID)
	if err != nil {
		t.Fatal(err)
	}
	n.GateURL = gateURL
	if err := e.st.UpdateNode(context.Background(), n, n.Revision); err != nil {
		t.Fatal(err)
	}
}

func TestHealthPollDebounceFailureThresholdRecoveryAndAudit(t *testing.T) {
	e := newEnv(t)
	node := e.addNode("rivendell", "Rivendell", "DE", false, "healthy", capDirect("hy2", 500))
	ctx := context.Background()
	validURL := node.GateURL
	closedURL := fmt.Sprintf("http://127.0.0.1:%d", closedLocalTCPPort(t))
	setNodeGateURL(t, e, node.ID, closedURL)

	failureThreshold := e.cfg.Gate.HealthFailureThreshold
	successThreshold := e.cfg.Gate.HealthSuccessThreshold
	if failureThreshold != 3 || successThreshold != 2 {
		t.Fatalf("defaults = %d/%d, want 3/2", failureThreshold, successThreshold)
	}

	// Первые N-1 сбоев подряд не красят healthy-узел и не пишут аудит.
	for i := 1; i < failureThreshold; i++ {
		if _, err := e.app.HealthCheckOnce(ctx); err != nil {
			t.Fatal(err)
		}
		got, err := e.st.GetNode(ctx, node.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Health != "healthy" || !got.GateReachable {
			t.Fatalf("failure %d/%d marked node unhealthy: %+v", i, failureThreshold, got)
		}
		if got.LastErrorClass != "" {
			t.Fatalf("transient failure %d should preserve last_error_class, got %q", i, got.LastErrorClass)
		}
		if n := countString(e.auditActions(), "node.unreachable"); n != 0 {
			t.Fatalf("transient failures wrote %d node.unreachable audits", n)
		}
	}

	// Успех сбрасывает серию сбоев: снова N-1 сбоев остаются transient.
	setNodeGateURL(t, e, node.ID, validURL)
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := e.st.GetNode(ctx, node.ID)
	if got.Health != "healthy" || !got.GateReachable {
		t.Fatalf("node not healthy after success: %+v", got)
	}
	setNodeGateURL(t, e, node.ID, closedURL)
	for i := 1; i < failureThreshold; i++ {
		if _, err := e.app.HealthCheckOnce(ctx); err != nil {
			t.Fatal(err)
		}
		got, _ = e.st.GetNode(ctx, node.ID)
		if got.Health != "healthy" || !got.GateReachable {
			t.Fatalf("failure streak was not reset by success (failure %d): %+v", i, got)
		}
	}

	// N-й сбой подряд переводит узел в unhealthy и пишет один аудит.
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ = e.st.GetNode(ctx, node.ID)
	if got.Health != "unhealthy" || got.GateReachable {
		t.Fatalf("threshold failure did not mark unhealthy: %+v", got)
	}
	if got.LastErrorClass != "TRANSPORT_connect_failed" {
		t.Fatalf("last_error_class = %q, want TRANSPORT_connect_failed", got.LastErrorClass)
	}
	if n := countString(e.auditActions(), "node.unreachable"); n != 1 {
		t.Fatalf("node.unreachable audits = %d, want 1", n)
	}

	// Повторные сбои (включая circuit_open) не добавляют аудит.
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if n := countString(e.auditActions(), "node.unreachable"); n != 1 {
		t.Fatalf("repeated failures wrote extra node.unreachable audit: %d", n)
	}

	// Восстановление: только после M подряд успехов и один аудит node.healthy.
	setNodeGateURL(t, e, node.ID, validURL)
	e.app.Gate.ResetNode(node.ID) // эмулируем истёкший cooldown breaker
	for i := 1; i <= successThreshold; i++ {
		if _, err := e.app.HealthCheckOnce(ctx); err != nil {
			t.Fatal(err)
		}
		got, _ = e.st.GetNode(ctx, node.ID)
		if i < successThreshold {
			if got.Health != "unhealthy" || got.GateReachable {
				t.Fatalf("success %d/%d recovered too early: %+v", i, successThreshold, got)
			}
			if n := countString(e.auditActions(), "node.healthy"); n != 0 {
				t.Fatalf("early success wrote node.healthy audit: %d", n)
			}
			continue
		}
		if got.Health != "healthy" || !got.GateReachable || got.LastErrorClass != "" {
			t.Fatalf("recovery after %d successes failed: %+v", successThreshold, got)
		}
		if n := countString(e.auditActions(), "node.healthy"); n != 1 {
			t.Fatalf("node.healthy audits = %d, want 1", n)
		}
	}
	// Последующие успешные poll'ы не дублируют аудит.
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if n := countString(e.auditActions(), "node.healthy"); n != 1 {
		t.Fatalf("repeated success wrote extra node.healthy audit: %d", n)
	}
}

func TestHealthPollCircuitOpenDoesNotChangeFailureCounter(t *testing.T) {
	e := newEnv(t)
	node := e.addNode("rivendell", "Rivendell", "DE", false, "healthy", capDirect("hy2", 500))
	ctx := context.Background()
	closedURL := fmt.Sprintf("http://127.0.0.1:%d", closedLocalTCPPort(t))
	setNodeGateURL(t, e, node.ID, closedURL)

	// two failures (< threshold) stay healthy
	for i := 0; i < e.cfg.Gate.HealthFailureThreshold-1; i++ {
		if _, err := e.app.HealthCheckOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := e.st.GetNode(ctx, node.ID)
	if got.Health != "healthy" || !got.GateReachable {
		t.Fatalf("transient failures degraded node: %+v", got)
	}

	// circuit_open не накручивает счётчик (иначе 3-й сбой) и не сбрасывает его.
	e.app.Gate.Breaker(node.ID).ForceOpen()
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ = e.st.GetNode(ctx, node.ID)
	if got.Health != "healthy" || !got.GateReachable {
		t.Fatalf("circuit_open must not mark healthy node unhealthy: %+v", got)
	}
	if got.LastErrorClass != "circuit_open" {
		t.Fatalf("circuit_open not recorded: %+v", got)
	}
	if n := countString(e.auditActions(), "node.unreachable"); n != 0 {
		t.Fatalf("circuit_open wrote node.unreachable audit: %d", n)
	}

	// Следующий реальный сбой после сброса breaker — уже N-й накопленный.
	e.app.Gate.ResetNode(node.ID)
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ = e.st.GetNode(ctx, node.ID)
	if got.Health != "unhealthy" || got.GateReachable {
		t.Fatalf("circuit_open reset failure counter; node still healthy: %+v", got)
	}
	if n := countString(e.auditActions(), "node.unreachable"); n != 1 {
		t.Fatalf("node.unreachable audits = %d, want 1", n)
	}
}

func TestHandleGateFailureDebouncesRetryableErrors(t *testing.T) {
	e := newEnv(t)
	node := e.addNode("rivendell", "Rivendell", "DE", false, "healthy", capDirect("hy2", 500))
	ctx := context.Background()
	err := &gate.TransportError{Class: "connect_failed"}
	for i := 1; i < e.cfg.Gate.HealthFailureThreshold; i++ {
		e.app.handleGateFailure(ctx, node, err, "reconcile")
		got, _ := e.st.GetNode(ctx, node.ID)
		if got.Health != "healthy" || !got.GateReachable {
			t.Fatalf("handleGateFailure transient %d marked unhealthy: %+v", i, got)
		}
		if n := countString(e.auditActions(), "node.unreachable"); n != 0 {
			t.Fatalf("transient handleGateFailure audit = %d", n)
		}
	}
	e.app.handleGateFailure(ctx, node, err, "reconcile")
	got, _ := e.st.GetNode(ctx, node.ID)
	if got.Health != "unhealthy" || got.GateReachable {
		t.Fatalf("threshold handleGateFailure not unhealthy: %+v", got)
	}
	if n := countString(e.auditActions(), "node.unreachable"); n != 1 {
		t.Fatalf("node.unreachable audits = %d, want 1", n)
	}
	// host_key_mismatch по-прежнему немедленный и отдельный аудит.
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	bree, _ := e.st.GetNodeBySlug(ctx, "bree")
	e.app.handleGateFailure(ctx, bree, &gate.TransportError{Class: "host_key_mismatch"}, "reconcile")
	got, _ = e.st.GetNode(ctx, bree.ID)
	if got.Health != "unhealthy" || got.LastErrorClass != "host_key_mismatch" {
		t.Fatalf("host key mismatch not immediate: %+v", got)
	}
	if n := countString(e.auditActions(), "node.host_key_changed"); n != 1 {
		t.Fatalf("node.host_key_changed audits = %d, want 1", n)
	}
	// circuit_open не меняет состояние и счётчики.
	before, _ := e.st.GetNode(ctx, bree.ID)
	e.app.handleGateFailure(ctx, bree, &gate.TransportError{Class: "circuit_open"}, "reconcile")
	after, _ := e.st.GetNode(ctx, bree.ID)
	if after.Health != before.Health || after.LastErrorClass != before.LastErrorClass {
		t.Fatalf("circuit_open changed node: before=%+v after=%+v", before, after)
	}
}
