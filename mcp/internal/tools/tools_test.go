package tools

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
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
