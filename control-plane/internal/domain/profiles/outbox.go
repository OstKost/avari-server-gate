package profiles

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"net/http"
	"time"

	"avari-control-plane/internal/domain/cascade"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

// ProcessOnce забирает пачку операций из outbox с lease и обрабатывает их.
// Single-flight по credential: вторая операция того же credential в пачке
// возвращается в очередь.
func (s *Service) ProcessOnce(ctx context.Context) (int, error) {
	now := s.Now()
	ops, err := s.DB().ClaimOperations(ctx, s.WorkerID, now, time.Duration(s.Cfg.Worker.LeaseSeconds)*time.Second, s.Cfg.Worker.BatchSize)
	if err != nil {
		return 0, err
	}
	busy := map[string]bool{}
	processed := 0
	for i := range ops {
		op := ops[i]
		credKey := ""
		if op.CredentialID != nil {
			credKey = *op.CredentialID
		} else if op.ProfileID != nil {
			credKey = "profile:" + *op.ProfileID
		}
		if credKey != "" && busy[credKey] {
			// возвращаем lease в pending, чтобы не нарушить single-flight
			op.State = "pending"
			op.LeaseOwner = ""
			op.LeaseUntil = nil
			op.UpdatedAt = s.Now()
			_ = s.DB().UpdateOperation(ctx, &op)
			continue
		}
		if credKey != "" {
			busy[credKey] = true
		}
		s.processOperation(ctx, op)
		processed++
	}
	return processed, nil
}

func (s *Service) backoff(op *store.Operation) time.Duration {
	base := time.Duration(s.Cfg.Worker.BaseBackoffMS) * time.Millisecond
	if base <= 0 {
		base = 500 * time.Millisecond
	}
	maxB := time.Duration(s.Cfg.Worker.MaxBackoffMS) * time.Millisecond
	if maxB <= 0 {
		maxB = 30 * time.Second
	}
	shift := op.Attempts - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 16 {
		shift = 16
	}
	d := base * time.Duration(1<<uint(shift))
	if d > maxB {
		d = maxB
	}
	// jitter до 25% детерминированно от id+attempts (без глобального rand)
	h := fnv.New64a()
	_, _ = h.Write([]byte(op.ID))
	_, _ = h.Write([]byte{byte(op.Attempts)})
	jitter := time.Duration(h.Sum64() % uint64(d/4+1))
	return d + jitter
}

func (s *Service) retryOperation(ctx context.Context, op *store.Operation, gerr error, uncertain bool) {
	now := s.Now()
	next := now.Add(s.backoff(op))
	op.State = "pending"
	if uncertain {
		op.State = "unknown"
	}
	op.ErrorCode = gate.ErrorCode(gerr)
	op.ErrorMessage = sanitizeErrMessage(gerr)
	op.LastErrorClass = errorClass(gerr)
	op.NextAttemptAt = &next
	op.LeaseOwner = ""
	op.LeaseUntil = nil
	op.UpdatedAt = now
	if err := s.DB().UpdateOperation(ctx, op); err != nil {
		s.Log.Error("update operation retry failed", "error", err.Error(), "operation_id", op.ID)
	}
}

func sanitizeErrMessage(err error) string {
	var ae *gate.APIError
	if errors.As(err, &ae) {
		msg := ae.Message
		if len(msg) > 200 {
			msg = msg[:200]
		}
		if msg == "" {
			msg = ae.Code
		}
		return msg
	}
	return gate.ErrorCode(err)
}

func errorClass(err error) string {
	var ae *gate.APIError
	if errors.As(err, &ae) {
		return "api_" + ae.Code
	}
	var te *gate.TransportError
	if errors.As(err, &te) {
		return te.Class
	}
	return "unknown"
}

