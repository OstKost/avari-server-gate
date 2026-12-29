package http

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"avari-server-gate/internal/service"
)

type credentialErrorEnvelope struct {
	Error credentialErrorBody `json:"error"`
}

type credentialErrorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
	Details   any    `json:"details"`
}

func isCredentialAPIPath(path string) bool {
	return strings.HasPrefix(path, "/v1/credentials") || strings.HasPrefix(path, "/v1/operations")
}

func newCredentialRequestID() string {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "req_gate"
	}
	return "req_" + hex.EncodeToString(raw)
}

func writeCredentialError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="avari-server-gate", error="invalid_token"`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(credentialErrorEnvelope{
		Error: credentialErrorBody{
			Code:      code,
			Message:   service.SanitizeLogLine(message),
			RequestID: newCredentialRequestID(),
			Details:   nil,
		},
	})
}

func writeCredentialServiceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, service.ErrCredentialInvalid):
		writeCredentialError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid credential request")
	case errors.Is(err, service.ErrCredentialInvalidSpec):
		writeCredentialError(w, r, http.StatusBadRequest, "INVALID_SPEC", "Invalid credential spec")
	case errors.Is(err, service.ErrCredentialProtocolUnsupport):
		writeCredentialError(w, r, http.StatusUnprocessableEntity, "PROTOCOL_NOT_SUPPORTED", "Protocol or route is not supported")
	case errors.Is(err, service.ErrCredentialCapacity):
		writeCredentialError(w, r, http.StatusUnprocessableEntity, "CAPACITY_EXCEEDED", "Credential pool capacity exceeded")
	case errors.Is(err, service.ErrCredentialConflict):
		writeCredentialError(w, r, http.StatusConflict, "CREDENTIAL_CONFLICT", "Credential conflict")
	case errors.Is(err, service.ErrCredentialRevisionConflict):
		writeCredentialError(w, r, http.StatusConflict, "REVISION_CONFLICT", "Credential revision conflict")
	case errors.Is(err, service.ErrCredentialNotFound):
		writeCredentialError(w, r, http.StatusNotFound, "CREDENTIAL_NOT_FOUND", "Credential not found")
	case errors.Is(err, service.ErrCredentialNodeDomain):
		writeCredentialError(w, r, http.StatusConflict, "NODE_DOMAIN_UNAVAILABLE", "Node domain is not configured for client profiles; set --node-domain or AVARI_NODE_DOMAIN")
	case errors.Is(err, service.ErrCredentialSecretUnavailable):
		writeCredentialError(w, r, http.StatusConflict, "SECRET_UNAVAILABLE", "Credential secret is unavailable")
	case errors.Is(err, service.ErrCredentialOperationNotFound):
		writeCredentialError(w, r, http.StatusNotFound, "OPERATION_NOT_FOUND", "Operation not found")
	case errors.Is(err, service.ErrCredentialApplyFailed):
		writeCredentialError(w, r, http.StatusServiceUnavailable, "APPLY_FAILED", "Credential operation could not be applied")
	default:
		writeCredentialError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Internal server error occurred")
	}
}

func (s *Server) handleCapabilitiesWithCredentials(w http.ResponseWriter, r *http.Request) {
	caps := map[string]int{
		"credential_api":      service.CredentialAPIv1,
		"hysteria_http_auth":  service.HysteriaHTTPAuthv1,
		"mieru_cascade":       service.MieruCascadeAPIV1,
		"awg_pools":           service.AWGPoolsAPIV1,
		"cascade":             1,
		"awg_direct_clients":  1,
		"vless_clients":       1,
		"vless_empty_clients": 1,
	}
	if s.cfg.UsageCtl != nil {
		caps["usage_counters"] = service.UsageCountersV1
	}
	if svc := s.credentialService(); svc != nil {
		if svc.AWGCascadeModesReady(r.Context()) {
			caps["awg_cascade_modes"] = service.AWGCascadeModesV1
		}
		if svc.HasAdapter(service.CredentialProtocolQeli, service.CredentialRouteDirect) {
			caps["qeli_direct"] = service.QeliDirectV1
		}
		if svc.HasAdapter(service.CredentialProtocolTrustTunnel, service.CredentialRouteDirect) {
			caps["trusttunnel_direct"] = service.TrustTunnelDirectV1
		}
	}
	writeJSON(w, http.StatusOK, caps)
}

func (s *Server) handleListCredentials(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	svc := s.credentialService()
	if svc == nil {
		writeCredentialError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Credential service is unavailable")
		return
	}
	q := r.URL.Query()
	filter := service.CredentialListFilter{
		Cursor:   q.Get("cursor"),
		Protocol: service.CredentialProtocol(q.Get("protocol")),
		Route:    service.CredentialRoute(q.Get("route")),
		Kind:     service.CredentialKind(q.Get("kind")),
		State:    service.CredentialState(q.Get("state")),
	}
	if rawLimit := q.Get("limit"); rawLimit != "" {
		limit, err := strconv.Atoi(rawLimit)
		if err != nil || limit < 1 || limit > 100 {
			writeCredentialError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid limit")
			return
		}
		filter.Limit = limit
	}
	resp, err := svc.ListCredentials(filter)
	if err != nil {
		writeCredentialServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCreateCredential(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	svc := s.credentialService()
	if svc == nil {
		writeCredentialError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Credential service is unavailable")
		return
	}
	var req service.CreateCredentialRequest
	if err := decodeCascadeRequest(r, &req); err != nil {
		writeCredentialError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request body")
		return
	}
	resp, replayed, err := svc.CreateCredential(r.Context(), req)
	if err != nil {
		writeCredentialServiceError(w, r, err)
		return
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, resp)
}

func (s *Server) handleGetCredential(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	svc := s.credentialService()
	if svc == nil {
		writeCredentialError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Credential service is unavailable")
		return
	}
	cred, err := svc.GetCredential(r.PathValue("credential_id"))
	if err != nil {
		writeCredentialServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, cred)
}

func (s *Server) handleRotateCredential(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	svc := s.credentialService()
	if svc == nil {
		writeCredentialError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Credential service is unavailable")
		return
	}
	var req service.RotateCredentialRequest
	if err := decodeCascadeRequest(r, &req); err != nil {
		writeCredentialError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request body")
		return
	}
	resp, _, err := svc.RotateCredential(r.Context(), r.PathValue("credential_id"), req)
	if err != nil {
		writeCredentialServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRevokeCredential(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	svc := s.credentialService()
	if svc == nil {
		writeCredentialError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Credential service is unavailable")
		return
	}
	var req service.RevokeCredentialRequest
	if err := decodeCascadeRequest(r, &req); err != nil {
		writeCredentialError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request body")
		return
	}
	resp, _, err := svc.RevokeCredential(r.Context(), r.PathValue("credential_id"), req)
	if err != nil {
		writeCredentialServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func decodeCredentialOptionalJSON(r *http.Request, out any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(out)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("unexpected trailing JSON")
		}
		return err
	}
	return nil
}

func (s *Server) handleGetCredentialSecret(w http.ResponseWriter, r *http.Request) {
	svc := s.credentialService()
	if svc == nil {
		writeCredentialError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Credential service is unavailable")
		return
	}
	var req service.SecretRequest
	if err := decodeCredentialOptionalJSON(r, &req); err != nil {
		writeCredentialError(w, r, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request body")
		return
	}
	secret, err := svc.GetSecret(r.Context(), r.PathValue("credential_id"), req)
	if err != nil {
		writeCredentialServiceError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, http.StatusOK, secret)
}

func (s *Server) handleGetOperation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	svc := s.credentialService()
	if svc == nil {
		writeCredentialError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Credential service is unavailable")
		return
	}
	op, err := svc.GetOperation(r.PathValue("operation_id"))
	if err != nil {
		writeCredentialServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, op)
}
