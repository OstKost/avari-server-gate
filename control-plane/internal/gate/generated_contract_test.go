package gate

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"avari-control-plane/internal/fakegate"
)

func TestClientWrapperGeneratedLifecycleAndFallbacks(t *testing.T) {
	fg := fakegate.New()
	srv := httptest.NewServer(fg.Handler())
	defer srv.Close()
	client := NewClient(&HTTPTransport{MaxBytes: 1 << 20}, Options{RequestTimeout: 2 * time.Second, SecretTimeout: 2 * time.Second}, nil)
	ep := NodeEndpoint{NodeID: "node-wrapper", GateURL: srv.URL, Token: "EXAMPLE_FAKE_TOKEN"}
	ctx := context.Background()

	caps, err := client.Capabilities(ctx, ep)
	if err != nil || caps.CredentialAPI != 1 || caps.HysteriaHTTPAuth != 1 {
		t.Fatalf("capabilities = %+v err=%v", caps, err)
	}
	if _, err := client.Status(ctx, ep); err != nil {
		t.Fatalf("status: %v", err)
	}
	if usage, err := client.GetUsage(ctx, ep); err != nil || usage.ContractVersion != 1 {
		t.Fatalf("usage = %+v err=%v", usage, err)
	}
	if cascades, err := client.GetCascades(ctx, ep); err != nil || len(cascades.Cascades) != 3 {
		t.Fatalf("cascades = %+v err=%v", cascades, err)
	}
	if sw, err := client.SwitchCascade(ctx, ep, "mieru", CascadeSwitchRequest{
		OperationID: "op-switch-wrapper", Version: 1, TargetExit: "exit-wrapper", Force: true,
	}); err != nil || sw.ActiveExit != "exit-wrapper" {
		t.Fatalf("switch = %+v err=%v", sw, err)
	}

	credID := uuid.NewString()
	opID := uuid.NewString()
	label := "Laptop"
	created, err := client.CreateCredential(ctx, ep, CreateCredentialRequest{
		CredentialID: credID, OperationID: opID, Protocol: "awg", Route: "cascade", Label: label,
		Spec: CredentialSpec{Username: "user-1", Listener: "l-1", ClientIP: "10.66.66.130", CascadeMode: "split"},
	})
	if err != nil || created.Credential.CredentialID != credID || created.Credential.Revision != 1 {
		t.Fatalf("create = %+v err=%v", created, err)
	}
	got, err := client.GetCredential(ctx, ep, credID)
	if err != nil || got.CredentialID != credID {
		t.Fatalf("get credential = %+v err=%v", got, err)
	}
	listed, err := client.ListCredentials(ctx, ep, "cursor-1", 25)
	if err != nil || len(listed.Items) != 1 {
		t.Fatalf("list credentials = %+v err=%v", listed, err)
	}
	for _, format := range []string{"", "awg_conf"} {
		secret, err := client.GetSecret(ctx, ep, credID, format)
		if err != nil || secret.Payload == "" || secret.Format != "awg_conf" {
			t.Fatalf("secret format %q = %+v err=%v", format, secret, err)
		}
	}
	rotated, err := client.RotateCredential(ctx, ep, credID, RotateCredentialRequest{
		OperationID: uuid.NewString(), ExpectedRevision: 1, Reason: "rotate", CascadeMode: "full",
	})
	if err != nil || rotated.Credential.Revision != 2 {
		t.Fatalf("rotate = %+v err=%v", rotated, err)
	}
	op, err := client.GetOperation(ctx, ep, opID)
	if err != nil || op.OperationID != opID || op.State != "applied" {
		t.Fatalf("get operation = %+v err=%v", op, err)
	}
	revoked, err := client.RevokeCredential(ctx, ep, credID, RevokeCredentialRequest{
		OperationID: uuid.NewString(), ExpectedRevision: 2, Reason: "revoke",
	})
	if err != nil || revoked.Credential.State != "revoked" {
		t.Fatalf("revoke = %+v err=%v", revoked, err)
	}

	// Non-UUID legacy fixture ids fall back through the same transport/breaker.
	fg.SeedCredential(fakegate.Credential{CredentialID: "legacy-1", Revision: 1, Protocol: "hy2", Route: "direct", Kind: "managed", State: "active", Spec: json.RawMessage(`{}`)})
	legacy, err := client.GetCredential(ctx, ep, "legacy-1")
	if err != nil || legacy.CredentialID != "legacy-1" {
		t.Fatalf("legacy get = %+v err=%v", legacy, err)
	}
	legacySecret, err := client.GetSecret(ctx, ep, "legacy-1", "")
	if err != nil || legacySecret.Format != "hysteria2_uri" {
		t.Fatalf("legacy secret = %+v err=%v", legacySecret, err)
	}
	legacyRotated, err := client.RotateCredential(ctx, ep, "legacy-1", RotateCredentialRequest{
		OperationID: uuid.NewString(), ExpectedRevision: 1,
	})
	if err != nil || legacyRotated.Credential.Revision != 2 {
		t.Fatalf("legacy rotate = %+v err=%v", legacyRotated, err)
	}
	fg.Operations["legacy-op"] = &fakegate.Operation{OperationID: "legacy-op", CredentialID: "legacy-1", Type: "create", State: "applied", CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	legacyOp, err := client.GetOperation(ctx, ep, "legacy-op")
	if err != nil || legacyOp.OperationID != "legacy-op" {
		t.Fatalf("legacy operation = %+v err=%v", legacyOp, err)
	}
	if _, err := client.RevokeCredential(ctx, ep, "legacy-1", RevokeCredentialRequest{
		OperationID: "not-a-uuid", ExpectedRevision: 2,
	}); err != nil {
		t.Fatalf("legacy revoke = %v", err)
	}
	if _, err := client.CreateCredential(ctx, ep, CreateCredentialRequest{
		CredentialID: "legacy-create", OperationID: "legacy-create-op", Protocol: "mieru", Route: "direct",
	}); err != nil {
		t.Fatalf("legacy create = %v", err)
	}

	_, err = client.GetCredential(ctx, ep, uuid.NewString())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 404 || apiErr.Code != "CREDENTIAL_NOT_FOUND" {
		t.Fatalf("expected APIError 404, got %v", err)
	}
}

func TestDecodeResponseErrors(t *testing.T) {
	resp := &http.Response{StatusCode: 400, Header: http.Header{}}
	var out map[string]any
	err := decodeResponse(resp, []byte(`{"error":{"code":"BAD","message":"bad","request_id":"r1"}}`), &out)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "BAD" || apiErr.Message != "bad" || apiErr.RequestID != "r1" {
		t.Fatalf("nested error = %#v", err)
	}
	err = decodeResponse(resp, []byte(`{"code":"FLAT","message":"flat"}`), &out)
	if !errors.As(err, &apiErr) || apiErr.Code != "FLAT" || apiErr.Message != "flat" {
		t.Fatalf("flat error = %#v", err)
	}
	err = decodeResponse(resp, []byte(`not-json`), &out)
	if !errors.As(err, &apiErr) || apiErr.Code != "INTERNAL_ERROR" {
		t.Fatalf("fallback error = %#v", err)
	}
	okResp := &http.Response{StatusCode: 200, Header: http.Header{}}
	err = decodeResponse(okResp, []byte(`not-json`), &out)
	var te *TransportError
	if !errors.As(err, &te) || te.Class != "bad_response" {
		t.Fatalf("bad JSON = %#v", err)
	}
	if err := decodeResponse(okResp, nil, nil); err != nil {
		t.Fatalf("empty nil decode = %v", err)
	}
}

func TestClientGeneratedTransportFailureAndBadResponse(t *testing.T) {
	client := NewClient(&HTTPTransport{MaxBytes: 1 << 20}, Options{RequestTimeout: 50 * time.Millisecond}, nil)
	ep := NodeEndpoint{NodeID: "bad-node", GateURL: "http://127.0.0.1:1"}
	if _, err := client.Capabilities(context.Background(), ep); err == nil {
		t.Fatal("expected connection failure")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`not-json`))
	}))
	defer srv.Close()
	ep.GateURL = srv.URL
	ep.NodeID = "bad-json"
	_, err := client.Capabilities(context.Background(), ep)
	var te *TransportError
	if !errors.As(err, &te) || te.Class != "bad_response" {
		t.Fatalf("expected bad_response, got %v", err)
	}
}

