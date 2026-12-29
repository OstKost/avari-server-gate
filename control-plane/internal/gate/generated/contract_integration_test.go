//go:build gate_contract_integration

package generated_test

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestCPGeneratedClientAgainstRealGate is launched by the root Gate
// integration test with an ephemeral loopback httptest URL and a synthetic
// bearer token passed only via the environment.
func TestCPGeneratedClientAgainstRealGate(t *testing.T) {
	baseURL := os.Getenv("AVARI_GATE_HTTP_URL")
	token := os.Getenv("AVARI_GATE_HTTP_TOKEN")
	if baseURL == "" || token == "" {
		t.Fatal("AVARI_GATE_HTTP_URL and AVARI_GATE_HTTP_TOKEN are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := exerciseGateContract(ctx, baseURL, token); err != nil {
		t.Fatal(err)
	}
}
