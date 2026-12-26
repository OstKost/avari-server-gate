// Package server implements the stateless MCP Streamable HTTP endpoint
// (JSON-RPC 2.0 over POST /mcp) exposed by avari-server-gate-mcp.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"avari-mcp/internal/cpclient"
	"avari-mcp/internal/tools"
)

const (
	serverName     = "avari-mcp"
	serverVersion  = "0.1.0"
	defaultMaxBody = 256 << 10
)

var supportedVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

func latestVersion() string { return supportedVersions[0] }

func versionSupported(v string) bool {
	for _, x := range supportedVersions {
		if x == v {
			return true
		}
	}
	return false
}

// CPClient is the subset of the Control Plane agent API used by tools.
type CPClient interface {
	GetMe(ctx context.Context, bearer string) ([]byte, error)
	Do(ctx context.Context, method, path, bearer string, in any) ([]byte, error)
}

type Server struct {
	cp       CPClient
	maxBody  int64
	now      func() time.Time
	toolDefs []tools.Tool
}

type Options struct {
	CP      CPClient
	MaxBody int64
	Now     func() time.Time
}

func New(opts Options) *Server {
	maxBody := opts.MaxBody
	if maxBody <= 0 {
		maxBody = defaultMaxBody
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Server{cp: opts.CP, maxBody: maxBody, now: now, toolDefs: tools.Definitions()}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/healthz":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	case "/mcp":
		s.handleMCP(w, r)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "NOT_FOUND", "message": "Not found"}})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func writeRPCError(w http.ResponseWriter, status int, id json.RawMessage, code int, msg string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	writeJSON(w, status, rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}})
}

func rpcOK(w http.ResponseWriter, id json.RawMessage, result any) {
	writeJSON(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: id, Result: result})
}

