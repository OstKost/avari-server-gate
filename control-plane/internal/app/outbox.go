package app

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"net/http"
	"time"

	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

// ProcessOnce забирает пачку операций из outbox с lease и обрабатывает их.
// Single-flight по credential: вторая операция того же credential в пачке
// возвращается в очередь.
func (a *App) ProcessOnce(ctx context.Context) (int, error) {
	now := a.now()
	ops, err := a.Store.ClaimOperations(ctx, a.workerID, now, time.Duration(a.Cfg.Worker.LeaseSeconds)*time.Second, a.Cfg.Worker.BatchSize)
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
			op.UpdatedAt = a.now()
			_ = a.Store.UpdateOperation(ctx, &op)
			continue
		}
		if credKey != "" {
			busy[credKey] = true
		}
		a.processOperation(ctx, op)
		processed++
	}
	return processed, nil
}

// RunOutbox — фоновый цикл воркера.
func (a *App) RunOutbox(ctx context.Context) {
	interval := time.Duration(a.Cfg.Worker.PollIntervalMS) * time.Millisecond
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := a.ProcessOnce(ctx); err != nil {
				a.Log.Error("outbox iteration failed", "error", err.Error())
			}
		}
	}
}

func (a *App) backoff(op *store.Operation) time.Duration {
	base := time.Duration(a.Cfg.Worker.BaseBackoffMS) * time.Millisecond
	if base <= 0 {
		base = 500 * time.Millisecond
	}
	maxB := time.Duration(a.Cfg.Worker.MaxBackoffMS) * time.Millisecond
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

func (a *App) retryOperation(ctx context.Context, op *store.Operation, gerr error, uncertain bool) {
	now := a.now()
	next := now.Add(a.backoff(op))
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
	if err := a.Store.UpdateOperation(ctx, op); err != nil {
		a.Log.Error("update operation retry failed", "error", err.Error(), "operation_id", op.ID)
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

func (a *App) failOperation(ctx context.Context, op *store.Operation, gerr error, profileStatus string) {
	now := a.now()
	op.State = "failed"
	op.ErrorCode = gate.ErrorCode(gerr)
	op.ErrorMessage = sanitizeErrMessage(gerr)
	op.LastErrorClass = errorClass(gerr)
	op.LeaseOwner = ""
	op.LeaseUntil = nil
	op.NextAttemptAt = nil
	op.CompletedAt = &now
	op.UpdatedAt = now
	_ = a.Store.WithTx(ctx, func(tx store.Store) error {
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
	a.auditSystem(ctx, "operation.failed", "operation", op.ID, op.ID, "failure", auditMeta{"type": op.Type, "error_code": op.ErrorCode})
}

// observeOperation пытается узнать результат потерянного ответа через Gate.
// Возвращает (applied, result, error).
func (a *App) observeOperation(ctx context.Context, ep gate.NodeEndpoint, opID string) (bool, *gate.GateOperation, error) {
	gop, err := a.Gate.GetOperation(ctx, ep, opID)
	if err != nil {
		return false, nil, err
	}
	return gop.State == "applied", gop, nil
}

func (a *App) processOperation(ctx context.Context, op store.Operation) {
	nodeID := ""
	if op.NodeID != nil {
		nodeID = *op.NodeID
	}
	if nodeID == "" {
		a.failOperation(ctx, &op, &gate.APIError{StatusCode: 400, Code: "NO_ELIGIBLE_NODE", Message: "operation has no node"}, "failed")
		return
	}
	node, err := a.Store.GetNode(ctx, nodeID)
	if err != nil {
		a.retryOperation(ctx, &op, &gate.TransportError{Class: "connect_failed", Err: errors.New("node not found")}, false)
		return
	}
	ep, err := a.Endpoint(ctx, node)
	if err != nil {
		a.retryOperation(ctx, &op, &gate.TransportError{Class: "connect_failed", Err: errors.New("gate token unavailable")}, false)
		return
	}
	switch op.Type {
	case "create_profile":
		a.applyCreate(ctx, &op, node, ep)
	case "rotate_profile":
		a.applyRotate(ctx, &op, node, ep)
	case "revoke_profile":
		a.applyRevoke(ctx, &op, node, ep)
	case "switch_cascade_exit":
		a.applySwitchCascade(ctx, &op, node, ep)
	default:
		a.failOperation(ctx, &op, &gate.APIError{StatusCode: 400, Code: "VALIDATION_ERROR", Message: "unsupported operation type"}, "")
	}
}

// A successful operation alone cannot confirm the effective routing mode after
// a lost response. Read back that exact credential revision before publishing it.
func (a *App) confirmAWGMode(ctx context.Context, ep gate.NodeEndpoint, op *store.Operation, cred *store.Credential, revision int64, requested string, observed *gate.Credential) bool {
	if cred.Protocol != "awg" || cred.Route != "cascade" {
		return true
	}
	if observed == nil {
		var err error
		observed, err = a.Gate.GetCredential(ctx, ep, cred.CredentialID)
		if err != nil {
			a.retryOperation(ctx, op, err, true)
			return false
		}
	}
	if requested == "" {
		requested = effectiveCascadeMode(cred.Protocol, cred.Route, cred.SpecJSON)
	}
	if observed == nil || observed.CredentialID != cred.CredentialID || observed.Revision != revision ||
		observed.State != "active" || effectiveCascadeMode(observed.Protocol, observed.Route, string(observed.Spec)) != requested {
		a.retryOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: "APPLY_FAILED", Message: "AWG mode not confirmed"}, true)
		return false
	}
	return true
}

func (a *App) applyCreate(ctx context.Context, op *store.Operation, node *store.Node, ep gate.NodeEndpoint) {
	cred, err := a.Store.GetCredential(ctx, *op.CredentialID)
	if err != nil {
		a.failOperation(ctx, op, &gate.APIError{StatusCode: 409, Code: "CREDENTIAL_CONFLICT", Message: "credential reference missing"}, "failed")
		return
	}
	var payload struct {
		Label       string `json:"label"`
		CascadeMode string `json:"cascade_mode"`
	}
	_ = json.Unmarshal([]byte(op.PayloadJSON), &payload)
	spec := gateSpecFromCredential(cred)
	if cred.Protocol == "awg" && cred.Route == "cascade" {
		mode := effectiveCascadeMode(cred.Protocol, cred.Route, cred.SpecJSON)
		if cascadeModeFromSpecJSON(cred.SpecJSON) == "" && validCascadeMode(payload.CascadeMode) {
			mode = payload.CascadeMode
		}
		spec.CascadeMode = mode
		if mode == cascadeModeSplit && !a.nodeSupportsAWGCascadeModes(node.ID, a.now()) {
			spec.CascadeMode = "" // pre-P2 Gate accepts only the legacy spec
		}
		cred.SpecJSON = specJSONWithCascadeMode(cred.SpecJSON, mode)
	}
	req := gate.CreateCredentialRequest{
		CredentialID: cred.CredentialID, OperationID: op.ID, Protocol: cred.Protocol, Route: cred.Route, Label: payload.Label,
		Spec: spec,
	}
	res, gerr := a.Gate.CreateCredential(ctx, ep, req)
	if gerr != nil {
		a.handleGateFailure(ctx, node, gerr, "credential.create")
		// lost reply / повтор: проверяем операцию на Gate
		if applied, gop, oerr := a.observeOperation(ctx, ep, op.ID); oerr == nil {
			if applied {
				rev := cred.GateRevision
				if gop.RevisionAfter != nil {
					rev = *gop.RevisionAfter
				}
				if !a.confirmAWGMode(ctx, ep, op, cred, rev, "", nil) {
					return
				}
				a.completeCreate(ctx, op, cred, rev, "active")
				return
			}
			if gop.State == "failed" {
				code := "APPLY_FAILED"
				if gop.Error != nil {
					code = gop.Error.Code
				}
				a.failOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: code, Message: "gate operation failed"}, "failed")
				return
			}
		}
		var ae *gate.APIError
		if errors.As(gerr, &ae) {
			if ae.StatusCode == http.StatusConflict {
				// повтор с другим operation_id/параметрами либо конфликт
				a.failOperation(ctx, op, gerr, "failed")
				return
			}
			if ae.StatusCode == 400 || ae.StatusCode == 422 || ae.StatusCode == 401 || ae.StatusCode == 403 {
				a.failOperation(ctx, op, gerr, "failed")
				return
			}
			if ae.StatusCode >= 500 || ae.StatusCode == 429 || ae.StatusCode == 408 {
				a.retryOperation(ctx, op, gerr, ae.StatusCode >= 500)
				return
			}
		}
		a.retryOperation(ctx, op, gerr, true)
		return
	}
	if res.Operation.State == "failed" {
		a.failOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: "APPLY_FAILED", Message: "gate apply failed"}, "failed")
		return
	}
	rev := res.Credential.Revision
	state := "active"
	if res.Credential.State != "" {
		state = res.Credential.State
	}
	if !a.confirmAWGMode(ctx, ep, op, cred, rev, "", &res.Credential) {
		return
	}
	a.completeCreate(ctx, op, cred, rev, state)
}

