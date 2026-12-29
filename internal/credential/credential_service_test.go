package credential

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func testCredUUID(n int) string {
	return fmt.Sprintf("0192f0a0-7b3c-7d4e-8f60-%012x", n)
}

type fakeCredentialAdapter struct {
	mu        sync.Mutex
	applied   map[string]credentialRecord
	applyErr  error
	removeErr error
	applyN    int64
	removeN   int64
}

func newFakeCredentialAdapter() *fakeCredentialAdapter {
	return &fakeCredentialAdapter{applied: make(map[string]credentialRecord)}
}

func (f *fakeCredentialAdapter) Apply(_ context.Context, rec credentialRecord, previous *credentialRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	atomic.AddInt64(&f.applyN, 1)
	if f.applyErr != nil {
		return f.applyErr
	}
	f.applied[rec.CredentialID] = cloneCredentialRecord(rec)
	return nil
}

func (f *fakeCredentialAdapter) Remove(_ context.Context, rec credentialRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	atomic.AddInt64(&f.removeN, 1)
	if f.removeErr != nil {
		return f.removeErr
	}
	delete(f.applied, rec.CredentialID)
	return nil
}

func (f *fakeCredentialAdapter) RenderSecret(rec credentialRecord, format ProfileFormat) (*SecretResponse, error) {
	switch rec.Protocol {
	case CredentialProtocolAWG:
		if format == "" {
			format = ProfileFormatAWGConf
		}
		if format != ProfileFormatAWGConf {
			return nil, ErrCredentialInvalid
		}
		return &SecretResponse{Format: format, ContentType: "text/plain; charset=utf-8", Payload: "fake-awg " + rec.Secret.PrivateKey + " " + rec.Spec.ClientIP}, nil
	case CredentialProtocolHy2:
		if format == "" {
			format = ProfileFormatHysteria2URI
		}
		if format != ProfileFormatHysteria2URI && format != ProfileFormatHysteria2YAML {
			return nil, ErrCredentialInvalid
		}
		return &SecretResponse{Format: format, ContentType: "text/plain; charset=utf-8", Payload: "fake-hy2 " + rec.Secret.Password}, nil
	default:
		if format == "" {
			format = ProfileFormatMieruJSON
		}
		if format != ProfileFormatMieruJSON {
			return nil, ErrCredentialInvalid
		}
		return &SecretResponse{Format: format, ContentType: "application/json", Payload: "fake-mieru " + rec.Secret.Password}, nil
	}
}

func setupCredentialService(t *testing.T) (*CredentialService, *fakeCredentialAdapter, *CredentialStore) {
	t.Helper()
	store := NewCredentialStore(filepath.Join(t.TempDir(), "credentials.json"))
	adapter := newFakeCredentialAdapter()
	adapters := &CredentialAdapters{}
	for _, proto := range []CredentialProtocol{CredentialProtocolMieru, CredentialProtocolHy2, CredentialProtocolAWG} {
		for _, route := range []CredentialRoute{CredentialRouteDirect, CredentialRouteCascade} {
			adapters.Register(proto, route, adapter)
		}
	}
	svc := NewCredentialService(store, adapters)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	svc.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(time.Second)
		return now
	}
	return svc, adapter, store
}

func createReq(n int, proto CredentialProtocol, route CredentialRoute) CreateCredentialRequest {
	return CreateCredentialRequest{
		CredentialID: testCredUUID(n),
		OperationID:  testCredUUID(100000 + n),
		Protocol:     proto,
		Route:        route,
	}
}

