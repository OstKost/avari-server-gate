package credential

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultServiceHysteriaTokensPath is the bootstrap file with service
	// Hysteria 2 tokens rendered by ops/launch/render_configs.py. It stays
	// outside the credential API and the credential store.
	DefaultServiceHysteriaTokensPath = "/etc/avari-server-gate/service-hy2.json"
	maxServiceHysteriaTokenLen       = 1024
)

type CredentialService struct {
	mu       sync.Mutex
	store    *CredentialStore
	adapters *CredentialAdapters
	now      func() time.Time

	serviceHy2Mu sync.RWMutex
	serviceHy2   []ServiceHysteriaToken
}

func NewCredentialService(store *CredentialStore, adapters *CredentialAdapters) *CredentialService {
	if store == nil {
		store = NewCredentialStore("")
	}
	return &CredentialService{store: store, adapters: adapters, now: time.Now}
}

// NewSystemCredentialService is kept for source compatibility. It no longer
// invents a system state path; callers must construct an explicit store in the
// composition root (the returned service fails closed on state operations).
func NewSystemCredentialService(nodeCfg CredentialNodeConfig, runner CredentialCommandRunner) *CredentialService {
	return NewCredentialService(NewCredentialStore(""), NewSystemCredentialAdapters(nodeCfg, runner))
}

func (s *CredentialService) Store() *CredentialStore {
	if s == nil {
		return nil
	}
	return s.store
}

func (s *CredentialService) SetAdapters(adapters *CredentialAdapters) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.adapters = adapters
}

func (s *CredentialService) lookupAdapter(protocol CredentialProtocol, route CredentialRoute) (CredentialAdapter, bool) {
	if s == nil || s.adapters == nil {
		return nil, false
	}
	return s.adapters.Lookup(protocol, route)
}

// HasAdapter reports whether this node can apply the protocol/route pair.
func (s *CredentialService) HasAdapter(protocol CredentialProtocol, route CredentialRoute) bool {
	adapter, ok := s.lookupAdapter(protocol, route)
	return ok && adapter != nil
}

func (s *CredentialService) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

const credentialInternalTimeout = 30 * time.Second

func (s *CredentialService) updateWithRetry(mutate func(*credentialState) error) (*credentialState, error) {
	if s == nil || s.store == nil {
		return nil, ErrCredentialApplyFailed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var lastErr error
	for attempt := 0; attempt < 8; attempt++ {
		state, err := s.store.Load()
		if err != nil {
			return nil, err
		}
		updated, err := s.store.Update(state.Generation, mutate)
		if err == nil {
			return updated, nil
		}
		if errors.Is(err, ErrCredentialStateConflict) || errors.Is(err, ErrCredentialStateBusy) {
			lastErr = err
			time.Sleep(time.Duration(5+attempt*5) * time.Millisecond)
			continue
		}
		return updated, err
	}
	return nil, lastErr
}

func defaultCredentialContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, credentialInternalTimeout)
}

type credentialMutationOutcome struct {
	replayed    bool
	replayFail  bool
	applyFailed bool
	result      *CredentialMutationResponse
	previous    *credentialRecord
	applied     *credentialRecord
	action      CredentialOperationType
	credential  *Credential
}

func (o *credentialMutationOutcome) rollbackAdapter(ctx context.Context, adapter CredentialAdapter) {
	if o == nil || adapter == nil || o.applyFailed || o.applied == nil {
		return
	}
	switch o.action {
	case CredentialOperationCreate:
		_ = adapter.Remove(ctx, *o.applied)
	case CredentialOperationRotate:
		if o.previous != nil {
			_ = adapter.Apply(ctx, *o.previous, o.applied)
		}
	case CredentialOperationRevoke:
		if o.previous != nil {
			_ = adapter.Apply(ctx, *o.previous, nil)
		}
	}
}

func CredentialOperationErrorForReplay(op credentialOperationRecord) *CredentialOperationError {
	if op.Error == nil {
		return &CredentialOperationError{Code: "APPLY_FAILED", Message: "credential apply failed"}
	}
	cp := *op.Error
	return &cp
}

func cloneGateOperation(op GateOperation) GateOperation {
	out := op
	if op.RevisionAfter != nil {
		v := *op.RevisionAfter
		out.RevisionAfter = &v
	}
	if op.SecretVersionAfter != nil {
		v := *op.SecretVersionAfter
		out.SecretVersionAfter = &v
	}
	if op.Error != nil {
		v := *op.Error
		out.Error = &v
	}
	return out
}

func operationSnapshot(op credentialOperationRecord) GateOperation {
	out := cloneGateOperation(op.GateOperation)
	if out.Error != nil && out.Error.Code == "APPLY_FAILED" {
		out.Error = &CredentialOperationError{Code: "APPLY_FAILED", Message: "credential apply failed"}
	}
	return out
}