func (a *App) completeCreate(ctx context.Context, op *store.Operation, cred *store.Credential, gateRev int64, credState string) {
	now := a.now()
	err := a.Store.WithTx(ctx, func(tx store.Store) error {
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
		a.Log.Error("complete create failed", "error", err.Error(), "operation_id", op.ID)
		return
	}
	a.auditSystem(ctx, "profile.provisioned", "profile", ptrVal(op.ProfileID), op.ID, "success", auditMeta{"credential_id": ptrVal(op.CredentialID)})
}

func ptrVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (a *App) applyRotate(ctx context.Context, op *store.Operation, node *store.Node, ep gate.NodeEndpoint) {
	cred, err := a.Store.GetCredential(ctx, *op.CredentialID)
	if err != nil {
		a.failOperation(ctx, op, &gate.APIError{StatusCode: 409, Code: "CREDENTIAL_CONFLICT", Message: "credential reference missing"}, "failed")
		return
	}
	var payload struct {
		Reason      string `json:"reason"`
		CascadeMode string `json:"cascade_mode"`
	}
	_ = json.Unmarshal([]byte(op.PayloadJSON), &payload)
	if payload.CascadeMode != "" && !validCascadeMode(payload.CascadeMode) {
		a.failOperation(ctx, op, &gate.APIError{StatusCode: 400, Code: "VALIDATION_ERROR", Message: "invalid cascade_mode"}, "active")
		return
	}
	req := gate.RotateCredentialRequest{
		OperationID: op.ID, ExpectedRevision: cred.GateRevision, Reason: payload.Reason, CascadeMode: payload.CascadeMode,
	}
	res, gerr := a.Gate.RotateCredential(ctx, ep, cred.CredentialID, req)
	if gerr != nil {
		a.handleGateFailure(ctx, node, gerr, "credential.rotate")
		if applied, gop, oerr := a.observeOperation(ctx, ep, op.ID); oerr == nil {
			if applied {
				rev := cred.GateRevision + 1
				if gop.RevisionAfter != nil {
					rev = *gop.RevisionAfter
				}
				if !a.confirmAWGMode(ctx, ep, op, cred, rev, payload.CascadeMode, nil) {
					return
				}
				a.completeRotate(ctx, op, cred, rev, payload.CascadeMode, "")
				return
			}
			if gop.State == "failed" {
				a.failOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: "APPLY_FAILED", Message: "gate operation failed"}, "active")
				return
			}
		}
		var ae *gate.APIError
		if errors.As(gerr, &ae) {
			if ae.StatusCode == http.StatusConflict {
				// Ревизия на Gate разошлась: синхронизируем и пробуем ещё раз с той же операцией.
				if observed, gcerr := a.Gate.GetCredential(ctx, ep, cred.CredentialID); gcerr == nil {
					if observed.Revision != cred.GateRevision {
						cred.GateRevision = observed.Revision
						cred.UpdatedAt = a.now()
						_ = a.Store.UpdateCredential(ctx, cred)
						a.retryOperation(ctx, op, gerr, false)
						return
					}
				}
				a.failOperation(ctx, op, gerr, "active")
				return
			}
			if ae.StatusCode == 400 || ae.StatusCode == 404 || ae.StatusCode == 401 || ae.StatusCode == 403 {
				a.failOperation(ctx, op, gerr, "active")
				return
			}
			a.retryOperation(ctx, op, gerr, ae.StatusCode >= 500)
			return
		}
		a.retryOperation(ctx, op, gerr, true)
		return
	}
	if res.Operation.State == "failed" {
		a.failOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: "APPLY_FAILED", Message: "gate apply failed"}, "active")
		return
	}
	if !a.confirmAWGMode(ctx, ep, op, cred, res.Credential.Revision, payload.CascadeMode, &res.Credential) {
		return
	}
	a.completeRotate(ctx, op, cred, res.Credential.Revision, payload.CascadeMode, string(res.Credential.Spec))
}