type blockingTransport struct {
	started chan struct{}
	release chan struct{}
}

func (t *blockingTransport) Do(ctx context.Context, node NodeEndpoint, method, path string, body []byte) (*http.Response, []byte, error) {
	if method == http.MethodPost && path == "/v1/credentials" {
		close(t.started)
		select {
		case <-t.release:
			return &http.Response{StatusCode: http.StatusCreated, Header: http.Header{"Content-Type": []string{"application/json"}}}, []byte(`{"credential":{"credential_id":"0192f0a0-7b3c-7d4e-8f60-000000000001","revision":1,"protocol":"hy2","route":"direct","kind":"managed","state":"active","secret_version":1,"spec":{},"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"},"operation":{"operation_id":"0192f0a0-7b3c-7d4e-8f60-000000000002","credential_id":"0192f0a0-7b3c-7d4e-8f60-000000000001","type":"create","state":"applied"}}`), nil
		case <-ctx.Done():
			return nil, nil, &TransportError{Class: "timeout", Err: errors.New("timeout")}
		}
	}
	if method == http.MethodGet && path == "/v1/capabilities" {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}}, []byte(`{"credential_api":1}`), nil
	}
	if method == http.MethodGet && path == "/v1/credentials/legacy-second" {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}}, []byte(`{"credential_id":"legacy-second","revision":1,"protocol":"hy2","route":"direct","kind":"managed","state":"active","secret_version":1,"spec":{},"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}`), nil
	}
	return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{"Content-Type": []string{"application/json"}}}, []byte(`{"error":{"code":"NOT_FOUND","message":"not found"}}`), nil
}

