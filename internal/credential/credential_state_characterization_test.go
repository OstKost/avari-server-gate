package credential

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestCredentialStatePersistsSecretIn0600FileAndRedactsAPISurfaces(t *testing.T) {
	svc, adapter, store := setupCredentialService(t)
	ctx := context.Background()
	req := createReq(70, CredentialProtocolHy2, CredentialRouteDirect)

	created, replay, err := svc.CreateCredential(ctx, req)
	if err != nil || replay {
		t.Fatalf("CreateCredential replay=%v err=%v", replay, err)
	}
	secret := adapter.applied[req.CredentialID].Secret.Password
	if secret == "" {
		t.Fatal("created credential has empty secret")
	}
	path := store.Path()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatalf("credential state info = %v, %v; want regular 0600", info, err)
	}
	lockInfo, err := os.Lstat(path + ".lock")
	if err != nil || !lockInfo.Mode().IsRegular() || lockInfo.Mode().Perm() != 0600 {
		t.Fatalf("credential lock info = %v, %v; want regular 0600", lockInfo, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), secret) {
		t.Fatal("state file does not contain persisted secret material")
	}
	var envelope credentialStateEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("decode state envelope: %v", err)
	}
	if len(envelope.State.Credentials) != 1 || envelope.State.Credentials[0].Secret.Password != secret {
		t.Fatalf("persisted credential count = %d, secret match = %v; want 1 credential with persisted secret",
			len(envelope.State.Credentials),
			len(envelope.State.Credentials) == 1 && envelope.State.Credentials[0].Secret.Password == secret,
		)
	}

	restarted := NewCredentialService(NewCredentialStore(path), svc.adapters)
	cred, err := restarted.GetCredential(req.CredentialID)
	if err != nil || cred.CredentialID != req.CredentialID {
		credID := ""
		if cred != nil {
			credID = cred.CredentialID
		}
		t.Fatalf("restart GetCredential id=%q, want %q: %v", credID, req.CredentialID, err)
	}
	secretResp, err := restarted.GetSecret(ctx, req.CredentialID, SecretRequest{})
	if err != nil {
		t.Fatalf("restart GetSecret: %v", err)
	}
	if secretResp == nil || !strings.Contains(secretResp.Payload, secret) {
		t.Fatal("restart GetSecret payload does not contain the persisted secret")
	}
	list, err := restarted.ListCredentials(CredentialListFilter{})
	if err != nil || list == nil || len(list.Items) != 1 || list.Items[0].CredentialID != req.CredentialID {
		count := -1
		credID := ""
		if list != nil {
			count = len(list.Items)
			if count > 0 {
				credID = list.Items[0].CredentialID
			}
		}
		t.Fatalf("restart ListCredentials count=%d id=%q, want 1 item %q: %v", count, credID, req.CredentialID, err)
	}
	op, err := restarted.GetOperation(req.OperationID)
	if err != nil || op == nil || op.OperationID != req.OperationID {
		opID := ""
		if op != nil {
			opID = op.OperationID
		}
		t.Fatalf("restart GetOperation id=%q, want %q: %v", opID, req.OperationID, err)
	}

	assertRedacted := func(label string, value any) {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("marshal %s: %v", label, err)
		}
		text := string(data)
		if strings.Contains(text, secret) {
			t.Fatalf("%s leaked secret value", label)
		}
		for _, marker := range []string{`"secret"`, `"password"`, `"private_key"`, `"preshared_key"`} {
			if strings.Contains(text, marker) {
				t.Fatalf("%s exposes secret field marker %s", label, marker)
			}
		}
	}
	assertRedacted("create response", created)
	assertRedacted("get response", cred)
	assertRedacted("list response", list)
	assertRedacted("operation response", op)
}