func TestCredentialStoreRoundTripRestartAndSafety(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "credentials.json")
	store := NewCredentialStore(path)
	loaded, err := store.Load()
	if err != nil || loaded.Generation != 0 || len(loaded.Credentials) != 0 {
		t.Fatalf("empty load = %+v, %v", loaded, err)
	}

	svc, adapter, _ := setupCredentialService(t)
	// Replace store with the explicit path above to test file layout.
	svc.store = store
	created, replay, err := svc.CreateCredential(context.Background(), createReq(1, CredentialProtocolMieru, CredentialRouteDirect))
	if err != nil || replay || created.Credential.Revision != 1 {
		t.Fatalf("create = %+v replay=%v err=%v", created, replay, err)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != 0600 || !info.Mode().IsRegular() {
		t.Fatalf("state permissions = %v, %v", info, err)
	}
	lockInfo, err := os.Lstat(path + ".lock")
	if err != nil || lockInfo.Mode().Perm() != 0600 {
		t.Fatalf("lock permissions = %v, %v", lockInfo, err)
	}
	// The local store must contain secret material (0600), but API metadata must not.
	if len(adapter.applied) != 1 {
		t.Fatalf("adapter did not apply credential")
	}

	restarted := NewCredentialService(NewCredentialStore(path), svc.adapters)
	cred, err := restarted.GetCredential(created.Credential.CredentialID)
	if err != nil || cred.CredentialID != created.Credential.CredentialID || cred.Revision != 1 {
		t.Fatalf("restart get = %+v, %v", cred, err)
	}
	op, err := restarted.GetOperation(created.Operation.OperationID)
	if err != nil || op.State != CredentialOperationApplied || op.RevisionAfter == nil || *op.RevisionAfter != 1 {
		t.Fatalf("restart operation = %+v, %v", op, err)
	}
	rawMeta, _ := json.Marshal(cred)
	if strings.Contains(string(rawMeta), `"secret":`) || strings.Contains(string(rawMeta), "password") || strings.Contains(string(rawMeta), "private_key") || strings.Contains(string(rawMeta), "preshared") {
		t.Fatalf("metadata leaked secret field: %s", rawMeta)
	}

	// Tampered checksum is rejected.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var env credentialStateEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	env.State.Generation = 9
	tampered, _ := json.Marshal(env)
	if err := os.WriteFile(path, tampered, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.GetCredential(created.Credential.CredentialID); !errors.Is(err, ErrCredentialInternal) && !errors.Is(err, ErrCredentialStateCorrupt) {
		t.Fatalf("corrupt file err = %v", err)
	}
	_ = os.WriteFile(path, raw, 0600)

	// Insecure permissions and symlinks are rejected.
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewCredentialStore(path).Load(); !errors.Is(err, ErrCredentialStateUnsafe) {
		t.Fatalf("insecure load = %v", err)
	}
	_ = os.Chmod(path, 0600)
	target := filepath.Join(t.TempDir(), "target.json")
	_ = os.WriteFile(target, raw, 0600)
	link := filepath.Join(t.TempDir(), "credentials.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := NewCredentialStore(link).Load(); !errors.Is(err, ErrCredentialStateUnsafe) {
		t.Fatalf("symlink load = %v", err)
	}
	if _, err := NewCredentialStore("relative/credentials.json").Load(); !errors.Is(err, ErrCredentialStateUnsafe) {
		t.Fatalf("relative path load = %v", err)
	}

	// Stale generation is rejected independently of the lock.
	stateBeforeLock, _ := store.Load()
	if _, err := store.Update(stateBeforeLock.Generation+1, func(*credentialState) error { return nil }); !errors.Is(err, ErrCredentialStateConflict) {
		t.Fatalf("stale generation accepted: %v", err)
	}

	// Busy lock is rejected like the cascade store.
	lock, err := os.OpenFile(path+".lock", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		t.Fatal(err)
	}
	state, _ := store.Load()
	if _, err := store.Update(state.Generation, func(*credentialState) error { return nil }); !errors.Is(err, ErrCredentialStateBusy) {
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		lock.Close()
		t.Fatalf("busy lock = %v", err)
	}
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	lock.Close()
}

func TestCredentialLifecycleIdempotencyRevisionConflictsAndBreakglass(t *testing.T) {
	svc, adapter, _ := setupCredentialService(t)
	ctx := context.Background()
	req := createReq(2, CredentialProtocolAWG, CredentialRouteDirect)
	created, replay, err := svc.CreateCredential(ctx, req)
	if err != nil || replay {
		t.Fatalf("create = %+v replay=%v err=%v", created, replay, err)
	}
	if created.Credential.Spec.ClientIP != "10.66.66.32" || created.Credential.Kind != CredentialKindManaged || created.Credential.State != CredentialStateActive {
		t.Fatalf("created credential = %+v", created.Credential)
	}
	if created.Operation.State != CredentialOperationApplied || created.Operation.RevisionAfter == nil || *created.Operation.RevisionAfter != 1 {
		t.Fatalf("created operation = %+v", created.Operation)
	}
	appliesBefore := atomic.LoadInt64(&adapter.applyN)

	// Lost-reply style retry: same credential_id + operation_id + body => replay, no re-apply.
	replayed, replay, err := svc.CreateCredential(ctx, req)
	if err != nil || !replay || replayed.Credential.CredentialID != req.CredentialID {
		t.Fatalf("replay = %+v replay=%v err=%v", replayed, replay, err)
	}
	if atomic.LoadInt64(&adapter.applyN) != appliesBefore {
		t.Fatal("idempotent replay re-applied adapter")
	}
	// Same credential_id with another operation_id conflicts.
	conflictReq := req
	conflictReq.OperationID = testCredUUID(100099)
	if _, _, err := svc.CreateCredential(ctx, conflictReq); !errors.Is(err, ErrCredentialConflict) {
		t.Fatalf("credential conflict = %v", err)
	}
	// Same operation_id with different body conflicts.
	diffBody := req
	diffBody.Spec = CredentialSpec{ClientIP: "10.66.66.40"}
	if _, _, err := svc.CreateCredential(ctx, diffBody); !errors.Is(err, ErrCredentialConflict) {
		t.Fatalf("operation conflict = %v", err)
	}
	// Explicit reserved or out-of-pool IP is rejected.
	for _, bad := range []string{"10.66.66.1", "10.66.66.11", "10.66.66.21", "10.66.66.22", "10.66.66.200", "10.66.66.128", "10.66.66.31", "10.66.66.240"} {
		badReq := createReq(50+len(bad), CredentialProtocolAWG, CredentialRouteDirect)
		badReq.Spec.ClientIP = bad
		if _, _, err := svc.CreateCredential(ctx, badReq); !errors.Is(err, ErrCredentialInvalidSpec) {
			t.Fatalf("bad client_ip %s = %v", bad, err)
		}
	}
	// Missing required field / unknown protocol values.
	if _, _, err := svc.CreateCredential(ctx, CreateCredentialRequest{}); !errors.Is(err, ErrCredentialInvalid) {
		t.Fatalf("empty create = %v", err)
	}
	badProto := createReq(70, CredentialProtocol("vless"), CredentialRouteDirect)
	if _, _, err := svc.CreateCredential(ctx, badProto); !errors.Is(err, ErrCredentialProtocolUnsupport) {
		t.Fatalf("unsupported protocol = %v", err)
	}

	// List/get do not expose secrets; filters work.
	list, err := svc.ListCredentials(CredentialListFilter{})
	if err != nil || len(list.Items) != 1 || list.Items[0].CredentialID != req.CredentialID {
		t.Fatalf("list = %+v, %v", list, err)
	}
	rawList, _ := json.Marshal(list)
	if strings.Contains(string(rawList), "password") || strings.Contains(string(rawList), "private_key") || strings.Contains(string(rawList), "preshared") {
		t.Fatalf("list leaked secret material: %s", rawList)
	}
	secret, err := svc.GetSecret(ctx, req.CredentialID, SecretRequest{})
	if err != nil || secret.Format != ProfileFormatAWGConf || !strings.Contains(secret.Payload, "10.66.66.32") {
		t.Fatalf("secret = %+v, %v", secret, err)
	}
	// Incompatible format is validation error.
	if _, err := svc.GetSecret(ctx, req.CredentialID, SecretRequest{Format: ProfileFormatMieruJSON}); !errors.Is(err, ErrCredentialInvalid) {
		t.Fatalf("incompatible format = %v", err)
	}

	// Rotation: optimistic concurrency.
	if _, _, err := svc.RotateCredential(ctx, req.CredentialID, RotateCredentialRequest{OperationID: testCredUUID(100200), ExpectedRevision: 2}); !errors.Is(err, ErrCredentialRevisionConflict) {
		t.Fatalf("stale rotate = %v", err)
	}
	oldSecret, _ := svc.GetSecret(ctx, req.CredentialID, SecretRequest{})
	rotReq := RotateCredentialRequest{OperationID: testCredUUID(100201), ExpectedRevision: 1}
	rotated, replay, err := svc.RotateCredential(ctx, req.CredentialID, rotReq)
	if err != nil || replay || rotated.Credential.Revision != 2 || rotated.Credential.SecretVersion != 2 {
		t.Fatalf("rotate = %+v replay=%v err=%v", rotated, replay, err)
	}
	newSecret, err := svc.GetSecret(ctx, req.CredentialID, SecretRequest{})
	if err != nil || newSecret.Payload == oldSecret.Payload {
		t.Fatalf("rotate did not invalidate old secret: %+v %v", newSecret, err)
	}
	// Rotation replay returns stored result without another apply.
	appliesAfterRotate := atomic.LoadInt64(&adapter.applyN)
	if _, replay, err := svc.RotateCredential(ctx, req.CredentialID, rotReq); err != nil || !replay {
		t.Fatalf("rotate replay = %v", err)
	}
	if atomic.LoadInt64(&adapter.applyN) != appliesAfterRotate {
		t.Fatal("rotate replay re-applied adapter")
	}
	// Reusing rotate operation_id with different expected revision conflicts.
	badReplay := rotReq
	badReplay.ExpectedRevision = 2
	if _, _, err := svc.RotateCredential(ctx, req.CredentialID, badReplay); !errors.Is(err, ErrCredentialConflict) {
		t.Fatalf("rotate op conflict = %v", err)
	}

	// Revoke: optimistic concurrency and confirmation.
	if _, _, err := svc.RevokeCredential(ctx, req.CredentialID, RevokeCredentialRequest{OperationID: testCredUUID(100300), ExpectedRevision: 1}); !errors.Is(err, ErrCredentialRevisionConflict) {
		t.Fatalf("stale revoke = %v", err)
	}
	revokeReq := RevokeCredentialRequest{OperationID: testCredUUID(100301), ExpectedRevision: 2}
	revoked, _, err := svc.RevokeCredential(ctx, req.CredentialID, revokeReq)
	if err != nil || revoked.Credential.State != CredentialStateRevoked || revoked.Credential.Revision != 3 {
		t.Fatalf("revoke = %+v, %v", revoked, err)
	}
	if _, ok := adapter.applied[req.CredentialID]; ok {
		t.Fatal("adapter still has revoked credential")
	}
	if _, err := svc.GetSecret(ctx, req.CredentialID, SecretRequest{}); !errors.Is(err, ErrCredentialSecretUnavailable) {
		t.Fatalf("revoked secret = %v", err)
	}
	if _, _, err := svc.RotateCredential(ctx, req.CredentialID, RotateCredentialRequest{OperationID: testCredUUID(100302), ExpectedRevision: 3}); !errors.Is(err, ErrCredentialConflict) {
		t.Fatalf("rotate revoked = %v", err)
	}
	if _, _, err := svc.RevokeCredential(ctx, req.CredentialID, RevokeCredentialRequest{OperationID: testCredUUID(100303), ExpectedRevision: 3}); !errors.Is(err, ErrCredentialConflict) {
		t.Fatalf("revoke revoked new op = %v", err)
	}
	// Same revoke operation_id replay returns saved result.
	if replayRevoked, replay, err := svc.RevokeCredential(ctx, req.CredentialID, revokeReq); err != nil || !replay || replayRevoked.Credential.State != CredentialStateRevoked {
		t.Fatalf("revoke replay = %+v replay=%v err=%v", replayRevoked, replay, err)
	}

	// Breakglass: reserved credential outside API, one per node, ignored by CP filters.
	bgID := testCredUUID(900)
	if _, err := svc.SeedBreakglass(BreakglassSeed{
		CredentialID: bgID, Protocol: CredentialProtocolAWG, Route: CredentialRouteDirect,
		Spec:   CredentialSpec{Username: "breakglass", ClientIP: "10.66.66.11"},
		Secret: &BreakglassSecret{PrivateKey: base64.StdEncoding.EncodeToString(make([]byte, 32)), PresharedKey: base64.StdEncoding.EncodeToString(make([]byte, 32))},
	}); err != nil {
		t.Fatalf("seed breakglass: %v", err)
	}
	// Same breakglass seed is idempotent; second breakglass conflicts.
	if _, err := svc.SeedBreakglass(BreakglassSeed{CredentialID: bgID, Protocol: CredentialProtocolAWG, Route: CredentialRouteDirect, Spec: CredentialSpec{ClientIP: "10.66.66.11"}}); err != nil {
		t.Fatalf("repeat breakglass: %v", err)
	}
	if _, err := svc.SeedBreakglass(BreakglassSeed{CredentialID: testCredUUID(901), Protocol: CredentialProtocolMieru, Route: CredentialRouteDirect}); !errors.Is(err, ErrCredentialConflict) {
		t.Fatalf("second breakglass = %v", err)
	}
	managedList, err := svc.ListCredentials(CredentialListFilter{Kind: CredentialKindManaged})
	if err != nil || len(managedList.Items) != 1 || managedList.Items[0].CredentialID == bgID {
		t.Fatalf("managed list = %+v, %v", managedList, err)
	}
	bgList, err := svc.ListCredentials(CredentialListFilter{Kind: CredentialKindBreakglass})
	if err != nil || len(bgList.Items) != 1 || bgList.Items[0].Kind != CredentialKindBreakglass {
		t.Fatalf("breakglass list = %+v, %v", bgList, err)
	}
	if bg, err := svc.GetCredential(bgID); err != nil || bg.Kind != CredentialKindBreakglass {
		t.Fatalf("breakglass get = %+v, %v", bg, err)
	}
	if _, _, err := svc.RotateCredential(ctx, bgID, RotateCredentialRequest{OperationID: testCredUUID(100400), ExpectedRevision: 1}); !errors.Is(err, ErrCredentialConflict) {
		t.Fatalf("rotate breakglass = %v", err)
	}
	if _, _, err := svc.RevokeCredential(ctx, bgID, RevokeCredentialRequest{OperationID: testCredUUID(100401), ExpectedRevision: 1}); !errors.Is(err, ErrCredentialConflict) {
		t.Fatalf("revoke breakglass = %v", err)
	}
	if _, err := svc.GetSecret(ctx, bgID, SecretRequest{}); !errors.Is(err, ErrCredentialSecretUnavailable) {
		t.Fatalf("secret breakglass = %v", err)
	}
}

func TestCredentialApplyFailureRollbackAndFailedJournal(t *testing.T) {
	svc, adapter, _ := setupCredentialService(t)
	ctx := context.Background()
	req := createReq(3, CredentialProtocolHy2, CredentialRouteDirect)
	adapter.applyErr = errors.New("synthetic apply failure")
	if _, _, err := svc.CreateCredential(ctx, req); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("create apply failure = %v", err)
	}
	if _, err := svc.GetCredential(req.CredentialID); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("partial credential after apply failure = %v", err)
	}
	op, err := svc.GetOperation(req.OperationID)
	if err != nil || op.State != CredentialOperationFailed || op.Error == nil || op.Error.Code != "APPLY_FAILED" {
		t.Fatalf("failed operation = %+v, %v", op, err)
	}
	// Replaying a failed operation returns APPLY_FAILED without re-applying.
	adapter.applyErr = nil
	if _, _, err := svc.CreateCredential(ctx, req); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("failed op replay = %v", err)
	}
	// A new operation_id may retry creation because no partial credential exists.
	req.OperationID = testCredUUID(100500)
	created, _, err := svc.CreateCredential(ctx, req)
	if err != nil {
		t.Fatalf("retry create = %v", err)
	}

	// Rotate failure keeps old revision and secret.
	oldSecret, _ := svc.GetSecret(ctx, req.CredentialID, SecretRequest{})
	adapter.applyErr = errors.New("synthetic rotate failure")
	rotReq := RotateCredentialRequest{OperationID: testCredUUID(100501), ExpectedRevision: 1}
	if _, _, err := svc.RotateCredential(ctx, req.CredentialID, rotReq); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("rotate failure = %v", err)
	}
	after, _ := svc.GetCredential(req.CredentialID)
	if after.Revision != created.Credential.Revision || after.SecretVersion != created.Credential.SecretVersion {
		t.Fatalf("failed rotate changed credential: %+v", after)
	}
	newSecret, _ := svc.GetSecret(ctx, req.CredentialID, SecretRequest{})
	if newSecret.Payload != oldSecret.Payload {
		t.Fatal("failed rotate changed secret")
	}
	adapter.applyErr = nil

	// Revoke failure leaves credential active with secret available.
	adapter.removeErr = errors.New("synthetic remove failure")
	revokeReq := RevokeCredentialRequest{OperationID: testCredUUID(100502), ExpectedRevision: 1}
	if _, _, err := svc.RevokeCredential(ctx, req.CredentialID, revokeReq); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("revoke failure = %v", err)
	}
	active, _ := svc.GetCredential(req.CredentialID)
	if active.State != CredentialStateActive {
		t.Fatalf("failed revoke changed state: %+v", active)
	}
	if _, err := svc.GetSecret(ctx, req.CredentialID, SecretRequest{}); err != nil {
		t.Fatalf("secret unavailable after failed revoke: %v", err)
	}
}

