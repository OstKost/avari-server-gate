package http

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"avari-server-gate/internal/service"
)

type httpAWGModesRunner struct {
	mu        sync.Mutex
	available bool
	split     map[string]bool
	live      map[string]bool
}

func (r *httpAWGModesRunner) Run(_ context.Context, stdin, name string, args ...string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch name {
	case "nft":
		if strings.Join(args, " ") == "-j -n list set inet avari_cascade awg_split_clients" {
			if !r.available {
				return "", fmt.Errorf("set unavailable")
			}
			elems := make([]any, 0, len(r.split))
			keys := make([]string, 0, len(r.split))
			for ip := range r.split {
				keys = append(keys, ip)
			}
			sort.Strings(keys)
			for _, ip := range keys {
				elems = append(elems, ip)
			}
			raw, _ := json.Marshal(map[string]any{"nftables": []any{
				map[string]any{"set": map[string]any{
					"family": "inet", "table": "avari_cascade", "name": "awg_split_clients",
					"type": "ipv4_addr", "elem": elems,
				}},
			}})
			return string(raw), nil
		}
		if len(args) == 2 && args[0] == "-f" && args[1] == "-" {
			if !r.available {
				return "", fmt.Errorf("set unavailable")
			}
			next := map[string]bool{}
			for _, rawLine := range strings.Split(stdin, "\n") {
				line := strings.TrimSpace(rawLine)
				if line == "" {
					continue
				}
				if line == "flush set inet avari_cascade awg_split_clients" {
					next = map[string]bool{}
					continue
				}
				if strings.HasPrefix(line, "add element inet avari_cascade awg_split_clients { ") && strings.HasSuffix(line, " }") {
					body := strings.TrimSuffix(strings.TrimPrefix(line, "add element inet avari_cascade awg_split_clients { "), " }")
					for _, ip := range strings.Split(body, ",") {
						if ip = strings.TrimSpace(ip); ip != "" {
							next[ip] = true
						}
					}
					continue
				}
				return "", fmt.Errorf("unexpected nft line %q", line)
			}
			r.split = next
			return "", nil
		}
		return "", fmt.Errorf("unexpected nft command %v", args)
	case "awg":
		if len(args) >= 4 && args[0] == "set" && args[2] == "peer" {
			pub := args[3]
			removed := false
			for _, arg := range args[4:] {
				if arg == "remove" {
					removed = true
				}
			}
			if removed {
				delete(r.live, pub)
			} else {
				r.live[pub] = true
			}
			return "", nil
		}
		if len(args) >= 2 && args[0] == "show" && args[1] == "peers" {
			keys := make([]string, 0, len(r.live))
			for pub := range r.live {
				keys = append(keys, pub)
			}
			sort.Strings(keys)
			return strings.Join(keys, "\n"), nil
		}
	}
	return "", fmt.Errorf("unexpected command %s %v", name, args)
}

