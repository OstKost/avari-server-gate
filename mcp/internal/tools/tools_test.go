package tools

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"avari-mcp/internal/protocolcatalog"
)

func TestManifestMatchesFile(t *testing.T) {
	path := filepath.Join("..", "..", "api", "tools-v2.json")
	want := BuildManifest()
	got := Manifest{}
	if os.Getenv("UPDATE_MANIFEST") == "1" {
		raw, err := json.MarshalIndent(want, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, '\n')
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read manifest: %v (run UPDATE_MANIFEST=1 go test ./internal/tools)", err)
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	wantJSON, _ := json.Marshal(want)
	gotJSON, _ := json.Marshal(got)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatalf("api/tools-v2.json is out of sync with tools.Definitions(); run UPDATE_MANIFEST=1 go test ./internal/tools")
	}
}

func anyToolStrings(t *testing.T, value any) []string {
	t.Helper()
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("expected JSON array, got %T", value)
	}
	out := make([]string, len(items))
	for i, item := range items {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("expected JSON string item, got %T", item)
		}
		out[i] = text
	}
	return out
}

func TestLegacyV1ManifestSemanticsPreserved(t *testing.T) {
	path := filepath.Join("..", "..", "api", "tools-v1.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read legacy manifest: %v", err)
	}
	var got Manifest
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("parse legacy manifest: %v", err)
	}
	if got.Manifest != "avari-mcp-tools-v1" {
		t.Fatalf("legacy manifest name = %q", got.Manifest)
	}
	var names []string
	for _, tool := range got.Tools {
		names = append(names, tool.Name)
	}
	wantNames := []string{
		NameGetMe, NameListProfiles, NameAvailability, NameGetOperation, NamePrepareCreate, NameGetAction,
	}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("legacy v1 tool list changed: %v", names)
	}
	var create *Tool
	for i := range got.Tools {
		if got.Tools[i].Name == NamePrepareCreate {
			create = &got.Tools[i]
			break
		}
	}
	if create == nil {
		t.Fatal("legacy manifest missing prepare_create_profile")
	}
	properties := create.InputSchema["properties"].(map[string]any)
	protocol := properties["protocol"].(map[string]any)
	route := properties["route"].(map[string]any)
	if !reflect.DeepEqual(anyToolStrings(t, protocol["enum"]), protocolcatalog.CredentialProtocolIDs()) {
		t.Fatalf("legacy protocol enum = %v", protocol["enum"])
	}
	if protocol["description"] != "VPN protocol: "+protocolcatalog.CredentialProtocolDescription()+"." {
		t.Fatalf("legacy protocol description = %v", protocol["description"])
	}
	if !reflect.DeepEqual(anyToolStrings(t, route["enum"]), protocolcatalog.RouteIDs()) {
		t.Fatalf("legacy route enum = %v", route["enum"])
	}
}

func TestParseStrict(t *testing.T) {
	if _, e := Parse(NameGetMe, json.RawMessage(`{"x":1}`)); e == nil || e.Code != "invalid_request" {
		t.Fatalf("expected invalid_request, got %+v", e)
	}
	if _, e := Parse("nope", nil); e == nil || e.Code != "unknown_tool" {
		t.Fatalf("expected unknown_tool, got %+v", e)
	}
	args, e := Parse(NamePrepareCreate, json.RawMessage(`{"protocol":"awg","route":"direct","label":"  Дом  ","node_id":"bree","request_id":"req-1"}`))
	if e != nil {
		t.Fatalf("unexpected: %+v", e)
	}
	if args.Label != "Дом" || args.Protocol != "awg" || args.Route != "direct" || args.NodeID != "bree" || args.RequestID != "req-1" {
		t.Fatalf("unexpected args: %+v", args)
	}
	bad := []string{
		`{"protocol":"vless","route":"direct","label":"X"}`,
		`{"protocol":"awg","route":"double","label":"X"}`,
		`{"protocol":"awg","route":"direct","label":""}`,
		`{"protocol":"awg","route":"direct","label":"X","extra":true}`,
		`{"protocol":"awg","route":"direct","label":"X","node_id":"../x"}`,
	}
	for _, raw := range bad {
		if _, e := Parse(NamePrepareCreate, json.RawMessage(raw)); e == nil || e.Code != "invalid_request" {
			t.Fatalf("expected invalid_request for %s, got %+v", raw, e)
		}
	}
}

func TestParseEnforcesPerProtocolRouteSupport(t *testing.T) {
	previous := routeSupported
	routeSupported = func(protocol, route string) bool { return protocol == "awg" && route == "direct" }
	t.Cleanup(func() { routeSupported = previous })
	if _, e := Parse(NamePrepareCreate, json.RawMessage(`{"protocol":"awg","route":"cascade","label":"X"}`)); e == nil || e.Code != "invalid_request" {
		t.Fatalf("unsupported protocol/route accepted: %+v", e)
	}
	if _, e := Parse(NamePrepareCreate, json.RawMessage(`{"protocol":"awg","route":"direct","label":"X"}`)); e != nil {
		t.Fatalf("supported protocol/route rejected: %+v", e)
	}
}
