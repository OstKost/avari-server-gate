// Package fakegate — in-process fake Avari Server Gate для тестов CP
// (httptest + fake SSH). Не содержит реальных секретов/адресов.
package fakegate

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type Credential struct {
	CredentialID  string          `json:"credential_id"`
	Revision      int64           `json:"revision"`
	Protocol      string          `json:"protocol"`
	Route         string          `json:"route"`
	Kind          string          `json:"kind"`
	State         string          `json:"state"`
	SecretVersion int64           `json:"secret_version"`
	Label         *string         `json:"label,omitempty"`
	Spec          json.RawMessage `json:"spec,omitempty"`
	CreatedAt     string          `json:"created_at"`
	UpdatedAt     string          `json:"updated_at"`
}

type Operation struct {
	OperationID        string `json:"operation_id"`
	CredentialID       string `json:"credential_id"`
	Type               string `json:"type"`
	State              string `json:"state"`
	RevisionAfter      *int64 `json:"revision_after,omitempty"`
	SecretVersionAfter *int64 `json:"secret_version_after,omitempty"`
	Error              *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type CascadeExitHealth struct {
	ExitID               string `json:"exit_id"`
	State                string `json:"state"`
	ConsecutiveFailures  int    `json:"consecutive_failures"`
	ConsecutiveSuccesses int    `json:"consecutive_successes"`
	CheckedAt            string `json:"checked_at,omitempty"`
}

type AWGSplitStatus struct {
	State          string `json:"state"`
	SetsState      string `json:"sets_state"`
	CheckedAt      string `json:"checked_at,omitempty"`
	LastAttemptAt  string `json:"last_attempt_at,omitempty"`
	LastAppliedAt  string `json:"last_applied_at,omitempty"`
	DataAt         string `json:"data_at,omitempty"`
	Source         string `json:"source,omitempty"`
	LoadedPrefixes int    `json:"loaded_prefixes,omitempty"`
	LastError      string `json:"last_error,omitempty"`
	RouteState     string `json:"route_state"`
	RouteCheckedAt string `json:"route_checked_at,omitempty"`
}

type Cascade struct {
	Protocol    string              `json:"protocol"`
	Version     int64               `json:"version"`
	Exits       []map[string]any    `json:"exits"`
	Phase       string              `json:"phase"`
	ActiveExit  string              `json:"active_exit,omitempty"`
	ExitHealth  []CascadeExitHealth `json:"exit_health,omitempty"`
	UpdatedAt   string              `json:"updated_at"`
	LastSwitch  map[string]any      `json:"last_switch,omitempty"`
	SplitStatus *AWGSplitStatus     `json:"split_status,omitempty"`
}

type UsageEntry struct {
	CredentialID string `json:"credential_id"`
	Protocol     string `json:"protocol"`
	Route        string `json:"route"`
	RxBytes      int64  `json:"rx_bytes"`
	TxBytes      int64  `json:"tx_bytes"`
	UpdatedAt    string `json:"updated_at"`
}

// MitaStatus mirrors the mita block of Gate GET /v1/status.
type MitaStatus struct {
	Installed     bool `json:"installed"`
	SystemdActive bool `json:"systemd_active"`
	DaemonRunning bool `json:"daemon_running"`
	ProxyRunning  bool `json:"proxy_running"`
	Port          int  `json:"port"`
	UsersCount    int  `json:"users_count"`
}

type Server struct {
	mu          sync.Mutex
	Credentials map[string]*Credential
	Operations  map[string]*Operation
	Cascades    map[string]*Cascade
	CreateKeys  map[string]string // operation_id -> credential_id
	// MitaStatus, if set, is included as "mita" in GET /v1/status.
	MitaStatus *MitaStatus

	FailAll             bool
	FailStatus          int
	FailCreatePermanent bool
	DropReplyNext       bool
	DropNextOps         map[string]bool // operation type to drop next reply

	SecretCalls     int
	RevokeCalls     int
	CapCalls        int
	AWGCascadeModes int
	UsageGeneration string
	UsageCapturedAt string
	UsageEntries    []UsageEntry
}

func New() *Server {
	s := &Server{
		Credentials: map[string]*Credential{},
		Operations:  map[string]*Operation{},
		Cascades:    map[string]*Cascade{},
		CreateKeys:  map[string]string{},
		DropNextOps: map[string]bool{},
	}
	for _, p := range []string{"mieru", "hy2", "awg"} {
		s.Cascades[p] = &Cascade{
			Protocol: p, Version: 1, Exits: []map[string]any{}, Phase: "active", UpdatedAt: time.Now().UTC().Format(time.RFC3339),
			ExitHealth: []CascadeExitHealth{},
		}
	}
	return s
}

func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.serveHTTP) }