func TestCredentialLostReplyRestartAndConcurrentIdempotency(t *testing.T) {
	svc, adapter, store := setupCredentialService(t)
	ctx := context.Background()

	// Persisted write with lost reply: the caller sees an error, restart sees the credential.
	store.fault = func(stage string) error {
		if stage == "after_write" {
			return errors.New("synthetic lost reply")
		}
		return nil
	}
	req := createReq(4, CredentialProtocolMieru, CredentialRouteDirect)
	if _, _, err := svc.CreateCredential(ctx, req); !errors.Is(err, ErrCredentialStateAfterCommit) {
		t.Fatalf("lost reply create = %v", err)
	}
	store.fault = nil
	if _, ok := adapter.applied[req.CredentialID]; !ok {
		t.Fatal("adapter apply was rolled back despite persisted state")
	}
	// Restart Gate from the same store path.
	restarted := NewCredentialService(NewCredentialStore(store.Path()), svc.adapters)
	if _, err := restarted.GetCredential(req.CredentialID); err != nil {
		t.Fatalf("restart missing credential: %v", err)
	}
	if op, err := restarted.GetOperation(req.OperationID); err != nil || op.State != CredentialOperationApplied {
		t.Fatalf("restart operation = %+v, %v", op, err)
	}
	// Lost-reply retry returns the existing credential and does not duplicate/apply.
	appliesBefore := atomic.LoadInt64(&adapter.applyN)
	replayResp, replay, err := restarted.CreateCredential(ctx, req)
	if err != nil || !replay || replayResp.Credential.CredentialID != req.CredentialID {
		t.Fatalf("lost reply retry = %+v replay=%v err=%v", replayResp, replay, err)
	}
	if atomic.LoadInt64(&adapter.applyN) != appliesBefore {
		t.Fatal("lost-reply replay re-applied adapter")
	}

	// Concurrent idempotent calls with the same request: one apply, all same result.
	svc2, adapter2, _ := setupCredentialService(t)
	same := createReq(5, CredentialProtocolMieru, CredentialRouteDirect)
	const workers = 8
	var wg sync.WaitGroup
	results := make([]*CredentialMutationResponse, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], _, errs[i] = svc2.CreateCredential(ctx, same)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil || results[i] == nil || results[i].Credential.CredentialID != same.CredentialID {
			t.Fatalf("concurrent worker %d = %+v, %v", i, results[i], errs[i])
		}
	}
	if atomic.LoadInt64(&adapter2.applyN) != 1 {
		t.Fatalf("concurrent identical creates applied adapter %d times", adapter2.applyN)
	}

	// Concurrent distinct AWG creates allocate unique addresses.
	svc3, _, _ := setupCredentialService(t)
	const distinct = 8
	var wg2 sync.WaitGroup
	ips := make([]string, distinct)
	errs2 := make([]error, distinct)
	for i := 0; i < distinct; i++ {
		wg2.Add(1)
		go func(i int) {
			defer wg2.Done()
			resp, _, err := svc3.CreateCredential(ctx, createReq(600+i, CredentialProtocolAWG, CredentialRouteDirect))
			errs2[i] = err
			if resp != nil {
				ips[i] = resp.Credential.Spec.ClientIP
			}
		}(i)
	}
	wg2.Wait()
	seen := make(map[string]bool)
	for i := 0; i < distinct; i++ {
		if errs2[i] != nil || !strings.HasPrefix(ips[i], "10.66.66.") || seen[ips[i]] {
			t.Fatalf("concurrent AWG worker %d ip=%q err=%v", i, ips[i], errs2[i])
		}
		seen[ips[i]] = true
	}
}