func (s *Service) failOperation(ctx context.Context, op *store.Operation, gerr error, profileStatus string) {
	now := s.Now()
	op.State = "failed"
	op.ErrorCode = gate.ErrorCode(gerr)
	op.ErrorMessage = sanitizeErrMessage(gerr)
	op.LastErrorClass = errorClass(gerr)
	op.LeaseOwner = ""
	op.LeaseUntil = nil
	op.NextAttemptAt = nil
	op.CompletedAt = &now
	op.UpdatedAt = now
	_ = s.DB().WithTx(ctx, func(tx store.Store) error {
		if op.ProfileID != nil && profileStatus != "" {
			if p, err := tx.GetProfile(ctx, *op.ProfileID); err == nil {
				oldRev := p.Revision
				p.Status = profileStatus
				p.Revision++
				p.UpdatedAt = now
				if err := tx.UpdateProfile(ctx, p, oldRev); err != nil && !errors.Is(err, store.ErrRevisionConflict) {
					return err
				}
				if op.CredentialID != nil && profileStatus == "failed" {
					if c, err := tx.GetCredential(ctx, *op.CredentialID); err == nil {
						c.State = "missing"
						c.UpdatedAt = now
						_ = tx.UpdateCredential(ctx, c)
					}
				}
				if profileStatus == "failed" {
					if reg, rerr := tx.GetRegistrationByUserID(ctx, p.UserID); rerr == nil && reg.BootstrapProfileID != nil && *reg.BootstrapProfileID == p.ID {
						_ = tx.UpdateRegistrationBootstrap(ctx, reg.ID, "failed", p.ID, op.ID, op.ErrorCode, now)
					}
				}
			}
		}
		return tx.UpdateOperation(ctx, op)
	})
	s.AuditSystem(ctx, "operation.failed", "operation", op.ID, op.ID, "failure", shared.AuditMeta{"type": op.Type, "error_code": op.ErrorCode})
}

// observeOperation пытается узнать результат потерянного ответа через Gate.
// Возвращает (applied, result, error).
func (s *Service) observeOperation(ctx context.Context, ep gate.NodeEndpoint, opID string) (bool, *gate.GateOperation, error) {
	gop, err := s.Gate.GetOperation(ctx, ep, opID)
	if err != nil {
		return false, nil, err
	}
	return gop.State == "applied", gop, nil
}

func (s *Service) processOperation(ctx context.Context, op store.Operation) {
	nodeID := ""
	if op.NodeID != nil {
		nodeID = *op.NodeID
	}
	if nodeID == "" {
		s.failOperation(ctx, &op, &gate.APIError{StatusCode: 400, Code: "NO_ELIGIBLE_NODE", Message: "operation has no node"}, "failed")
		return
	}
	node, err := s.DB().GetNode(ctx, nodeID)
	if err != nil {
		s.retryOperation(ctx, &op, &gate.TransportError{Class: "connect_failed", Err: errors.New("node not found")}, false)
		return
	}
	ep, err := s.Endpoint(ctx, node)
	if err != nil {
		s.retryOperation(ctx, &op, &gate.TransportError{Class: "connect_failed", Err: errors.New("gate token unavailable")}, false)
		return
	}
	switch op.Type {
	case "create_profile":
		s.applyCreate(ctx, &op, node, ep)
	case "rotate_profile":
		s.applyRotate(ctx, &op, node, ep)
	case "revoke_profile":
		s.applyRevoke(ctx, &op, node, ep)
	case "switch_cascade_exit":
		s.applySwitchCascade(ctx, &op, node, ep)
	default:
		s.failOperation(ctx, &op, &gate.APIError{StatusCode: 400, Code: "VALIDATION_ERROR", Message: "unsupported operation type"}, "")
	}
}

// A successful operation alone cannot confirm the effective routing mode after
// a lost response. Read back that exact credential revision before publishing it.
func (s *Service) confirmAWGMode(ctx context.Context, ep gate.NodeEndpoint, op *store.Operation, cred *store.Credential, revision int64, requested string, observed *gate.Credential) bool {
	if cred.Protocol != "awg" || cred.Route != "cascade" {
		return true
	}
	if observed == nil {
		var err error
		observed, err = s.Gate.GetCredential(ctx, ep, cred.CredentialID)
		if err != nil {
			s.retryOperation(ctx, op, err, true)
			return false
		}
	}
	if requested == "" {
		requested = cascade.EffectiveCascadeMode(cred.Protocol, cred.Route, cred.SpecJSON)
	}
	if observed == nil || observed.CredentialID != cred.CredentialID || observed.Revision != revision ||
		observed.State != "active" || cascade.EffectiveCascadeMode(observed.Protocol, observed.Route, string(observed.Spec)) != requested {
		s.retryOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: "APPLY_FAILED", Message: "AWG mode not confirmed"}, true)
		return false
	}
	return true
}

