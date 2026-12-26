// Package tools defines the versioned MCP tool manifest and strict argument
// validation for the Avari MCP gateway.
package tools

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	NameGetMe         = "get_me"
	NameListProfiles  = "list_profiles"
	NameAvailability  = "get_availability"
	NameGetOperation  = "get_operation"
	NamePrepareCreate = "prepare_create_profile"
	NameGetAction     = "get_action"
)

// Tool is a tools/list entry and a tools-v1.json manifest entry.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations map[string]bool `json:"annotations,omitempty"`
}

// Manifest is the versioned contract tested against api/tools-v1.json.
type Manifest struct {
	Manifest string `json:"manifest"`
	Tools    []Tool `json:"tools"`
}

// Definitions returns the tools in stable manifest order.
func Definitions() []Tool {
	noArgs := objectSchema(map[string]any{}, nil)
	idArg := func(field, desc string) map[string]any {
		return objectSchema(map[string]any{
			field: map[string]any{"type": "string", "minLength": 1, "maxLength": 128, "description": desc},
		}, []string{field})
	}
	return []Tool{
		{
			Name:        NameGetMe,
			Description: "Return the authenticated account: login, role, status, quotas and token metadata.",
			InputSchema: noArgs,
			Annotations: map[string]bool{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true},
		},
		{
			Name:        NameListProfiles,
			Description: "List the authenticated user's VPN profiles (metadata and status only; never secrets).",
			InputSchema: noArgs,
			Annotations: map[string]bool{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true},
		},
		{
			Name:        NameAvailability,
			Description: "Return current protocol, route and node availability for the authenticated user.",
			InputSchema: noArgs,
			Annotations: map[string]bool{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true},
		},
		{
			Name:        NameGetOperation,
			Description: "Return status of one operation owned by the authenticated user.",
			InputSchema: idArg("operation_id", "Operation identifier returned after an action is applied."),
			Annotations: map[string]bool{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true},
		},
		{
			Name:        NamePrepareCreate,
			Description: "Prepare creation of a VPN profile. Creates a pending action that the user must approve in the Avari web cabinet; no profile is created until approval. Use get_action to check the result.",
			InputSchema: objectSchema(map[string]any{
				"protocol": map[string]any{
					"type": "string", "enum": []string{"mieru", "hy2", "awg"},
					"description": "VPN protocol: mieru, hy2 (Hysteria 2) or awg (AmneziaWG).",
				},
				"route": map[string]any{
					"type": "string", "enum": []string{"direct", "cascade"},
					"description": "direct — connect to one node; cascade — common cascade route.",
				},
				"label": map[string]any{
					"type": "string", "minLength": 1, "maxLength": 64,
					"description": "Human-readable key title shown in the cabinet, for example «Ноутбук».",
				},
				"node_id": map[string]any{
					"type": "string", "minLength": 1, "maxLength": 64,
					"description": "Optional explicit node id from get_availability. Omit for automatic selection.",
				},
				"request_id": map[string]any{
					"type": "string", "minLength": 1, "maxLength": 128,
					"description": "Optional idempotency key: repeating the request with the same parameters returns the same action.",
				},
			}, []string{"protocol", "route", "label"}),
			Annotations: map[string]bool{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": true},
		},
		{
			Name:        NameGetAction,
			Description: "Return status of a pending action prepared by this agent: status (pending, accepted, failed, rejected, expired), profile_id, operation_id or safe error.",
			InputSchema: idArg("action_id", "Action identifier returned by prepare_create_profile."),
			Annotations: map[string]bool{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true},
		},
	}
}

func objectSchema(props map[string]any, required []string) map[string]any {
	m := map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

// Manifest returns the manifest current for this binary.
func BuildManifest() Manifest {
	return Manifest{Manifest: "avari-mcp-tools-v1", Tools: Definitions()}
}

// Args is the validated union of arguments for all MVP tools.
type Args struct {
	OperationID string
	ActionID    string
	Protocol    string
	Route       string
	Label       string
	NodeID      string
	RequestID   string
}

// CallError is a safe, tool-level error returned to the agent.
type CallError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *CallError) Error() string { return e.Code + ": " + e.Message }

func bad(code, msg string) *CallError { return &CallError{Code: code, Message: msg} }

func decodeStrict(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		trimmed = []byte("{}")
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("arguments must be an object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("arguments must be one JSON object")
	}
	return nil
}

func validID(v string) bool {
	if len(v) < 1 || len(v) > 128 {
		return false
	}
	for _, c := range v {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == ':' {
			continue
		}
		return false
	}
	return true
}

func validNodeID(v string) bool {
	if len(v) < 1 || len(v) > 64 {
		return false
	}
	for _, c := range v {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

// Parse strictly validates tool arguments. Unknown tools and extra fields are
// rejected before any Control Plane request is made.
func Parse(name string, raw json.RawMessage) (Args, *CallError) {
	switch name {
	case NameGetMe, NameListProfiles, NameAvailability:
		var in struct{}
		if err := decodeStrict(raw, &in); err != nil {
			return Args{}, bad("invalid_request", "arguments must be an empty object")
		}
		return Args{}, nil
	case NameGetOperation:
		var in struct {
			OperationID string `json:"operation_id"`
		}
		if err := decodeStrict(raw, &in); err != nil {
			return Args{}, bad("invalid_request", "invalid arguments")
		}
		if !validID(in.OperationID) {
			return Args{}, bad("invalid_request", "operation_id is required")
		}
		return Args{OperationID: in.OperationID}, nil
	case NameGetAction:
		var in struct {
			ActionID string `json:"action_id"`
		}
		if err := decodeStrict(raw, &in); err != nil {
			return Args{}, bad("invalid_request", "invalid arguments")
		}
		if !validID(in.ActionID) {
			return Args{}, bad("invalid_request", "action_id is required")
		}
		return Args{ActionID: in.ActionID}, nil
	case NamePrepareCreate:
		var in struct {
			Protocol  string `json:"protocol"`
			Route     string `json:"route"`
			Label     string `json:"label"`
			NodeID    string `json:"node_id"`
			RequestID string `json:"request_id"`
		}
		if err := decodeStrict(raw, &in); err != nil {
			return Args{}, bad("invalid_request", "invalid arguments")
		}
		in.Label = strings.TrimSpace(in.Label)
		if in.Protocol != "mieru" && in.Protocol != "hy2" && in.Protocol != "awg" {
			return Args{}, bad("invalid_request", "protocol must be mieru, hy2 or awg")
		}
		if in.Route != "direct" && in.Route != "cascade" {
			return Args{}, bad("invalid_request", "route must be direct or cascade")
		}
		if in.Label == "" || len([]rune(in.Label)) > 64 {
			return Args{}, bad("invalid_request", "label must be 1..64 characters")
		}
		for _, r := range in.Label {
			if r < 0x20 || r == 0x7f {
				return Args{}, bad("invalid_request", "label contains control characters")
			}
		}
		if in.NodeID != "" && !validNodeID(in.NodeID) {
			return Args{}, bad("invalid_request", "node_id is invalid")
		}
		if in.RequestID != "" && !validID(in.RequestID) {
			return Args{}, bad("invalid_request", "request_id is invalid")
		}
		return Args{
			Protocol: in.Protocol, Route: in.Route, Label: in.Label,
			NodeID: in.NodeID, RequestID: in.RequestID,
		}, nil
	default:
		return Args{}, bad("unknown_tool", fmt.Sprintf("unknown tool: %s", name))
	}
}