func (s *CredentialService) recordFailedOperation(credentialID, operationID string, opType CredentialOperationType, requestHash string, now time.Time) {
	op := credentialOperationRecord{
		GateOperation: GateOperation{
			OperationID:  operationID,
			CredentialID: credentialID,
			Type:         opType,
			State:        CredentialOperationFailed,
			Error:        &CredentialOperationError{Code: "APPLY_FAILED", Message: "credential apply failed"},
			CreatedAt:    now,
			UpdatedAt:    now,
		},
		RequestHash: requestHash,
	}
	_, _ = s.updateWithRetry(func(state *credentialState) error {
		if existing, ok := findCredentialOperation(state, operationID); ok {
			if existing.Type != opType || existing.CredentialID != credentialID || existing.RequestHash != requestHash {
				return ErrCredentialConflict
			}
			return nil
		}
		appendCredentialOperation(state, op)
		return nil
	})
}

func checkOperationReplay(state *credentialState, operationID string, opType CredentialOperationType, credentialID, requestHash string, outcome *credentialMutationOutcome) (bool, error) {
	op, ok := findCredentialOperation(state, operationID)
	if !ok {
		return false, nil
	}
	if op.Type != opType || op.CredentialID != credentialID || op.RequestHash != requestHash {
		return true, ErrCredentialConflict
	}
	switch op.State {
	case CredentialOperationApplied:
		if op.Result == nil {
			return true, ErrCredentialConflict
		}
		outcome.replayed = true
		outcome.result = &CredentialMutationResponse{
			Credential: publicCredential(*op.Result),
			Operation:  operationSnapshot(*op),
		}
		return true, nil
	case CredentialOperationFailed:
		outcome.replayFail = true
		return true, nil
	case CredentialOperationPending:
		outcome.replayFail = true
		return true, nil
	default:
		return true, ErrCredentialConflict
	}
}

func validateProtocolRoute(protocol CredentialProtocol, route CredentialRoute) error {
	if protocol == "" || route == "" {
		return ErrCredentialInvalid
	}
	if !protocol.Valid() || !route.Valid() {
		return ErrCredentialProtocolUnsupport
	}
	return nil
}

func validateAWGCascadeModeRequest(adapter CredentialAdapter, protocol CredentialProtocol, route CredentialRoute, mode AWGCascadeMode) error {
	if mode == "" {
		return nil
	}
	if protocol != CredentialProtocolAWG || route != CredentialRouteCascade {
		return fmt.Errorf("%w: cascade_mode is only valid for awg cascade", ErrCredentialInvalidSpec)
	}
	if !mode.Valid() {
		return fmt.Errorf("%w: cascade_mode must be split or full", ErrCredentialInvalidSpec)
	}
	if mode == AWGCascadeModeFull {
		if ctrl, ok := adapter.(interface{ AWGCascadeModesEnabled() bool }); ok && !ctrl.AWGCascadeModesEnabled() {
			return fmt.Errorf("%w: cascade_mode full is not enabled on this node", ErrCredentialInvalidSpec)
		}
	}
	return nil
}