func (s *Service) applyCreate(ctx context.Context, op *store.Operation, node *store.Node, ep gate.NodeEndpoint) {
	cred, err := s.DB().GetCredential(ctx, *op.CredentialID)
	if err != nil {
		s.failOperation(ctx, op, &gate.APIError{StatusCode: 409, Code: "CREDENTIAL_CONFLICT", Message: "credential reference missing"}, "failed")
		return
	}
	var payload struct {
		Label       string `json:"label"`
		CascadeMode string `json:"cascade_mode"`
	}
	_ = json.Unmarshal([]byte(op.PayloadJSON), &payload)
	spec := cascade.GateSpecFromCredential(cred)
	if cred.Protocol == "awg" && cred.Route == "cascade" {
		mode := cascade.EffectiveCascadeMode(cred.Protocol, cred.Route, cred.SpecJSON)
		if cascade.CascadeModeFromSpecJSON(cred.SpecJSON) == "" && cascade.ValidCascadeMode(payload.CascadeMode) {
			mode = payload.CascadeMode
		}
		spec.CascadeMode = mode
		if mode == cascade.CascadeModeSplit && !s.Cascade.NodeSupportsAWGCascadeModes(node.ID, s.Now()) {
			spec.CascadeMode = "" // pre-P2 Gate accepts only the legacy spec
		}
		cred.SpecJSON = cascade.SpecJSONWithCascadeMode(cred.SpecJSON, mode)
	}
	req := gate.CreateCredentialRequest{
		CredentialID: cred.CredentialID, OperationID: op.ID, Protocol: cred.Protocol, Route: cred.Route, Label: payload.Label,
		Spec: spec,
	}
	res, gerr := s.Gate.CreateCredential(ctx, ep, req)
	if gerr != nil {
		s.HandleGateFailure(ctx, node, gerr, "credential.create")
		// lost reply / повтор: проверяем операцию на Gate
		if applied, gop, oerr := s.observeOperation(ctx, ep, op.ID); oerr == nil {
			if applied {
				rev := cred.GateRevision
				if gop.RevisionAfter != nil {
					rev = *gop.RevisionAfter
				}
				if !s.confirmAWGMode(ctx, ep, op, cred, rev, "", nil) {
					return
				}
				s.completeCreate(ctx, op, cred, rev, "active")
				return
			}
			if gop.State == "failed" {
				code := "APPLY_FAILED"
				if gop.Error != nil {
					code = gop.Error.Code
				}
				s.failOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: code, Message: "gate operation failed"}, "failed")
				return
			}
		}
		var ae *gate.APIError
		if errors.As(gerr, &ae) {
			if ae.StatusCode == http.StatusConflict {
				// повтор с другим operation_id/параметрами либо конфликт
				s.failOperation(ctx, op, gerr, "failed")
				return
			}
			if ae.StatusCode == 400 || ae.StatusCode == 422 || ae.StatusCode == 401 || ae.StatusCode == 403 {
				s.failOperation(ctx, op, gerr, "failed")
				return
			}
			if ae.StatusCode >= 500 || ae.StatusCode == 429 || ae.StatusCode == 408 {
				s.retryOperation(ctx, op, gerr, ae.StatusCode >= 500)
				return
			}
		}
		s.retryOperation(ctx, op, gerr, true)
		return
	}
	if res.Operation.State == "failed" {
		s.failOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: "APPLY_FAILED", Message: "gate apply failed"}, "failed")
		return
	}
	rev := res.Credential.Revision
	state := "active"
	if res.Credential.State != "" {
		state = res.Credential.State
	}
	if !s.confirmAWGMode(ctx, ep, op, cred, rev, "", &res.Credential) {
		return
	}
	s.completeCreate(ctx, op, cred, rev, state)
}

