package http

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"avari-server-gate/internal/domain"
	"avari-server-gate/internal/service"
)

type Client struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
}

func NewClient(baseURL, token string) *Client {
	if baseURL == "" {
		baseURL = "http://127.0.0.1:9081/v1"
	}
	baseURL = strings.TrimSuffix(baseURL, "/")
	return &Client{
		BaseURL: baseURL,
		Token:   token,
		HTTPClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

func (c *Client) doRequest(ctx context.Context, method, path string, reqBody any, respData any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(b)
	}

	url := c.BaseURL + path
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("http request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response body: %w", err)
	}

	if resp.StatusCode >= 400 {
		var errResp ErrorResponse
		if err := json.Unmarshal(respBytes, &errResp); err == nil && errResp.Message != "" {
			return fmt.Errorf("API error (%s): %s", errResp.Code, errResp.Message)
		}
		return fmt.Errorf("API returned HTTP %d: %s", resp.StatusCode, string(respBytes))
	}

	if respData != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, respData); err != nil {
			return fmt.Errorf("unmarshal response: %w", err)
		}
	}
	return nil
}

func (c *Client) GetStatus(ctx context.Context) (*service.StatusResult, error) {
	var res service.StatusResult
	err := c.doRequest(ctx, http.MethodGet, "/status", nil, &res)
	return &res, err
}

func (c *Client) InstallMita(ctx context.Context, debPath string) (string, error) {
	req := map[string]any{"deb_path": debPath}
	var res map[string]any
	err := c.doRequest(ctx, http.MethodPost, "/installation", req, &res)
	if err != nil {
		return "", err
	}
	ver, _ := res["version"].(string)
	return ver, nil
}

func (c *Client) GetConfig(ctx context.Context) (*service.ConfigResult, error) {
	var res service.ConfigResult
	err := c.doRequest(ctx, http.MethodGet, "/config", nil, &res)
	return &res, err
}

func (c *Client) PreviewConfig(ctx context.Context, patch map[string]any) (*service.PreviewResult, error) {
	req := map[string]any{"patch": patch}
	var res service.PreviewResult
	err := c.doRequest(ctx, http.MethodPost, "/config/preview", req, &res)
	return &res, err
}

func (c *Client) ApplyConfig(ctx context.Context, baseRev string, config map[string]any) (*service.ApplyResult, error) {
	req := map[string]any{"base_revision": baseRev, "config": config}
	var res service.ApplyResult
	err := c.doRequest(ctx, http.MethodPut, "/config", req, &res)
	return &res, err
}

func (c *Client) ListUsers(ctx context.Context) ([]domain.UserSummary, error) {
	var res struct {
		Users []domain.UserSummary `json:"users"`
	}
	err := c.doRequest(ctx, http.MethodGet, "/users", nil, &res)
	return res.Users, err
}

func (c *Client) AddUser(ctx context.Context, name, password string) (string, error) {
	req := map[string]any{"name": name, "password": password}
	var res struct {
		Revision string `json:"revision"`
	}
	err := c.doRequest(ctx, http.MethodPost, "/users", req, &res)
	return res.Revision, err
}

func (c *Client) ResetUserPassword(ctx context.Context, name, password string) (string, error) {
	req := map[string]any{"password": password}
	var res struct {
		Revision string `json:"revision"`
	}
	err := c.doRequest(ctx, http.MethodPatch, "/users/"+name, req, &res)
	return res.Revision, err
}

func (c *Client) DeleteUser(ctx context.Context, name string) (string, error) {
	var res struct {
		Revision string `json:"revision"`
	}
	err := c.doRequest(ctx, http.MethodDelete, "/users/"+name, nil, &res)
	return res.Revision, err
}

func (c *Client) ControlService(ctx context.Context, action string) (*service.ServiceControlResult, error) {
	req := map[string]any{"action": action}
	var res service.ServiceControlResult
	err := c.doRequest(ctx, http.MethodPost, "/service", req, &res)
	return &res, err
}

func (c *Client) GetLogs(ctx context.Context, lines int) ([]string, error) {
	var res struct {
		Lines []string `json:"lines"`
	}
	path := fmt.Sprintf("/logs?lines=%d", lines)
	err := c.doRequest(ctx, http.MethodGet, path, nil, &res)
	return res.Lines, err
}

func (c *Client) ExportProfile(ctx context.Context, username, password, serverHost string, port int) (*domain.ClientProfile, error) {
	req := map[string]any{
		"username":    username,
		"password":    password,
		"server_host": serverHost,
		"server_port": port,
	}
	var profile domain.ClientProfile
	err := c.doRequest(ctx, http.MethodPost, "/profiles/export", req, &profile)
	return &profile, err
}

func (c *Client) ExportBundle(ctx context.Context, username, password, serverHost string, port int) (*domain.MultiProtocolBundle, error) {
	req := map[string]any{
		"username":    username,
		"password":    password,
		"server_host": serverHost,
		"server_port": port,
	}
	var bundle domain.MultiProtocolBundle
	err := c.doRequest(ctx, http.MethodPost, "/profiles/export-bundle", req, &bundle)
	return &bundle, err
}