// CreateCredential creates one managed credential. It returns the mutation
// response and whether this was an idempotent replay (200 vs 201).
func (s *CredentialService) CreateCredential(ctx context.Context, req CreateCredentialRequest) (*CredentialMutationResponse, bool, error) {
	if err := validateCredentialUUID("credential_id", req.CredentialID); err != nil {
		return nil, false, err
	}
	if err := validateCredentialUUID("operation_id", req.OperationID); err != nil {
		return nil, false, err
	}
	if err := validateProtocolRoute(req.Protocol, req.Route); err != nil {
		return nil, false, err
	}
	label, err := normalizeCredentialLabel(req.Label)
	if err != nil {
		return nil, false, err
	}
	spec, err := normalizeCredentialSpec(req.Protocol, req.Route, req.Spec)
	if err != nil {
		return nil, false, err
	}
	adapter, ok := s.lookupAdapter(req.Protocol, req.Route)
	if !ok || adapter == nil {
		return nil, false, ErrCredentialProtocolUnsupport
	}
	if err := validateAWGCascadeModeRequest(adapter, req.Protocol, req.Route, spec.CascadeMode); err != nil {
		return nil, false, err
	}
	labelVal := ""
	if label != nil {
		labelVal = *label
	}
	requestHash, err := credentialRequestHash("create", req.CredentialID, req.Protocol, req.Route, labelVal, spec)
	if err != nil {
		return nil, false, err
	}
	ctx, cancel := defaultCredentialContext(ctx)
	defer cancel()

	outcome := &credentialMutationOutcome{action: CredentialOperationCreate}
	_, err = s.updateWithRetry(func(state *credentialState) error {
		outcome.replayed = false
		outcome.replayFail = false
		outcome.applyFailed = false
		outcome.result = nil
		outcome.previous = nil
		outcome.applied = nil
		if handled, err := checkOperationReplay(state, req.OperationID, CredentialOperationCreate, req.CredentialID, requestHash, outcome); handled {
			return err
		}
		if _, exists := findCredential(state, req.CredentialID); exists {
			return ErrCredentialConflict
		}
		now := s.currentTime()
		rec := credentialRecord{
			Credential: Credential{
				CredentialID:  req.CredentialID,
				Revision:      1,
				Protocol:      req.Protocol,
				Route:         req.Route,
				Kind:          CredentialKindManaged,
				State:         CredentialStateActive,
				SecretVersion: 1,
				Label:         label,
				Spec:          spec,
				CreatedAt:     now,
				UpdatedAt:     now,
			},
		}
		if rec.Protocol == CredentialProtocolAWG {
			used := activeAWGAddresses(state)
			if rec.Spec.ClientIP == "" {
				ip, ok := allocateAWGAddress(rec.Route, used)
				if !ok {
					return ErrCredentialCapacity
				}
				rec.Spec.ClientIP = ip
			} else if used[rec.Spec.ClientIP] {
				return ErrCredentialInvalidSpec
			}
		}
		secret, err := generateCredentialSecret(rec.Protocol, rec.Spec.ClientIP)
		if err != nil {
			return ErrCredentialApplyFailed
		}
		rec.Secret = secret
		if err := adapter.Apply(ctx, rec, nil); err != nil {
			outcome.applyFailed = true
			return fmt.Errorf("%w: adapter apply failed", ErrCredentialApplyFailed)
		}
		appliedAt := now
		rec.LastAppliedAt = &appliedAt
		state.Credentials = append(state.Credentials, cloneCredentialRecord(rec))
		appliedSnap := cloneCredentialRecord(rec)
		outcome.applied = &appliedSnap
		rev, secVer := rec.Revision, rec.SecretVersion
		resultMeta := cloneCredential(rec.Credential)
		op := credentialOperationRecord{
			GateOperation: GateOperation{
				OperationID:        req.OperationID,
				CredentialID:       rec.CredentialID,
				Type:               CredentialOperationCreate,
				State:              CredentialOperationApplied,
				RevisionAfter:      &rev,
				SecretVersionAfter: &secVer,
				CreatedAt:          now,
				UpdatedAt:          now,
			},
			RequestHash: requestHash,
			Result:      &resultMeta,
		}
		appendCredentialOperation(state, op)
		outcome.result = &CredentialMutationResponse{
			Credential: publicCredential(rec.Credential),
			Operation:  operationSnapshot(op),
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrCredentialApplyFailed) {
			outcome.applyFailed = true
			s.recordFailedOperation(req.CredentialID, req.OperationID, CredentialOperationCreate, requestHash, s.currentTime())
			return nil, false, ErrCredentialApplyFailed
		}
		if errors.Is(err, ErrCredentialStateAfterCommit) {
			return outcome.result, false, err
		}
		outcome.rollbackAdapter(ctx, adapter)
		return nil, false, mapCredentialStoreError(err)
	}
	if outcome.replayFail {
		return nil, false, ErrCredentialApplyFailed
	}
	if outcome.result == nil {
		return nil, false, ErrCredentialStateCorrupt
	}
	return outcome.result, outcome.replayed, nil
}

func mapCredentialStoreError(err error) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{
		ErrCredentialInvalid, ErrCredentialInvalidSpec, ErrCredentialProtocolUnsupport, ErrCredentialCapacity,
		ErrCredentialConflict, ErrCredentialRevisionConflict, ErrCredentialNotFound, ErrCredentialSecretUnavailable,
		ErrCredentialNodeDomain, ErrCredentialOperationNotFound, ErrCredentialApplyFailed, ErrCredentialStateAfterCommit,
	} {
		if errors.Is(err, known) {
			return err
		}
	}
	if errors.Is(err, ErrCredentialStateConflict) || errors.Is(err, ErrCredentialStateBusy) {
		return fmt.Errorf("%w: credential state busy", ErrCredentialInternal)
	}
	return fmt.Errorf("%w: credential state unavailable", ErrCredentialInternal)
}

func activeAWGAddresses(state *credentialState) map[string]bool {
	used := make(map[string]bool)
	for _, rec := range state.Credentials {
		if rec.State != CredentialStateActive || rec.Protocol != CredentialProtocolAWG || rec.Spec.ClientIP == "" {
			continue
		}
		used[rec.Spec.ClientIP] = true
	}
	return used
}

func allocateAWGAddress(route CredentialRoute, used map[string]bool) (string, bool) {
	start, end, ok := awgPoolRange(route)
	if !ok {
		return "", false
	}
	for octet := start; octet <= end; octet++ {
		if awgReservedOctets[octet] {
			continue
		}
		ip := awgIPFromOctet(octet)
		if !used[ip] {
			return ip, true
		}
	}
	return "", false
}

