package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"
)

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

func (c *Client) do(ctx context.Context, node NodeEndpoint, method, path string, body any, timeout time.Duration, out any) error {
	br := c.breaker(node.NodeID)
	if !br.Allow() {
		return &TransportError{Class: "circuit_open"}
	}
	sem := c.sem(node.NodeID)
	select {
	case sem <- struct{}{}:
	case <-ctx.Done():
		// не считаем отказом breaker: запрос не отправлялся
		br.Record(true)
		return &TransportError{Class: "timeout", Err: errors.New("canceled while waiting for slot")}
	}
	defer func() { <-sem }()

	var payload []byte
	var err error
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			br.Record(true)
			return err
		}
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, data, err := c.transport.Do(reqCtx, node, method, path, payload)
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
		return te
	}
	if resp.StatusCode >= 500 {
		br.Record(false)
	} else {
		br.Record(true)
	}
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

func (c *Client) Capabilities(ctx context.Context, node NodeEndpoint) (*Capabilities, error) {
	var out Capabilities
	if err := c.do(ctx, node, http.MethodGet, "/v1/capabilities", nil, c.opt.RequestTimeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Status проверяет доступность legacy /v1/status (health-poll).
func (c *Client) GetUsage(ctx context.Context, node NodeEndpoint) (*UsageSnapshot, error) {
	var out UsageSnapshot
	if err := c.do(ctx, node, http.MethodGet, "/v1/usage", nil, c.opt.RequestTimeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Status(ctx context.Context, node NodeEndpoint) (map[string]any, error) {
	var out map[string]any
	if err := c.do(ctx, node, http.MethodGet, "/v1/status", nil, c.opt.RequestTimeout, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) CreateCredential(ctx context.Context, node NodeEndpoint, req CreateCredentialRequest) (*CredentialMutation, error) {
	var out CredentialMutation
	if err := c.do(ctx, node, http.MethodPost, "/v1/credentials", req, c.opt.SecretTimeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetCredential(ctx context.Context, node NodeEndpoint, credentialID string) (*Credential, error) {
	var out Credential
	if err := c.do(ctx, node, http.MethodGet, "/v1/credentials/"+url.PathEscape(credentialID), nil, c.opt.RequestTimeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ListCredentials(ctx context.Context, node NodeEndpoint, cursor string, limit int) (*CredentialList, error) {
	q := url.Values{}
	q.Set("kind", "managed")
	q.Set("limit", fmt.Sprint(limit))
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var out CredentialList
	if err := c.do(ctx, node, http.MethodGet, "/v1/credentials?"+q.Encode(), nil, c.opt.RequestTimeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RotateCredential(ctx context.Context, node NodeEndpoint, credentialID string, req RotateCredentialRequest) (*CredentialMutation, error) {
	var out CredentialMutation
	if err := c.do(ctx, node, http.MethodPost, "/v1/credentials/"+url.PathEscape(credentialID)+"/rotate", req, c.opt.SecretTimeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RevokeCredential(ctx context.Context, node NodeEndpoint, credentialID string, req RevokeCredentialRequest) (*CredentialMutation, error) {
	var out CredentialMutation
	if err := c.do(ctx, node, http.MethodPost, "/v1/credentials/"+url.PathEscape(credentialID)+"/revoke", req, c.opt.SecretTimeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetSecret(ctx context.Context, node NodeEndpoint, credentialID, format string) (*SecretResponse, error) {
	var req map[string]any
	if format != "" {
		req = map[string]any{"format": format}
	}
	var out SecretResponse
	if err := c.do(ctx, node, http.MethodPost, "/v1/credentials/"+url.PathEscape(credentialID)+"/secret", req, c.opt.SecretTimeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetOperation(ctx context.Context, node NodeEndpoint, operationID string) (*GateOperation, error) {
	var out GateOperation
	if err := c.do(ctx, node, http.MethodGet, "/v1/operations/"+url.PathEscape(operationID), nil, c.opt.RequestTimeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetCascades(ctx context.Context, node NodeEndpoint) (*CascadeList, error) {
	var out CascadeList
	if err := c.do(ctx, node, http.MethodGet, "/v1/cascades", nil, c.opt.RequestTimeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SwitchCascade(ctx context.Context, node NodeEndpoint, protocol string, req CascadeSwitchRequest) (*Cascade, error) {
	var out Cascade
	if err := c.do(ctx, node, http.MethodPost, "/v1/cascades/"+url.PathEscape(protocol)+"/switch", req, c.opt.SecretTimeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