func (c *Client) InstallHysteria(ctx context.Context, path string) (string, error) {
	req := map[string]any{"path": path}
	var res struct {
		Version string `json:"version"`
		Message string `json:"message"`
	}
	err := c.doRequest(ctx, http.MethodPost, "/hysteria/install", req, &res)
	return res.Version, err
}

func (c *Client) GetHysteriaConfig(ctx context.Context) (*service.HysteriaConfig, error) {
	var res service.HysteriaConfig
	err := c.doRequest(ctx, http.MethodGet, "/hysteria/config", nil, &res)
	return &res, err
}

func (c *Client) SaveHysteriaConfig(ctx context.Context, cfg *service.HysteriaConfig) error {
	var res map[string]any
	return c.doRequest(ctx, http.MethodPut, "/hysteria/config", cfg, &res)
}

func (c *Client) ControlHysteria(ctx context.Context, action string) error {
	req := map[string]any{"action": action}
	var res map[string]any
	return c.doRequest(ctx, http.MethodPost, "/hysteria/service", req, &res)
}

func (c *Client) ExportHysteria(ctx context.Context) (*service.HysteriaClientExport, error) {
	var res service.HysteriaClientExport
	err := c.doRequest(ctx, http.MethodGet, "/hysteria/export", nil, &res)
	return &res, err
}

func (c *Client) InstallAmneziaWG(ctx context.Context, port int, protocol string) (*service.AmneziaWGInstallResult, error) {
	req := map[string]any{"port": port, "protocol": protocol}
	var res service.AmneziaWGInstallResult
	client := *c
	httpClient := *c.HTTPClient
	httpClient.Timeout = 0
	client.HTTPClient = &httpClient
	err := client.doRequest(ctx, http.MethodPost, "/amneziawg/install", req, &res)
	return &res, err
}

func (c *Client) GetAmneziaWGStatus(ctx context.Context) (*service.AmneziaWGStatus, error) {
	var res service.AmneziaWGStatus
	err := c.doRequest(ctx, http.MethodGet, "/amneziawg/status", nil, &res)
	return &res, err
}

func (c *Client) ListAmneziaWGClients(ctx context.Context) ([]string, error) {
	var res struct {
		Clients []string `json:"clients"`
	}
	err := c.doRequest(ctx, http.MethodGet, "/amneziawg/clients", nil, &res)
	return res.Clients, err
}

func (c *Client) AddAmneziaWGClient(ctx context.Context, name string) (*service.AmneziaWGClient, error) {
	req := map[string]any{"name": name}
	var res service.AmneziaWGClient
	err := c.doRequest(ctx, http.MethodPost, "/amneziawg/clients", req, &res)
	return &res, err
}

func (c *Client) GetAmneziaWGClient(ctx context.Context, name string) (*service.AmneziaWGClient, error) {
	var res service.AmneziaWGClient
	err := c.doRequest(ctx, http.MethodGet, "/amneziawg/clients/"+url.PathEscape(name), nil, &res)
	return &res, err
}

func (c *Client) DeleteAmneziaWGClient(ctx context.Context, name string) error {
	return c.doRequest(ctx, http.MethodDelete, "/amneziawg/clients/"+url.PathEscape(name), nil, nil)
}

func (c *Client) ControlAmneziaWG(ctx context.Context, action string) error {
	req := map[string]any{"action": action}
	var res map[string]any
	return c.doRequest(ctx, http.MethodPost, "/amneziawg/service", req, &res)
}

func (c *Client) InstallVless(ctx context.Context) (string, error) {
	var res struct {
		Message string `json:"message"`
	}
	err := c.doRequest(ctx, http.MethodPost, "/vless/install", map[string]any{}, &res)
	return res.Message, err
}

func (c *Client) GetVlessStatus(ctx context.Context) (*service.VlessStatus, error) {
	var res service.VlessStatus
	err := c.doRequest(ctx, http.MethodGet, "/vless/status", nil, &res)
	return &res, err
}

func (c *Client) GetVlessConfig(ctx context.Context) (*service.VlessConfig, error) {
	var res service.VlessConfig
	err := c.doRequest(ctx, http.MethodGet, "/vless/config", nil, &res)
	return &res, err
}

func (c *Client) SaveVlessConfig(ctx context.Context, cfg *service.VlessConfig) error {
	var res map[string]any
	return c.doRequest(ctx, http.MethodPut, "/vless/config", cfg, &res)
}

func (c *Client) ControlVless(ctx context.Context, action string) error {
	req := map[string]any{"action": action}
	var res map[string]any
	return c.doRequest(ctx, http.MethodPost, "/vless/service", req, &res)
}

func (c *Client) ExportVless(ctx context.Context, username, host string) (*service.VlessClientExport, error) {
	var res service.VlessClientExport
	path := "/vless/export"
	params := make([]string, 0, 2)
	if username != "" {
		params = append(params, "username="+username)
	}
	if host != "" {
		params = append(params, "host="+host)
	}
	if len(params) > 0 {
		path += "?" + strings.Join(params, "&")
	}
	err := c.doRequest(ctx, http.MethodGet, path, nil, &res)
	return &res, err
}
