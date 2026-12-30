package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/google/uuid"

	"avari-control-plane/internal/gate/generated"
)

const generatedGateBaseURL = "http://127.0.0.1:9081/v1"

type requestTimeoutKey struct{}
type probePathKey struct{}

type StatusProbe struct {
	Path      string
	LatencyMS int64
}

func recordProbePath(ctx context.Context, path string) {
	if probe, ok := ctx.Value(probePathKey{}).(*StatusProbe); ok {
		probe.Path = path
	}
}

type Options struct {
	RequestTimeout       time.Duration
	SecretTimeout        time.Duration
	MaxConcurrency       int
	BreakerFailureThresh int
	BreakerSuccessThresh int
	BreakerCooldown      time.Duration
}

type Client struct {
	transport Transport
	opt       Options
	clock     func() time.Time

	mu       sync.Mutex
	breakers map[string]*Breaker
	sems     map[string]chan struct{}
}

func NewClient(transport Transport, opt Options, clock func() time.Time) *Client {
	if opt.RequestTimeout <= 0 {
		opt.RequestTimeout = 10 * time.Second
	}
	if opt.SecretTimeout <= 0 {
		opt.SecretTimeout = 15 * time.Second
	}
	if opt.MaxConcurrency <= 0 {
		opt.MaxConcurrency = 10
	}
	if opt.BreakerFailureThresh <= 0 {
		opt.BreakerFailureThresh = 3
	}
	if opt.BreakerSuccessThresh <= 0 {
		opt.BreakerSuccessThresh = 2
	}
	if opt.BreakerCooldown <= 0 {
		opt.BreakerCooldown = 30 * time.Second
	}
	if clock == nil {
		clock = time.Now
	}
	return &Client{transport: transport, opt: opt, clock: clock, breakers: map[string]*Breaker{}, sems: map[string]chan struct{}{}}
}

func (c *Client) breaker(nodeID string) *Breaker {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.breakers[nodeID]
	if !ok {
		b = NewBreaker(c.opt.BreakerFailureThresh, c.opt.BreakerSuccessThresh, c.opt.BreakerCooldown, c.clock)
		c.breakers[nodeID] = b
	}
	return b
}

// Breaker exposes the breaker for tests/metrics.
func (c *Client) Breaker(nodeID string) *Breaker { return c.breaker(nodeID) }

func (c *Client) sem(nodeID string) chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, ok := c.sems[nodeID]
	if !ok {
		ch = make(chan struct{}, c.opt.MaxConcurrency)
		c.sems[nodeID] = ch
	}
	return ch
}

func (c *Client) ResetNode(nodeID string) {
	c.transport.Close(nodeID)
	c.mu.Lock()
	delete(c.breakers, nodeID)
	c.mu.Unlock()
}

func (c *Client) Close() {
	c.mu.Lock()
	ids := make([]string, 0, len(c.breakers))
	for id := range c.breakers {
		ids = append(ids, id)
	}
	c.mu.Unlock()
	for _, id := range ids {
		c.transport.Close(id)
	}
}

type errorEnvelope struct {
	Error struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
	} `json:"error"`
}

// nodeDoer keeps the manual SSH/HTTP transport, concurrency slot and circuit
// breaker around the generated OpenAPI client.
type nodeDoer struct {
	c    *Client
	node NodeEndpoint
}

