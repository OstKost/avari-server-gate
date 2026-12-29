package generated_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	generated "avari-control-plane/internal/gate/generated"
)

// exerciseGateContract drives the generated CP→Gate client through the real
// HTTP-visible lifecycle: legacy and credential auth errors, capabilities,
// idempotent create/list/get/secret/rotate/revoke and nested error envelopes.
// It intentionally never includes the bearer token or secret payload in
// returned errors.
func exerciseGateContract(ctx context.Context, baseURL, token string) error {
	if strings.TrimSpace(baseURL) == "" || strings.TrimSpace(token) == "" {
		return errors.New("gate contract requires base URL and bearer token")
	}
	client, err := newContractClient(baseURL, token)
	if err != nil {
		return err
	}
	unauthorized, err := newContractClient(baseURL, "synthetic-wrong-token")
	if err != nil {
		return err
	}

	legacyDenied, err := unauthorized.GetStatusWithResponse(ctx)
	if err != nil {
		return fmt.Errorf("unauthenticated legacy status request: %w", err)
	}
	if legacyDenied.StatusCode() != http.StatusUnauthorized || legacyDenied.JSON401 == nil || legacyDenied.JSON401.Code != "UNAUTHORIZED" {
		return fmt.Errorf("legacy auth error mismatch: status=%d code=%s", legacyDenied.StatusCode(), generatedErrorCode(legacyDenied.JSON401))
	}

	credDenied, err := unauthorized.GetCredentialWithResponse(ctx, uuid.New())
	if err != nil {
		return fmt.Errorf("unauthenticated credential request: %w", err)
	}
	if credDenied.StatusCode() != http.StatusUnauthorized || credDenied.JSON401 == nil || credDenied.JSON401.Error.Code != "UNAUTHENTICATED" {
		return fmt.Errorf("credential auth error mismatch: status=%d code=%s", credDenied.StatusCode(), credentialErrorCode(credDenied.JSON401))
	}
	if credDenied.HTTPResponse == nil || !strings.Contains(credDenied.HTTPResponse.Header.Get("WWW-Authenticate"), `Bearer realm="avari-server-gate"`) {
		return errors.New("credential auth error missing Bearer challenge")
	}

	caps, err := client.GetCapabilitiesWithResponse(ctx)
	if err != nil {
		return fmt.Errorf("capabilities request: %w", err)
	}
	if caps.StatusCode() != http.StatusOK || caps.JSON200 == nil || caps.JSON200.CredentialApi != 1 || caps.JSON200.HysteriaHttpAuth != 1 || caps.JSON200.VlessClients != 1 {
		return fmt.Errorf("capabilities response mismatch: status=%d", caps.StatusCode())
	}

	status, err := client.GetStatusWithResponse(ctx)
	if err != nil {
		return fmt.Errorf("status request: %w", err)
	}
	if status.StatusCode() != http.StatusOK || status.JSON200 == nil {
		return fmt.Errorf("status response mismatch: status=%d", status.StatusCode())
	}

	credID := uuid.New()
	createOp := uuid.New()
	label := "CP contract"
	username := "cp-contract-user"
	createBody := generated.CreateCredentialJSONRequestBody{
		CredentialId: credID,
		OperationId:  createOp,
		Protocol:     generated.ProtocolHy2,
		Route:        generated.RouteDirect,
		Label:        &label,
		Spec:         &generated.CredentialSpec{Username: &username},
	}
	created, err := client.CreateCredentialWithResponse(ctx, createBody)
	if err != nil {
		return fmt.Errorf("create credential request: %w", err)
	}
	if created.StatusCode() != http.StatusCreated || created.JSON201 == nil {
		return fmt.Errorf("create credential status=%d", created.StatusCode())
	}
	if created.JSON201.Credential.CredentialId != credID || created.JSON201.Credential.Revision != 1 ||
		created.JSON201.Credential.SecretVersion != 1 || created.JSON201.Credential.Protocol != generated.ProtocolHy2 ||
		created.JSON201.Credential.Route != generated.RouteDirect || created.JSON201.Credential.Kind != generated.Managed ||
		created.JSON201.Credential.State != generated.Active || created.JSON201.Operation.OperationId != createOp ||
		created.JSON201.Operation.State != generated.GateOperationStateApplied || created.JSON201.Operation.Type != "create" {
		return errors.New("create credential response mismatch")
	}
	if err := rejectCredentialSecrets(created.Body); err != nil {
		return fmt.Errorf("create response: %w", err)
	}

	replayed, err := client.CreateCredentialWithResponse(ctx, createBody)
	if err != nil {
		return fmt.Errorf("replay create request: %w", err)
	}
	if replayed.StatusCode() != http.StatusOK || replayed.JSON200 == nil || replayed.JSON200.Credential.Revision != 1 {
		return fmt.Errorf("create replay status=%d", replayed.StatusCode())
	}
	if err := rejectCredentialSecrets(replayed.Body); err != nil {
		return fmt.Errorf("create replay response: %w", err)
	}

	kind := generated.Managed
	limit := 10
	listed, err := client.ListCredentialsWithResponse(ctx, &generated.ListCredentialsParams{
		Kind: &kind, Limit: &limit,
	})
	if err != nil {
		return fmt.Errorf("list credentials request: %w", err)
	}
	if listed.StatusCode() != http.StatusOK || listed.JSON200 == nil || len(listed.JSON200.Items) != 1 ||
		listed.JSON200.Items[0].CredentialId != credID {
		return fmt.Errorf("list credentials response mismatch: status=%d", listed.StatusCode())
	}
	if err := rejectCredentialSecrets(listed.Body); err != nil {
		return fmt.Errorf("list response: %w", err)
	}

	observed, err := client.GetCredentialWithResponse(ctx, credID)
	if err != nil {
		return fmt.Errorf("get credential request: %w", err)
	}
	if observed.StatusCode() != http.StatusOK || observed.JSON200 == nil || observed.JSON200.CredentialId != credID ||
		observed.JSON200.State != generated.Active || observed.JSON200.Revision != 1 {
		return fmt.Errorf("get credential response mismatch: status=%d", observed.StatusCode())
	}
	if err := rejectCredentialSecrets(observed.Body); err != nil {
		return fmt.Errorf("get response: %w", err)
	}

	secret, err := client.GetCredentialSecretWithResponse(ctx, credID, generated.GetCredentialSecretJSONRequestBody{})
	if err != nil {
		return fmt.Errorf("secret request: %w", err)
	}
	if secret.StatusCode() != http.StatusOK || secret.JSON200 == nil || secret.JSON200.Format != generated.Hysteria2Uri ||
		!strings.Contains(secret.JSON200.Payload, "hy2://") || secret.JSON200.ContentType == "" {
		return fmt.Errorf("secret response mismatch: status=%d", secret.StatusCode())
	}
	if secret.HTTPResponse == nil || secret.HTTPResponse.Header.Get("Cache-Control") != "no-store" ||
		secret.HTTPResponse.Header.Get("Pragma") != "no-cache" {
		return errors.New("secret response missing no-store headers")
	}
	firstSecret := secret.JSON200.Payload
	if bytes.Contains(created.Body, []byte(firstSecret)) || bytes.Contains(listed.Body, []byte(firstSecret)) || bytes.Contains(observed.Body, []byte(firstSecret)) {
		return errors.New("metadata response leaked secret payload")
	}

	missingID := uuid.New()
	missing, err := client.GetCredentialWithResponse(ctx, missingID)
	if err != nil {
		return fmt.Errorf("missing credential request: %w", err)
	}
	if missing.StatusCode() != http.StatusNotFound || missing.JSON404 == nil || missing.JSON404.Error.Code != "CREDENTIAL_NOT_FOUND" {
		return fmt.Errorf("missing credential error mismatch: status=%d code=%s", missing.StatusCode(), credentialErrorCode(missing.JSON404))
	}

	staleOp := uuid.New()
	staleRotate, err := client.RotateCredentialWithResponse(ctx, credID, generated.RotateCredentialJSONRequestBody{
		OperationId: staleOp, ExpectedRevision: 2,
	})
	if err != nil {
		return fmt.Errorf("stale rotate request: %w", err)
	}
	if staleRotate.StatusCode() != http.StatusConflict || staleRotate.JSON409 == nil || staleRotate.JSON409.Error.Code != "REVISION_CONFLICT" {
		return fmt.Errorf("stale rotate error mismatch: status=%d code=%s", staleRotate.StatusCode(), credentialErrorCode(staleRotate.JSON409))
	}

	rotateOp := uuid.New()
	reason := "contract rotation"
	rotated, err := client.RotateCredentialWithResponse(ctx, credID, generated.RotateCredentialJSONRequestBody{
		OperationId: rotateOp, ExpectedRevision: 1, Reason: &reason,
	})
	if err != nil {
		return fmt.Errorf("rotate request: %w", err)
	}
	if rotated.StatusCode() != http.StatusOK || rotated.JSON200 == nil || rotated.JSON200.Credential.Revision != 2 ||
		rotated.JSON200.Credential.SecretVersion != 2 || rotated.JSON200.Operation.OperationId != rotateOp ||
		rotated.JSON200.Operation.State != generated.GateOperationStateApplied {
		return fmt.Errorf("rotate response mismatch: status=%d", rotated.StatusCode())
	}

	rotatedSecret, err := client.GetCredentialSecretWithResponse(ctx, credID, generated.GetCredentialSecretJSONRequestBody{})
	if err != nil {
		return fmt.Errorf("rotated secret request: %w", err)
	}
	if rotatedSecret.StatusCode() != http.StatusOK || rotatedSecret.JSON200 == nil || rotatedSecret.JSON200.Payload == "" ||
		rotatedSecret.JSON200.Payload == firstSecret {
		return fmt.Errorf("rotated secret response mismatch: status=%d", rotatedSecret.StatusCode())
	}

	operation, err := client.GetGateOperationWithResponse(ctx, createOp)
	if err != nil {
		return fmt.Errorf("operation request: %w", err)
	}
	if operation.StatusCode() != http.StatusOK || operation.JSON200 == nil || operation.JSON200.OperationId != createOp ||
		operation.JSON200.State != generated.GateOperationStateApplied {
		return fmt.Errorf("operation response mismatch: status=%d", operation.StatusCode())
	}

	missingOp, err := client.GetGateOperationWithResponse(ctx, uuid.New())
	if err != nil {
		return fmt.Errorf("missing operation request: %w", err)
	}
	if missingOp.StatusCode() != http.StatusNotFound || missingOp.JSON404 == nil || missingOp.JSON404.Error.Code != "OPERATION_NOT_FOUND" {
		return fmt.Errorf("missing operation error mismatch: status=%d code=%s", missingOp.StatusCode(), credentialErrorCode(missingOp.JSON404))
	}

	unsupported, err := client.CreateCredentialWithResponse(ctx, generated.CreateCredentialJSONRequestBody{
		CredentialId: uuid.New(), OperationId: uuid.New(),
		Protocol: generated.Protocol("vless"), Route: generated.RouteDirect,
	})
	if err != nil {
		return fmt.Errorf("unsupported protocol request: %w", err)
	}
	if unsupported.StatusCode() != http.StatusUnprocessableEntity || unsupported.JSON422 == nil || unsupported.JSON422.Error.Code != "PROTOCOL_NOT_SUPPORTED" {
		return fmt.Errorf("unsupported protocol error mismatch: status=%d code=%s", unsupported.StatusCode(), credentialErrorCode(unsupported.JSON422))
	}

	revokeOp := uuid.New()
	revokeReason := "contract revoke"
	revoked, err := client.RevokeCredentialWithResponse(ctx, credID, generated.RevokeCredentialJSONRequestBody{
		OperationId: revokeOp, ExpectedRevision: 2, Reason: &revokeReason,
	})
	if err != nil {
		return fmt.Errorf("revoke request: %w", err)
	}
	if revoked.StatusCode() != http.StatusOK || revoked.JSON200 == nil || revoked.JSON200.Credential.State != generated.Revoked ||
		revoked.JSON200.Credential.Revision != 3 || revoked.JSON200.Operation.OperationId != revokeOp {
		return fmt.Errorf("revoke response mismatch: status=%d", revoked.StatusCode())
	}

	revokedSecret, err := client.GetCredentialSecretWithResponse(ctx, credID, generated.GetCredentialSecretJSONRequestBody{})
	if err != nil {
		return fmt.Errorf("revoked secret request: %w", err)
	}
	if revokedSecret.StatusCode() != http.StatusConflict || revokedSecret.JSON409 == nil || revokedSecret.JSON409.Error.Code != "SECRET_UNAVAILABLE" {
		return fmt.Errorf("revoked secret error mismatch: status=%d code=%s", revokedSecret.StatusCode(), credentialErrorCode(revokedSecret.JSON409))
	}

	return nil
}

