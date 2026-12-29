package credential

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type awgModesTestRunner struct {
	mu           sync.Mutex
	setAvailable bool
	splitClients map[string]bool
	awgLive      map[string]bool
	calls        []string
	events       []string
	failSubstr   string
	failRemain   int
}

func newAWGModesTestRunner() *awgModesTestRunner {
	return &awgModesTestRunner{
		setAvailable: true,
		splitClients: map[string]bool{},
		awgLive:      map[string]bool{},
	}
}

func (r *awgModesTestRunner) setFail(substr string, count int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failSubstr = substr
	r.failRemain = count
}

func (r *awgModesTestRunner) bumpFailureLocked(command string) error {
	if r.failSubstr != "" && r.failRemain > 0 && strings.Contains(command, r.failSubstr) {
		r.failRemain--
		return errors.New("synthetic command failure")
	}
	return nil
}

func (r *awgModesTestRunner) Run(_ context.Context, stdin, name string, args ...string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	command := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, command)
	if err := r.bumpFailureLocked(command); err != nil {
		return "", err
	}
	switch name {
	case "nft":
		if strings.Join(args, " ") == "-j -n list set inet avari_cascade awg_split_clients" {
			if !r.setAvailable {
				return "", errors.New("set unavailable")
			}
			elems := make([]string, 0, len(r.splitClients))
			for ip := range r.splitClients {
				elems = append(elems, ip)
			}
			sort.Strings(elems)
			rawElems := make([]any, 0, len(elems))
			for _, ip := range elems {
				rawElems = append(rawElems, ip)
			}
			payload := map[string]any{"nftables": []any{
				map[string]any{"metainfo": map[string]any{"version": "1.0.9"}},
				map[string]any{"set": map[string]any{
					"family": "inet", "table": "avari_cascade", "name": "awg_split_clients",
					"type": "ipv4_addr", "elem": rawElems,
				}},
			}}
			data, _ := json.Marshal(payload)
			return string(data), nil
		}
		if len(args) == 2 && args[0] == "-f" && args[1] == "-" {
			if !r.setAvailable {
				return "", errors.New("set unavailable")
			}
			if err := r.bumpFailureLocked("nft -f -"); err != nil {
				return "", err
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
						ip = strings.TrimSpace(ip)
						if ip != "" {
							next[ip] = true
						}
					}
					continue
				}
				return "", fmt.Errorf("unexpected nft script line %q", line)
			}
			r.splitClients = next
			r.events = append(r.events, "nft-rebuild:"+strings.Join(sortedMapKeys(next), ","))
			return "", nil
		}
		return "", fmt.Errorf("unexpected nft command %s", command)
	case "awg":
		if len(args) >= 1 && args[0] == "set" {
			peerIdx := -1
			for i, arg := range args {
				if arg == "peer" && i+1 < len(args) {
					peerIdx = i + 1
					break
				}
			}
			if peerIdx < 0 {
				return "", errors.New("invalid awg set")
			}
			pub := args[peerIdx]
			removed := false
			for _, arg := range args[peerIdx+1:] {
				if arg == "remove" {
					removed = true
				}
			}
			if removed {
				delete(r.awgLive, pub)
				r.events = append(r.events, "awg-remove:"+pub)
			} else {
				r.awgLive[pub] = true
				r.events = append(r.events, "awg-set:"+pub)
			}
			return "", nil
		}
		if len(args) == 3 && args[0] == "show" && args[2] == "peers" {
			keys := make([]string, 0, len(r.awgLive))
			for key := range r.awgLive {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			return strings.Join(keys, "\n"), nil
		}
	}
	return "", fmt.Errorf("unexpected command %s", command)
}

func sortedMapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for key := range m {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func (r *awgModesTestRunner) snapshot() (map[string]bool, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneAWGSplitClients(r.splitClients), append([]string{}, r.events...)
}

func (r *awgModesTestRunner) setMembers(members ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.splitClients = map[string]bool{}
	for _, ip := range members {
		r.splitClients[ip] = true
	}
}

func (r *awgModesTestRunner) callCount(prefix string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, call := range r.calls {
		if strings.HasPrefix(call, prefix) {
			n++
		}
	}
	return n
}

func awgModesTestServerConfig(t *testing.T, dir string) CredentialNodeConfig {
	t.Helper()
	cfg := DefaultCredentialNodeConfig()
	cfg.Domain = "entry.example.test"
	cfg.AWGConfigPath = filepath.Join(dir, "awg0.conf")
	cfg.AWGInterface = "awg0"
	serverPriv := base64.StdEncoding.EncodeToString(bytesRepeat(7, 32))
	initial := "[Interface]\nPrivateKey = " + serverPriv + "\nAddress = 10.66.66.1/24\nListenPort = 51820\nJc = 4\n\n"
	if err := os.WriteFile(cfg.AWGConfigPath, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	cfg.AWGModesMarkerPath = filepath.Join(dir, "awg-modes.enabled")
	return cfg
}

func enableAWGModesMarker(t *testing.T, cfg CredentialNodeConfig) {
	t.Helper()
	if err := os.WriteFile(cfg.AWGModesMarkerPath, []byte("{}\n"), 0644); err != nil {
		t.Fatal(err)
	}
}

func awgModesTestService(t *testing.T, cfg CredentialNodeConfig, runner CredentialCommandRunner) (*CredentialService, *CredentialStore) {
	t.Helper()
	store := NewCredentialStore(filepath.Join(t.TempDir(), "credentials.json"))
	svc := NewCredentialService(store, NewSystemCredentialAdapters(cfg, runner))
	return svc, store
}

func awgModesRecord(t *testing.T, id int, mode AWGCascadeMode, ip string) credentialRecord {
	t.Helper()
	secret, err := generateCredentialSecret(CredentialProtocolAWG, ip)
	if err != nil {
		t.Fatal(err)
	}
	return credentialRecord{Credential: Credential{
		CredentialID: testCredUUID(id), Revision: 1, Protocol: CredentialProtocolAWG,
		Route: CredentialRouteCascade, Kind: CredentialKindManaged, State: CredentialStateActive,
		SecretVersion: 1, Spec: CredentialSpec{Username: fmt.Sprintf("u-mode-%d", id), ClientIP: ip, CascadeMode: mode},
	}, Secret: secret}
}

func TestAWGCascadeModesServiceContractAndLifecycle(t *testing.T) {
	dir := t.TempDir()
	cfg := awgModesTestServerConfig(t, dir)
	enableAWGModesMarker(t, cfg)
	runner := newAWGModesTestRunner()
	svc, _ := awgModesTestService(t, cfg, runner)
	ctx := context.Background()

	// Missing create mode defaults to split and stays visible in responses.
	req := createReq(701, CredentialProtocolAWG, CredentialRouteCascade)
	created, replay, err := svc.CreateCredential(ctx, req)
	if err != nil || replay {
		t.Fatalf("create legacy-mode cascade: %+v replay=%v err=%v", created, replay, err)
	}
	if created.Credential.Spec.CascadeMode != AWGCascadeModeSplit {
		t.Fatalf("missing create mode = %+v", created.Credential)
	}
	if runner.splitClients[created.Credential.Spec.ClientIP] != true {
		t.Fatalf("split credential missing from split set: %+v", runner.splitClients)
	}

	// Explicit full create removes stale split membership before applying peer.
	fullReq := createReq(702, CredentialProtocolAWG, CredentialRouteCascade)
	fullReq.Spec.CascadeMode = AWGCascadeModeFull
	fullReq.Spec.ClientIP = "10.66.66.140"
	runner.setMembers(fullReq.Spec.ClientIP)
	full, replay, err := svc.CreateCredential(ctx, fullReq)
	if err != nil || replay {
		t.Fatalf("create full: %+v replay=%v err=%v", full, replay, err)
	}
	if full.Credential.Spec.CascadeMode != AWGCascadeModeFull {
		t.Fatalf("full create response mode = %+v", full.Credential)
	}
	if runner.splitClients[fullReq.Spec.ClientIP] {
		t.Fatal("full credential kept stale split membership")
	}

	// Profile endpoint still renders the full credential profile.
	if _, err := svc.GetSecret(ctx, full.Credential.CredentialID, SecretRequest{}); err != nil {
		t.Fatalf("full profile response = %v", err)
	}

	// Rotate without cascade_mode preserves full.
	rotated, replay, err := svc.RotateCredential(ctx, full.Credential.CredentialID, RotateCredentialRequest{
		OperationID: testCredUUID(200702), ExpectedRevision: 1,
	})
	if err != nil || replay || rotated.Credential.Spec.CascadeMode != AWGCascadeModeFull {
		t.Fatalf("rotate preserve full = %+v replay=%v err=%v", rotated, replay, err)
	}
	// Rotate to split adds membership after old full peer is removed.
	rotatedSplit, replay, err := svc.RotateCredential(ctx, full.Credential.CredentialID, RotateCredentialRequest{
		OperationID: testCredUUID(200703), ExpectedRevision: 2, CascadeMode: AWGCascadeModeSplit,
	})
	if err != nil || replay || rotatedSplit.Credential.Spec.CascadeMode != AWGCascadeModeSplit {
		t.Fatalf("rotate to split = %+v replay=%v err=%v", rotatedSplit, replay, err)
	}
	if !runner.splitClients[fullReq.Spec.ClientIP] {
		t.Fatal("rotate to split did not add split membership")
	}
	// Replay of rotate with mode uses matching hash and does not reapply.
	if _, replay, err := svc.RotateCredential(ctx, full.Credential.CredentialID, RotateCredentialRequest{
		OperationID: testCredUUID(200703), ExpectedRevision: 2, CascadeMode: AWGCascadeModeSplit,
	}); err != nil || !replay {
		t.Fatalf("rotate mode replay = %v", err)
	}

	// Revoke removes split membership and confirms peer absence.
	if _, _, err := svc.RevokeCredential(ctx, full.Credential.CredentialID, RevokeCredentialRequest{
		OperationID: testCredUUID(200704), ExpectedRevision: 3,
	}); err != nil {
		t.Fatalf("revoke split: %v", err)
	}
	if runner.splitClients[fullReq.Spec.ClientIP] {
		t.Fatal("revoked split credential remains in split set")
	}

	// Other protocols and direct AWG reject modes.
	for i, tc := range []struct {
		proto CredentialProtocol
		route CredentialRoute
	}{
		{CredentialProtocolAWG, CredentialRouteDirect},
		{CredentialProtocolMieru, CredentialRouteDirect},
		{CredentialProtocolMieru, CredentialRouteCascade},
		{CredentialProtocolHy2, CredentialRouteCascade},
	} {
		bad := createReq(710+i, tc.proto, tc.route)
		bad.Spec.CascadeMode = AWGCascadeModeSplit
		if _, _, err := svc.CreateCredential(ctx, bad); !errors.Is(err, ErrCredentialInvalidSpec) {
			t.Fatalf("mode on %s/%s = %v", tc.proto, tc.route, err)
		}
	}
	invalid := createReq(720, CredentialProtocolAWG, CredentialRouteCascade)
	invalid.Spec.CascadeMode = "other"
	if _, _, err := svc.CreateCredential(ctx, invalid); !errors.Is(err, ErrCredentialInvalidSpec) {
		t.Fatalf("invalid mode create = %v", err)
	}
}

func TestAWGCascadeModeFullRequiresMarkerAndSetFailsClosed(t *testing.T) {
	dir := t.TempDir()
	cfg := awgModesTestServerConfig(t, dir)
	runner := newAWGModesTestRunner()
	svc, _ := awgModesTestService(t, cfg, runner)
	ctx := context.Background()

	// Without marker, full is rejected and capability is absent.
	fullReq := createReq(730, CredentialProtocolAWG, CredentialRouteCascade)
	fullReq.Spec.CascadeMode = AWGCascadeModeFull
	if _, _, err := svc.CreateCredential(ctx, fullReq); !errors.Is(err, ErrCredentialInvalidSpec) {
		t.Fatalf("full without marker = %v", err)
	}
	if svc.AWGCascadeModesEnabled() || svc.AWGCascadeModesReady(ctx) {
		t.Fatal("modes enabled without marker")
	}
	// Legacy split still works without marker and never touches nft.
	legacy := createReq(731, CredentialProtocolAWG, CredentialRouteCascade)
	if _, _, err := svc.CreateCredential(ctx, legacy); err != nil {
		t.Fatalf("legacy split without marker: %v", err)
	}
	if runner.callCount("nft ") != 0 {
		t.Fatalf("legacy node touched nft: %v", runner.calls)
	}

	enableAWGModesMarker(t, cfg)
	if !svc.AWGCascadeModesEnabled() || !svc.AWGCascadeModesReady(ctx) {
		t.Fatal("modes not ready with marker and set")
	}
	runner.mu.Lock()
	runner.setAvailable = false
	runner.mu.Unlock()
	if svc.AWGCascadeModesReady(ctx) {
		t.Fatal("capability advertised while set is unavailable")
	}
	if err := svc.SyncAWGCascadeModes(ctx); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("startup sync with unavailable set = %v", err)
	}
	setUnavailable := createReq(732, CredentialProtocolAWG, CredentialRouteCascade)
	setUnavailable.Spec.CascadeMode = AWGCascadeModeFull
	setUnavailable.Spec.ClientIP = "10.66.66.141"
	if _, _, err := svc.CreateCredential(ctx, setUnavailable); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("full create with unavailable set = %v", err)
	}
	if _, err := svc.GetCredential(setUnavailable.CredentialID); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("failed create left state behind: %v", err)
	}
}