func (a *App) completeRotate(ctx context.Context, op *store.Operation, cred *store.Credential, gateRev int64, requestedMode, gateSpecJSON string) {
	now := a.now()
	err := a.Store.WithTx(ctx, func(tx store.Store) error {
		if cred.Protocol == "awg" && cred.Route == "cascade" {
			mode := ""
			if gateMode := cascadeModeFromSpecJSON(gateSpecJSON); gateMode != "" {
				mode = gateMode
			} else if validCascadeMode(requestedMode) {
				mode = requestedMode
			} else {
				mode = effectiveCascadeMode(cred.Protocol, cred.Route, cred.SpecJSON)
			}
			cred.SpecJSON = specJSONWithCascadeMode(cred.SpecJSON, mode)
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
		a.Log.Error("complete rotate failed", "error", err.Error(), "operation_id", op.ID)
		return
	}
	a.auditSystem(ctx, "profile.rotated", "profile", ptrVal(op.ProfileID), op.ID, "success", auditMeta{"gate_revision": gateRev})
}

func (a *App) applyRevoke(ctx context.Context, op *store.Operation, node *store.Node, ep gate.NodeEndpoint) {
	cred, err := a.Store.GetCredential(ctx, *op.CredentialID)
	if err != nil {
		a.failOperation(ctx, op, &gate.APIError{StatusCode: 409, Code: "CREDENTIAL_CONFLICT", Message: "credential reference missing"}, "revoked")
		return
	}
	var payload struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal([]byte(op.PayloadJSON), &payload)
	req := gate.RevokeCredentialRequest{OperationID: op.ID, ExpectedRevision: cred.GateRevision, Reason: payload.Reason}
	res, gerr := a.Gate.RevokeCredential(ctx, ep, cred.CredentialID, req)
	if gerr != nil {
		a.handleGateFailure(ctx, node, gerr, "credential.revoke")
		if applied, gop, oerr := a.observeOperation(ctx, ep, op.ID); oerr == nil {
			if applied {
				rev := cred.GateRevision + 1
				if gop.RevisionAfter != nil {
					rev = *gop.RevisionAfter
				}
				a.completeRevoke(ctx, op, cred, rev)
				return
			}
			if gop.State == "failed" {
				a.failOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: "APPLY_FAILED", Message: "gate operation failed"}, "")
				return
			}
		}
		var ae *gate.APIError
		if errors.As(gerr, &ae) {
			if ae.StatusCode == http.StatusNotFound && ae.Code == "CREDENTIAL_NOT_FOUND" {
				// credential уже отсутствует на Gate — отзыв считаем подтверждённым
				a.completeRevoke(ctx, op, cred, cred.GateRevision+1)
				return
			}
			if ae.StatusCode == http.StatusConflict {
				if observed, gcerr := a.Gate.GetCredential(ctx, ep, cred.CredentialID); gcerr == nil {
					if observed.State == "revoked" {
						a.completeRevoke(ctx, op, cred, observed.Revision)
						return
					}
					if observed.Revision != cred.GateRevision {
						cred.GateRevision = observed.Revision
						cred.UpdatedAt = a.now()
						_ = a.Store.UpdateCredential(ctx, cred)
						a.retryOperation(ctx, op, gerr, false)
						return
					}
				}
				a.failOperation(ctx, op, gerr, "")
				return
			}
			if ae.StatusCode == 400 || ae.StatusCode == 401 || ae.StatusCode == 403 {
				a.failOperation(ctx, op, gerr, "")
				return
			}
			a.retryOperation(ctx, op, gerr, ae.StatusCode >= 500)
			return
		}
		a.retryOperation(ctx, op, gerr, true)
		return
	}
	if res.Operation.State == "failed" {
		a.failOperation(ctx, op, &gate.APIError{StatusCode: 503, Code: "APPLY_FAILED", Message: "gate apply failed"}, "")
		return
	}
	a.completeRevoke(ctx, op, cred, res.Credential.Revision)
}