func newContractClient(baseURL, token string) (*generated.ClientWithResponses, error) {
	return generated.NewClientWithResponses(baseURL, generated.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
		req.Header.Set("Authorization", "Bearer "+token)
		return nil
	}))
}

func rejectCredentialSecrets(body []byte) error {
	for _, key := range []string{`"password"`, `"private_key"`, `"preshared_key"`, `"secret"`} {
		if bytes.Contains(body, []byte(key)) {
			return fmt.Errorf("unexpected secret field %s", key)
		}
	}
	return nil
}

func generatedErrorCode(resp *generated.Unauthorized) string {
	if resp == nil {
		return ""
	}
	return resp.Code
}

func credentialErrorCode(resp *generated.CredentialErrorResponse) string {
	if resp == nil {
		return ""
	}
	return string(resp.Error.Code)
}

// localGateHTTPHandler is a compact, strict Gate HTTP contract double for
// independently testing exerciseGateContract without fakegate or network.
func localGateHTTPHandler(token string) http.Handler {
	type credentialState struct {
		ID            string
		Revision      int
		SecretVersion int
		State         string
		Label         *string
		Spec          map[string]any
		CreatedAt     string
		UpdatedAt     string
	}
	type operationState struct {
		ID            string
		CredentialID  string
		Type          string
		State         string
		RevisionAfter int
		SecretAfter   int
		CreatedAt     string
		UpdatedAt     string
	}
	var credentials = map[string]*credentialState{}
	var operations = map[string]*operationState{}

	writeJSON := func(w http.ResponseWriter, status int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	credentialError := func(w http.ResponseWriter, status int, code, message string) {
		if status == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", `Bearer realm="avari-server-gate", error="invalid_token"`)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
			"code": code, "message": message, "request_id": "req_synthetic", "details": nil,
		}})
	}
	credentialJSON := func(c *credentialState) map[string]any {
		return map[string]any{
			"credential_id": c.ID, "revision": c.Revision, "protocol": "hy2", "route": "direct",
			"kind": "managed", "state": c.State, "secret_version": c.SecretVersion,
			"label": c.Label, "spec": c.Spec, "created_at": c.CreatedAt, "updated_at": c.UpdatedAt,
		}
	}
	operationJSON := func(op *operationState) map[string]any {
		return map[string]any{
			"operation_id": op.ID, "credential_id": op.CredentialID, "type": op.Type, "state": op.State,
			"revision_after": op.RevisionAfter, "secret_version_after": op.SecretAfter,
			"created_at": op.CreatedAt, "updated_at": op.UpdatedAt,
		}
	}
	mutation := func(c *credentialState, op *operationState) map[string]any {
		return map[string]any{"credential": credentialJSON(c), "operation": operationJSON(op)}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		credentialPath := strings.HasPrefix(r.URL.Path, "/v1/credentials") || strings.HasPrefix(r.URL.Path, "/v1/operations")
		if r.Header.Get("Authorization") != "Bearer "+token {
			if credentialPath {
				credentialError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid authorization token")
			} else {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"code": "UNAUTHORIZED", "message": "Invalid authorization token"})
			}
			return
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/capabilities":
			writeJSON(w, http.StatusOK, map[string]any{
				"credential_api": 1, "hysteria_http_auth": 1, "mieru_cascade": 1, "awg_pools": 1,
				"cascade": 1, "awg_direct_clients": 1, "vless_clients": 1, "vless_empty_clients": 1,
				"gate_version": "synthetic-local", "supported_formats": []string{"hysteria2_uri", "hysteria2_yaml"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/status":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/credentials":
			var req struct {
				CredentialID string         `json:"credential_id"`
				OperationID  string         `json:"operation_id"`
				Protocol     string         `json:"protocol"`
				Route        string         `json:"route"`
				Label        *string        `json:"label"`
				Spec         map[string]any `json:"spec"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.CredentialID == "" || req.OperationID == "" {
				credentialError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid credential request")
				return
			}
			if req.Protocol == "vless" {
				credentialError(w, http.StatusUnprocessableEntity, "PROTOCOL_NOT_SUPPORTED", "Protocol or route is not supported")
				return
			}
			if existing, ok := credentials[req.CredentialID]; ok {
				if op := operations[req.OperationID]; op != nil && op.CredentialID == req.CredentialID && existing.Revision == 1 {
					writeJSON(w, http.StatusOK, mutation(existing, op))
					return
				}
				credentialError(w, http.StatusConflict, "CREDENTIAL_CONFLICT", "Credential conflict")
				return
			}
			if req.Spec == nil {
				req.Spec = map[string]any{}
			}
			cred := &credentialState{
				ID: req.CredentialID, Revision: 1, SecretVersion: 1, State: "active",
				Label: req.Label, Spec: req.Spec, CreatedAt: now, UpdatedAt: now,
			}
			op := &operationState{
				ID: req.OperationID, CredentialID: req.CredentialID, Type: "create", State: "applied",
				RevisionAfter: 1, SecretAfter: 1, CreatedAt: now, UpdatedAt: now,
			}
			credentials[req.CredentialID] = cred
			operations[req.OperationID] = op
			writeJSON(w, http.StatusCreated, mutation(cred, op))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/credentials":
			items := make([]map[string]any, 0, len(credentials))
			for _, cred := range credentials {
				items = append(items, credentialJSON(cred))
			}
			writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
		case strings.HasPrefix(r.URL.Path, "/v1/credentials/"):
			parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/credentials/"), "/")
			cred := credentials[parts[0]]
			if cred == nil {
				credentialError(w, http.StatusNotFound, "CREDENTIAL_NOT_FOUND", "Credential not found")
				return
			}
			if len(parts) == 1 && r.Method == http.MethodGet {
				writeJSON(w, http.StatusOK, credentialJSON(cred))
				return
			}
			if len(parts) != 2 {
				credentialError(w, http.StatusNotFound, "NOT_FOUND", "not found")
				return
			}
			switch parts[1] {
			case "secret":
				if cred.State != "active" {
					credentialError(w, http.StatusConflict, "SECRET_UNAVAILABLE", "Credential secret is unavailable")
					return
				}
				var req struct {
					Format string `json:"format"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				format := req.Format
				if format == "" {
					format = "hysteria2_uri"
				}
				payload := fmt.Sprintf("hy2://synthetic-%d@node.example.test:8443/?sni=node.example.test#Avari", cred.SecretVersion)
				contentType := "text/plain; charset=utf-8"
				if format == "hysteria2_yaml" {
					payload = fmt.Sprintf("server: node.example.test:8443\npassword: synthetic-%d\n", cred.SecretVersion)
					contentType = "text/yaml; charset=utf-8"
				}
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Pragma", "no-cache")
				writeJSON(w, http.StatusOK, map[string]any{"format": format, "content_type": contentType, "payload": payload})
			case "rotate":
				var req struct {
					OperationID      string `json:"operation_id"`
					ExpectedRevision int    `json:"expected_revision"`
					Reason           string `json:"reason"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				if req.ExpectedRevision != cred.Revision {
					credentialError(w, http.StatusConflict, "REVISION_CONFLICT", "Credential revision conflict")
					return
				}
				cred.Revision++
				cred.SecretVersion++
				cred.UpdatedAt = now
				op := &operationState{
					ID: req.OperationID, CredentialID: cred.ID, Type: "rotate", State: "applied",
					RevisionAfter: cred.Revision, SecretAfter: cred.SecretVersion, CreatedAt: now, UpdatedAt: now,
				}
				operations[req.OperationID] = op
				writeJSON(w, http.StatusOK, mutation(cred, op))
			case "revoke":
				var req struct {
					OperationID      string `json:"operation_id"`
					ExpectedRevision int    `json:"expected_revision"`
					Reason           string `json:"reason"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				if req.ExpectedRevision != cred.Revision {
					credentialError(w, http.StatusConflict, "REVISION_CONFLICT", "Credential revision conflict")
					return
				}
				cred.Revision++
				cred.State = "revoked"
				cred.UpdatedAt = now
				op := &operationState{
					ID: req.OperationID, CredentialID: cred.ID, Type: "revoke", State: "applied",
					RevisionAfter: cred.Revision, SecretAfter: cred.SecretVersion, CreatedAt: now, UpdatedAt: now,
				}
				operations[req.OperationID] = op
				writeJSON(w, http.StatusOK, mutation(cred, op))
			default:
				credentialError(w, http.StatusNotFound, "NOT_FOUND", "not found")
			}
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/operations/"):
			id := strings.TrimPrefix(r.URL.Path, "/v1/operations/")
			op := operations[id]
			if op == nil {
				credentialError(w, http.StatusNotFound, "OPERATION_NOT_FOUND", "Operation not found")
				return
			}
			writeJSON(w, http.StatusOK, operationJSON(op))
		default:
			credentialError(w, http.StatusNotFound, "NOT_FOUND", "not found")
		}
	})
}
