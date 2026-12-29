package generated_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"avari-control-plane/internal/fakegate"
	generated "avari-control-plane/internal/gate/generated"
)

func TestGeneratedClientContractAgainstGateHTTP(t *testing.T) {
	fg := fakegate.New()
	srv := httptest.NewServer(fg.Handler())
	defer srv.Close()
	client, err := generated.NewClientWithResponses(srv.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	caps, err := client.GetCapabilitiesWithResponse(ctx)
	if err != nil || caps.StatusCode() != 200 || caps.JSON200 == nil || caps.JSON200.CredentialApi != 1 {
		t.Fatalf("capabilities = %+v err=%v", caps, err)
	}
	cascades, err := client.ListCascadesWithResponse(ctx)
	if err != nil || cascades.StatusCode() != 200 || cascades.JSON200 == nil || len(cascades.JSON200.Cascades) != 3 {
		t.Fatalf("cascades = %+v err=%v", cascades, err)
	}
	status, err := client.GetStatusWithResponse(ctx)
	if err != nil || status.StatusCode() != 200 || status.JSON200 == nil {
		t.Fatalf("status = %+v err=%v", status, err)
	}
	usage, err := client.GetUsageWithResponse(ctx)
	if err != nil || usage.StatusCode() != 200 || usage.JSON200 == nil || usage.JSON200.ContractVersion != 1 {
		t.Fatalf("usage = %+v err=%v", usage, err)
	}
	switched, err := client.SwitchCascadeWithResponse(ctx, "mieru", generated.CascadeSwitchRequest{
		OperationId: "op-switch-contract", Version: 1, TargetExit: "exit-a",
	})
	if err != nil || switched.StatusCode() != 200 || switched.JSON200 == nil || switched.JSON200.Protocol != "mieru" {
		t.Fatalf("switch = %+v err=%v", switched, err)
	}

	credID := uuid.New()
	opID := uuid.New()
	label := "Contract"
	user := "contract-user"
	spec := &generated.CredentialSpec{Username: &user}
	created, err := client.CreateCredentialWithResponse(ctx, generated.CreateCredentialJSONRequestBody{
		CredentialId: credID, OperationId: opID, Protocol: generated.ProtocolAwg, Route: generated.RouteCascade,
		Label: &label, Spec: spec,
	})
	if err != nil || created.StatusCode() != 201 || created.JSON201 == nil ||
		created.JSON201.Credential.CredentialId != credID || created.JSON201.Operation.OperationId != opID {
		t.Fatalf("create = %+v err=%v", created, err)
	}
	kind := generated.Managed
	limit := 10
	listed, err := client.ListCredentialsWithResponse(ctx, &generated.ListCredentialsParams{
		Kind: &kind, Limit: &limit,
	})
	if err != nil || listed.StatusCode() != 200 || listed.JSON200 == nil || len(listed.JSON200.Items) != 1 {
		t.Fatalf("list = %+v err=%v", listed, err)
	}
	got, err := client.GetCredentialWithResponse(ctx, credID)
	if err != nil || got.StatusCode() != 200 || got.JSON200 == nil || got.JSON200.CredentialId != credID {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	secret, err := client.GetCredentialSecretWithResponse(ctx, credID, generated.GetCredentialSecretJSONRequestBody{})
	if err != nil || secret.StatusCode() != 200 || secret.JSON200 == nil || secret.JSON200.Payload == "" {
		t.Fatalf("secret = %+v err=%v", secret, err)
	}
	rotateOp := uuid.New()
	rotated, err := client.RotateCredentialWithResponse(ctx, credID, generated.RotateCredentialJSONRequestBody{
		OperationId: rotateOp, ExpectedRevision: 1,
	})
	if err != nil || rotated.StatusCode() != 200 || rotated.JSON200 == nil || rotated.JSON200.Credential.Revision != 2 {
		t.Fatalf("rotate = %+v err=%v", rotated, err)
	}
	gateOp, err := client.GetGateOperationWithResponse(ctx, opID)
	if err != nil || gateOp.StatusCode() != 200 || gateOp.JSON200 == nil || gateOp.JSON200.OperationId != opID {
		t.Fatalf("get operation = %+v err=%v", gateOp, err)
	}
	revokeOp := uuid.New()
	revoked, err := client.RevokeCredentialWithResponse(ctx, credID, generated.RevokeCredentialJSONRequestBody{
		OperationId: revokeOp, ExpectedRevision: 2,
	})
	if err != nil || revoked.StatusCode() != 200 || revoked.JSON200 == nil || revoked.JSON200.Credential.State != generated.Revoked {
		t.Fatalf("revoke = %+v err=%v", revoked, err)
	}

	missing := uuid.New()
	missingResp, err := client.GetCredentialWithResponse(ctx, missing)
	if err != nil || missingResp.StatusCode() != 404 || missingResp.JSON404 == nil ||
		missingResp.JSON404.Error.Code != "CREDENTIAL_NOT_FOUND" {
		t.Fatalf("missing credential = %+v err=%v", missingResp, err)
	}
	conflict, err := client.CreateCredentialWithResponse(ctx, generated.CreateCredentialJSONRequestBody{
		CredentialId: credID, OperationId: uuid.New(), Protocol: generated.ProtocolAwg, Route: generated.RouteCascade,
	})
	if err != nil || conflict.StatusCode() != 409 || conflict.JSON409 == nil {
		t.Fatalf("conflict = %+v err=%v", conflict, err)
	}
	secretResp, err := client.GetCredentialSecretWithResponse(ctx, credID, generated.GetCredentialSecretJSONRequestBody{})
	if err != nil || secretResp.StatusCode() != 409 || secretResp.JSON409 == nil {
		t.Fatalf("revoked secret = %+v err=%v", secretResp, err)
	}
	missingOp, err := client.GetGateOperationWithResponse(ctx, uuid.New())
	if err != nil || missingOp.StatusCode() != 404 || missingOp.JSON404 == nil {
		t.Fatalf("missing operation = %+v err=%v", missingOp, err)
	}
	fg.SetFail(true, 500)
	failed, err := client.GetStatusWithResponse(ctx)
	if err != nil || failed.StatusCode() != 500 || failed.JSON500 == nil {
		t.Fatalf("failed status = %+v err=%v", failed, err)
	}
}

func TestGeneratedClientWithBodyContract(t *testing.T) {
	fg := fakegate.New()
	srv := httptest.NewServer(fg.Handler())
	defer srv.Close()
	client, err := generated.NewClientWithResponses(srv.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	credID := uuid.New()
	opID := uuid.New()
	createRaw, _ := json.Marshal(generated.CreateCredentialJSONRequestBody{
		CredentialId: credID, OperationId: opID, Protocol: generated.ProtocolMieru, Route: generated.RouteDirect,
	})
	created, err := client.CreateCredentialWithBodyWithResponse(ctx, "application/json", strings.NewReader(string(createRaw)))
	if err != nil || created.StatusCode() != 201 || created.JSON201 == nil {
		t.Fatalf("create raw = %+v err=%v", created, err)
	}
	rotateRaw := []byte(`{"operation_id":"` + uuid.NewString() + `","expected_revision":1}`)
	rotated, err := client.RotateCredentialWithBodyWithResponse(ctx, credID, "application/json", strings.NewReader(string(rotateRaw)))
	if err != nil || rotated.StatusCode() != 200 || rotated.JSON200 == nil {
		t.Fatalf("rotate raw = %+v err=%v", rotated, err)
	}
	secret, err := client.GetCredentialSecretWithBodyWithResponse(ctx, credID, "application/json", strings.NewReader(`{}`))
	if err != nil || secret.StatusCode() != 200 || secret.JSON200 == nil {
		t.Fatalf("secret raw = %+v err=%v", secret, err)
	}
	revokeRaw := []byte(`{"operation_id":"` + uuid.NewString() + `","expected_revision":2}`)
	revoked, err := client.RevokeCredentialWithBodyWithResponse(ctx, credID, "application/json", strings.NewReader(string(revokeRaw)))
	if err != nil || revoked.StatusCode() != 200 || revoked.JSON200 == nil {
		t.Fatalf("revoke raw = %+v err=%v", revoked, err)
	}
	switched, err := client.SwitchCascadeWithBodyWithResponse(ctx, "hy2", "application/json", strings.NewReader(`{"operation_id":"op-raw","version":1,"target_exit":"exit-b"}`))
	if err != nil || switched.StatusCode() != 200 || switched.JSON200 == nil {
		t.Fatalf("switch raw = %+v err=%v", switched, err)
	}
}

func TestParseResponseStatusBranches(t *testing.T) {
	jsonHeaders := http.Header{"Content-Type": []string{"application/json"}}
	testCases := []struct {
		name     string
		statuses []int
		parse    func(*http.Response) (any, error)
	}{
		{"capabilities", []int{200, 401, 500}, func(r *http.Response) (any, error) { return generated.ParseGetCapabilitiesResponse(r) }},
		{"list-cascades", []int{200, 401, 500, 503}, func(r *http.Response) (any, error) { return generated.ParseListCascadesResponse(r) }},
		{"switch-cascade", []int{200, 400, 401, 404, 409, 500, 503}, func(r *http.Response) (any, error) { return generated.ParseSwitchCascadeResponse(r) }},
		{"list-credentials", []int{200, 400, 401, 500}, func(r *http.Response) (any, error) { return generated.ParseListCredentialsResponse(r) }},
		{"create-credential", []int{200, 201, 400, 401, 409, 422, 500, 503}, func(r *http.Response) (any, error) { return generated.ParseCreateCredentialResponse(r) }},
		{"get-credential", []int{200, 401, 404, 500}, func(r *http.Response) (any, error) { return generated.ParseGetCredentialResponse(r) }},
		{"revoke-credential", []int{200, 400, 401, 404, 409, 500, 503}, func(r *http.Response) (any, error) { return generated.ParseRevokeCredentialResponse(r) }},
		{"rotate-credential", []int{200, 400, 401, 404, 409, 500, 503}, func(r *http.Response) (any, error) { return generated.ParseRotateCredentialResponse(r) }},
		{"get-secret", []int{200, 400, 401, 404, 409, 500}, func(r *http.Response) (any, error) { return generated.ParseGetCredentialSecretResponse(r) }},
		{"get-operation", []int{200, 401, 404, 500}, func(r *http.Response) (any, error) { return generated.ParseGetGateOperationResponse(r) }},
		{"get-status", []int{200, 401, 500}, func(r *http.Response) (any, error) { return generated.ParseGetStatusResponse(r) }},
		{"get-usage", []int{200, 401, 500, 503}, func(r *http.Response) (any, error) { return generated.ParseGetUsageResponse(r) }},
	}
	for _, tc := range testCases {
		for _, status := range tc.statuses {
			t.Run(tc.name+"-"+http.StatusText(status), func(t *testing.T) {
				resp := &http.Response{
					StatusCode: status,
					Header:     jsonHeaders.Clone(),
					Body:       io.NopCloser(strings.NewReader(`{}`)),
				}
				parsed, err := tc.parse(resp)
				if err != nil || parsed == nil {
					t.Fatalf("parse status %d = %#v err=%v", status, parsed, err)
				}
			})
		}
		t.Run(tc.name+"-non-json", func(t *testing.T) {
			resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/plain"}}, Body: io.NopCloser(strings.NewReader(`{}`))}
			if _, err := tc.parse(resp); err != nil {
				t.Fatalf("non-json parse: %v", err)
			}
		})
		t.Run(tc.name+"-bad-json", func(t *testing.T) {
			resp := &http.Response{StatusCode: 200, Header: jsonHeaders.Clone(), Body: io.NopCloser(strings.NewReader(`not-json`))}
			if _, err := tc.parse(resp); err == nil {
				t.Fatal("bad JSON must fail")
			}
		})
	}
}

type responseStatus interface {
	Status() string
	StatusCode() int
}

func TestResponseStatusHelpers(t *testing.T) {
	httpResp := &http.Response{Status: "201 Created", StatusCode: 201}
	empty := []responseStatus{
		generated.GetCapabilitiesResponse{},
		generated.ListCascadesResponse{},
		generated.SwitchCascadeResponse{},
		generated.ListCredentialsResponse{},
		generated.CreateCredentialResponse{},
		generated.GetCredentialResponse{},
		generated.RevokeCredentialResponse{},
		generated.RotateCredentialResponse{},
		generated.GetCredentialSecretResponse{},
		generated.GetGateOperationResponse{},
		generated.GetStatusResponse{},
		generated.GetUsageResponse{},
	}
	for _, response := range empty {
		if response.Status() != "" || response.StatusCode() != 0 {
			t.Fatalf("empty status = %q/%d", response.Status(), response.StatusCode())
		}
	}
	filled := []responseStatus{
		generated.GetCapabilitiesResponse{HTTPResponse: httpResp},
		generated.ListCascadesResponse{HTTPResponse: httpResp},
		generated.SwitchCascadeResponse{HTTPResponse: httpResp},
		generated.ListCredentialsResponse{HTTPResponse: httpResp},
		generated.CreateCredentialResponse{HTTPResponse: httpResp},
		generated.GetCredentialResponse{HTTPResponse: httpResp},
		generated.RevokeCredentialResponse{HTTPResponse: httpResp},
		generated.RotateCredentialResponse{HTTPResponse: httpResp},
		generated.GetCredentialSecretResponse{HTTPResponse: httpResp},
		generated.GetGateOperationResponse{HTTPResponse: httpResp},
		generated.GetStatusResponse{HTTPResponse: httpResp},
		generated.GetUsageResponse{HTTPResponse: httpResp},
	}
	for _, response := range filled {
		if response.Status() != "201 Created" || response.StatusCode() != 201 {
			t.Fatalf("filled status = %q/%d", response.Status(), response.StatusCode())
		}
	}
}

func TestClientOptionsAndEditorErrors(t *testing.T) {
	client, err := generated.NewClientWithResponses("http://example.invalid/v1", generated.WithBaseURL("http://127.0.0.1:1/v1"))
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("editor failed")
	_, err = client.GetCapabilities(context.Background(), func(context.Context, *http.Request) error {
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("editor error = %v", err)
	}
	if _, err := generated.NewClientWithResponses("http://example.invalid", generated.WithBaseURL("://bad")); err == nil {
		t.Fatal("invalid base URL must fail")
	}
}