func TestAWGPoolAllocationAndBoundaries(t *testing.T) {
	used := make(map[string]bool)
	for octet := awgDirectPoolStart; octet <= awgDirectPoolEnd; octet++ {
		used[awgIPFromOctet(octet)] = true
	}
	if _, ok := allocateAWGAddress(CredentialRouteDirect, used); ok {
		t.Fatal("exhausted direct pool still allocated")
	}
	delete(used, "10.66.66.127")
	if ip, ok := allocateAWGAddress(CredentialRouteDirect, used); !ok || ip != "10.66.66.127" {
		t.Fatalf("direct pool boundary allocation = %q, %v", ip, ok)
	}
	usedCascade := make(map[string]bool)
	for octet := awgCascadePoolStart; octet <= awgCascadePoolEnd; octet++ {
		if !awgReservedOctets[octet] {
			usedCascade[awgIPFromOctet(octet)] = true
		}
	}
	if _, ok := allocateAWGAddress(CredentialRouteCascade, usedCascade); ok {
		t.Fatal("exhausted cascade pool still allocated")
	}
	delete(usedCascade, "10.66.66.239")
	if ip, ok := allocateAWGAddress(CredentialRouteCascade, usedCascade); !ok || ip != "10.66.66.239" {
		t.Fatalf("cascade pool boundary allocation = %q, %v", ip, ok)
	}
	if !awgAddressAllowed(CredentialRouteCascade, "10.66.66.128") || awgAddressAllowed(CredentialRouteCascade, "10.66.66.200") {
		t.Fatal("cascade pool reserved boundary mismatch")
	}
}