func (t *blockingTransport) Close(string) {}

func TestClientTimeoutStartsAfterConcurrencySlotAcquired(t *testing.T) {
	tr := &blockingTransport{started: make(chan struct{}), release: make(chan struct{})}
	c := NewClient(tr, Options{
		RequestTimeout: 80 * time.Millisecond,
		SecretTimeout:  2 * time.Second,
		MaxConcurrency: 1,
	}, nil)
	ep := NodeEndpoint{NodeID: "timeout-parity"}
	firstErr := make(chan error, 1)
	go func() {
		_, err := c.CreateCredential(context.Background(), ep, CreateCredentialRequest{
			CredentialID: "0192f0a0-7b3c-7d4e-8f60-000000000001",
			OperationID:  "0192f0a0-7b3c-7d4e-8f60-000000000002",
			Protocol:     "hy2",
			Route:        "direct",
		})
		firstErr <- err
	}()
	<-tr.started
	secondErr := make(chan error, 1)
	secondCaps := make(chan *Capabilities, 1)
	go func() {
		caps, err := c.Capabilities(context.Background(), ep)
		secondErr <- err
		secondCaps <- caps
	}()
	time.Sleep(180 * time.Millisecond)
	close(tr.release)
	if err := <-firstErr; err != nil {
		t.Fatalf("first request failed: %v", err)
	}
	select {
	case err := <-secondErr:
		if err != nil {
			t.Fatalf("queued request timed out before receiving slot: %v", err)
		}
		if caps := <-secondCaps; caps == nil || caps.CredentialAPI != 1 {
			t.Fatalf("queued capabilities = %+v", caps)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued request did not complete")
	}
}

func TestManualClientTimeoutStartsAfterConcurrencySlotAcquired(t *testing.T) {
	tr := &blockingTransport{started: make(chan struct{}), release: make(chan struct{})}
	c := NewClient(tr, Options{
		RequestTimeout: 80 * time.Millisecond,
		SecretTimeout:  2 * time.Second,
		MaxConcurrency: 1,
	}, nil)
	ep := NodeEndpoint{NodeID: "manual-timeout-parity"}
	firstErr := make(chan error, 1)
	go func() {
		_, err := c.CreateCredential(context.Background(), ep, CreateCredentialRequest{
			CredentialID: "legacy-timeout-1",
			OperationID:  "legacy-timeout-op",
			Protocol:     "hy2",
			Route:        "direct",
		})
		firstErr <- err
	}()
	<-tr.started
	secondErr := make(chan error, 1)
	secondCred := make(chan *Credential, 1)
	go func() {
		got, err := c.GetCredential(context.Background(), ep, "legacy-second")
		secondErr <- err
		secondCred <- got
	}()
	time.Sleep(180 * time.Millisecond)
	close(tr.release)
	if err := <-firstErr; err != nil {
		t.Fatalf("first manual request failed: %v", err)
	}
	select {
	case err := <-secondErr:
		if err != nil {
			t.Fatalf("queued manual request timed out before receiving slot: %v", err)
		}
		if got := <-secondCred; got == nil || got.CredentialID != "legacy-second" {
			t.Fatalf("queued manual credential = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued manual request did not complete")
	}
}
