package shared

import (
	"context"
	"encoding/json"
	"time"

	"avari-control-plane/internal/profilename"
	"avari-control-plane/internal/protocolcatalog"
	"avari-control-plane/internal/store"
)

func FmtTS(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func FmtTSP(t *time.Time) any {
	if t == nil {
		return nil
	}
	return FmtTS(*t)
}

func StrPtrVal(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func NilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func BillingRoleOrDefault(role string) string {
	if role == "" {
		return "standard"
	}
	return role
}

func FallbackTechnicalName(nodeDisplayName, protocol, route string, label *string) string {
	labelText := ""
	if label != nil {
		labelText = *label
	}
	return profilename.WithSequence(profilename.Base(nodeDisplayName, protocol, route, labelText), 1)
}

// Serializer owns the stable JSON projections shared by several bounded
// contexts. Domain-specific projections (diagnostics/cascade mode) are
// injected by the composition root.
type Serializer struct {
	Deps                 *Deps
	EffectiveCascadeMode func(protocol, route, specJSON string) string
	DiagnosticsSummary   func(ctx context.Context, node store.Node) any
}

func (s *Serializer) QuotaFor(ctx context.Context, u *store.User) map[string]any {
	maxActive := s.Deps.Cfg.Settings.MaxActiveProfiles
	maxPerProto := s.Deps.Cfg.Settings.MaxPerProtocol
	source := "default"
	if u.Role == "admin" {
		maxActive = s.Deps.Cfg.Settings.AdminMaxActiveProfiles
		maxPerProto = s.Deps.Cfg.Settings.AdminMaxPerProtocol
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
	total, byProto, err := s.Deps.DB().CountUserProfiles(ctx, u.ID)
	if err != nil {
		total, byProto = 0, nil
	}
	credentialProtocols := protocolcatalog.CredentialProtocolIDs()
	perProtocol := make(map[string]int, len(credentialProtocols))
	for _, protocol := range credentialProtocols {
		perProtocol[protocol] = byProto[protocol]
	}
	return map[string]any{
		"max_active_profiles":  maxActive,
		"max_per_protocol":     maxPerProto,
		"active_profiles":      total,
		"profiles_by_protocol": perProtocol,
		"source":               source,
	}
}

func (s *Serializer) UserJSON(ctx context.Context, u *store.User) map[string]any {
	tg := map[string]any{
		"linked":            u.TelegramUserID != nil,
		"telegram_user_id":  StrPtrVal(u.TelegramUserID),
		"telegram_username": StrPtrVal(u.TelegramUsername),
		"linked_at":         FmtTSP(u.TelegramLinkedAt),
	}
	return map[string]any{
		"user_id":      u.ID,
		"login":        u.Login,
		"role":         u.Role,
		"billing_role": BillingRoleOrDefault(u.BillingRole),
		"status":       u.Status,
		"telegram":     tg,
		"quotas":       s.QuotaFor(ctx, u),
		"revision":     u.Revision,
		"created_at":   FmtTS(u.CreatedAt),
		"updated_at":   FmtTS(u.UpdatedAt),
	}
}

func (s *Serializer) AdminUserJSON(ctx context.Context, u *store.User) map[string]any {
	m := s.UserJSON(ctx, u)
	pk, _ := s.Deps.DB().CountPasskeys(ctx, u.ID)
	_, byProto, _ := s.Deps.DB().CountUserProfiles(ctx, u.ID)
	total := 0
	for _, v := range byProto {
		total += v
	}
	sessions, _ := s.Deps.DB().CountActiveSessions(ctx, u.ID, s.Deps.Now())
	m["passkeys_count"] = pk
	m["active_profiles"] = total
	m["session_count"] = sessions
	m["last_login_at"] = FmtTSP(u.LastLoginAt)
	var qo any
	if u.QuotaOverrideJSON != "" && u.QuotaOverrideJSON != "{}" {
		_ = json.Unmarshal([]byte(u.QuotaOverrideJSON), &qo)
	}
	m["quota_override"] = qo
	if acc, err := s.Deps.DB().GetBillingAccount(ctx, u.ID); err == nil {
		m["balance_lmt"] = acc.BalanceLMT
	} else {
		m["balance_lmt"] = 0
	}
	groupIDs := []string{}
	if groups, err := s.Deps.DB().ListAccessGroups(ctx); err == nil {
		for i := range groups {
			for _, id := range groups[i].UserIDs {
				if id == u.ID {
					groupIDs = append(groupIDs, groups[i].ID)
					break
				}
			}
		}
	}
	m["group_ids"] = groupIDs
	return m
}

func RegistrationJSON(reg *store.Registration) map[string]any {
	return map[string]any{
		"registration_id":   reg.ID,
		"user_id":           reg.UserID,
		"login":             reg.Login,
		"note":              StrPtrVal(reg.Note),
		"telegram_username": StrPtrVal(reg.TelegramUsername),
		"telegram_user_id":  StrPtrVal(reg.TelegramUserID),
		"status":            reg.Status,
		"reason":            StrPtrVal(reg.Reason),
		"decided_by":        StrPtrVal(reg.DecidedBy),
		"submitted_at":      FmtTS(reg.SubmittedAt),
		"decided_at":        FmtTSP(reg.DecidedAt),
	}
}

func (s *Serializer) BootstrapJSON(ctx context.Context, reg *store.Registration) map[string]any {
	status := reg.BootstrapStatus
	if status == "" {
		status = "not_started"
	}
	b := map[string]any{
		"status":            status,
		"protocol":          "awg",
		"route":             "direct",
		"profile_id":        StrPtrVal(reg.BootstrapProfileID),
		"node_id":           nil,
		"node_display_name": nil,
		"country":           nil,
		"operation_id":      StrPtrVal(reg.BootstrapOperationID),
		"reason":            StrPtrVal(reg.BootstrapReason),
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
		if p, err := s.Deps.DB().GetProfile(ctx, *reg.BootstrapProfileID); err == nil {
			b["node_id"] = p.NodeID
			if n, err := s.Deps.DB().GetNode(ctx, p.NodeID); err == nil {
				b["node_display_name"] = n.DisplayName
				b["country"] = n.Country
				if p.TechnicalName != "" {
					b["technical_name"] = p.TechnicalName
				} else {
					b["technical_name"] = FallbackTechnicalName(n.DisplayName, p.Protocol, p.Route, p.Label)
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

func (s *Serializer) ProfileJSON(ctx context.Context, p *store.Profile) map[string]any {
	nodeName, slug, country := "", "", ""
	if n, err := s.Deps.DB().GetNode(ctx, p.NodeID); err == nil {
		nodeName, slug, country = n.DisplayName, n.Slug, n.Country
	}
	techName := p.TechnicalName
	if techName == "" {
		techName = FallbackTechnicalName(nodeName, p.Protocol, p.Route, p.Label)
	}
	out := map[string]any{
		"profile_id":     p.ID,
		"credential_id":  p.CredentialID,
		"user_id":        p.UserID,
		"label":          StrPtrVal(p.Label),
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
		"created_at":       FmtTS(p.CreatedAt),
		"updated_at":       FmtTS(p.UpdatedAt),
		"last_observed_at": FmtTSP(p.LastObservedAt),
	}
	if p.Protocol == "awg" && p.Route == "cascade" {
		specJSON := ""
		if cred, err := s.Deps.DB().GetCredentialByProfileID(ctx, p.ID); err == nil {
			specJSON = cred.SpecJSON
		}
		mode := "split"
		if s.EffectiveCascadeMode != nil {
			mode = s.EffectiveCascadeMode(p.Protocol, p.Route, specJSON)
		}
		out["cascade_mode"] = mode
	}
	return out
}

func OperationJSON(op *store.Operation) map[string]any {
	var errObj any
	if op.ErrorCode != "" {
		errObj = map[string]any{"code": op.ErrorCode, "message": op.ErrorMessage}
	}
	return map[string]any{
		"operation_id":  op.ID,
		"type":          op.Type,
		"status":        op.State,
		"user_id":       StrPtrVal(op.ActorID),
		"profile_id":    StrPtrVal(op.ProfileID),
		"credential_id": StrPtrVal(op.CredentialID),
		"node_id":       StrPtrVal(op.NodeID),
		"protocol":      StrPtrVal(op.Protocol),
		"error":         errObj,
		"attempts":      op.Attempts,
		"created_at":    FmtTS(op.CreatedAt),
		"updated_at":    FmtTS(op.UpdatedAt),
	}
}

func (s *Serializer) NodeJSON(ctx context.Context, nw store.NodeWithCapabilities) map[string]any {
	return s.nodeJSONWithIP(ctx, nw, true)
}

func (s *Serializer) AgentNodeJSON(ctx context.Context, nw store.NodeWithCapabilities) map[string]any {
	return s.nodeJSONWithIP(ctx, nw, false)
}

func (s *Serializer) nodeJSONWithIP(ctx context.Context, nw store.NodeWithCapabilities, includeIP bool) map[string]any {
	caps := make([]map[string]any, 0, len(nw.Capabilities))
	for _, c := range nw.Capabilities {
		cur, _ := s.Deps.DB().CountNodeProfiles(ctx, nw.Node.ID, c.Protocol)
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
	var diag any
	if s.DiagnosticsSummary != nil {
		diag = s.DiagnosticsSummary(ctx, nw.Node)
	}
	out := map[string]any{
		"node_id":           nw.Node.ID,
		"slug":              nw.Node.Slug,
		"display_name":      nw.Node.DisplayName,
		"country":           nw.Node.Country,
		"gate_exit_id":      nw.Node.GateExitID,
		"probe_tcp_ports":   probeTCPPortsJSON(nw.Node.ProbeTCPPorts),
		"enabled":           nw.Node.Enabled,
		"admin_only":        nw.Node.AdminOnly,
		"billing_exclusive": nw.Node.BillingExclusive,
		"monthly_cost_lmt":  nw.Node.MonthlyCostLMT,
		"health": map[string]any{
			"state":            nw.Node.Health,
			"gate_reachable":   nw.Node.GateReachable,
			"last_checked":     FmtTSP(nw.Node.LastCheckedAt),
			"last_error_class": NilIfEmpty(nw.Node.LastErrorClass),
		},
		"diagnostics":  diag,
		"capabilities": caps,
		"revision":     nw.Node.Revision,
		"updated_at":   FmtTS(nw.Node.UpdatedAt),
	}
	if includeIP {
		out["ip"] = NilIfEmpty(nw.Node.IP)
		if s.Deps.Cfg.Diagnostics.HealthMatrixCutover {
			sample, _ := s.Deps.DB().LatestAutoHealthMatrixSample(ctx, nw.Node.ID)
			health, _ := s.Deps.MatrixHealth(nw.Node, sample, s.Deps.Now())
			out["presentation_health"] = health
		}
	}
	return out
}

func probeTCPPortsJSON(ports *[]int) any {
	if ports == nil {
		return nil
	}
	if *ports == nil {
		return []int{}
	}
	return append([]int{}, (*ports)...)
}

func AuditJSON(e *store.AuditEvent) map[string]any {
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
		"at":           FmtTS(e.At),
		"actor":        actor,
		"action":       e.Action,
		"target":       map[string]any{"type": e.TargetType, "id": e.TargetID},
		"operation_id": NilIfEmpty(e.OperationID),
		"result":       e.Result,
		"request_id":   e.RequestID,
		"metadata":     meta,
	}
}

func PasskeyJSON(p *store.Passkey) map[string]any {
	return map[string]any{
		"passkey_id":   p.ID,
		"label":        p.Label,
		"created_at":   FmtTS(p.CreatedAt),
		"last_used_at": FmtTSP(p.LastUsedAt),
	}
}