func (s *CredentialService) RotateCredential(ctx context.Context, credentialID string, req RotateCredentialRequest) (*CredentialMutationResponse, bool, error) {
	if !validCredentialUUID(credentialID) {
		return nil, false, ErrCredentialNotFound
	}
	if err := validateCredentialUUID("operation_id", req.OperationID); err != nil {
		return nil, false, err
	}
	if req.ExpectedRevision < 1 {
		return nil, false, ErrCredentialInvalid
	}
	if len(req.Reason) > 500 {
		return nil, false, ErrCredentialInvalid
	}
	if req.CascadeMode != "" && !req.CascadeMode.Valid() {
		return nil, false, fmt.Errorf("%w: cascade_mode must be split or full", ErrCredentialInvalidSpec)
	}
	var requestHash string
	var err error
	// Preserve the legacy hash for requests without cascade_mode so replay of
	// operations recorded before cascade_mode existed remains idempotent.
	if req.CascadeMode == "" {
		requestHash, err = credentialRequestHash("rotate", credentialID, req.ExpectedRevision, req.Reason)
	} else {
		requestHash, err = credentialRequestHash("rotate", credentialID, req.ExpectedRevision, req.Reason, req.CascadeMode)
	}
	if err != nil {
		return nil, false, err
	}
	ctx, cancel := defaultCredentialContext(ctx)
	defer cancel()

	var adapter CredentialAdapter
	outcome := &credentialMutationOutcome{action: CredentialOperationRotate}
	_, err = s.updateWithRetry(func(state *credentialState) error {
		outcome.replayed = false
		outcome.replayFail = false
		outcome.applyFailed = false
		outcome.result = nil
		outcome.previous = nil
		outcome.applied = nil
		if handled, err := checkOperationReplay(state, req.OperationID, CredentialOperationRotate, credentialID, requestHash, outcome); handled {
			return err
		}
		rec, exists := findCredential(state, credentialID)
		if !exists {
			return ErrCredentialNotFound
		}
		if rec.Kind == CredentialKindBreakglass {
			return ErrCredentialConflict
		}
		if rec.State == CredentialStateRevoked {
			return ErrCredentialConflict
		}
		if rec.Revision != req.ExpectedRevision {
			return ErrCredentialRevisionConflict
		}
		adp, ok := s.lookupAdapter(rec.Protocol, rec.Route)
		if !ok {
			return ErrCredentialProtocolUnsupport
		}
		adapter = adp
		if req.CascadeMode != "" {
			if err := validateAWGCascadeModeRequest(adp, rec.Protocol, rec.Route, req.CascadeMode); err != nil {
				return err
			}
		}
		oldRec := cloneCredentialRecord(*rec)
		outcome.previous = &oldRec
		newRec := cloneCredentialRecord(*rec)
		if req.CascadeMode != "" {
			newRec.Spec.CascadeMode = req.CascadeMode
		}
		secret, err := generateCredentialSecret(newRec.Protocol, newRec.Spec.ClientIP)
		if err != nil {
			outcome.applyFailed = true
			return ErrCredentialApplyFailed
		}
		newRec.Secret = secret
		now := s.currentTime()
		newRec.Revision++
		newRec.SecretVersion++
		newRec.UpdatedAt = now
		appliedAt := now
		newRec.LastAppliedAt = &appliedAt
		if err := adapter.Apply(ctx, newRec, &oldRec); err != nil {
			outcome.applyFailed = true
			return fmt.Errorf("%w: adapter rotate failed", ErrCredentialApplyFailed)
		}
		*rec = cloneCredentialRecord(newRec)
		appliedSnap := cloneCredentialRecord(newRec)
		outcome.applied = &appliedSnap
		rev, secVer := newRec.Revision, newRec.SecretVersion
		resultMeta := cloneCredential(newRec.Credential)
		op := credentialOperationRecord{
			GateOperation: GateOperation{
				OperationID:        req.OperationID,
				CredentialID:       credentialID,
				Type:               CredentialOperationRotate,
				State:              CredentialOperationApplied,
				RevisionAfter:      &rev,
				SecretVersionAfter: &secVer,
				CreatedAt:          now,
				UpdatedAt:          now,
			},
			RequestHash: requestHash,
			Result:      &resultMeta,
		}
		appendCredentialOperation(state, op)
		outcome.result = &CredentialMutationResponse{
			Credential: publicCredential(newRec.Credential),
			Operation:  operationSnapshot(op),
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrCredentialApplyFailed) {
			outcome.applyFailed = true
			s.recordFailedOperation(credentialID, req.OperationID, CredentialOperationRotate, requestHash, s.currentTime())
			return nil, false, ErrCredentialApplyFailed
		}
		if errors.Is(err, ErrCredentialStateAfterCommit) {
			return outcome.result, false, err
		}
		if adapter != nil {
			outcome.rollbackAdapter(ctx, adapter)
		}
		return nil, false, mapCredentialStoreError(err)
	}
	if outcome.replayFail {
		return nil, false, ErrCredentialApplyFailed
	}
	if outcome.result == nil {
		return nil, false, ErrCredentialStateCorrupt
	}
	return outcome.result, outcome.replayed, nil
}

func (s *CredentialService) snapshotAdapterForCredential(credentialID string) (CredentialAdapter, bool) {
	if s == nil || s.store == nil {
		return nil, false
	}
	state, err := s.store.Load()
	if err != nil {
		return nil, false
	}
	rec, ok := findCredential(state, credentialID)
	if !ok {
		return nil, false
	}
	return s.lookupAdapter(rec.Protocol, rec.Route)
}

func (s *CredentialService) RevokeCredential(ctx context.Context, credentialID string, req RevokeCredentialRequest) (*CredentialMutationResponse, bool, error) {
	if !validCredentialUUID(credentialID) {
		return nil, false, ErrCredentialNotFound
	}
	if err := validateCredentialUUID("operation_id", req.OperationID); err != nil {
		return nil, false, err
	}
	if req.ExpectedRevision < 1 {
		return nil, false, ErrCredentialInvalid
	}
	if len(req.Reason) > 500 {
		return nil, false, ErrCredentialInvalid
	}
	// Use a per-call adapter variable captured by the mutation closure; the
	// store may contain the credential under any protocol/route.
	var adapter CredentialAdapter
	requestHash, err := credentialRequestHash("revoke", credentialID, req.ExpectedRevision, req.Reason)
	if err != nil {
		return nil, false, err
	}
	ctx, cancel := defaultCredentialContext(ctx)
	defer cancel()

	outcome := &credentialMutationOutcome{action: CredentialOperationRevoke}
	_, err = s.updateWithRetry(func(state *credentialState) error {
		outcome.replayed = false
		outcome.replayFail = false
		outcome.applyFailed = false
		outcome.result = nil
		outcome.previous = nil
		outcome.applied = nil
		if handled, err := checkOperationReplay(state, req.OperationID, CredentialOperationRevoke, credentialID, requestHash, outcome); handled {
			return err
		}
		rec, exists := findCredential(state, credentialID)
		if !exists {
			return ErrCredentialNotFound
		}
		if rec.Kind == CredentialKindBreakglass || rec.State == CredentialStateRevoked {
			return ErrCredentialConflict
		}
		if rec.Revision != req.ExpectedRevision {
			return ErrCredentialRevisionConflict
		}
		adp, ok := s.lookupAdapter(rec.Protocol, rec.Route)
		if !ok {
			return ErrCredentialProtocolUnsupport
		}
		adapter = adp
		oldRec := cloneCredentialRecord(*rec)
		outcome.previous = &oldRec
		if err := adapter.Remove(ctx, oldRec); err != nil {
			outcome.applyFailed = true
			return fmt.Errorf("%w: adapter revoke failed", ErrCredentialApplyFailed)
		}
		now := s.currentTime()
		newRec := cloneCredentialRecord(*rec)
		newRec.State = CredentialStateRevoked
		newRec.Revision++
		newRec.UpdatedAt = now
		appliedAt := now
		newRec.LastAppliedAt = &appliedAt
		newRec.Secret = credentialSecret{}
		*rec = newRec
		appliedSnap := cloneCredentialRecord(newRec)
		outcome.applied = &appliedSnap
		rev, secVer := newRec.Revision, newRec.SecretVersion
		resultMeta := cloneCredential(newRec.Credential)
		op := credentialOperationRecord{
			GateOperation: GateOperation{
				OperationID:        req.OperationID,
				CredentialID:       credentialID,
				Type:               CredentialOperationRevoke,
				State:              CredentialOperationApplied,
				RevisionAfter:      &rev,
				SecretVersionAfter: &secVer,
				CreatedAt:          now,
				UpdatedAt:          now,
			},
			RequestHash: requestHash,
			Result:      &resultMeta,
		}
		appendCredentialOperation(state, op)
		outcome.result = &CredentialMutationResponse{
			Credential: publicCredential(newRec.Credential),
			Operation:  operationSnapshot(op),
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrCredentialApplyFailed) {
			outcome.applyFailed = true
			s.recordFailedOperation(credentialID, req.OperationID, CredentialOperationRevoke, requestHash, s.currentTime())
			return nil, false, ErrCredentialApplyFailed
		}
		if errors.Is(err, ErrCredentialStateAfterCommit) {
			return outcome.result, false, err
		}
		if adapter != nil {
			outcome.rollbackAdapter(ctx, adapter)
		}
		return nil, false, mapCredentialStoreError(err)
	}
	if outcome.replayFail {
		return nil, false, ErrCredentialApplyFailed
	}
	if outcome.result == nil {
		return nil, false, ErrCredentialStateCorrupt
	}
	return outcome.result, outcome.replayed, nil
}

// ObserveCredential returns secret-free credential metadata.
func (s *CredentialService) GetCredential(credentialID string) (*Credential, error) {
	if !validCredentialUUID(credentialID) {
		return nil, ErrCredentialNotFound
	}
	state, err := s.store.Load()
	if err != nil {
		return nil, mapCredentialStoreError(err)
	}
	rec, ok := findCredential(state, credentialID)
	if !ok {
		return nil, ErrCredentialNotFound
	}
	meta := publicCredential(rec.Credential)
	return &meta, nil
}

func (s *CredentialService) ListCredentials(filter CredentialListFilter) (*CredentialListResponse, error) {
	limit := filter.Limit
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return nil, ErrCredentialInvalid
	}
	if filter.Protocol != "" && !filter.Protocol.Valid() {
		return nil, ErrCredentialInvalid
	}
	if filter.Route != "" && !filter.Route.Valid() {
		return nil, ErrCredentialInvalid
	}
	if filter.Kind != "" && !filter.Kind.Valid() {
		return nil, ErrCredentialInvalid
	}
	if filter.State != "" && !filter.State.Valid() {
		return nil, ErrCredentialInvalid
	}
	cursorID := ""
	if filter.Cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(filter.Cursor)
		if err != nil || !strings.HasPrefix(string(raw), "id:") {
			return nil, ErrCredentialInvalid
		}
		cursorID = strings.TrimPrefix(string(raw), "id:")
		if !validCredentialUUID(cursorID) {
			return nil, ErrCredentialInvalid
		}
	}
	state, err := s.store.Load()
	if err != nil {
		return nil, mapCredentialStoreError(err)
	}
	items := make([]Credential, 0, limit)
	nextCursor := ""
	for i := range state.Credentials {
		rec := state.Credentials[i]
		if cursorID != "" && rec.CredentialID <= cursorID {
			continue
		}
		if filter.Protocol != "" && rec.Protocol != filter.Protocol {
			continue
		}
		if filter.Route != "" && rec.Route != filter.Route {
			continue
		}
		if filter.Kind != "" && rec.Kind != filter.Kind {
			continue
		}
		if filter.State != "" && rec.State != filter.State {
			continue
		}
		if len(items) == limit {
			nextCursor = base64.RawURLEncoding.EncodeToString([]byte("id:" + items[len(items)-1].CredentialID))
			break
		}
		items = append(items, publicCredential(rec.Credential))
	}
	resp := &CredentialListResponse{Items: items, NextCursor: nil}
	if nextCursor != "" {
		resp.NextCursor = &nextCursor
	}
	return resp, nil
}