func TestServiceHysteriaTokensBootstrapAuthNoLeakAndManagedIndependence(t *testing.T) {
	svc, adapter, store := setupCredentialService(t)
	ctx := context.Background()
	req := createReq(7, CredentialProtocolHy2, CredentialRouteDirect)
	if _, _, err := svc.CreateCredential(ctx, req); err != nil {
		t.Fatalf("create managed hy2: %v", err)
	}
	managedToken := adapter.applied[req.CredentialID].Secret.Password
	if managedToken == "" {
		t.Fatal("managed hy2 token is empty")
	}
	// Missing/empty files are not startup errors.
	if err := svc.LoadServiceHysteriaTokensFile(filepath.Join(t.TempDir(), "missing.json")); err != nil {
		t.Fatalf("missing service-hy2 file = %v", err)
	}
	if err := svc.LoadServiceHysteriaTokensFile(""); err != nil {
		t.Fatalf("empty path = %v", err)
	}
	dir := t.TempDir()
	emptyPath := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(emptyPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := svc.LoadServiceHysteriaTokensFile(emptyPath); err != nil {
		t.Fatalf("empty service-hy2 file = %v", err)
	}
	if _, ok := svc.AuthenticateHysteriaToken(managedToken); !ok {
		t.Fatal("managed hy2 token stopped authenticating")
	}

	serviceToken := "svc-hy2-secret-bree"
	path := filepath.Join(dir, "service-hy2.json")
	data, _ := json.Marshal([]ServiceHysteriaToken{{
		Name: "hy2-service-bree", Token: serviceToken, Username: "hy2-service-bree",
	}})
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := svc.LoadServiceHysteriaTokensFile(path); err != nil {
		t.Fatalf("load service-hy2: %v", err)
	}
	if id, ok := svc.AuthenticateHysteriaToken(serviceToken); !ok || id != "hy2-service-bree" {
		t.Fatalf("service token auth = %q, %v", id, ok)
	}
	if id, ok := svc.AuthenticateHysteriaToken(managedToken); !ok || id != req.CredentialID {
		t.Fatalf("managed token auth = %q, %v", id, ok)
	}
	if id, ok := svc.AuthenticateHysteriaToken("wrong-token"); ok || id != "" {
		t.Fatalf("wrong token auth = %q, %v", id, ok)
	}
	// Service tokens are not credentials: list/observe/operations/state exclude them.
	list, err := svc.ListCredentials(CredentialListFilter{})
	if err != nil || len(list.Items) != 1 || list.Items[0].CredentialID != req.CredentialID {
		t.Fatalf("list = %+v, %v", list, err)
	}
	rawList, _ := json.Marshal(list)
	for _, forbidden := range []string{serviceToken, "hy2-service-bree"} {
		if strings.Contains(string(rawList), forbidden) {
			t.Fatalf("list leaked service token metadata: %s", rawList)
		}
	}
	stateRaw, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if strings.Contains(string(stateRaw), serviceToken) || strings.Contains(string(stateRaw), "hy2-service-bree") {
		t.Fatalf("credential state persisted service token: %s", stateRaw)
	}
	// Rotation and revoke of managed credentials do not affect service tokens.
	rotated, _, err := svc.RotateCredential(ctx, req.CredentialID, RotateCredentialRequest{
		OperationID: testCredUUID(1007001), ExpectedRevision: 1,
	})
	if err != nil || rotated.Credential.Revision != 2 {
		t.Fatalf("rotate managed = %+v, %v", rotated, err)
	}
	if id, ok := svc.AuthenticateHysteriaToken(serviceToken); !ok || id != "hy2-service-bree" {
		t.Fatalf("service token after rotate = %q, %v", id, ok)
	}
	rotatedToken := adapter.applied[req.CredentialID].Secret.Password
	if rotatedToken == managedToken {
		t.Fatal("rotate did not produce a new managed token")
	}
	if id, ok := svc.AuthenticateHysteriaToken(rotatedToken); !ok || id != req.CredentialID {
		t.Fatalf("rotated managed token auth = %q, %v", id, ok)
	}
	if _, _, err := svc.RevokeCredential(ctx, req.CredentialID, RevokeCredentialRequest{
		OperationID: testCredUUID(1007002), ExpectedRevision: 2,
	}); err != nil {
		t.Fatalf("revoke managed = %v", err)
	}
	if _, ok := svc.AuthenticateHysteriaToken(rotatedToken); ok {
		t.Fatal("revoked managed token still accepted")
	}
	if id, ok := svc.AuthenticateHysteriaToken(serviceToken); !ok || id != "hy2-service-bree" {
		t.Fatalf("service token after managed revoke = %q, %v", id, ok)
	}
	// Unsafe permissions/symlinks and invalid entries are rejected without
	// replacing the already loaded service tokens.
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if err := svc.LoadServiceHysteriaTokensFile(path); !errors.Is(err, ErrCredentialStateUnsafe) {
		t.Fatalf("insecure service-hy2 perms = %v", err)
	}
	if id, ok := svc.AuthenticateHysteriaToken(serviceToken); !ok || id != "hy2-service-bree" {
		t.Fatalf("service token lost after rejected reload = %q, %v", id, ok)
	}
	_ = os.Chmod(path, 0600)
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := svc.LoadServiceHysteriaTokensFile(link); !errors.Is(err, ErrCredentialStateUnsafe) {
		t.Fatalf("symlink service-hy2 = %v", err)
	}
	if err := svc.SetServiceHysteriaTokens([]ServiceHysteriaToken{
		{Name: "a", Token: "same"}, {Name: "b", Token: "same"},
	}); !errors.Is(err, ErrCredentialConflict) {
		t.Fatalf("duplicate service token = %v", err)
	}
	if err := svc.SetServiceHysteriaTokens([]ServiceHysteriaToken{{Name: "a", Token: ""}}); !errors.Is(err, ErrCredentialInvalid) {
		t.Fatalf("empty service token = %v", err)
	}
}

func TestCredentialStoreChecksumDetectsTamperDirect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.json")
	svc, _, _ := setupCredentialService(t)
	svc.store = NewCredentialStore(path)
	if _, _, err := svc.CreateCredential(context.Background(), createReq(6, CredentialProtocolMieru, CredentialRouteDirect)); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	// Recompute checksum after maliciously changing the state: checksum guards integrity, not authenticity.
	var env credentialStateEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	env.Checksum = fmt.Sprintf("%x", sha256.Sum256([]byte("wrong")))
	data, _ := json.Marshal(env)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewCredentialStore(path).Load(); !errors.Is(err, ErrCredentialStateCorrupt) {
		t.Fatalf("bad checksum err = %v", err)
	}
}