func TestAWGCascadeModesStartupSyncPeriodicRepairAndRevoke(t *testing.T) {
	dir := t.TempDir()
	cfg := awgModesTestServerConfig(t, dir)
	enableAWGModesMarker(t, cfg)
	runner := newAWGModesTestRunner()
	svc, store := awgModesTestService(t, cfg, runner)
	ctx := context.Background()

	splitReq := createReq(740, CredentialProtocolAWG, CredentialRouteCascade)
	splitReq.Spec.CascadeMode = AWGCascadeModeSplit
	splitReq.Spec.ClientIP = "10.66.66.150"
	splitCred, _, err := svc.CreateCredential(ctx, splitReq)
	if err != nil {
		t.Fatal(err)
	}
	fullReq := createReq(741, CredentialProtocolAWG, CredentialRouteCascade)
	fullReq.Spec.CascadeMode = AWGCascadeModeFull
	fullReq.Spec.ClientIP = "10.66.66.151"
	fullCred, _, err := svc.CreateCredential(ctx, fullReq)
	if err != nil {
		t.Fatal(err)
	}
	revokedReq := createReq(742, CredentialProtocolAWG, CredentialRouteCascade)
	revokedReq.Spec.CascadeMode = AWGCascadeModeSplit
	revokedReq.Spec.ClientIP = "10.66.66.152"
	revokedCred, _, err := svc.CreateCredential(ctx, revokedReq)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.RevokeCredential(ctx, revokedCred.Credential.CredentialID, RevokeCredentialRequest{
		OperationID: testCredUUID(200742), ExpectedRevision: 1,
	}); err != nil {
		t.Fatal(err)
	}

	// Startup forces an atomic rebuild from active split credentials only.
	runner.setMembers("10.66.66.199", fullReq.Spec.ClientIP, revokedReq.Spec.ClientIP)
	rebuildsBefore := runner.callCount("nft -f -")
	if err := svc.SyncAWGCascadeModes(ctx); err != nil {
		t.Fatalf("startup sync: %v", err)
	}
	if runner.callCount("nft -f -") <= rebuildsBefore {
		t.Fatal("startup sync did not rebuild")
	}
	if !runner.splitClients[splitReq.Spec.ClientIP] || len(runner.splitClients) != 1 {
		t.Fatalf("startup rebuild set = %+v", runner.splitClients)
	}

	// Periodic repair is a no-op when already correct.
	appliesBefore := runner.callCount("nft -f -")
	if err := svc.RepairAWGCascadeModes(ctx); err != nil {
		t.Fatalf("repair noop: %v", err)
	}
	if runner.callCount("nft -f -") != appliesBefore {
		t.Fatal("repair rewrote an already correct set")
	}
	// Drift is repaired back to active split credentials.
	runner.setMembers(fullReq.Spec.ClientIP)
	if err := svc.RepairAWGCascadeModes(ctx); err != nil {
		t.Fatalf("repair drift: %v", err)
	}
	if !runner.splitClients[splitReq.Spec.ClientIP] || runner.splitClients[fullReq.Spec.ClientIP] || runner.splitClients[revokedReq.Spec.ClientIP] {
		t.Fatalf("repaired set = %+v", runner.splitClients)
	}
	// Full never gets split and direct revoke of a full credential is safe.
	if err := svc.SyncAWGCascadeModes(ctx); err != nil {
		t.Fatal(err)
	}
	if runner.splitClients[fullReq.Spec.ClientIP] {
		t.Fatal("full credential present in split set")
	}
	if _, _, err := svc.RevokeCredential(ctx, fullCred.Credential.CredentialID, RevokeCredentialRequest{
		OperationID: testCredUUID(200741), ExpectedRevision: 1,
	}); err != nil {
		t.Fatalf("revoke full: %v", err)
	}
	if fmt.Sprint(sortedMapKeys(runner.splitClients)) != "["+splitReq.Spec.ClientIP+"]" {
		t.Fatalf("final split set = %+v", runner.splitClients)
	}
	if splitCred.Credential.Spec.CascadeMode != AWGCascadeModeSplit {
		t.Fatalf("split create response mode = %+v", splitCred.Credential)
	}
	_ = store
}