func (s *CredentialService) GetOperation(operationID string) (*GateOperation, error) {
	if !validCredentialUUID(operationID) {
		return nil, ErrCredentialOperationNotFound
	}
	state, err := s.store.Load()
	if err != nil {
		return nil, mapCredentialStoreError(err)
	}
	op, ok := findCredentialOperation(state, operationID)
	if !ok {
		return nil, ErrCredentialOperationNotFound
	}
	out := operationSnapshot(*op)
	return &out, nil
}

func (s *CredentialService) GetSecret(ctx context.Context, credentialID string, req SecretRequest) (*SecretResponse, error) {
	if !validCredentialUUID(credentialID) {
		return nil, ErrCredentialNotFound
	}
	state, err := s.store.Load()
	if err != nil {
		return nil, mapCredentialStoreError(err)
	}
	rec, ok := findCredential(state, credentialID)
	if !ok {
		return nil, ErrCredentialNotFound
	}
	if rec.Kind == CredentialKindBreakglass || rec.State != CredentialStateActive || rec.Secret.empty() {
		return nil, ErrCredentialSecretUnavailable
	}
	adapter, ok := s.lookupAdapter(rec.Protocol, rec.Route)
	if !ok || adapter == nil {
		return nil, ErrCredentialSecretUnavailable
	}
	resp, err := adapter.RenderSecret(cloneCredentialRecord(*rec), req.Format)
	if err != nil {
		if errors.Is(err, ErrCredentialInvalid) || errors.Is(err, ErrCredentialNodeDomain) {
			return nil, err
		}
		return nil, ErrCredentialSecretUnavailable
	}
	if resp == nil || resp.Payload == "" {
		return nil, ErrCredentialSecretUnavailable
	}
	return resp, nil
}