func (s *Service) completeCreate(ctx context.Context, op *store.Operation, cred *store.Credential, gateRev int64, credState string) {
	now := s.Now()
	err := s.DB().WithTx(ctx, func(tx store.Store) error {
		cred.GateRevision = gateRev
		cred.State = credState
		cred.LastSeenAt = &now
		cred.UpdatedAt = now
		if err := tx.UpdateCredential(ctx, cred); err != nil {
			return err
		}
		if op.ProfileID != nil {
			if p, err := tx.GetProfile(ctx, *op.ProfileID); err == nil {
				oldRev := p.Revision
				if p.Status == "provisioning" {
					p.Status = "active"
					p.Revision++
				}
				p.LastObservedAt = &now
				p.UpdatedAt = now
				if err := tx.UpdateProfile(ctx, p, oldRev); err != nil && !errors.Is(err, store.ErrRevisionConflict) {
					return err
				}
				if reg, rerr := tx.GetRegistrationByUserID(ctx, p.UserID); rerr == nil && reg.BootstrapProfileID != nil && *reg.BootstrapProfileID == p.ID {
					_ = tx.UpdateRegistrationBootstrap(ctx, reg.ID, "ready", p.ID, op.ID, "", now)
				}
			}
		}
		op.State = "applied"
		op.ErrorCode, op.ErrorMessage, op.LastErrorClass = "", "", ""
		op.NextAttemptAt, op.LeaseOwner, op.LeaseUntil = nil, "", nil
		op.CompletedAt = &now
		op.UpdatedAt = now
		return tx.UpdateOperation(ctx, op)
	})
	if err != nil {
		s.Log.Error("complete create failed", "error", err.Error(), "operation_id", op.ID)
		return
	}
	s.AuditSystem(ctx, "profile.provisioned", "profile", ptrVal(op.ProfileID), op.ID, "success", shared.AuditMeta{"credential_id": ptrVal(op.CredentialID)})
}

func ptrVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *Service) applyRotate(ctx context.Context, op *store.Operation, node *store.Node, ep gate.NodeEndpoint) {
	cred, err := s.DB().GetCredential(ctx, *op.CredentialID)
	if err != nil {
		s.failOperation(ctx, op, &gate.APIError{StatusCode: 409, Code: "CREDENTIAL_CONFLICT", Message: "credential reference missing"}, "failed")
		return
	}
	var payload struct {
		Reason      string `json:"reason"`
		CascadeMode string `json:"cascade_mode"`
	}
	_ = json.Unmarshal([]byte(op.PayloadJSON), &payload)
	if payload.CascadeMode != "" && !cascade.ValidCascadeMode(payload.CascadeMode) {
		s.failOperation(ctx, op, &gate.APIError{StatusCode: 400, Code: "VALIDATION_ERROR", Message: "invalid cascade_mode"}, "active")
		return
	}
	req := gate.RotateCredentialRequest{
		OperationID: op.ID, ExpectedRevision: cred.GateRevision, Reason: payload.Reason, CascadeMode: payload.CascadeMode,
	}
	res, gerr := s.Gate.RotateCredential(ctx, ep, cred.CredentialID, req)
	if gerr != nil {
		s.HandleGateFailure(ctx, node, gerr, "credential.rotate")
		if applied, gop, oerr := s.observeOperation(ctx, ep, op.ID); oerr == nil {
			if applied {
				rev := cred.GateRevision + 1
				if gop.RevisionAfter != nil {
					rev = *gop.RevisionAfter
				}
				if !s.confirmAWGMode(ctx, ep, op, cred, rev, payload.CascadeMode, nil) {
					return
				}
				s.completeRotate(ctx, op, cred, rev, payload.CascadeMode, "")
				return
			}
			if gop.State == "failed" {
				s.failOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: "APPLY_FAILED", Message: "gate operation failed"}, "active")
				return
			}
		}
		var ae *gate.APIError
		if errors.As(gerr, &ae) {
			if ae.StatusCode == http.StatusConflict {
				// Ревизия на Gate разошлась: синхронизируем и пробуем ещё раз с той же операцией.
				if observed, gcerr := s.Gate.GetCredential(ctx, ep, cred.CredentialID); gcerr == nil {
					if observed.Revision != cred.GateRevision {
						cred.GateRevision = observed.Revision
						cred.UpdatedAt = s.Now()
						_ = s.DB().UpdateCredential(ctx, cred)
						s.retryOperation(ctx, op, gerr, false)
						return
					}
				}
				s.failOperation(ctx, op, gerr, "active")
				return
			}
			if ae.StatusCode == 400 || ae.StatusCode == 404 || ae.StatusCode == 401 || ae.StatusCode == 403 {
				s.failOperation(ctx, op, gerr, "active")
				return
			}
			s.retryOperation(ctx, op, gerr, ae.StatusCode >= 500)
			return
		}
		s.retryOperation(ctx, op, gerr, true)
		return
	}
	if res.Operation.State == "failed" {
		s.failOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: "APPLY_FAILED", Message: "gate apply failed"}, "active")
		return
	}
	if !s.confirmAWGMode(ctx, ep, op, cred, res.Credential.Revision, payload.CascadeMode, &res.Credential) {
		return
	}
	s.completeRotate(ctx, op, cred, res.Credential.Revision, payload.CascadeMode, string(res.Credential.Spec))
}