func TestAWGModeAdapterOrderingRollbackAndRevoke(t *testing.T) {
	dir := t.TempDir()
	cfg := awgModesTestServerConfig(t, dir)
	enableAWGModesMarker(t, cfg)
	runner := newAWGModesTestRunner()
	adapterAny, ok := NewSystemCredentialAdapters(cfg, runner).Lookup(CredentialProtocolAWG, CredentialRouteCascade)
	if !ok {
		t.Fatal("missing AWG cascade adapter")
	}
	adapter := adapterAny.(*AWGCredentialAdapter)
	ctx := context.Background()

	// Full create with stale split membership removes membership before peer.
	fullRec := awgModesRecord(t, 750, AWGCascadeModeFull, "10.66.66.160")
	runner.setMembers("10.66.66.160")
	newPub, _ := awgPublicKey(fullRec.Secret.PrivateKey)
	if err := adapter.Apply(ctx, fullRec, nil); err != nil {
		t.Fatalf("apply full: %v", err)
	}
	if runner.splitClients["10.66.66.160"] {
		t.Fatal("full peer retained split membership")
	}
	events := runner.events
	rebuildIdx, setIdx := -1, -1
	for i, event := range events {
		if strings.HasPrefix(event, "nft-rebuild:") && rebuildIdx < 0 {
			rebuildIdx = i
		}
		if event == "awg-set:"+newPub {
			setIdx = i
		}
	}
	if rebuildIdx < 0 || setIdx < 0 || rebuildIdx > setIdx {
		t.Fatalf("full membership removal not before new peer: %v", events)
	}

	// Full -> split rotation removes old full peer, then adds membership, then
	// activates the new split peer.
	oldFull := cloneCredentialRecord(fullRec)
	next := cloneCredentialRecord(fullRec)
	secret, _ := generateCredentialSecret(CredentialProtocolAWG, fullRec.Spec.ClientIP)
	next.Secret = secret
	next.Spec.CascadeMode = AWGCascadeModeSplit
	next.Revision = 2
	next.SecretVersion = 2
	nextPub, _ := awgPublicKey(next.Secret.PrivateKey)
	runner.mu.Lock()
	runner.events = nil
	runner.mu.Unlock()
	if err := adapter.Apply(ctx, next, &oldFull); err != nil {
		t.Fatalf("full->split rotate: %v", err)
	}
	if !runner.splitClients[fullRec.Spec.ClientIP] {
		t.Fatal("split membership missing after full->split")
	}
	events = runner.events
	oldRemoveIdx, rebuildIdx, newSetIdx := -1, -1, -1
	for i, event := range events {
		if event == "awg-remove:"+newPub {
			oldRemoveIdx = i
		}
		if strings.HasPrefix(event, "nft-rebuild:") && strings.Contains(event, fullRec.Spec.ClientIP) {
			rebuildIdx = i
		}
		if event == "awg-set:"+nextPub {
			newSetIdx = i
		}
	}
	if oldRemoveIdx < 0 || rebuildIdx < 0 || newSetIdx < 0 || !(oldRemoveIdx < rebuildIdx && rebuildIdx < newSetIdx) {
		t.Fatalf("full->split ordering = %v", events)
	}

	// Failure after split membership is added rolls membership and peer back.
	oldSplit := cloneCredentialRecord(next)
	targetFull := cloneCredentialRecord(next)
	secret2, _ := generateCredentialSecret(CredentialProtocolAWG, next.Spec.ClientIP)
	targetFull.Secret = secret2
	targetFull.Spec.CascadeMode = AWGCascadeModeFull
	targetFull.Revision = 3
	targetFull.SecretVersion = 3
	targetPub, _ := awgPublicKey(targetFull.Secret.PrivateKey)
	runner.setFail("awg set awg0 peer "+targetPub, 1)
	if err := adapter.Apply(ctx, targetFull, &oldSplit); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("failed split->full = %v", err)
	}
	if !runner.splitClients[next.Spec.ClientIP] {
		t.Fatal("failed split->full rollback did not restore split membership")
	}
	raw, _ := os.ReadFile(cfg.AWGConfigPath)
	if strings.Contains(string(raw), targetPub) || !strings.Contains(string(raw), nextPub) {
		t.Fatalf("failed split->full did not restore config:\n%s", raw)
	}
	if !runner.awgLive[nextPub] || runner.awgLive[targetPub] {
		t.Fatalf("failed split->full runtime = %+v", runner.awgLive)
	}

	// Revoke failure on nft rebuild restores config and runtime peer.
	runner.setFail("nft -f -", 1)
	if err := adapter.Remove(ctx, oldSplit); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("failed revoke = %v", err)
	}
	if !runner.splitClients[next.Spec.ClientIP] {
		t.Fatal("failed revoke changed split membership")
	}
	raw, _ = os.ReadFile(cfg.AWGConfigPath)
	if !strings.Contains(string(raw), nextPub) {
		t.Fatalf("failed revoke did not restore config:\n%s", raw)
	}
	if !runner.awgLive[nextPub] {
		t.Fatal("failed revoke did not restore runtime peer")
	}
	// Successful revoke removes both peer and split membership.
	if err := adapter.Remove(ctx, oldSplit); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if runner.splitClients[next.Spec.ClientIP] || runner.awgLive[nextPub] {
		t.Fatalf("revoke left peer or membership: set=%+v live=%+v", runner.splitClients, runner.awgLive)
	}
}