// ServiceHysteriaToken is one service Hysteria 2 token loaded from the
// bootstrap file (service-hy2.json). Service tokens are used only by the
// loopback HTTP auth verifier; they are never stored as credentials, exposed
// through the credential API, counted by pools or affected by managed revoke.
type ServiceHysteriaToken struct {
	Name     string `json:"name"`
	Token    string `json:"token"`
	Username string `json:"username,omitempty"`
}

func normalizeServiceHysteriaTokens(tokens []ServiceHysteriaToken) ([]ServiceHysteriaToken, error) {
	out := make([]ServiceHysteriaToken, 0, len(tokens))
	names := make(map[string]bool, len(tokens))
	seenTokens := make(map[string]bool, len(tokens))
	for _, entry := range tokens {
		entry.Name = strings.TrimSpace(entry.Name)
		entry.Username = strings.TrimSpace(entry.Username)
		if entry.Name == "" {
			entry.Name = entry.Username
		}
		if entry.Name == "" || !validCredentialText(entry.Name, maxCredentialSpecLen) {
			return nil, fmt.Errorf("%w: invalid service Hysteria token name", ErrCredentialInvalid)
		}
		if entry.Token == "" || len(entry.Token) > maxServiceHysteriaTokenLen || !validCredentialText(entry.Token, maxServiceHysteriaTokenLen) {
			return nil, fmt.Errorf("%w: invalid service Hysteria token", ErrCredentialInvalid)
		}
		if entry.Username != "" && !validCredentialText(entry.Username, maxCredentialSpecLen) {
			return nil, fmt.Errorf("%w: invalid service Hysteria token username", ErrCredentialInvalid)
		}
		if names[entry.Name] || seenTokens[entry.Token] {
			return nil, ErrCredentialConflict
		}
		names[entry.Name] = true
		seenTokens[entry.Token] = true
		out = append(out, entry)
	}
	return out, nil
}

