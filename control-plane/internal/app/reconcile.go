package app

import (
	"context"
	"time"

	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

// ReconcileOnce сверяет credentials Gate (kind=managed) с БД CP:
// - orphan на Gate (нет записи CP) → аудит и авто-отзыв после grace (24ч);
// - breakglass игнорируется полностью (не orphan, не квоты);
// - профиль CP без credential на Gate → unavailable/failed, секрет не пересоздаётся;
// - revocation_pending без credential на Gate → revoked.
func (a *App) ReconcileOnce(ctx context.Context) (int, error) {
	now := a.now()
	nodes, err := a.Store.ListNodesWithCapabilities(ctx)
	if err != nil {
		return 0, err
	}
	graceHours := a.settingInt(ctx, "orphan_grace_hours", a.Cfg.Settings.OrphanGraceHours)
	grace := time.Duration(graceHours) * time.Hour
	events := 0
	for i := range nodes {
		nw := nodes[i]
		if !nw.Node.Enabled || nw.Node.Health != "healthy" {
			continue
		}
		ev, err := a.reconcileNode(ctx, &nw.Node, grace, now)
		if err != nil {
			a.Log.Error("reconcile node failed", "error", err.Error(), "node_id", nw.Node.ID)
			continue
		}
		events += ev
	}
	return events, nil
}

type gateCredInfo struct {
	Cred  gate.Credential
	Found bool
}

func (a *App) reconcileNode(ctx context.Context, node *store.Node, grace time.Duration, now time.Time) (int, error) {
	ep, err := a.Endpoint(ctx, node)
	if err != nil {
		return 0, err
	}
	gateCreds, err := a.listAllGateCredentials(ctx, ep)
	if err != nil {
		a.handleGateFailure(ctx, node, err, "reconcile")
		return 0, err
	}
	byID := map[string]gate.Credential{}
	for _, gc := range gateCreds {
		if gc.Kind != "managed" {
			continue // breakglass игнорируется: не orphan и не квота
		}
		byID[gc.CredentialID] = gc
	}
	all, err := a.Store.ListCredentials(ctx)
	if err != nil {
		return 0, err
	}
	cpByID := map[string]*store.Credential{}
	var nodeCP []*store.Credential
	for i := range all {
		c := &all[i]
		if c.NodeID != node.ID {
			continue
		}
		cpByID[c.CredentialID] = c
		nodeCP = append(nodeCP, c)
	}
	events := 0

	// 1) Gate credentials
	for id, gc := range byID {
		cp, exists := cpByID[id]
		if !exists {
			// orphan: создаём запись с orphan_since (или сохраняем существующий orphan)
			if existing, gerr := a.Store.GetCredential(ctx, id); gerr == nil {
				cp = existing
				exists = true
			} else {
				spec := string(gc.Spec)
				if spec == "" {
					spec = "{}"
				}
				since := now
				rec := &store.Credential{
					CredentialID: id, NodeID: node.ID, ProfileID: nil, Protocol: gc.Protocol, Route: gc.Route,
					SpecJSON: spec, GateRevision: gc.Revision, State: "orphan", OrphanSince: &since,
					LastSeenAt: &now, CreatedAt: now, UpdatedAt: now,
				}
				if err := a.Store.UpsertCredential(ctx, rec); err != nil {
					return events, err
				}
				a.auditSystem(ctx, "reconcile.orphan_detected", "credential", id, "", "success", auditMeta{
					"node_id": node.ID, "protocol": gc.Protocol, "route": gc.Route,
				})
				events++
				continue
			}
		}
		// существующая запись CP (orphan или profile)
		if cp.State == "orphan" || cp.ProfileID == nil {
			specChanged := syncCredentialCascadeModeFromGate(cp, string(gc.Spec))
			if specChanged {
				events++
			}
			if gc.State == "revoked" {
				if cp.State != "revoked" {
					cp.State = "revoked"
					cp.GateRevision = gc.Revision
					cp.UpdatedAt = now
					_ = a.Store.UpdateCredential(ctx, cp)
					events++
				} else if specChanged {
					cp.UpdatedAt = now
					_ = a.Store.UpdateCredential(ctx, cp)
				}
				continue
			}
			cp.LastSeenAt = &now
			cp.GateRevision = gc.Revision
			cp.UpdatedAt = now
			_ = a.Store.UpdateCredential(ctx, cp)
			if cp.OrphanSince != nil && now.Sub(*cp.OrphanSince) >= grace {
				opID := newID()
				_, rerr := a.Gate.RevokeCredential(ctx, ep, id, gate.RevokeCredentialRequest{
					OperationID: opID, ExpectedRevision: gc.Revision, Reason: "reconcile_orphan",
				})
				if rerr != nil {
					a.handleGateFailure(ctx, node, rerr, "reconcile.orphan_revoke")
					continue
				}
				cp.State = "revoked"
				cp.UpdatedAt = now
				_ = a.Store.UpdateCredential(ctx, cp)
				a.auditSystem(ctx, "reconcile.orphan_revoked", "credential", id, opID, "success", auditMeta{
					"node_id": node.ID, "protocol": gc.Protocol, "route": gc.Route,
				})
				events++
			}
			continue
		}
		// профиль CP с credential на Gate: синхронизируем ревизию/состояние
		changed := false
		if syncCredentialCascadeModeFromGate(cp, string(gc.Spec)) {
			changed = true
		}
		if cp.GateRevision != gc.Revision {
			cp.GateRevision = gc.Revision
			changed = true
		}
		cp.LastSeenAt = &now
		if gc.State == "revoked" {
			if cp.State != "revoked" {
				cp.State = "revoked"
				changed = true
			}
			if p, perr := a.Store.GetProfile(ctx, *cp.ProfileID); perr == nil {
				if p.Status == "revocation_pending" {
					oldRev := p.Revision
					p.Status = "revoked"
					p.Revision++
					p.LastObservedAt = &now
					p.UpdatedAt = now
					_ = a.Store.UpdateProfile(ctx, p, oldRev)
					a.auditSystem(ctx, "reconcile.revocation_completed", "profile", p.ID, "", "success", auditMeta{"credential_id": id})
					events++
				} else if p.Status == "active" {
					oldRev := p.Revision
					p.Status = "unavailable"
					p.Revision++
					p.LastObservedAt = &now
					p.UpdatedAt = now
					_ = a.Store.UpdateProfile(ctx, p, oldRev)
					a.auditSystem(ctx, "reconcile.credential_revoked_externally", "profile", p.ID, "", "failure", auditMeta{"credential_id": id})
					events++
				}
			}
		} else if cp.State == "active" || cp.State == "pending" || cp.State == "missing" {
			if gc.State == "active" && cp.State != "active" {
				cp.State = "active"
				changed = true
			}
		}
		if changed {
			cp.UpdatedAt = now
			_ = a.Store.UpdateCredential(ctx, cp)
			events++
		}
	}

	// 2) CP credentials, отсутствующие на Gate
	for _, cp := range nodeCP {
		if _, ok := byID[cp.CredentialID]; ok {
			continue
		}
		if cp.ProfileID == nil {
			// orphan исчез с Gate (удалён вручную/отозван и вычищен)
			if cp.State != "revoked" {
				a.auditSystem(ctx, "reconcile.orphan_gone", "credential", cp.CredentialID, "", "success", auditMeta{"node_id": node.ID})
				events++
			}
			_ = a.Store.DeleteCredential(ctx, cp.CredentialID)
			continue
		}
		p, perr := a.Store.GetProfile(ctx, *cp.ProfileID)
		if perr != nil {
			continue
		}
		if p.Status == "revocation_pending" {
			oldRev := p.Revision
			p.Status = "revoked"
			p.Revision++
			p.LastObservedAt = &now
			p.UpdatedAt = now
			_ = a.Store.UpdateProfile(ctx, p, oldRev)
			cp.State = "revoked"
			cp.UpdatedAt = now
			_ = a.Store.UpdateCredential(ctx, cp)
			a.auditSystem(ctx, "reconcile.revocation_completed", "profile", p.ID, "", "success", auditMeta{"credential_id": cp.CredentialID})
			events++
			continue
		}
		if p.Status == "revoked" {
			if cp.State != "missing" && cp.State != "revoked" {
				cp.State = "missing"
				cp.UpdatedAt = now
				_ = a.Store.UpdateCredential(ctx, cp)
			}
			continue
		}
		if cp.State == "missing" && (p.Status == "unavailable" || p.Status == "failed") {
			continue // уже отмечено, повторный аудит не нужен; секрет не пересоздаётся
		}
		oldRev := p.Revision
		if p.Status == "provisioning" {
			p.Status = "failed"
		} else {
			p.Status = "unavailable"
		}
		p.Revision++
		p.LastObservedAt = &now
		p.UpdatedAt = now
		_ = a.Store.UpdateProfile(ctx, p, oldRev)
		cp.State = "missing"
		cp.UpdatedAt = now
		_ = a.Store.UpdateCredential(ctx, cp)
		a.auditSystem(ctx, "reconcile.profile_missing_credential", "profile", p.ID, "", "failure", auditMeta{
			"credential_id": cp.CredentialID, "node_id": node.ID,
		})
		events++
	}
	return events, nil
}

func (a *App) listAllGateCredentials(ctx context.Context, ep gate.NodeEndpoint) ([]gate.Credential, error) {
	var out []gate.Credential
	cursor := ""
	for page := 0; page < 200; page++ {
		res, err := a.Gate.ListCredentials(ctx, ep, cursor, 100)
		if err != nil {
			return nil, err
		}
		out = append(out, res.Items...)
		if res.NextCursor == nil || *res.NextCursor == "" {
			break
		}
		cursor = *res.NextCursor
	}
	return out, nil
}
