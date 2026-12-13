package http

import (
	"avari-server-gate/internal/service"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

type emptyVlessClientsCtrl struct {
	*testVlessCtrl
}

func (m *emptyVlessClientsCtrl) ListVlessClients() ([]string, error) { return nil, nil }
func (m *emptyVlessClientsCtrl) GetVlessClient(string) (*service.VlessClient, error) {
	return nil, nil
}
func (m *emptyVlessClientsCtrl) AddVlessClient(string) (*service.VlessClient, error) {
	return nil, nil
}
func (m *emptyVlessClientsCtrl) DeleteVlessClient(string) error { return nil }

// Empty client inventories must stay JSON arrays as the published schemas
// declare, not become null when a controller returns a nil slice.
func TestEmptyClientListsSerializeAsArrays(t *testing.T) {
	srv, client, token := setupTestServer(t)
	srv.adminSvc.SetAmneziaWGController(&testAmneziaWGCtrl{clients: map[string]*service.AmneziaWGClient{}})
	srv.adminSvc.SetVlessController(&emptyVlessClientsCtrl{testVlessCtrl: &testVlessCtrl{}})

	for _, path := range []string{"/amneziawg/status", "/amneziawg/clients", "/vless/clients"} {
		t.Run(path, func(t *testing.T) {
			req, err := http.NewRequest("GET", client.BaseURL+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status %d: %s", resp.StatusCode, body)
			}
			var payload map[string]json.RawMessage
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Fatal(err)
			}
			if got := string(payload["clients"]); got != "[]" {
				t.Errorf("clients = %s, want []", got)
			}
		})
	}
}