func (d nodeDoer) Do(req *http.Request) (*http.Response, error) {
	c := d.c
	node := d.node
	br := c.breaker(node.NodeID)
	if !br.Allow() {
		return nil, &TransportError{Class: "circuit_open"}
	}
	sem := c.sem(node.NodeID)
	select {
	case sem <- struct{}{}:
	case <-req.Context().Done():
		// не считаем отказом breaker: запрос не отправлялся
		br.Record(true)
		return nil, &TransportError{Class: "timeout", Err: errors.New("canceled while waiting for slot")}
	}
	defer func() { <-sem }()

	var payload []byte
	if req.Body != nil {
		var err error
		payload, err = io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			br.Record(true)
			return nil, err
		}
	}
	transportCtx := req.Context()
	if timeout, ok := transportCtx.Value(requestTimeoutKey{}).(time.Duration); ok && timeout > 0 {
		var cancel context.CancelFunc
		transportCtx, cancel = context.WithTimeout(transportCtx, timeout)
		defer cancel()
	}
	resp, data, err := c.transport.Do(transportCtx, node, req.Method, req.URL.RequestURI(), payload)
	if err != nil {
		var te *TransportError
		if !errors.As(err, &te) {
			te = &TransportError{Class: "connect_failed", Err: sanitizeNetErr(err)}
		}
		if te.Class == "host_key_mismatch" {
			br.Record(false)
			br.ForceOpen()
		} else if te.Class != "circuit_open" {
			br.Record(false)
		}
		return nil, te
	}
	if resp.StatusCode >= 500 {
		br.Record(false)
	} else {
		br.Record(true)
	}
	header := make(http.Header)
	if resp.Header != nil {
		header = resp.Header.Clone()
	}
	return &http.Response{
		StatusCode:    resp.StatusCode,
		Status:        fmt.Sprintf("%d %s", resp.StatusCode, http.StatusText(resp.StatusCode)),
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(data)),
		ContentLength: int64(len(data)),
		Request:       req,
	}, nil
}

func (c *Client) generatedFor(node NodeEndpoint) (*generated.Client, error) {
	return generated.NewClient(generatedGateBaseURL, generated.WithHTTPClient(nodeDoer{c: c, node: node}))
}

func (c *Client) generatedCall(ctx context.Context, node NodeEndpoint, timeout time.Duration, fn func(context.Context, *generated.Client) (*http.Response, error)) (*http.Response, []byte, error) {
	gc, err := c.generatedFor(node)
	if err != nil {
		return nil, nil, err
	}
	reqCtx := context.WithValue(ctx, requestTimeoutKey{}, timeout)
	resp, err := fn(reqCtx, gc)
	if err != nil {
		return nil, nil, err
	}
	data, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, nil, &TransportError{Class: "bad_response", Err: errors.New("invalid json from gate")}
	}
	return resp, data, nil
}

func decodeResponse(resp *http.Response, data []byte, out any) error {
	if resp.StatusCode >= 400 {
		var env errorEnvelope
		_ = json.Unmarshal(data, &env)
		code := env.Error.Code
		msg := env.Error.Message
		if code == "" {
			var flat struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			}
			_ = json.Unmarshal(data, &flat)
			code, msg = flat.Code, flat.Message
		}
		if code == "" {
			code = "INTERNAL_ERROR"
		}
		return &APIError{StatusCode: resp.StatusCode, Code: code, Message: msg, RequestID: env.Error.RequestID}
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return &TransportError{Class: "bad_response", Err: errors.New("invalid json from gate")}
		}
	}
	return nil
}