func (s *Service) completeRotate(ctx context.Context, op *store.Operation, cred *store.Credential, gateRev int64, requestedMode, gateSpecJSON string) {
	now := s.Now()
	err := s.DB().WithTx(ctx, func(tx store.Store) error {
		if cred.Protocol == "awg" && cred.Route == "cascade" {
			mode := ""
			if gateMode := cascade.CascadeModeFromSpecJSON(gateSpecJSON); gateMode != "" {
				mode = gateMode
			} else if cascade.ValidCascadeMode(requestedMode) {
				mode = requestedMode
			} else {
				mode = cascade.EffectiveCascadeMode(cred.Protocol, cred.Route, cred.SpecJSON)
			}
			cred.SpecJSON = cascade.SpecJSONWithCascadeMode(cred.SpecJSON, mode)
		}
		cred.GateRevision = gateRev
		cred.State = "active"
		cred.LastSeenAt = &now
		cred.UpdatedAt = now
		if err := tx.UpdateCredential(ctx, cred); err != nil {
			return err
		}
		if op.ProfileID != nil {
			if p, err := tx.GetProfile(ctx, *op.ProfileID); err == nil {
				oldRev := p.Revision
				if p.Status != "active" {
					p.Status = "active"
					p.Revision++
				}
				p.LastObservedAt = &now
				p.UpdatedAt = now
				if err := tx.UpdateProfile(ctx, p, oldRev); err != nil && !errors.Is(err, store.ErrRevisionConflict) {
					return err
				}
			}
		}
		op.State = "applied"
		op.ErrorCode, op.ErrorMessage, op.LastErrorClass = "", "", ""
		op.NextAttemptAt, op.LeaseOwner, op.LeaseUntil = nil, "", nil
		op.CompletedAt = &now
		op.UpdatedAt = now
		return tx.UpdateOperation(ctx, op)
	})
	if err != nil {
		s.Log.Error("complete rotate failed", "error", err.Error(), "operation_id", op.ID)
		return
	}
	s.AuditSystem(ctx, "profile.rotated", "profile", ptrVal(op.ProfileID), op.ID, "success", shared.AuditMeta{"gate_revision": gateRev})
}

func (s *Service) applyRevoke(ctx context.Context, op *store.Operation, node *store.Node, ep gate.NodeEndpoint) {
	cred, err := s.DB().GetCredential(ctx, *op.CredentialID)
	if err != nil {
		s.failOperation(ctx, op, &gate.APIError{StatusCode: 409, Code: "CREDENTIAL_CONFLICT", Message: "credential reference missing"}, "revoked")
		return
	}
	var payload struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal([]byte(op.PayloadJSON), &payload)
	req := gate.RevokeCredentialRequest{OperationID: op.ID, ExpectedRevision: cred.GateRevision, Reason: payload.Reason}
	res, gerr := s.Gate.RevokeCredential(ctx, ep, cred.CredentialID, req)
	if gerr != nil {
		s.HandleGateFailure(ctx, node, gerr, "credential.revoke")
		if applied, gop, oerr := s.observeOperation(ctx, ep, op.ID); oerr == nil {
			if applied {
				rev := cred.GateRevision + 1
				if gop.RevisionAfter != nil {
					rev = *gop.RevisionAfter
				}
				s.completeRevoke(ctx, op, cred, rev)
				return
			}
			if gop.State == "failed" {
				s.failOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: "APPLY_FAILED", Message: "gate operation failed"}, "")
				return
			}
		}
		var ae *gate.APIError
		if errors.As(gerr, &ae) {
			if ae.StatusCode == http.StatusNotFound && ae.Code == "CREDENTIAL_NOT_FOUND" {
				// credential уже отсутствует на Gate — отзыв считаем подтверждённым
				s.completeRevoke(ctx, op, cred, cred.GateRevision+1)
				return
			}
			if ae.StatusCode == http.StatusConflict {
				if observed, gcerr := s.Gate.GetCredential(ctx, ep, cred.CredentialID); gcerr == nil {
					if observed.State == "revoked" {
						s.completeRevoke(ctx, op, cred, observed.Revision)
						return
					}
					if observed.Revision != cred.GateRevision {
						cred.GateRevision = observed.Revision
						cred.UpdatedAt = s.Now()
						_ = s.DB().UpdateCredential(ctx, cred)
						s.retryOperation(ctx, op, gerr, false)
						return
					}
				}
				s.failOperation(ctx, op, gerr, "")
				return
			}
			if ae.StatusCode == 400 || ae.StatusCode == 401 || ae.StatusCode == 403 {
				s.failOperation(ctx, op, gerr, "")
				return
			}
			s.retryOperation(ctx, op, gerr, ae.StatusCode >= 500)
			return
		}
		s.retryOperation(ctx, op, gerr, true)
		return
	}
	if res.Operation.State == "failed" {
		s.failOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: "APPLY_FAILED", Message: "gate apply failed"}, "")
		return
	}
	s.completeRevoke(ctx, op, cred, res.Credential.Revision)
}

