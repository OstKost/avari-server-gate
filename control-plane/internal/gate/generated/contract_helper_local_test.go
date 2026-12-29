package generated_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGeneratedClientContractHelperLocalHTTP(t *testing.T) {
	const token = "synthetic-local-contract-token-123456"
	srv := httptest.NewServer(localGateHTTPHandler(token))
	defer srv.Close()
	if err := exerciseGateContract(context.Background(), srv.URL+"/v1", token); err != nil {
		t.Fatalf("helper contract failed: %v", err)
	}
}

func TestGeneratedClientContractHelperDetectsMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"code":"INTERNAL_ERROR","message":"synthetic failure"}`))
	}))
	defer srv.Close()
	if err := exerciseGateContract(context.Background(), srv.URL+"/v1", "synthetic-local-contract-token"); err == nil {
		t.Fatal("helper accepted a failing Gate endpoint")
	}
	if err := exerciseGateContract(context.Background(), "", ""); err == nil {
		t.Fatal("helper accepted empty base URL/token")
	}
}