func authError(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="avari-mcp"`)
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]any{
		"code": "UNAUTHENTICATED", "message": "Invalid or expired MCP token",
	}})
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": map[string]any{"code": "FORBIDDEN", "message": "Browser origins are not supported"}})
		return
	}
	switch r.Method {
	case http.MethodPost:
	case http.MethodGet, http.MethodDelete:
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": map[string]any{"code": "METHOD_NOT_ALLOWED", "message": "Only POST is supported; SSE is disabled"}})
		return
	default:
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": map[string]any{"code": "METHOD_NOT_ALLOWED", "message": "Method not allowed"}})
		return
	}

	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": map[string]any{"code": "UNSUPPORTED_MEDIA_TYPE", "message": "Content-Type must be application/json"}})
		return
	}
	ct := r.Header.Get("Authorization")
	if !strings.HasPrefix(ct, "Bearer ") {
		authError(w)
		return
	}
	bearer := strings.TrimSpace(strings.TrimPrefix(ct, "Bearer "))
	if !strings.HasPrefix(bearer, "avm_") || len(bearer) < 20 || len(bearer) > 256 {
		authError(w)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.maxBody))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": map[string]any{"code": "PAYLOAD_TOO_LARGE", "message": "Request body too large"}})
			return
		}
		writeRPCError(w, http.StatusBadRequest, nil, -32700, "Parse error")
		return
	}
	req, rpcErrStatus, rpcErrCode, rpcErrMsg := parseRequest(body)
	if rpcErrCode != 0 {
		writeRPCError(w, rpcErrStatus, nil, rpcErrCode, rpcErrMsg)
		return
	}

	// Аутентификация всегда через CP: токен не кешируется, отзыв действует сразу.
	ctx := r.Context()
	if _, err := s.cp.GetMe(ctx, bearer); err != nil {
		s.writeAuthOrUpstream(w, err)
		return
	}

	if req.ID == nil {
		// Notifications (including notifications/initialized) never get a JSON-RPC response.
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if req.Method != "initialize" {
		if v := r.Header.Get("MCP-Protocol-Version"); v != "" && !versionSupported(v) {
			writeRPCError(w, http.StatusBadRequest, req.ID, -32600, "Unsupported MCP-Protocol-Version")
			return
		}
	}

	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 && !bytes.Equal(bytes.TrimSpace(req.Params), []byte("null")) {
			if err := json.Unmarshal(req.Params, &params); err != nil {
				writeRPCError(w, http.StatusOK, req.ID, -32602, "Invalid params")
				return
			}
		}
		version := latestVersion()
		if versionSupported(params.ProtocolVersion) {
			version = params.ProtocolVersion
		}
		rpcOK(w, req.ID, map[string]any{
			"protocolVersion": version,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{"name": serverName, "version": serverVersion},
			"instructions": "Avari VPN control tools. Use list_profiles and get_availability to inspect access. " +
				"Creating a profile requires two steps: call prepare_create_profile, then ask the user to approve the pending action in the Avari web cabinet (AI agents section), and poll get_action for the result.",
		})
	case "ping":
		rpcOK(w, req.ID, map[string]any{})
	case "tools/list":
		rpcOK(w, req.ID, map[string]any{"tools": s.toolDefs})
	case "tools/call":
		s.handleToolsCall(w, r, req, bearer)
	default:
		writeRPCError(w, http.StatusOK, req.ID, -32601, "Method not found")
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func parseRequest(body []byte) (rpcRequest, int, int, string) {
	var req rpcRequest
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return req, http.StatusBadRequest, -32700, "Parse error"
	}
	if trimmed[0] == '[' {
		return req, http.StatusBadRequest, -32600, "Batch requests are not supported"
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		if strings.Contains(err.Error(), "unexpected EOF") || strings.Contains(err.Error(), "invalid character") {
			return req, http.StatusBadRequest, -32700, "Parse error"
		}
		return req, http.StatusBadRequest, -32600, "Invalid Request"
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return req, http.StatusBadRequest, -32600, "Invalid Request"
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return req, http.StatusBadRequest, -32600, "Invalid Request"
	}
	if len(req.ID) > 0 {
		t := bytes.TrimSpace(req.ID)
		if len(t) == 0 || (t[0] != '"' && t[0] != '-' && (t[0] < '0' || t[0] > '9') && !bytes.Equal(t, []byte("null"))) {
			return req, http.StatusBadRequest, -32600, "Invalid Request"
		}
	}
	return req, 0, 0, ""
}

func (s *Server) writeAuthOrUpstream(w http.ResponseWriter, err error) {
	if errors.Is(err, cpclient.ErrUnauthenticated) {
		authError(w)
		return
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": map[string]any{"code": "UNAVAILABLE", "message": "Control Plane is unavailable"}})
}

type callParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type contentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type callResult struct {
	Content           []contentItem `json:"content"`
	StructuredContent any           `json:"structuredContent,omitempty"`
	IsError           bool          `json:"isError,omitempty"`
}

func toolOK(w http.ResponseWriter, id json.RawMessage, payload any, raw []byte) {
	if payload == nil {
		payload = map[string]any{}
	}
	text := string(raw)
	if text == "" {
		b, _ := json.Marshal(payload)
		text = string(b)
	}
	rpcOK(w, id, callResult{
		Content:           []contentItem{{Type: "text", Text: text}},
		StructuredContent: payload,
	})
}

func toolError(w http.ResponseWriter, id json.RawMessage, code, message string) {
	payload := map[string]any{"error": map[string]any{"code": code, "message": message}}
	b, _ := json.Marshal(payload)
	rpcOK(w, id, callResult{
		Content:           []contentItem{{Type: "text", Text: string(b)}},
		StructuredContent: payload,
		IsError:           true,
	})
}

func normalizeCode(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return "error"
	}
	return strings.ToLower(code)
}

func (s *Server) handleToolsCall(w http.ResponseWriter, r *http.Request, req rpcRequest, bearer string) {
	var params callParams
	if len(req.Params) == 0 || json.Unmarshal(req.Params, &params) != nil || strings.TrimSpace(params.Name) == "" {
		writeRPCError(w, http.StatusOK, req.ID, -32602, "Invalid params")
		return
	}
	args, callErr := tools.Parse(params.Name, params.Arguments)
	if callErr != nil {
		toolError(w, req.ID, callErr.Code, callErr.Message)
		return
	}
	ctx := r.Context()
	var (
		body []byte
		err  error
	)
	switch params.Name {
	case tools.NameGetMe:
		body, err = s.cp.Do(ctx, http.MethodGet, "/agent/v1/me", bearer, nil)
	case tools.NameListProfiles:
		body, err = s.cp.Do(ctx, http.MethodGet, "/agent/v1/profiles", bearer, nil)
	case tools.NameAvailability:
		body, err = s.cp.Do(ctx, http.MethodGet, "/agent/v1/availability", bearer, nil)
	case tools.NameGetOperation:
		body, err = s.cp.Do(ctx, http.MethodGet, cpclient.ActionPath("/agent/v1/operations/", args.OperationID), bearer, nil)
	case tools.NameGetAction:
		body, err = s.cp.Do(ctx, http.MethodGet, cpclient.ActionPath("/agent/v1/actions/", args.ActionID), bearer, nil)
	case tools.NamePrepareCreate:
		in := map[string]any{"protocol": args.Protocol, "route": args.Route, "label": args.Label}
		if args.NodeID != "" {
			in["node_id"] = args.NodeID
		}
		if args.RequestID != "" {
			in["request_id"] = args.RequestID
		}
		body, err = s.cp.Do(ctx, http.MethodPost, "/agent/v1/actions/create-profile", bearer, in)
	default:
		toolError(w, req.ID, "unknown_tool", fmt.Sprintf("Unknown tool: %s", params.Name))
		return
	}
	if err != nil {
		if errors.Is(err, cpclient.ErrUnauthenticated) {
			authError(w)
			return
		}
		var apiErr *cpclient.APIError
		if errors.As(err, &apiErr) {
			toolError(w, req.ID, normalizeCode(apiErr.Code), apiErr.Message)
			return
		}
		toolError(w, req.ID, "unavailable", "Control Plane is unavailable")
		return
	}
	var payload any
	if err := json.Unmarshal(body, &payload); err != nil {
		toolError(w, req.ID, "unavailable", "Control Plane returned an invalid response")
		return
	}
	toolOK(w, req.ID, payload, bytes.TrimSpace(body))
}