// doManual preserves requests whose identifiers are not valid UUIDs (legacy
// fixtures/tests) through the same transport, breaker and error decoder.
func (c *Client) doManual(ctx context.Context, node NodeEndpoint, method, path string, body any, timeout time.Duration, out any) error {
	var payload []byte
	var err error
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			c.breaker(node.NodeID).Record(true)
			return err
		}
	}
	reqCtx := context.WithValue(ctx, requestTimeoutKey{}, timeout)
	req, err := http.NewRequestWithContext(reqCtx, method, "http://127.0.0.1:9081"+path, bytes.NewReader(payload))
	if err != nil {
		return &TransportError{Class: "bad_response", Err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := (nodeDoer{c: c, node: node}).Do(req)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return &TransportError{Class: "bad_response", Err: errors.New("invalid json from gate")}
	}
	return decodeResponse(resp, data, out)
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func (c *Client) Capabilities(ctx context.Context, node NodeEndpoint) (*Capabilities, error) {
	var out Capabilities
	resp, data, err := c.generatedCall(ctx, node, c.opt.RequestTimeout, func(ctx context.Context, gc *generated.Client) (*http.Response, error) {
		return gc.GetCapabilities(ctx)
	})
	if err != nil {
		return nil, err
	}
	if err := decodeResponse(resp, data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Status проверяет доступность legacy /v1/status (health-poll).
func (c *Client) GetUsage(ctx context.Context, node NodeEndpoint) (*UsageSnapshot, error) {
	var out UsageSnapshot
	resp, data, err := c.generatedCall(ctx, node, c.opt.RequestTimeout, func(ctx context.Context, gc *generated.Client) (*http.Response, error) {
		return gc.GetUsage(ctx)
	})
	if err != nil {
		return nil, err
	}
	if err := decodeResponse(resp, data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Status(ctx context.Context, node NodeEndpoint) (map[string]any, error) {
	var out map[string]any
	resp, data, err := c.generatedCall(ctx, node, c.opt.RequestTimeout, func(ctx context.Context, gc *generated.Client) (*http.Response, error) {
		return gc.GetStatus(ctx)
	})
	if err != nil {
		return nil, err
	}
	if err := decodeResponse(resp, data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) StatusWithProbe(ctx context.Context, node NodeEndpoint) (map[string]any, StatusProbe, error) {
	probe := StatusProbe{Path: "unknown"}
	start := time.Now()
	status, err := c.Status(context.WithValue(ctx, probePathKey{}, &probe), node)
	probe.LatencyMS = time.Since(start).Milliseconds()
	return status, probe, err
}

func generatedCredentialSpec(spec CredentialSpec) *generated.CredentialSpec {
	out := &generated.CredentialSpec{}
	out.ClientIp = optionalString(spec.ClientIP)
	out.Username = optionalString(spec.Username)
	out.Listener = optionalString(spec.Listener)
	if spec.CascadeMode != "" {
		mode := generated.CredentialSpecCascadeMode(spec.CascadeMode)
		out.CascadeMode = &mode
	}
	return out
}

func (c *Client) CreateCredential(ctx context.Context, node NodeEndpoint, req CreateCredentialRequest) (*CredentialMutation, error) {
	credentialID, credErr := uuid.Parse(req.CredentialID)
	operationID, opErr := uuid.Parse(req.OperationID)
	if credErr != nil || opErr != nil {
		var out CredentialMutation
		if err := c.doManual(ctx, node, http.MethodPost, "/v1/credentials", req, c.opt.SecretTimeout, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	body := generated.CreateCredentialJSONRequestBody{
		CredentialId: credentialID,
		OperationId:  operationID,
		Protocol:     generated.Protocol(req.Protocol),
		Route:        generated.Route(req.Route),
		Label:        optionalString(req.Label),
		Spec:         generatedCredentialSpec(req.Spec),
	}
	var out CredentialMutation
	resp, data, err := c.generatedCall(ctx, node, c.opt.SecretTimeout, func(ctx context.Context, gc *generated.Client) (*http.Response, error) {
		return gc.CreateCredential(ctx, body)
	})
	if err != nil {
		return nil, err
	}
	if err := decodeResponse(resp, data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetCredential(ctx context.Context, node NodeEndpoint, credentialID string) (*Credential, error) {
	id, err := uuid.Parse(credentialID)
	if err != nil {
		var out Credential
		if err := c.doManual(ctx, node, http.MethodGet, "/v1/credentials/"+url.PathEscape(credentialID), nil, c.opt.RequestTimeout, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	var out Credential
	resp, data, err := c.generatedCall(ctx, node, c.opt.RequestTimeout, func(ctx context.Context, gc *generated.Client) (*http.Response, error) {
		return gc.GetCredential(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	if err := decodeResponse(resp, data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ListCredentials(ctx context.Context, node NodeEndpoint, cursor string, limit int) (*CredentialList, error) {
	kind := generated.CredentialKind("managed")
	params := &generated.ListCredentialsParams{
		Limit: &limit,
		Kind:  &kind,
	}
	if cursor != "" {
		params.Cursor = &cursor
	}
	var out CredentialList
	resp, data, err := c.generatedCall(ctx, node, c.opt.RequestTimeout, func(ctx context.Context, gc *generated.Client) (*http.Response, error) {
		return gc.ListCredentials(ctx, params)
	})
	if err != nil {
		return nil, err
	}
	if err := decodeResponse(resp, data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RotateCredential(ctx context.Context, node NodeEndpoint, credentialID string, req RotateCredentialRequest) (*CredentialMutation, error) {
	id, idErr := uuid.Parse(credentialID)
	opID, opErr := uuid.Parse(req.OperationID)
	if idErr != nil || opErr != nil {
		var out CredentialMutation
		if err := c.doManual(ctx, node, http.MethodPost, "/v1/credentials/"+url.PathEscape(credentialID)+"/rotate", req, c.opt.SecretTimeout, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	body := generated.RotateCredentialJSONRequestBody{
		OperationId:      opID,
		ExpectedRevision: int(req.ExpectedRevision),
		Reason:           optionalString(req.Reason),
	}
	if req.CascadeMode != "" {
		mode := generated.RotateCredentialRequestCascadeMode(req.CascadeMode)
		body.CascadeMode = &mode
	}
	var out CredentialMutation
	resp, data, err := c.generatedCall(ctx, node, c.opt.SecretTimeout, func(ctx context.Context, gc *generated.Client) (*http.Response, error) {
		return gc.RotateCredential(ctx, id, body)
	})
	if err != nil {
		return nil, err
	}
	if err := decodeResponse(resp, data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RevokeCredential(ctx context.Context, node NodeEndpoint, credentialID string, req RevokeCredentialRequest) (*CredentialMutation, error) {
	id, idErr := uuid.Parse(credentialID)
	opID, opErr := uuid.Parse(req.OperationID)
	if idErr != nil || opErr != nil {
		var out CredentialMutation
		if err := c.doManual(ctx, node, http.MethodPost, "/v1/credentials/"+url.PathEscape(credentialID)+"/revoke", req, c.opt.SecretTimeout, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	body := generated.RevokeCredentialJSONRequestBody{
		OperationId:      opID,
		ExpectedRevision: int(req.ExpectedRevision),
		Reason:           optionalString(req.Reason),
	}
	var out CredentialMutation
	resp, data, err := c.generatedCall(ctx, node, c.opt.SecretTimeout, func(ctx context.Context, gc *generated.Client) (*http.Response, error) {
		return gc.RevokeCredential(ctx, id, body)
	})
	if err != nil {
		return nil, err
	}
	if err := decodeResponse(resp, data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetSecret(ctx context.Context, node NodeEndpoint, credentialID, format string) (*SecretResponse, error) {
	id, idErr := uuid.Parse(credentialID)
	if idErr != nil {
		var req map[string]any
		if format != "" {
			req = map[string]any{"format": format}
		}
		var out SecretResponse
		if err := c.doManual(ctx, node, http.MethodPost, "/v1/credentials/"+url.PathEscape(credentialID)+"/secret", req, c.opt.SecretTimeout, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	body := generated.GetCredentialSecretJSONRequestBody{}
	if format != "" {
		f := generated.ProfileFormat(format)
		body.Format = &f
	}
	var out SecretResponse
	resp, data, err := c.generatedCall(ctx, node, c.opt.SecretTimeout, func(ctx context.Context, gc *generated.Client) (*http.Response, error) {
		return gc.GetCredentialSecret(ctx, id, body)
	})
	if err != nil {
		return nil, err
	}
	if err := decodeResponse(resp, data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetOperation(ctx context.Context, node NodeEndpoint, operationID string) (*GateOperation, error) {
	id, err := uuid.Parse(operationID)
	if err != nil {
		var out GateOperation
		if err := c.doManual(ctx, node, http.MethodGet, "/v1/operations/"+url.PathEscape(operationID), nil, c.opt.RequestTimeout, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	var out GateOperation
	resp, data, err := c.generatedCall(ctx, node, c.opt.RequestTimeout, func(ctx context.Context, gc *generated.Client) (*http.Response, error) {
		return gc.GetGateOperation(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	if err := decodeResponse(resp, data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetCascades(ctx context.Context, node NodeEndpoint) (*CascadeList, error) {
	var out CascadeList
	resp, data, err := c.generatedCall(ctx, node, c.opt.RequestTimeout, func(ctx context.Context, gc *generated.Client) (*http.Response, error) {
		return gc.ListCascades(ctx)
	})
	if err != nil {
		return nil, err
	}
	if err := decodeResponse(resp, data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SwitchCascade(ctx context.Context, node NodeEndpoint, protocol string, req CascadeSwitchRequest) (*Cascade, error) {
	body := generated.CascadeSwitchRequest{
		OperationId: req.OperationID,
		Version:     int(req.Version),
		TargetExit:  req.TargetExit,
	}
	if req.Force {
		force := true
		body.Force = &force
	}
	var out Cascade
	resp, data, err := c.generatedCall(ctx, node, c.opt.SecretTimeout, func(ctx context.Context, gc *generated.Client) (*http.Response, error) {
		return gc.SwitchCascade(ctx, protocol, body)
	})
	if err != nil {
		return nil, err
	}
	if err := decodeResponse(resp, data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