// SetServiceHysteriaTokens replaces the in-memory service Hysteria token set.
// Tokens are validated and held only in memory; errors never include token values.
func (s *CredentialService) SetServiceHysteriaTokens(tokens []ServiceHysteriaToken) error {
	if s == nil {
		return ErrCredentialInvalid
	}
	normalized, err := normalizeServiceHysteriaTokens(tokens)
	if err != nil {
		return err
	}
	s.serviceHy2Mu.Lock()
	s.serviceHy2 = normalized
	s.serviceHy2Mu.Unlock()
	return nil
}

// LoadServiceHysteriaTokensFile reads the bootstrap service-hy2.json file. A
// missing, empty path or empty file is not an error. The file must be a regular
// non-symlink file with 0600 permissions. Token values are never logged.
func (s *CredentialService) LoadServiceHysteriaTokensFile(path string) error {
	if s == nil {
		return ErrCredentialInvalid
	}
	if strings.TrimSpace(path) == "" {
		return nil
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return s.SetServiceHysteriaTokens(nil)
	}
	if err != nil {
		return errors.New("service Hysteria token file is unreadable")
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("%w: service Hysteria token file is not a regular file", ErrCredentialStateUnsafe)
	}
	if info.Mode().Perm()&0077 != 0 || info.Mode().Perm()&0600 != 0600 {
		return fmt.Errorf("%w: service Hysteria token file permissions must be 0600", ErrCredentialStateUnsafe)
	}
	data, existed, err := readCredentialFile(path)
	if err != nil {
		return err
	}
	if !existed || len(bytes.TrimSpace(data)) == 0 {
		return s.SetServiceHysteriaTokens(nil)
	}
	var tokens []ServiceHysteriaToken
	if err := json.Unmarshal(data, &tokens); err != nil {
		return fmt.Errorf("%w: service Hysteria token file is invalid JSON", ErrCredentialInvalid)
	}
	return s.SetServiceHysteriaTokens(tokens)
}

// AuthenticateHysteriaToken validates a Hysteria 2 HTTP auth token against
// active managed credentials and bootstrap service tokens without exposing or
// logging any secret material. Managed credential IDs are returned as-is;
// service tokens return their configured name (never a credential_id).
func (s *CredentialService) AuthenticateHysteriaToken(token string) (string, bool) {
	if s == nil || token == "" {
		return "", false
	}
	provided := []byte(token)
	var managedID string
	managedFound := false
	if s.store != nil {
		state, err := s.store.Load()
		if err == nil {
			for i := range state.Credentials {
				rec := &state.Credentials[i]
				if rec.Protocol != CredentialProtocolHy2 || rec.State != CredentialStateActive || rec.Secret.Password == "" {
					continue
				}
				if subtle.ConstantTimeCompare([]byte(rec.Secret.Password), provided) == 1 {
					managedID = rec.CredentialID
					managedFound = true
				}
			}
		}
	}
	s.serviceHy2Mu.RLock()
	var serviceID string
	serviceFound := false
	for i := range s.serviceHy2 {
		entry := s.serviceHy2[i]
		if subtle.ConstantTimeCompare([]byte(entry.Token), provided) == 1 {
			serviceID = entry.Name
			if serviceID == "" {
				serviceID = entry.Username
			}
			serviceFound = true
		}
	}
	s.serviceHy2Mu.RUnlock()
	if managedFound {
		return managedID, true
	}
	if serviceFound {
		return serviceID, true
	}
	return "", false
}

// BreakglassSeed is the bootstrap/operator input for the single reserved
// static direct credential per node. It is intentionally outside the HTTP API.
type BreakglassSeed struct {
	CredentialID string
	Protocol     CredentialProtocol
	Route        CredentialRoute
	Label        *string
	Spec         CredentialSpec
	Secret       *BreakglassSecret
}

