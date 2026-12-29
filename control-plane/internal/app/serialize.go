package app

import (
	"context"
	"encoding/json"
	"time"

	"avari-control-plane/internal/profilename"
	"avari-control-plane/internal/store"
)

func fmtTS(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
func fmtTSP(t *time.Time) any {
	if t == nil {
		return nil
	}
	return fmtTS(*t)
}

func (a *App) quotaFor(ctx context.Context, u *store.User) map[string]any {
	maxActive := a.Cfg.Settings.MaxActiveProfiles
	maxPerProto := a.Cfg.Settings.MaxPerProtocol
	source := "default"
	if u.Role == "admin" {
		maxActive = a.Cfg.Settings.AdminMaxActiveProfiles
		maxPerProto = a.Cfg.Settings.AdminMaxPerProtocol
		source = "role_default"
	}
	if u.QuotaOverrideJSON != "" && u.QuotaOverrideJSON != "{}" {
		var ov struct {
			MaxActiveProfiles *int `json:"max_active_profiles"`
			MaxPerProtocol    *int `json:"max_per_protocol"`
		}
		if json.Unmarshal([]byte(u.QuotaOverrideJSON), &ov) == nil {
			if ov.MaxActiveProfiles != nil {
				maxActive = *ov.MaxActiveProfiles
				source = "user_override"
			}
			if ov.MaxPerProtocol != nil {
				maxPerProto = *ov.MaxPerProtocol
				source = "user_override"
			}
		}
	}
	total, byProto, err := a.Store.CountUserProfiles(ctx, u.ID)
	if err != nil {
		total, byProto = 0, map[string]int{"mieru": 0, "hy2": 0, "awg": 0}
	}
	if byProto == nil {
		byProto = map[string]int{"mieru": 0, "hy2": 0, "awg": 0}
	}
	return map[string]any{
		"max_active_profiles": maxActive,
		"max_per_protocol":    maxPerProto,
		"active_profiles":     total,
		"profiles_by_protocol": map[string]int{
			"mieru": byProto["mieru"],
			"hy2":   byProto["hy2"],
			"awg":   byProto["awg"],
		},
		"source": source,
	}
}

func (a *App) userJSON(ctx context.Context, u *store.User) map[string]any {
	tg := map[string]any{
		"linked":            u.TelegramUserID != nil,
		"telegram_user_id":  strPtrVal(u.TelegramUserID),
		"telegram_username": strPtrVal(u.TelegramUsername),
		"linked_at":         fmtTSP(u.TelegramLinkedAt),
	}
	return map[string]any{
		"user_id":      u.ID,
		"login":        u.Login,
		"role":         u.Role,
		"billing_role": billingRoleOrDefault(u.BillingRole),
		"status":       u.Status,
		"telegram":     tg,
		"quotas":       a.quotaFor(ctx, u),
		"revision":     u.Revision,
		"created_at":   fmtTS(u.CreatedAt),
		"updated_at":   fmtTS(u.UpdatedAt),
	}
}

func strPtrVal(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func (a *App) adminUserJSON(ctx context.Context, u *store.User) map[string]any {
	m := a.userJSON(ctx, u)
	pk, _ := a.Store.CountPasskeys(ctx, u.ID)
	_, byProto, _ := a.Store.CountUserProfiles(ctx, u.ID)
	total := 0
	for _, v := range byProto {
		total += v
	}
	sessions, _ := a.Store.CountActiveSessions(ctx, u.ID, a.now())
	m["passkeys_count"] = pk
	m["active_profiles"] = total
	m["session_count"] = sessions
	m["last_login_at"] = fmtTSP(u.LastLoginAt)
	var qo any
	if u.QuotaOverrideJSON != "" && u.QuotaOverrideJSON != "{}" {
		_ = json.Unmarshal([]byte(u.QuotaOverrideJSON), &qo)
	}
	m["quota_override"] = qo
	if acc, err := a.Store.GetBillingAccount(ctx, u.ID); err == nil {
		m["balance_lmt"] = acc.BalanceLMT
	} else {
		m["balance_lmt"] = 0
	}
	return m
}

func registrationJSON(reg *store.Registration) map[string]any {
	return map[string]any{
		"registration_id":   reg.ID,
		"user_id":           reg.UserID,
		"login":             reg.Login,
		"note":              strPtrVal(reg.Note),
		"telegram_username": strPtrVal(reg.TelegramUsername),
		"telegram_user_id":  strPtrVal(reg.TelegramUserID),
		"status":            reg.Status,
		"reason":            strPtrVal(reg.Reason),
		"decided_by":        strPtrVal(reg.DecidedBy),
		"submitted_at":      fmtTS(reg.SubmittedAt),
		"decided_at":        fmtTSP(reg.DecidedAt),
	}
}

func (a *App) bootstrapJSON(ctx context.Context, reg *store.Registration) map[string]any {
	status := reg.BootstrapStatus
	if status == "" {
		status = "not_started"
	}
	b := map[string]any{
		"status":            status,
		"protocol":          "awg",
		"route":             "direct",
		"profile_id":        strPtrVal(reg.BootstrapProfileID),
		"node_id":           nil,
		"node_display_name": nil,
		"country":           nil,
		"operation_id":      strPtrVal(reg.BootstrapOperationID),
		"reason":            strPtrVal(reg.BootstrapReason),
	}
	if reg.Status == "pending" && reg.BootstrapProfileID == nil {
		b["status"] = "not_started"
		b["reason"] = nil
		return b
	}
	if reg.Status == "rejected" && reg.BootstrapProfileID == nil {
		b["status"] = "failed"
		if reg.Reason != nil {
			b["reason"] = *reg.Reason
		} else {
			b["reason"] = "REGISTRATION_REJECTED"
		}
		return b
	}
	if reg.Status == "approved" && reg.BootstrapProfileID == nil && b["status"] == "not_started" {
		b["status"] = "awaiting_node"
	}
	if reg.BootstrapProfileID != nil {
		if p, err := a.Store.GetProfile(ctx, *reg.BootstrapProfileID); err == nil {
			b["node_id"] = p.NodeID
			if n, err := a.Store.GetNode(ctx, p.NodeID); err == nil {
				b["node_display_name"] = n.DisplayName
				b["country"] = n.Country
				if p.TechnicalName != "" {
					b["technical_name"] = p.TechnicalName
				} else {
					b["technical_name"] = fallbackTechnicalName(n.DisplayName, p.Protocol, p.Route, p.Label)
				}
			}
			switch p.Status {
			case "active", "unavailable", "rotation_pending", "revocation_pending":
				if p.Status == "active" {
					b["status"] = "ready"
				} else {
					b["status"] = "provisioning"
				}
			case "provisioning":
				b["status"] = "provisioning"
			case "failed", "revoked":
				b["status"] = "failed"
			}
		}
	}
	return b
}

func fallbackTechnicalName(nodeDisplayName, protocol, route string, label *string) string {
	labelText := ""
	if label != nil {
		labelText = *label
	}
	return profilename.WithSequence(profilename.Base(nodeDisplayName, protocol, route, labelText), 1)
}

func (a *App) profileJSON(ctx context.Context, p *store.Profile) map[string]any {
	nodeName, slug, country := "", "", ""
	if n, err := a.Store.GetNode(ctx, p.NodeID); err == nil {
		nodeName, slug, country = n.DisplayName, n.Slug, n.Country
	}
	techName := p.TechnicalName
	if techName == "" {
		techName = fallbackTechnicalName(nodeName, p.Protocol, p.Route, p.Label)
	}
	out := map[string]any{
		"profile_id":     p.ID,
		"credential_id":  p.CredentialID,
		"user_id":        p.UserID,
		"label":          strPtrVal(p.Label),
		"technical_name": techName,
		"protocol":       p.Protocol,
		"route":          p.Route,
		"node": map[string]any{
			"node_id":      p.NodeID,
			"display_name": nodeName,
			"slug":         slug,
		},
		"country":          country,
		"admin_only":       p.AdminOnly,
		"status":           p.Status,
		"revision":         p.Revision,
		"created_at":       fmtTS(p.CreatedAt),
		"updated_at":       fmtTS(p.UpdatedAt),
		"last_observed_at": fmtTSP(p.LastObservedAt),
	}
	if p.Protocol == "awg" && p.Route == "cascade" {
		specJSON := ""
		if cred, err := a.Store.GetCredentialByProfileID(ctx, p.ID); err == nil {
			specJSON = cred.SpecJSON
		}
		out["cascade_mode"] = effectiveCascadeMode(p.Protocol, p.Route, specJSON)
	}
	return out
}

func operationJSON(op *store.Operation) map[string]any {
	var errObj any
	if op.ErrorCode != "" {
		errObj = map[string]any{"code": op.ErrorCode, "message": op.ErrorMessage}
	}
	return map[string]any{
		"operation_id":  op.ID,
		"type":          op.Type,
		"status":        op.State,
		"user_id":       strPtrVal(op.ActorID),
		"profile_id":    strPtrVal(op.ProfileID),
		"credential_id": strPtrVal(op.CredentialID),
		"node_id":       strPtrVal(op.NodeID),
		"protocol":      strPtrVal(op.Protocol),
		"error":         errObj,
		"attempts":      op.Attempts,
		"created_at":    fmtTS(op.CreatedAt),
		"updated_at":    fmtTS(op.UpdatedAt),
	}
}

func (a *App) nodeJSON(ctx context.Context, nw store.NodeWithCapabilities) map[string]any {
	return a.nodeJSONWithIP(ctx, nw, true)
}

func (a *App) agentNodeJSON(ctx context.Context, nw store.NodeWithCapabilities) map[string]any {
	return a.nodeJSONWithIP(ctx, nw, false)
}

func (a *App) nodeJSONWithIP(ctx context.Context, nw store.NodeWithCapabilities, includeIP bool) map[string]any {
	caps := make([]map[string]any, 0, len(nw.Capabilities))
	for _, c := range nw.Capabilities {
		cur, _ := a.Store.CountNodeProfiles(ctx, nw.Node.ID, c.Protocol)
		warn := c.CapacityWarningPercent
		if warn <= 0 {
			warn = 80
		}
		item := map[string]any{
			"protocol":                 c.Protocol,
			"direct":                   c.Direct,
			"cascade_entry":            c.CascadeEntry,
			"cascade_exit":             c.CascadeExit,
			"split_enabled":            c.SplitEnabled,
			"current_credentials":      cur,
			"capacity_warning_percent": warn,
		}
		if c.MaxCredentials > 0 {
			item["max_credentials"] = c.MaxCredentials
		}
		caps = append(caps, item)
	}
	out := map[string]any{
		"node_id":           nw.Node.ID,
		"slug":              nw.Node.Slug,
		"display_name":      nw.Node.DisplayName,
		"country":           nw.Node.Country,
		"gate_exit_id":      nw.Node.GateExitID,
		"enabled":           nw.Node.Enabled,
		"admin_only":        nw.Node.AdminOnly,
		"billing_exclusive": nw.Node.BillingExclusive,
		"monthly_cost_lmt":  nw.Node.MonthlyCostLMT,
		"health": map[string]any{
			"state":            nw.Node.Health,
			"gate_reachable":   nw.Node.GateReachable,
			"last_checked":     fmtTSP(nw.Node.LastCheckedAt),
			"last_error_class": nilIfEmpty(nw.Node.LastErrorClass),
		},
		"diagnostics":  a.diagnosticsSummaryFor(ctx, nw.Node),
		"capabilities": caps,
		"revision":     nw.Node.Revision,
		"updated_at":   fmtTS(nw.Node.UpdatedAt),
	}
	if includeIP {
		out["ip"] = nilIfEmpty(nw.Node.IP)
	}
	return out
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func auditJSON(e *store.AuditEvent) map[string]any {
	var meta any = map[string]any{}
	if e.MetadataJSON != "" {
		_ = json.Unmarshal([]byte(e.MetadataJSON), &meta)
	}
	actor := map[string]any{"user_id": e.ActorID}
	if e.ActorLogin != "" {
		actor["login"] = e.ActorLogin
	}
	if e.ActorRole != "" {
		actor["role"] = e.ActorRole
	}
	return map[string]any{
		"audit_id":     e.ID,
		"at":           fmtTS(e.At),
		"actor":        actor,
		"action":       e.Action,
		"target":       map[string]any{"type": e.TargetType, "id": e.TargetID},
		"operation_id": nilIfEmpty(e.OperationID),
		"result":       e.Result,
		"request_id":   e.RequestID,
		"metadata":     meta,
	}
}

func passkeyJSON(p *store.Passkey) map[string]any {
	return map[string]any{
		"passkey_id":   p.ID,
		"label":        p.Label,
		"created_at":   fmtTS(p.CreatedAt),
		"last_used_at": fmtTSP(p.LastUsedAt),
	}
}

func billingRoleOrDefault(role string) string {
	if role == "" {
		return "standard"
	}
	return role
}
