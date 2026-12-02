package http

import (
	"avari-server-gate/internal/gateclient"
	"context"
	"net/http"
	"testing"
)

func TestGeneratedOpenAPIClient(t *testing.T) {
	_, old, token := setupTestServer(t)
	c, err := gateclient.NewClientWithResponses(old.BaseURL, gateclient.WithRequestEditorFn(func(ctx context.Context, r *http.Request) error {
		r.Header.Set("Authorization", "Bearer "+token)
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	status, err := c.GetStatusWithResponse(context.Background())
	if err != nil || status.StatusCode() != 200 || status.JSON200 == nil {
		t.Fatalf("generated status request failed: %v", err)
	}
	cfg, err := c.GetConfigWithResponse(context.Background())
	if err != nil || cfg.StatusCode() != 200 || cfg.JSON200 == nil {
		t.Fatalf("generated config request failed: %v", err)
	}
	action := gateclient.ControlServiceJSONRequestBody{Action: gateclient.ServiceControlRequestActionStart}
	result, err := c.ControlServiceWithResponse(context.Background(), action)
	if err != nil || result.StatusCode() != 200 || result.JSON200 == nil {
		t.Fatalf("generated service request failed: %v", err)
	}
}
