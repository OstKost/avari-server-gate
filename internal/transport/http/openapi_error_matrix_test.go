package http

import (
	"avari-server-gate/internal/gateclient"
	"avari-server-gate/internal/service"
	"context"
	"net/http"
	"testing"
)

type notFoundVlessCtrl struct {
	*testVlessCtrl
}

func (m *notFoundVlessCtrl) ListVlessClients() ([]string, error) { return []string{}, nil }
func (m *notFoundVlessCtrl) GetVlessClient(string) (*service.VlessClient, error) {
	return nil, service.ErrVlessClientNotFound
}
func (m *notFoundVlessCtrl) AddVlessClient(string) (*service.VlessClient, error) {
	return nil, service.ErrVlessClientNotFound
}
func (m *notFoundVlessCtrl) DeleteVlessClient(string) error {
	return service.ErrVlessClientNotFound
}

// The generated client must expose the documented error matrix as typed
// responses, not only success payloads.
func TestGeneratedClientErrorMatrix(t *testing.T) {
	srv, old, token := setupTestServer(t)
	srv.adminSvc.SetVlessController(&notFoundVlessCtrl{testVlessCtrl: &testVlessCtrl{}})
	c, err := gateclient.NewClientWithResponses(old.BaseURL, gateclient.WithRequestEditorFn(func(ctx context.Context, r *http.Request) error {
		r.Header.Set("Authorization", "Bearer "+token)
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}

	missing, err := c.GetVlessClientsNameWithResponse(context.Background(), "ghost")
	if err != nil {
		t.Fatal(err)
	}
	if missing.StatusCode() != http.StatusNotFound || missing.JSON404 == nil || missing.JSON404.Code != "NOT_FOUND" {
		t.Errorf("VLESS client 404 not parsed: status=%d body=%s", missing.StatusCode(), missing.Body)
	}

	deleted, err := c.DeleteVlessClientsNameWithResponse(context.Background(), "ghost")
	if err != nil {
		t.Fatal(err)
	}
	if deleted.StatusCode() != http.StatusNotFound || deleted.JSON404 == nil {
		t.Errorf("VLESS delete 404 not parsed: status=%d body=%s", deleted.StatusCode(), deleted.Body)
	}

	commit, err := c.CommitVlessMigrationWithResponse(context.Background(), gateclient.CommitVlessMigrationJSONRequestBody{PlanId: "example"})
	if err != nil {
		t.Fatal(err)
	}
	if commit.StatusCode() != http.StatusServiceUnavailable || commit.JSON503 == nil || commit.JSON503.Code != "MIGRATION_DISABLED" {
		t.Errorf("migration commit 503 not parsed: status=%d body=%s", commit.StatusCode(), commit.Body)
	}

	bundle, err := c.PostProfilesExportBundleWithResponse(context.Background(), gateclient.PostProfilesExportBundleJSONRequestBody{
		Username: "ghost",
		Password: "irrelevant",
	})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.StatusCode() != http.StatusBadRequest || bundle.JSON400 == nil || bundle.JSON400.Code != "EXPORT_FAILED" {
		t.Errorf("export-bundle 400 not parsed: status=%d body=%s", bundle.StatusCode(), bundle.Body)
	}
}
