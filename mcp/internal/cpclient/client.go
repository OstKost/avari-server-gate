// Package cpclient is a small HTTP client for the Control Plane agent API.
// It forwards the user's MCP bearer token and never logs headers or bodies.
package cpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"avari-mcp/internal/buildinfo"
)

const maxResponseBytes = 2 << 20

var clientVersion = buildinfo.Default

// APIError is a safe error returned by the Control Plane agent API.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("cp %d %s: %s", e.Status, e.Code, e.Message) }

// ErrUnauthenticated is returned when the Control Plane rejects the token.
var ErrUnauthenticated = errors.New("mcp token rejected")

// ErrUnavailable wraps transport/timeout failures.
var ErrUnavailable = errors.New("control plane unavailable")

type Client struct {
	baseURL string
	http    *http.Client
}

func New(baseURL string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				// Never forward Authorization across redirects.
				return http.ErrUseLastResponse
			},
		},
	}
}

// Do performs a JSON request against the agent API and returns the raw body.
// Bearer errors are mapped to ErrUnauthenticated; non-2xx map to *APIError.
func (c *Client) Do(ctx context.Context, method, path, bearer string, in any) ([]byte, error) {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return nil, fmt.Errorf("encode request: %w", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "avari-server-gate-mcp/"+clientVersion)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+bearer)

	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read response", ErrUnavailable)
	}
	if len(data) > maxResponseBytes {
		return nil, fmt.Errorf("%w: response too large", ErrUnavailable)
	}
	if res.StatusCode == http.StatusUnauthorized {
		return nil, ErrUnauthenticated
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		apiErr := &APIError{Status: res.StatusCode, Code: "UPSTREAM_ERROR", Message: "Control Plane request failed"}
		var env struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &env) == nil && env.Error.Code != "" {
			apiErr.Code = env.Error.Code
			if env.Error.Message != "" {
				apiErr.Message = env.Error.Message
			}
		}
		return nil, apiErr
	}
	return data, nil
}

// GetMe validates the token and loads the agent identity.
func (c *Client) GetMe(ctx context.Context, bearer string) ([]byte, error) {
	return c.Do(ctx, http.MethodGet, "/agent/v1/me", bearer, nil)
}

// ActionPath escapes a resource id for path composition.
func ActionPath(prefix, id string) string {
	return prefix + url.PathEscape(id)
}