func (s *Server) fail(w http.ResponseWriter) bool {
	s.mu.Lock()
	fail := s.FailAll
	status := s.FailStatus
	s.mu.Unlock()
	if fail {
		if status == 0 {
			status = 503
		}
		writeErr(w, status, "GATE_DOWN", "fake gate unavailable")
		return true
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": msg, "request_id": "req_fake", "details": nil}})
}

func nowS() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if s.fail(w) {
		return
	}
	path := r.URL.Path
	switch {
	case r.Method == http.MethodGet && path == "/v1/capabilities":
		s.mu.Lock()
		s.CapCalls++
		s.mu.Unlock()
		caps := map[string]any{
			"credential_api": 1, "hysteria_http_auth": 1, "mieru_cascade": 1, "awg_pools": 1,
			"cascade": 1, "awg_direct_clients": 1, "vless_clients": 1, "vless_empty_clients": 1, "usage_counters": 1,
			"gate_version": "fake-1.1.0", "supported_formats": []string{"mieru_json", "hysteria2_uri", "hysteria2_yaml", "awg_conf"},
		}
		s.mu.Lock()
		if s.AWGCascadeModes > 0 {
			caps["awg_cascade_modes"] = 1
		}
		s.mu.Unlock()
		writeJSON(w, 200, caps)
	case r.Method == http.MethodGet && path == "/v1/status":
		resp := map[string]any{"ok": true}
		s.mu.Lock()
		if s.MitaStatus != nil {
			resp["mita"] = s.MitaStatus
		}
		s.mu.Unlock()
		writeJSON(w, 200, resp)
	case r.Method == http.MethodGet && path == "/v1/usage":
		s.mu.Lock()
		gen := s.UsageGeneration
		if gen == "" {
			gen = "fake-usage-gen"
		}
		entries := append([]UsageEntry(nil), s.UsageEntries...)
		captured := s.UsageCapturedAt
		s.mu.Unlock()
		if captured == "" {
			captured = nowS()
		}
		writeJSON(w, 200, map[string]any{
			"contract_version": 1,
			"generation":       gen,
			"captured_at":      captured,
			"entries":          entries,
		})
	case r.Method == http.MethodGet && path == "/v1/cascades":
		s.mu.Lock()
		list := make([]*Cascade, 0, len(s.Cascades))
		for _, p := range []string{"mieru", "hy2", "awg"} {
			list = append(list, s.Cascades[p])
		}
		gen := 1
		s.mu.Unlock()
		writeJSON(w, 200, map[string]any{"generation": gen, "cascades": list})
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/v1/cascades/") && strings.HasSuffix(path, "/switch"):
		proto := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/cascades/"), "/switch")
		var req struct {
			OperationID string `json:"operation_id"`
			Version     int64  `json:"version"`
			TargetExit  string `json:"target_exit"`
			Force       bool   `json:"force"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.mu.Lock()
		c, ok := s.Cascades[proto]
		if !ok {
			s.mu.Unlock()
			writeErr(w, 404, "NOT_FOUND", "cascade not found")
			return
		}
		if req.Version != c.Version {
			s.mu.Unlock()
			writeErr(w, 409, "REVISION_CONFLICT", "cascade version conflict")
			return
		}
		old := c.ActiveExit
		c.ActiveExit = req.TargetExit
		c.Version++
		c.UpdatedAt = nowS()
		c.LastSwitch = map[string]any{"from": old, "to": req.TargetExit, "manual": true, "at": c.UpdatedAt}
		resp := *c
		drop := s.DropNextOps["switch"]
		if drop {
			s.DropNextOps["switch"] = false
		}
		s.mu.Unlock()
		if drop {
			hijackDrop(w)
			return
		}
		writeJSON(w, 200, resp)
	case r.Method == http.MethodGet && path == "/v1/credentials":
		s.mu.Lock()
		ids := make([]string, 0, len(s.Credentials))
		for id := range s.Credentials {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		items := make([]Credential, 0, len(ids))
		for _, id := range ids {
			items = append(items, *s.Credentials[id])
		}
		s.mu.Unlock()
		writeJSON(w, 200, map[string]any{"items": items, "next_cursor": nil})
	case r.Method == http.MethodPost && path == "/v1/credentials":
		s.mu.Lock()
		failPermanent := s.FailCreatePermanent
		s.mu.Unlock()
		if failPermanent {
			writeErr(w, 422, "PROTOCOL_NOT_SUPPORTED", "fake unsupported protocol")
			return
		}
		var req struct {
			CredentialID string          `json:"credential_id"`
			OperationID  string          `json:"operation_id"`
			Protocol     string          `json:"protocol"`
			Route        string          `json:"route"`
			Label        string          `json:"label"`
			Spec         json.RawMessage `json:"spec"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.CredentialID == "" || req.OperationID == "" {
			writeErr(w, 400, "VALIDATION_ERROR", "invalid request")
			return
		}
		s.mu.Lock()
		if c, ok := s.Credentials[req.CredentialID]; ok {
			op := s.Operations[req.OperationID]
			if op != nil && op.CredentialID == req.CredentialID && c.Protocol == req.Protocol && c.Route == req.Route {
				resp := map[string]any{"credential": c, "operation": op}
				s.mu.Unlock()
				writeJSON(w, 200, resp)
				return
			}
			s.mu.Unlock()
			writeErr(w, 409, "CREDENTIAL_CONFLICT", "credential conflict")
			return
		}
		if op, ok := s.Operations[req.OperationID]; ok {
			_ = op
			s.mu.Unlock()
			writeErr(w, 409, "CREDENTIAL_CONFLICT", "operation conflict")
			return
		}
		rev := int64(1)
		sv := int64(1)
		label := req.Label
		var labelPtr *string
		if label != "" {
			labelPtr = &label
		}
		spec := req.Spec
		if len(spec) == 0 {
			spec = json.RawMessage(`{}`)
		}
		now := nowS()
		cred := &Credential{CredentialID: req.CredentialID, Revision: rev, Protocol: req.Protocol, Route: req.Route, Kind: "managed", State: "active", SecretVersion: sv, Label: labelPtr, Spec: spec, CreatedAt: now, UpdatedAt: now}
		op := &Operation{OperationID: req.OperationID, CredentialID: req.CredentialID, Type: "create", State: "applied", RevisionAfter: &rev, SecretVersionAfter: &sv, CreatedAt: now, UpdatedAt: now}
		s.Credentials[req.CredentialID] = cred
		s.Operations[req.OperationID] = op
		s.CreateKeys[req.OperationID] = req.CredentialID
		drop := s.DropReplyNext || s.DropNextOps["create"]
		s.DropReplyNext = false
		s.DropNextOps["create"] = false
		resp := map[string]any{"credential": cred, "operation": op}
		s.mu.Unlock()
		if drop {
			hijackDrop(w)
			return
		}
		writeJSON(w, 201, resp)
	case strings.HasPrefix(path, "/v1/credentials/"):
		rest := strings.TrimPrefix(path, "/v1/credentials/")
		parts := strings.Split(rest, "/")
		id := parts[0]
		if len(parts) == 1 && r.Method == http.MethodGet {
			s.mu.Lock()
			c, ok := s.Credentials[id]
			s.mu.Unlock()
			if !ok {
				writeErr(w, 404, "CREDENTIAL_NOT_FOUND", "credential not found")
				return
			}
			writeJSON(w, 200, c)
			return
		}
		if len(parts) == 2 {
			action := parts[1]
			switch action {
			case "secret":
				s.mu.Lock()
				s.SecretCalls++
				c, ok := s.Credentials[id]
				if !ok {
					s.mu.Unlock()
					writeErr(w, 404, "CREDENTIAL_NOT_FOUND", "credential not found")
					return
				}
				if c.Kind != "managed" || c.State != "active" {
					s.mu.Unlock()
					writeErr(w, 409, "SECRET_UNAVAILABLE", "secret unavailable")
					return
				}
				format := map[string]string{"mieru": "mieru_json", "hy2": "hysteria2_uri", "awg": "awg_conf"}[c.Protocol]
				ct := map[string]string{"mieru_json": "application/json", "hysteria2_uri": "text/plain; charset=utf-8", "awg_conf": "text/plain; charset=utf-8"}[format]
				payload := fmt.Sprintf("FAKE_PROFILE_PAYLOAD_%s_v%d", id, c.SecretVersion)
				s.mu.Unlock()
				w.Header().Set("Cache-Control", "no-store")
				writeJSON(w, 200, map[string]any{"format": format, "content_type": ct, "payload": payload})
			case "rotate", "revoke":
				var req struct {
					OperationID      string `json:"operation_id"`
					ExpectedRevision int64  `json:"expected_revision"`
					Reason           string `json:"reason"`
					CascadeMode      string `json:"cascade_mode"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				s.mu.Lock()
				if op, ok := s.Operations[req.OperationID]; ok {
					if c, ok2 := s.Credentials[id]; ok2 {
						resp := map[string]any{"credential": c, "operation": op}
						s.mu.Unlock()
						writeJSON(w, 200, resp)
						return
					}
				}
				c, ok := s.Credentials[id]
				if !ok {
					s.mu.Unlock()
					writeErr(w, 404, "CREDENTIAL_NOT_FOUND", "credential not found")
					return
				}
				if c.Kind != "managed" {
					s.mu.Unlock()
					writeErr(w, 409, "CREDENTIAL_CONFLICT", "breakglass credential")
					return
				}
				if c.Revision != req.ExpectedRevision {
					s.mu.Unlock()
					writeErr(w, 409, "REVISION_CONFLICT", "revision conflict")
					return
				}
				now := nowS()
				if action == "rotate" {
					if c.State != "active" {
						s.mu.Unlock()
						writeErr(w, 409, "CREDENTIAL_CONFLICT", "credential not active")
						return
					}
					if req.CascadeMode != "" {
						c.Spec = setFakeCascadeMode(c.Spec, req.CascadeMode)
					}
					c.Revision++
					c.SecretVersion++
					c.UpdatedAt = now
				} else {
					if c.State == "revoked" {
						s.mu.Unlock()
						writeErr(w, 409, "CREDENTIAL_CONFLICT", "already revoked")
						return
					}
					c.Revision++
					c.State = "revoked"
					c.UpdatedAt = now
					s.RevokeCalls++
				}
				t := "rotate"
				if action == "revoke" {
					t = "revoke"
				}
				rev, sv := c.Revision, c.SecretVersion
				op := &Operation{OperationID: req.OperationID, CredentialID: id, Type: t, State: "applied", RevisionAfter: &rev, SecretVersionAfter: &sv, CreatedAt: now, UpdatedAt: now}
				s.Operations[req.OperationID] = op
				drop := s.DropReplyNext || s.DropNextOps[t]
				s.DropReplyNext = false
				s.DropNextOps[t] = false
				resp := map[string]any{"credential": c, "operation": op}
				s.mu.Unlock()
				if drop {
					hijackDrop(w)
					return
				}
				writeJSON(w, 200, resp)
			default:
				writeErr(w, 404, "NOT_FOUND", "unknown route")
			}
			return
		}
		writeErr(w, 404, "NOT_FOUND", "unknown route")
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/v1/operations/"):
		id := strings.TrimPrefix(path, "/v1/operations/")
		s.mu.Lock()
		op, ok := s.Operations[id]
		s.mu.Unlock()
		if !ok {
			writeErr(w, 404, "OPERATION_NOT_FOUND", "operation not found")
			return
		}
		writeJSON(w, 200, op)
	default:
		writeErr(w, 404, "NOT_FOUND", "not found")
	}
}

func hijackDrop(w http.ResponseWriter) {
	if hj, ok := w.(http.Hijacker); ok {
		conn, _, err := hj.Hijack()
		if err == nil {
			_ = conn.Close()
			return
		}
	}
	// fallback: 500
	writeErr(w, 500, "INTERNAL_ERROR", "dropped reply")
}

// --- helpers for tests ---

func (s *Server) SeedCredential(c Credential) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.Kind == "" {
		c.Kind = "managed"
	}
	if c.Revision == 0 {
		c.Revision = 1
	}
	if c.State == "" {
		c.State = "active"
	}
	if c.SecretVersion == 0 {
		c.SecretVersion = 1
	}
	cp := c
	s.Credentials[c.CredentialID] = &cp
}

func (s *Server) DeleteCredential(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.Credentials, id)
}

func (s *Server) GetCredential(id string) (*Credential, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.Credentials[id]
	if !ok {
		return nil, false
	}
	cp := *c
	return &cp, true
}

func (s *Server) SetCascade(protocol, activeExit string, exits []string, version int64, health map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := &Cascade{Protocol: protocol, Version: version, Phase: "active", ActiveExit: activeExit, UpdatedAt: nowS()}
	for i, e := range exits {
		c.Exits = append(c.Exits, map[string]any{"id": e, "endpoint": "example.invalid:443", "priority": i + 1, "enabled": true})
		st := "healthy"
		if h, ok := health[e]; ok {
			st = h
		}
		c.ExitHealth = append(c.ExitHealth, CascadeExitHealth{ExitID: e, State: st, CheckedAt: nowS()})
	}
	s.Cascades[protocol] = c
}

func (s *Server) SetCascadeSplitStatus(protocol string, status *AWGSplitStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.Cascades[protocol]; c != nil {
		c.SplitStatus = status
	}
}

func (s *Server) SetAWGCascadeModes(ready bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ready {
		s.AWGCascadeModes = 1
	} else {
		s.AWGCascadeModes = 0
	}
}

func setFakeCascadeMode(spec json.RawMessage, mode string) json.RawMessage {
	m := map[string]any{}
	_ = json.Unmarshal(spec, &m)
	if m == nil {
		m = map[string]any{}
	}
	m["cascade_mode"] = mode
	raw, err := json.Marshal(m)
	if err != nil {
		return spec
	}
	return raw
}

func (s *Server) SetFail(fail bool, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.FailAll = fail
	s.FailStatus = status
}

func (s *Server) SetDropReplyNext(drop bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.DropReplyNext = drop
}

func (s *Server) SetDropNext(opType string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.DropNextOps[opType] = true
}

func (s *Server) CountSecrets() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.SecretCalls
}