func TestAWGModeStateChecksumAndReplayCompatibility(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials.json")
	credID := testCredUUID(760)
	opID := testCredUUID(100760)
	rotOpID := testCredUUID(100761)
	ip := "10.66.66.170"
	secret := credentialSecret{
		PrivateKey:   base64.StdEncoding.EncodeToString(bytesRepeat(11, 32)),
		PresharedKey: base64.StdEncoding.EncodeToString(bytesRepeat(12, 32)),
	}
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	cred := Credential{
		CredentialID: credID, Revision: 1, Protocol: CredentialProtocolAWG, Route: CredentialRouteCascade,
		Kind: CredentialKindManaged, State: CredentialStateActive, SecretVersion: 1,
		Spec: CredentialSpec{ClientIP: ip}, CreatedAt: now, UpdatedAt: now,
	}
	createHash, err := credentialRequestHash("create", credID, CredentialProtocolAWG, CredentialRouteCascade, "", CredentialSpec{ClientIP: ip})
	if err != nil {
		t.Fatal(err)
	}
	rotateHash, err := credentialRequestHash("rotate", credID, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	rev := 1
	secVer := 1
	resultCreate := cloneCredential(cred)
	resultRotate := cloneCredential(cred)
	state := credentialState{
		Generation:  3,
		Credentials: []credentialRecord{{Credential: cred, Secret: secret}},
		Operations: []credentialOperationRecord{
			{
				GateOperation: GateOperation{OperationID: opID, CredentialID: credID, Type: CredentialOperationCreate,
					State: CredentialOperationApplied, RevisionAfter: &rev, SecretVersionAfter: &secVer,
					CreatedAt: now, UpdatedAt: now},
				RequestHash: createHash, Result: &resultCreate,
			},
			{
				GateOperation: GateOperation{OperationID: rotOpID, CredentialID: credID, Type: CredentialOperationRotate,
					State: CredentialOperationApplied, RevisionAfter: &rev, SecretVersionAfter: &secVer,
					CreatedAt: now, UpdatedAt: now},
				RequestHash: rotateHash, Result: &resultRotate,
			},
		},
	}
	if err := writeCredentialState(path, state); err != nil {
		t.Fatalf("write legacy state: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "cascade_mode") {
		t.Fatalf("legacy state unexpectedly gained cascade_mode: %s", raw)
	}
	cfg := awgModesTestServerConfig(t, dir)
	runner := newAWGModesTestRunner()
	svc := NewCredentialService(NewCredentialStore(path), NewSystemCredentialAdapters(cfg, runner))
	ctx := context.Background()
	if _, err := svc.GetCredential(credID); err != nil {
		t.Fatalf("legacy checksum load failed: %v", err)
	}
	// Legacy create request without cascade_mode replays with legacy hash and
	// reports effective split.
	createReqLegacy := createReq(760, CredentialProtocolAWG, CredentialRouteCascade)
	createReqLegacy.Spec = CredentialSpec{ClientIP: ip}
	createReqLegacy.OperationID = opID
	resp, replay, err := svc.CreateCredential(ctx, createReqLegacy)
	if err != nil || !replay {
		t.Fatalf("legacy create replay = %+v replay=%v err=%v", resp, replay, err)
	}
	if resp.Credential.Spec.CascadeMode != AWGCascadeModeSplit {
		t.Fatalf("legacy create replay mode = %+v", resp.Credential)
	}
	// Legacy rotate request without cascade_mode replays with legacy hash.
	rotResp, replay, err := svc.RotateCredential(ctx, credID, RotateCredentialRequest{OperationID: rotOpID, ExpectedRevision: 1})
	if err != nil || !replay {
		t.Fatalf("legacy rotate replay = %+v replay=%v err=%v", rotResp, replay, err)
	}
	if rotResp.Credential.Spec.CascadeMode != AWGCascadeModeSplit {
		t.Fatalf("legacy rotate replay mode = %+v", rotResp.Credential)
	}
	// Reading legacy state did not rewrite or corrupt it.
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