func TestHTTP_AWGCascadeModesCapabilityContractAndProfile(t *testing.T) {
	srv, old, token := setupTestServer(t)
	dir := t.TempDir()
	cfg := service.DefaultCredentialNodeConfig()
	cfg.Domain = "entry.example.test"
	cfg.AWGConfigPath = filepath.Join(dir, "awg0.conf")
	cfg.AWGInterface = "awg0"
	cfg.AWGModesMarkerPath = filepath.Join(dir, "awg-modes.enabled")
	serverKey := base64.StdEncoding.EncodeToString(bytesRepeat(7))
	initial := "[Interface]\nPrivateKey = " + serverKey + "\nAddress = 10.66.66.1/24\nListenPort = 51820\nJc = 4\n\n"
	if err := os.WriteFile(cfg.AWGConfigPath, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.AWGModesMarkerPath, []byte("{}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runner := &httpAWGModesRunner{available: true, split: map[string]bool{}, live: map[string]bool{}}
	svc := service.NewCredentialService(
		service.NewCredentialStore(filepath.Join(dir, "credentials.json")),
		service.NewSystemCredentialAdapters(cfg, runner),
	)
	srv.SetCredentialService(svc)
	baseURL := old.BaseURL

	status, _, body := httpCall(t, baseURL, "GET", "/capabilities", token, "")
	if status != 200 {
		t.Fatalf("capabilities status = %d %s", status, body)
	}
	var caps map[string]int
	decoupleJSON(t, body, &caps)
	if caps["awg_cascade_modes"] != 1 {
		t.Fatalf("awg_cascade_modes capability = %v", caps)
	}

	// Unavailable set removes capability and rejects full create fail-closed.
	runner.mu.Lock()
	runner.available = false
	runner.mu.Unlock()
	status, _, body = httpCall(t, baseURL, "GET", "/capabilities", token, "")
	if status != 200 {
		t.Fatalf("capabilities unavailable status = %d %s", status, body)
	}
	caps = nil
	decoupleJSON(t, body, &caps)
	if _, ok := caps["awg_cascade_modes"]; ok {
		t.Fatalf("capability advertised with unavailable set: %v", caps)
	}
	runner.mu.Lock()
	runner.available = true
	runner.mu.Unlock()

	credID := "0192f0a0-7b3c-7d4e-8f60-000000000901"
	opID := "0192f0a0-7b3c-7d4e-8f60-000000001901"
	createBody := fmt.Sprintf(`{"credential_id":%q,"operation_id":%q,"protocol":"awg","route":"cascade","spec":{"client_ip":"10.66.66.180","cascade_mode":"full"}}`, credID, opID)
	status, _, body = httpCall(t, baseURL, "POST", "/credentials", token, createBody)
	if status != 201 {
		t.Fatalf("create full = %d %s", status, body)
	}
	var created service.CredentialMutationResponse
	decoupleJSON(t, body, &created)
	if created.Credential.Spec.CascadeMode != service.AWGCascadeModeFull {
		t.Fatalf("created spec mode = %+v", created.Credential)
	}

	// Rotate without mode preserves full.
	rotBody := `{"operation_id":"0192f0a0-7b3c-7d4e-8f60-000000001902","expected_revision":1}`
	status, _, body = httpCall(t, baseURL, "POST", "/credentials/"+credID+"/rotate", token, rotBody)
	if status != 200 {
		t.Fatalf("rotate preserve = %d %s", status, body)
	}
	var rotated service.CredentialMutationResponse
	decoupleJSON(t, body, &rotated)
	if rotated.Credential.Spec.CascadeMode != service.AWGCascadeModeFull {
		t.Fatalf("rotate preserve mode = %+v", rotated.Credential)
	}

	// Profile endpoint remains available for AWG cascade full profiles.
	status, _, body = httpCall(t, baseURL, "POST", "/credentials/"+credID+"/secret", token, ``)
	if status != 200 {
		t.Fatalf("secret = %d %s", status, body)
	}
	var profile service.SecretResponse
	decoupleJSON(t, body, &profile)
	if profile.Format != service.ProfileFormatAWGConf || profile.Payload == "" {
		t.Fatalf("profile = %+v", profile)
	}

	// Direct and non-AWG reject cascade_mode.
	badID := "0192f0a0-7b3c-7d4e-8f60-000000000903"
	badOp := "0192f0a0-7b3c-7d4e-8f60-000000001903"
	badBody := fmt.Sprintf(`{"credential_id":%q,"operation_id":%q,"protocol":"awg","route":"direct","spec":{"cascade_mode":"split"}}`, badID, badOp)
	status, _, body = httpCall(t, baseURL, "POST", "/credentials", token, badBody)
	if status != 400 || nestedErrorCode(t, body) != "INVALID_SPEC" {
		t.Fatalf("direct mode rejection = %d %s", status, body)
	}
}

func bytesRepeat(b byte) []byte {
	out := make([]byte, 32)
	for i := range out {
		out[i] = b
	}
	return out
}