func (s *Service) completeRevoke(ctx context.Context, op *store.Operation, cred *store.Credential, gateRev int64) {
	now := s.Now()
	err := s.DB().WithTx(ctx, func(tx store.Store) error {
		cred.GateRevision = gateRev
		cred.State = "revoked"
		cred.LastSeenAt = &now
		cred.UpdatedAt = now
		if err := tx.UpdateCredential(ctx, cred); err != nil {
			return err
		}
		if op.ProfileID != nil {
			if p, err := tx.GetProfile(ctx, *op.ProfileID); err == nil {
				oldRev := p.Revision
				if p.Status != "revoked" {
					p.Status = "revoked"
					p.Revision++
				}
				p.LastObservedAt = &now
				p.UpdatedAt = now
				if err := tx.UpdateProfile(ctx, p, oldRev); err != nil && !errors.Is(err, store.ErrRevisionConflict) {
					return err
				}
			}
		}
		op.State = "applied"
		op.ErrorCode, op.ErrorMessage, op.LastErrorClass = "", "", ""
		op.NextAttemptAt, op.LeaseOwner, op.LeaseUntil = nil, "", nil
		op.CompletedAt = &now
		op.UpdatedAt = now
		return tx.UpdateOperation(ctx, op)
	})
	if err != nil {
		s.Log.Error("complete revoke failed", "error", err.Error(), "operation_id", op.ID)
		return
	}
	s.AuditSystem(ctx, "profile.revoked", "profile", ptrVal(op.ProfileID), op.ID, "success", shared.AuditMeta{"credential_id": ptrVal(op.CredentialID)})
}

func (s *Service) applySwitchCascade(ctx context.Context, op *store.Operation, node *store.Node, ep gate.NodeEndpoint) {
	var payload struct {
		Protocol     string `json:"protocol"`
		TargetNodeID string `json:"target_exit_node_id"`
		TargetExitID string `json:"gate_exit_id"`
		Version      int64  `json:"version"`
		Reason       string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(op.PayloadJSON), &payload); err != nil || payload.Protocol == "" || payload.TargetExitID == "" {
		s.failOperation(ctx, op, &gate.APIError{StatusCode: 400, Code: "VALIDATION_ERROR", Message: "invalid switch payload"}, "")
		return
	}
	cascade, gerr := s.Gate.SwitchCascade(ctx, ep, payload.Protocol, gate.CascadeSwitchRequest{
		OperationID: op.ID, Version: payload.Version, TargetExit: payload.TargetExitID,
	})
	if gerr != nil {
		s.HandleGateFailure(ctx, node, gerr, "cascade.switch")
		var ae *gate.APIError
		if errors.As(gerr, &ae) && (ae.StatusCode == 400 || ae.StatusCode == 404 || ae.StatusCode == 409) {
			s.failOperation(ctx, op, gerr, "")
			s.AuditSystem(ctx, "cascade.switch_failed", "cascade", payload.Protocol, op.ID, "failure", shared.AuditMeta{"error_code": ae.Code})
			return
		}
		s.retryOperation(ctx, op, gerr, false)
		return
	}
	if cascade != nil {
		_ = s.Cascade.SyncCascadeFromGate(ctx, payload.Protocol, *cascade, s.Now())
	}
	now := s.Now()
	op.State = "applied"
	op.ErrorCode, op.ErrorMessage, op.LastErrorClass = "", "", ""
	op.NextAttemptAt, op.LeaseOwner, op.LeaseUntil = nil, "", nil
	op.CompletedAt = &now
	op.UpdatedAt = now
	_ = s.DB().UpdateOperation(ctx, op)
	s.AuditSystem(ctx, "cascade.switched", "cascade", payload.Protocol, op.ID, "success", shared.AuditMeta{
		"target_exit_node_id": payload.TargetNodeID, "reason": payload.Reason,
	})
}