type BreakglassSecret struct {
	Password     string
	PrivateKey   string
	PresharedKey string
}

// SeedBreakglass registers a reserved breakglass credential outside the
// public API. The API never creates, rotates, revokes or exposes secrets for
// breakglass records; reconcile ignores them.
func (s *CredentialService) SeedBreakglass(seed BreakglassSeed) (*Credential, error) {
	if !validCredentialUUID(seed.CredentialID) {
		return nil, ErrCredentialInvalid
	}
	if err := validateProtocolRoute(seed.Protocol, seed.Route); err != nil {
		return nil, err
	}
	if seed.Route != CredentialRouteDirect {
		return nil, ErrCredentialInvalidSpec
	}
	if seed.Spec.CascadeMode != "" {
		return nil, ErrCredentialInvalidSpec
	}
	label, err := normalizeCredentialLabel(seed.Label)
	if err != nil {
		return nil, err
	}
	spec := seed.Spec
	if spec.Username != "" && (!validCredentialText(spec.Username, maxCredentialSpecLen) || strings.ContainsAny(spec.Username, "/\\\"'<>")) {
		return nil, ErrCredentialInvalidSpec
	}
	if spec.Listener != "" && (!validCredentialText(spec.Listener, maxCredentialSpecLen) || strings.ContainsAny(spec.Listener, "/\\")) {
		return nil, ErrCredentialInvalidSpec
	}
	if seed.Protocol == CredentialProtocolAWG {
		if spec.ClientIP != "" {
			ip := parseCanonicalIPv4(spec.ClientIP)
			if ip == "" {
				return nil, ErrCredentialInvalidSpec
			}
			spec.ClientIP = ip
		}
	} else if spec.ClientIP != "" {
		return nil, ErrCredentialInvalidSpec
	}
	secret := credentialSecret{}
	secretVersion := 0
	if seed.Secret != nil {
		secret = credentialSecret{Password: seed.Secret.Password, PrivateKey: seed.Secret.PrivateKey, PresharedKey: seed.Secret.PresharedKey}
		if !secret.empty() {
			secretVersion = 1
		}
	}
	if secret.empty() && seed.Protocol != CredentialProtocolAWG {
		// Breakglass may be seeded before its first secret is provisioned.
		secretVersion = 0
	}
	var result *Credential
	_, err = s.updateWithRetry(func(state *credentialState) error {
		for _, existing := range state.Credentials {
			if existing.Kind == CredentialKindBreakglass {
				if existing.CredentialID == seed.CredentialID {
					meta := publicCredential(existing.Credential)
					result = &meta
					return nil
				}
				return ErrCredentialConflict
			}
		}
		if _, exists := findCredential(state, seed.CredentialID); exists {
			return ErrCredentialConflict
		}
		now := s.currentTime()
		rec := credentialRecord{
			Credential: Credential{
				CredentialID:  seed.CredentialID,
				Revision:      1,
				Protocol:      seed.Protocol,
				Route:         seed.Route,
				Kind:          CredentialKindBreakglass,
				State:         CredentialStateActive,
				SecretVersion: secretVersion,
				Label:         label,
				Spec:          spec,
				CreatedAt:     now,
				UpdatedAt:     now,
			},
			Secret: secret,
		}
		state.Credentials = append(state.Credentials, rec)
		meta := publicCredential(rec.Credential)
		result = &meta
		return nil
	})
	if err != nil {
		return nil, mapCredentialStoreError(err)
	}
	return result, nil
}

func parseCanonicalIPv4(value string) string {
	ip := net.ParseIP(value)
	if ip == nil || ip.To4() == nil || ip.String() != value {
		return ""
	}
	return value
}

func normalizeCredentialSpecForKind(kind CredentialKind, protocol CredentialProtocol, route CredentialRoute, spec CredentialSpec) (CredentialSpec, error) {
	if kind == CredentialKindBreakglass && protocol == CredentialProtocolAWG {
		if spec.CascadeMode != "" {
			return CredentialSpec{}, fmt.Errorf("%w: cascade_mode is not valid for breakglass", ErrCredentialInvalidSpec)
		}
		allowed := CredentialSpec{Username: spec.Username, Listener: spec.Listener, ClientIP: spec.ClientIP}
		if allowed.ClientIP != "" {
			if parseCanonicalIPv4(allowed.ClientIP) == "" {
				return CredentialSpec{}, fmt.Errorf("%w: invalid client_ip", ErrCredentialInvalidSpec)
			}
		}
		return allowed, nil
	}
	return normalizeCredentialSpec(protocol, route, spec)
}

func sortedCredentialIDs(state *credentialState) []string {
	ids := make([]string, 0, len(state.Credentials))
	for _, rec := range state.Credentials {
		ids = append(ids, rec.CredentialID)
	}
	slices.Sort(ids)
	return ids
}