func (a *App) completeRevoke(ctx context.Context, op *store.Operation, cred *store.Credential, gateRev int64) {
	now := a.now()
	err := a.Store.WithTx(ctx, func(tx store.Store) error {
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
		a.Log.Error("complete revoke failed", "error", err.Error(), "operation_id", op.ID)
		return
	}
	a.auditSystem(ctx, "profile.revoked", "profile", ptrVal(op.ProfileID), op.ID, "success", auditMeta{"credential_id": ptrVal(op.CredentialID)})
}

func (a *App) applySwitchCascade(ctx context.Context, op *store.Operation, node *store.Node, ep gate.NodeEndpoint) {
	var payload struct {
		Protocol     string `json:"protocol"`
		TargetNodeID string `json:"target_exit_node_id"`
		TargetExitID string `json:"gate_exit_id"`
		Version      int64  `json:"version"`
		Reason       string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(op.PayloadJSON), &payload); err != nil || payload.Protocol == "" || payload.TargetExitID == "" {
		a.failOperation(ctx, op, &gate.APIError{StatusCode: 400, Code: "VALIDATION_ERROR", Message: "invalid switch payload"}, "")
		return
	}
	cascade, gerr := a.Gate.SwitchCascade(ctx, ep, payload.Protocol, gate.CascadeSwitchRequest{
		OperationID: op.ID, Version: payload.Version, TargetExit: payload.TargetExitID,
	})
	if gerr != nil {
		a.handleGateFailure(ctx, node, gerr, "cascade.switch")
		var ae *gate.APIError
		if errors.As(gerr, &ae) && (ae.StatusCode == 400 || ae.StatusCode == 404 || ae.StatusCode == 409) {
			a.failOperation(ctx, op, gerr, "")
			a.auditSystem(ctx, "cascade.switch_failed", "cascade", payload.Protocol, op.ID, "failure", auditMeta{"error_code": ae.Code})
			return
		}
		a.retryOperation(ctx, op, gerr, false)
		return
	}
	if cascade != nil {
		_ = a.syncCascadeFromGate(ctx, payload.Protocol, *cascade, a.now())
	}
	now := a.now()
	op.State = "applied"
	op.ErrorCode, op.ErrorMessage, op.LastErrorClass = "", "", ""
	op.NextAttemptAt, op.LeaseOwner, op.LeaseUntil = nil, "", nil
	op.CompletedAt = &now
	op.UpdatedAt = now
	_ = a.Store.UpdateOperation(ctx, op)
	a.auditSystem(ctx, "cascade.switched", "cascade", payload.Protocol, op.ID, "success", auditMeta{
		"target_exit_node_id": payload.TargetNodeID, "reason": payload.Reason,
	})
}
