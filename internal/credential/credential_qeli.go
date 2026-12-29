package credential

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxQeliAPIResponseBytes = 1 << 20

// QeliCredentialAdapter manages direct Qeli users through the local Qeli
// integration API. Gate never edits users.conf directly: Qeli remains the
// owner of its hashed accounts and link issuance.
type QeliCredentialAdapter struct {
	APIURL     string
	TokenFile  string
	Profile    string
	Port       int
	Domain     string
	HTTPClient *http.Client
}

func (a *QeliCredentialAdapter) withDefaults() *QeliCredentialAdapter {
	cfg := DefaultCredentialNodeConfig()
	out := *a
	if out.APIURL == "" {
		out.APIURL = cfg.QeliAPIURL
	}
	if out.TokenFile == "" {
		out.TokenFile = cfg.QeliTokenFile
	}
	if out.Profile == "" {
		out.Profile = cfg.QeliProfile
	}
	if out.Port <= 0 {
		out.Port = cfg.QeliPort
	}
	return &out
}

func (a *QeliCredentialAdapter) profileFor(rec credentialRecord) string {
	if rec.Spec.Listener != "" {
		return rec.Spec.Listener
	}
	return a.withDefaults().Profile
}

func (a *QeliCredentialAdapter) apiBase() (string, error) {
	base := strings.TrimRight(a.withDefaults().APIURL, "/")
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%w: invalid qeli api url", ErrCredentialApplyFailed)
	}
	return base + "/api/v1", nil
}

func qeliLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func qeliHTTPClient(base string) *http.Client {
	// The Qeli panel serves a self-signed certificate by default on loopback.
	// Self-signed TLS is accepted only for a loopback API URL; remote URLs must
	// present a certificate trusted by the system roots.
	u, err := url.Parse(base)
	if err == nil && u.Scheme == "https" && qeliLoopbackHost(u.Hostname()) {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // #nosec G402 -- loopback panel with self-signed cert
		return &http.Client{Timeout: 15 * time.Second, Transport: transport}
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (a *QeliCredentialAdapter) readToken() (string, error) {
	path := a.withDefaults().TokenFile
	raw, existed, err := readCredentialFile(path)
	if err != nil || !existed {
		return "", fmt.Errorf("%w: qeli api token is unavailable", ErrCredentialApplyFailed)
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return "", fmt.Errorf("%w: qeli api token is empty", ErrCredentialApplyFailed)
	}
	return token, nil
}

type qeliAPIResponse struct {
	OK         *bool  `json:"ok"`
	Revision   string `json:"revision"`
	URI        string `json:"uri"`
	NeedsReset bool   `json:"needs_reset"`
}

func (a *QeliCredentialAdapter) request(ctx context.Context, method, path string, payload any, headers map[string]string, out any) (int, error) {
	base, err := a.apiBase()
	if err != nil {
		return 0, err
	}
	token, err := a.readToken()
	if err != nil {
		return 0, err
	}
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return 0, fmt.Errorf("%w: qeli request encode failed", ErrCredentialApplyFailed)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return 0, fmt.Errorf("%w: qeli request failed", ErrCredentialApplyFailed)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	client := a.HTTPClient
	if client == nil {
		client = qeliHTTPClient(a.withDefaults().APIURL)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%w: qeli api is unavailable", ErrCredentialApplyFailed)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxQeliAPIResponseBytes+1))
	if err != nil || len(raw) > maxQeliAPIResponseBytes {
		return resp.StatusCode, fmt.Errorf("%w: qeli response is invalid", ErrCredentialApplyFailed)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("%w: qeli api returned status %d", ErrCredentialApplyFailed, resp.StatusCode)
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, fmt.Errorf("%w: qeli response is invalid", ErrCredentialApplyFailed)
		}
	}
	return resp.StatusCode, nil
}

func qeliResponseOK(resp qeliAPIResponse) bool {
	return resp.OK == nil || *resp.OK
}

func (a *QeliCredentialAdapter) userState(ctx context.Context, username string) (bool, string, error) {
	var resp qeliAPIResponse
	status, err := a.request(ctx, http.MethodGet, "/users/"+url.PathEscape(username), nil, nil, &resp)
	if err != nil {
		if status == http.StatusNotFound {
			return false, "", nil
		}
		return false, "", err
	}
	if !qeliResponseOK(resp) {
		return false, "", nil
	}
	if resp.Revision == "" {
		return false, "", fmt.Errorf("%w: qeli user revision is missing", ErrCredentialApplyFailed)
	}
	return true, resp.Revision, nil
}

func (a *QeliCredentialAdapter) applyUser(ctx context.Context, username, password, profile string) error {
	exists, revision, err := a.userState(ctx, username)
	if err != nil {
		return err
	}
	var resp qeliAPIResponse
	if exists {
		payload := map[string]any{
			"expected_revision": revision,
			"password":          password,
			"profiles":          []string{profile},
		}
		if _, err := a.request(ctx, http.MethodPut, "/users/"+url.PathEscape(username), payload, nil, &resp); err != nil {
			return err
		}
	} else {
		payload := map[string]any{
			"username": username,
			"password": password,
			"profiles": []string{profile},
		}
		if _, err := a.request(ctx, http.MethodPost, "/users", payload, nil, &resp); err != nil {
			return err
		}
	}
	if !qeliResponseOK(resp) {
		return fmt.Errorf("%w: qeli rejected user update", ErrCredentialApplyFailed)
	}
	return nil
}

func (a *QeliCredentialAdapter) Apply(ctx context.Context, rec credentialRecord, previous *credentialRecord) error {
	username := credentialUsername(rec)
	if !qeliCredentialNamePattern.MatchString(username) {
		return fmt.Errorf("%w: invalid qeli username", ErrCredentialInvalidSpec)
	}
	if rec.Secret.Password == "" {
		return fmt.Errorf("%w: qeli password is missing", ErrCredentialApplyFailed)
	}
	if previous != nil {
		oldName := credentialUsername(*previous)
		if oldName != username {
			if err := a.Remove(ctx, *previous); err != nil {
				return err
			}
		}
	}
	return a.applyUser(ctx, username, rec.Secret.Password, a.profileFor(rec))
}

func (a *QeliCredentialAdapter) Remove(ctx context.Context, rec credentialRecord) error {
	username := credentialUsername(rec)
	exists, revision, err := a.userState(ctx, username)
	if err != nil || !exists {
		return err
	}
	var resp qeliAPIResponse
	status, err := a.request(ctx, http.MethodDelete, "/users/"+url.PathEscape(username), nil,
		map[string]string{"X-Qeli-Revision": revision}, &resp)
	if err != nil {
		if status == http.StatusNotFound {
			return nil
		}
		return err
	}
	if !qeliResponseOK(resp) {
		return fmt.Errorf("%w: qeli rejected user removal", ErrCredentialApplyFailed)
	}
	return nil
}

func (a *QeliCredentialAdapter) RenderSecret(rec credentialRecord, format ProfileFormat) (*SecretResponse, error) {
	if format == "" {
		format = ProfileFormatQeliURI
	}
	if format != ProfileFormatQeliURI {
		return nil, fmt.Errorf("%w: format is not compatible with qeli", ErrCredentialInvalid)
	}
	domain, err := normalizeCredentialNodeDomain(a.Domain)
	if err != nil {
		return nil, err
	}
	username := credentialUsername(rec)
	if !qeliCredentialNamePattern.MatchString(username) {
		return nil, fmt.Errorf("%w: invalid qeli username", ErrCredentialInvalid)
	}
	host := net.JoinHostPort(domain, strconv.Itoa(a.withDefaults().Port))
	var resp qeliAPIResponse
	if _, err := a.request(context.Background(), http.MethodPost, "/share", map[string]any{
		"user":    username,
		"profile": a.profileFor(rec),
		"host":    host,
	}, nil, &resp); err != nil {
		return nil, err
	}
	if resp.NeedsReset || !qeliResponseOK(resp) || !strings.HasPrefix(resp.URI, "qeli://") {
		return nil, fmt.Errorf("%w: qeli did not issue a connection link", ErrCredentialApplyFailed)
	}
	return &SecretResponse{Format: format, ContentType: "text/plain; charset=utf-8", Payload: resp.URI + "\n"}, nil
}

var _ CredentialAdapter = (*QeliCredentialAdapter)(nil)
