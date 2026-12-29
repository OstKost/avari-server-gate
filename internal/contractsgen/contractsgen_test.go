package contractsgen

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const validCatalogYAML = `version: 1
routes:
  - id: direct
    label: Direct
  - id: cascade
    label: Cascade
protocols:
  - id: mieru
    display_name: Mieru
    short_name: Mieru
    profile_code: mi
    credential_api: true
    routes: [direct, cascade]
    capabilities: [credential_api, mieru_cascade, cascade]
    default_max_credentials: 500
    formats: [mieru_json]
    probe_ports: [28443]
  - id: hy2
    display_name: Hysteria 2
    short_name: Hy2
    profile_code: hy2
    credential_api: true
    routes: [direct, cascade]
    capabilities: [credential_api, hysteria_http_auth, cascade]
    default_max_credentials: 500
    formats: [hysteria2_uri, hysteria2_yaml]
    probe_ports: [8443]
    probe_aliases: [hysteria2]
  - id: awg
    display_name: AmneziaWG
    short_name: AWG
    profile_code: awg
    credential_api: true
    routes: [direct, cascade]
    capabilities: [credential_api, awg_pools, cascade]
    default_max_credentials: 100
    formats: [awg_conf]
    probe_ports: [51820]
  - id: vless
    display_name: VLESS + REALITY
    short_name: VLESS
    profile_code: vless
    credential_api: false
    routes: [direct]
    capabilities: [vless_clients]
    default_max_credentials: 0
    formats: []
    probe_ports: [443]
`

const syntheticCatalogYAML = validCatalogYAML + `  - id: testproto
    display_name: Test Protocol
    short_name: Test
    profile_code: tp
    credential_api: true
    routes: [direct]
    capabilities: [credential_api, test_capability]
    default_max_credentials: 25
    formats: [testproto_uri]
    probe_ports: [9443, 9444]
`

func TestParseAndLoad(t *testing.T) {
	c, err := Parse([]byte(validCatalogYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := strings.Join(c.CredentialProtocolIDs(), ","); got != "mieru,hy2,awg" {
		t.Fatalf("credential ids = %q", got)
	}
	if got := strings.Join(c.CascadeProtocolIDs(), ","); got != "mieru,hy2,awg" {
		t.Fatalf("cascade ids = %q", got)
	}
	if got := strings.Join(c.RouteIDs(), ","); got != "direct,cascade" {
		t.Fatalf("route ids = %q", got)
	}
	if got := strings.Join(c.CredentialFormats(), ","); got != "mieru_json,hysteria2_uri,hysteria2_yaml,awg_conf" {
		t.Fatalf("formats = %q", got)
	}
	if _, ok := c.Protocol("hy2"); !ok {
		t.Fatal("hy2 missing")
	}
	if _, ok := c.Protocol("missing"); ok {
		t.Fatal("missing protocol found")
	}
	path := filepath.Join(t.TempDir(), "protocols.yaml")
	if err := os.WriteFile(path, []byte(validCatalogYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if loaded, err := Load(path); err != nil || loaded.Version != 1 {
		t.Fatalf("Load = %+v err=%v", loaded, err)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("Load missing file should fail")
	}
}

func TestValidateNegativeCases(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"unknown field", strings.Replace(validCatalogYAML, "version: 1", "version: 1\nextra: true", 1), "field extra not found"},
		{"multiple documents", validCatalogYAML + "---\nversion: 1\n", "one YAML document"},
		{"malformed second document", validCatalogYAML + "---\n[unterminated", "trailing"},
		{"missing formats", strings.Replace(validCatalogYAML, "formats: [mieru_json]", "formats: []", 1), "must define at least one format"},
		{"bad version", strings.Replace(validCatalogYAML, "version: 1", "version: 2", 1), "version must be 1"},
		{"no routes", "version: 1\nroutes: []\nprotocols: []\n", "at least one route"},
		{"no protocols", "version: 1\nroutes:\n  - id: direct\n    label: Direct\nprotocols: []\n", "at least one protocol"},
		{"bad route id", strings.Replace(validCatalogYAML, "id: direct", "id: DIRECT", 1), "invalid id"},
		{"empty route label", strings.Replace(validCatalogYAML, "label: Direct", "label: ''", 1), "label is required"},
		{"duplicate route", strings.Replace(validCatalogYAML, "  - id: cascade\n    label: Cascade", "  - id: direct\n    label: Cascade", 1), "duplicate id"},
		{"bad protocol id", strings.Replace(validCatalogYAML, "id: mieru", "id: Mi", 1), "invalid id"},
		{"duplicate protocol", strings.Replace(validCatalogYAML, "id: hy2", "id: mieru", 1), "duplicate id"},
		{"bad code", strings.Replace(validCatalogYAML, "profile_code: mi", "profile_code: M!", 1), "invalid profile_code"},
		{"duplicate code", strings.Replace(validCatalogYAML, "profile_code: hy2", "profile_code: mi", 1), "duplicate profile_code"},
		{"no routes protocol", strings.Replace(validCatalogYAML, "routes: [direct, cascade]", "routes: []", 1), "routes must not be empty"},
		{"unknown route", strings.Replace(validCatalogYAML, "routes: [direct, cascade]", "routes: [direct, double]", 1), "unknown route"},
		{"duplicate route protocol", strings.Replace(validCatalogYAML, "routes: [direct, cascade]", "routes: [direct, direct]", 1), "duplicate route"},
		{"no capabilities", strings.Replace(validCatalogYAML, "capabilities: [credential_api, mieru_cascade, cascade]", "capabilities: []", 1), "capabilities must not be empty"},
		{"bad capability", strings.Replace(validCatalogYAML, "capabilities: [credential_api, mieru_cascade, cascade]", "capabilities: [Bad]", 1), "invalid capability"},
		{"duplicate capability", strings.Replace(validCatalogYAML, "capabilities: [credential_api, mieru_cascade, cascade]", "capabilities: [cascade, cascade]", 1), "duplicate capability"},
		{"zero quota", strings.Replace(validCatalogYAML, "default_max_credentials: 500", "default_max_credentials: 0", 1), "default_max_credentials must be positive"},
		{"quota on non credential", strings.Replace(validCatalogYAML, "default_max_credentials: 0", "default_max_credentials: 5", 1), "default_max_credentials must be 0"},
		{"bad format", strings.Replace(validCatalogYAML, "formats: [mieru_json]", "formats: [Bad]", 1), "invalid format"},
		{"duplicate format", strings.Replace(validCatalogYAML, "formats: [hysteria2_uri, hysteria2_yaml]", "formats: [mieru_json]", 1), "duplicate format"},
		{"bad probe port", strings.Replace(validCatalogYAML, "probe_ports: [28443]", "probe_ports: [70000]", 1), "invalid probe port"},
		{"bad alias", strings.Replace(validCatalogYAML, "probe_aliases: [hysteria2]", "probe_aliases: [mieru]", 1), "invalid or duplicate probe alias"},
		{"duplicate alias", strings.Replace(validCatalogYAML, "probe_aliases: [hysteria2]", "probe_aliases: [hysteria2, hysteria2]", 1), "invalid or duplicate probe alias"},
		{"alias matches later protocol", strings.Replace(validCatalogYAML, "    probe_ports: [28443]\n", "    probe_ports: [28443]\n    probe_aliases: [awg]\n", 1), "invalid or duplicate probe alias"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.raw))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestMinimalProtocolCatalogDefaults(t *testing.T) {
	raw := `version: 1
routes:
  - id: direct
    label: Direct
protocols:
  - id: test
    routes: [direct]
    capabilities: [credential_api]
    default_max_credentials: 25
    formats: [test_uri]
`
	c, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("minimal catalog: %v", err)
	}
	if got := strings.Join(c.CredentialProtocolIDs(), ","); got != "test" {
		t.Fatalf("credential ids = %q", got)
	}
	p, _ := c.Protocol("test")
	if p.DisplayName != "test" || p.ShortName != "test" || p.ProfileCode != "test" {
		t.Fatalf("defaults not applied: %+v", p)
	}
	if _, err := RenderGoProtocols(c, "protocolcatalog"); err != nil {
		t.Fatalf("render minimal catalog: %v", err)
	}
}

func syntheticCatalog(t *testing.T) *Catalog {
	t.Helper()
	c, err := Parse([]byte(syntheticCatalogYAML))
	if err != nil {
		t.Fatalf("parse synthetic catalog: %v", err)
	}
	return c
}

func yamlMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := yaml.Unmarshal(raw, &out); err != nil {
		t.Fatalf("parse YAML: %v", err)
	}
	return out
}

func lookupYAML(t *testing.T, root any, path ...string) any {
	t.Helper()
	cur := root
	for _, part := range path {
		switch node := cur.(type) {
		case map[string]any:
			var ok bool
			cur, ok = node[part]
			if !ok {
				t.Fatalf("YAML path %v missing at %q", path, part)
			}
		case []any:
			t.Fatalf("YAML path %v hit sequence at %q", path, part)
		default:
			t.Fatalf("YAML path %v cannot descend into %T at %q", path, cur, part)
		}
	}
	return cur
}

func stringSlice(t *testing.T, value any) []string {
	t.Helper()
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("expected sequence, got %T", value)
	}
	out := make([]string, len(items))
	for i, item := range items {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("expected string item, got %T", item)
		}
		out[i] = text
	}
	return out
}

func TestPatchOpenAPIInlineEnumsAndCascadeSubset(t *testing.T) {
	c := syntheticCatalog(t)
	input := `paths:
  /cascades/{protocol}:
    parameters:
      - name: protocol
        in: path
        schema:
          type: string
          enum: [old]
components:
  schemas:
    Protocol:
      type: string
      enum: [old]
    Route:
      type: string
      enum: [old]
    ProfileFormat:
      type: string
      enum: [old]
    Cascade:
      type: object
      properties:
        protocol:
          type: string
          enum: [old]
    SecretResponse:
      type: object
      properties:
        format:
          type: string
          enum: [old]
    BootstrapProvisioning:
      type: object
      properties:
        protocol:
          type: string
          enum: [awg]
        route:
          type: string
          enum: [direct]
`
	patched, err := PatchOpenAPI(c, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	doc := yamlMap(t, patched)
	credential := []string{"mieru", "hy2", "awg", "testproto"}
	cascade := []string{"mieru", "hy2", "awg"}
	formats := []string{"mieru_json", "hysteria2_uri", "hysteria2_yaml", "awg_conf", "testproto_uri"}
	checks := []struct {
		path []string
		want []string
	}{
		{[]string{"components", "schemas", "Protocol", "enum"}, credential},
		{[]string{"components", "schemas", "Cascade", "properties", "protocol", "enum"}, cascade},
		{[]string{"components", "schemas", "SecretResponse", "properties", "format", "enum"}, formats},
		{[]string{"components", "schemas", "ProfileFormat", "enum"}, formats},
		{[]string{"components", "schemas", "BootstrapProvisioning", "properties", "protocol", "enum"}, []string{"awg"}},
		{[]string{"components", "schemas", "BootstrapProvisioning", "properties", "route", "enum"}, []string{"direct"}},
	}
	for _, check := range checks {
		if got := stringSlice(t, lookupYAML(t, doc, check.path...)); !reflect.DeepEqual(got, check.want) {
			t.Fatalf("%v = %v, want %v", check.path, got, check.want)
		}
	}
	params := lookupYAML(t, doc, "paths", "/cascades/{protocol}", "parameters")
	paramList := params.([]any)
	pathEnum := stringSlice(t, lookupYAML(t, paramList[0], "schema", "enum"))
	if !reflect.DeepEqual(pathEnum, cascade) {
		t.Fatalf("cascade path enum = %v, want %v", pathEnum, cascade)
	}
}

func TestPatchOpenAPIRealSpecsSyntheticCatalog(t *testing.T) {
	c := syntheticCatalog(t)
	root := filepath.Join("..", "..")
	rootSpecRaw, err := os.ReadFile(filepath.Join(root, "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	rootPatched, err := PatchOpenAPIForFile(c, "api/openapi.yaml", rootSpecRaw)
	if err != nil {
		t.Fatal(err)
	}
	rootDoc := yamlMap(t, rootPatched)
	cascade := []string{"mieru", "hy2", "awg"}
	credential := []string{"mieru", "hy2", "awg", "testproto"}
	formats := []string{"mieru_json", "hysteria2_uri", "hysteria2_yaml", "awg_conf", "testproto_uri"}
	if got := stringSlice(t, lookupYAML(t, rootDoc, "components", "schemas", "Cascade", "properties", "protocol", "enum")); !reflect.DeepEqual(got, cascade) {
		t.Fatalf("root Cascade.protocol enum = %v", got)
	}
	if got := stringSlice(t, lookupYAML(t, rootDoc, "components", "schemas", "Protocol", "enum")); !reflect.DeepEqual(got, credential) {
		t.Fatalf("root Protocol enum = %v", got)
	}
	if got := stringSlice(t, lookupYAML(t, rootDoc, "components", "schemas", "ProfileFormat", "enum")); !reflect.DeepEqual(got, formats) {
		t.Fatalf("root ProfileFormat enum = %v", got)
	}
	params := lookupYAML(t, rootDoc, "paths", "/cascades/{protocol}", "parameters").([]any)
	if got := stringSlice(t, lookupYAML(t, params[0], "schema", "enum")); !reflect.DeepEqual(got, cascade) {
		t.Fatalf("root cascade path enum = %v", got)
	}

	cpRaw, err := os.ReadFile(filepath.Join(root, "api", "control-plane.openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cpPatched, err := PatchOpenAPIForFile(c, "api/control-plane.openapi.yaml", cpRaw)
	if err != nil {
		t.Fatal(err)
	}
	cpDoc := yamlMap(t, cpPatched)
	if got := stringSlice(t, lookupYAML(t, cpDoc, "components", "schemas", "SecretResponse", "properties", "format", "enum")); !reflect.DeepEqual(got, formats) {
		t.Fatalf("CP SecretResponse.format enum = %v", got)
	}
	quota := lookupYAML(t, cpDoc, "components", "schemas", "QuotaSummary", "properties", "profiles_by_protocol")
	quotaMap := quota.(map[string]any)
	if got := stringSlice(t, quotaMap["required"]); !reflect.DeepEqual(got, credential) {
		t.Fatalf("CP quota required = %v", got)
	}
	quotaProps := quotaMap["properties"].(map[string]any)
	for _, protocol := range credential {
		if _, ok := quotaProps[protocol]; !ok {
			t.Fatalf("CP quota properties missing %q", protocol)
		}
	}
	if got := stringSlice(t, lookupYAML(t, cpDoc, "components", "schemas", "BootstrapProvisioning", "properties", "protocol", "enum")); !reflect.DeepEqual(got, []string{"awg"}) {
		t.Fatalf("CP bootstrap protocol enum changed: %v", got)
	}
	if got := stringSlice(t, lookupYAML(t, cpDoc, "components", "schemas", "BootstrapProvisioning", "properties", "route", "enum")); !reflect.DeepEqual(got, []string{"direct"}) {
		t.Fatalf("CP bootstrap route enum changed: %v", got)
	}
}

func TestPatchMCPManifestSyntheticCatalog(t *testing.T) {
	c := syntheticCatalog(t)
	root := filepath.Join("..", "..")
	for _, tc := range []struct {
		file         string
		manifestName string
		toolCount    int
	}{
		{"mcp/api/tools-v1.json", "avari-mcp-tools-v1", 6},
		{"mcp/api/tools-v2.json", "avari-mcp-tools-v2", 13},
	} {
		t.Run(tc.manifestName, func(t *testing.T) {
			path := filepath.Join(root, filepath.FromSlash(tc.file))
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			patchedRaw, err := PatchMCPManifest(c, raw)
			if err != nil {
				t.Fatalf("patch manifest: %v", err)
			}
			var before, after MCPManifest
			if err := json.Unmarshal(raw, &before); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(patchedRaw, &after); err != nil {
				t.Fatal(err)
			}
			if after.Manifest != tc.manifestName || len(after.Tools) != tc.toolCount {
				t.Fatalf("manifest/tool set changed: name=%q tools=%d", after.Manifest, len(after.Tools))
			}
			if len(before.Tools) != len(after.Tools) {
				t.Fatalf("tool count changed: %d -> %d", len(before.Tools), len(after.Tools))
			}
			for i := range before.Tools {
				if before.Tools[i].Name != after.Tools[i].Name || before.Tools[i].Description != after.Tools[i].Description {
					t.Fatalf("tool %d identity/description changed", i)
				}
			}
			found := false
			for _, tool := range after.Tools {
				if tool.Name != "prepare_create_profile" {
					continue
				}
				found = true
				props := tool.InputSchema["properties"].(map[string]any)
				protocol := props["protocol"].(map[string]any)
				route := props["route"].(map[string]any)
				if got := stringSlice(t, protocol["enum"]); !reflect.DeepEqual(got, []string{"mieru", "hy2", "awg", "testproto"}) {
					t.Fatalf("protocol enum = %v", got)
				}
				if got := protocol["description"]; got != "VPN protocol: mieru, hy2 (Hysteria 2), awg (AmneziaWG) or testproto (Test Protocol)." {
					t.Fatalf("protocol description = %q", got)
				}
				if got := stringSlice(t, route["enum"]); !reflect.DeepEqual(got, []string{"direct", "cascade"}) {
					t.Fatalf("route enum = %v", got)
				}
			}
			if !found {
				t.Fatal("prepare_create_profile missing after patch")
			}
		})
	}
	if _, err := PatchMCPManifest(c, []byte("{bad")); err == nil {
		t.Fatal("invalid manifest JSON accepted")
	}
	if _, err := PatchMCPManifest(c, []byte(`{"manifest":"x","tools":[{"name":"get_me","description":"x","inputSchema":{"type":"object"}}]}`)); err == nil {
		t.Fatal("manifest without protocol schema accepted")
	}
}

func TestCurrentManifestsRoundTripExactly(t *testing.T) {
	root := filepath.Join("..", "..")
	c, err := Load(filepath.Join(root, "api", "protocols.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"mcp/api/tools-v1.json", "mcp/api/tools-v2.json"} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		patched, err := PatchMCPManifest(c, raw)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if string(patched) != string(raw) {
			t.Fatalf("%s formatting/content drifted from patcher:\n%s", rel, patched)
		}
	}
}

func TestRenderGoProtocolsIncludesAllProbePorts(t *testing.T) {
	c := syntheticCatalog(t)
	goSrc, err := RenderGoProtocols(c, "protocolcatalog")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"9443", "9444"} {
		if !strings.Contains(string(goSrc), want) {
			t.Fatalf("generated Go omitted probe port %s", want)
		}
	}
}

func TestPatchOpenAPIForFileRequiresEveryInlineSurface(t *testing.T) {
	c, err := Parse([]byte(validCatalogYAML))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("..", "..")
	raw, err := os.ReadFile(filepath.Join(root, "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	needle := `    UsageEntry:
      type: object
      required: [credential_id, protocol, route, rx_bytes, tx_bytes, updated_at]
      properties:
        credential_id:
          type: string
          format: uuid
        protocol:
          type: string
          enum: [mieru, hy2, awg, qeli, trusttunnel]`
	replacement := strings.Replace(needle, "        protocol:\n          type: string\n          enum: [mieru, hy2, awg, qeli, trusttunnel]", "        protocol:\n          type: string", 1)
	if needle == replacement || !strings.Contains(text, needle) {
		t.Fatal("UsageEntry protocol enum fixture not found")
	}
	text = strings.Replace(text, needle, replacement, 1)
	if _, err := PatchOpenAPIForFile(c, "api/openapi.yaml", []byte(text)); err == nil || !strings.Contains(err.Error(), "schemas.UsageEntry.properties.protocol.enum") {
		t.Fatalf("removed UsageEntry protocol enum not detected: %v", err)
	}
}

func TestGeneratorHelperBranchesAndErrors(t *testing.T) {
	if sentenceList(nil) != "" || sentenceList([]string{"a"}) != "a" || sentenceList([]string{"a", "b"}) != "a or b" {
		t.Fatal("sentenceList branches mismatch")
	}
	if got := exportedName("foo__bar"); got != "FooBar" {
		t.Fatalf("exportedName empty part = %q", got)
	}
	if leadingIndent(nil, 0) != "" || leadingIndent([]byte("x\n"), 99) != "" {
		t.Fatal("leadingIndent bounds mismatch")
	}
	if _, err := applyLineReplacements([]byte("a\n"), []lineReplacement{
		{start: 1, end: 1, lines: []string{"b"}},
		{start: 1, end: 1, lines: []string{"c"}},
	}); err == nil {
		t.Fatal("overlapping line replacements accepted")
	}
	c := syntheticCatalog(t)
	if _, err := PatchOpenAPI(c, []byte("scalar\n")); err == nil {
		t.Fatal("non-mapping OpenAPI root accepted")
	}
	if _, err := PatchOpenAPI(c, []byte("components:\n  schemas:\n    Tags:\n      enum: [a, b]\n")); err == nil {
		t.Fatal("OpenAPI without catalog-backed fields accepted")
	}
	if _, err := PatchOpenAPIForFile(c, "api/openapi.yaml", []byte("components:\n  schemas:\n    Protocol:\n      enum: [old]\n")); err == nil || !strings.Contains(err.Error(), "schemas.Cascade.properties.protocol.enum") {
		t.Fatalf("missing required OpenAPI surface not reported: %v", err)
	}
	if _, err := PatchOpenAPIForFile(c, "custom.yaml", []byte("components:\n  schemas:\n    Protocol:\n      enum: [old]\n")); err != nil {
		t.Fatalf("custom OpenAPI file rejected: %v", err)
	}
	if _, err := PatchMCPManifest(c, []byte("{}")); err == nil {
		t.Fatal("empty MCP manifest accepted")
	}
	if got, surface, ok := enumReplacement([]string{"paths", "/other/{protocol}", "parameters", "0", "schema", "enum"}, "p", "c", "r", "f"); !ok || surface != "paths./other/{protocol}.parameters.protocol.enum" || got != "p" {
		t.Fatalf("path-protocol enum branch = %q/%q/%v", got, surface, ok)
	}
	if _, _, ok := enumReplacement([]string{"components", "schemas", "Other", "enum"}, "p", "c", "r", "f"); ok {
		t.Fatal("unrelated enum path matched")
	}
}

func TestRenderGoAndTS(t *testing.T) {
	c, err := Parse([]byte(validCatalogYAML))
	if err != nil {
		t.Fatal(err)
	}
	goSrc, err := RenderGoProtocols(c, "protocolcatalog")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"package protocolcatalog",
		"ProtocolMieru ProtocolID = \"mieru\"",
		"const ProfileCodePattern = \"mi|hy2|awg\"",
		"func CredentialProtocolIDs() []string",
		"func CredentialProtocolSet() map[string]bool",
		"func CascadeProtocolIDs() []string",
		"func ProbePortsFor(protocol string) []int",
		"func HasProbePort(protocol string, port int) bool",
		"func FormatContentType(format string) string",
		"func CredentialProtocolSentence() string",
		"return \"mieru, hy2 or awg\"",
		"func CredentialProtocolDescription() string",
		"func RouteSentence() string",
	} {
		if !strings.Contains(string(goSrc), want) {
			t.Fatalf("generated Go missing %q:\n%s", want, goSrc)
		}
	}
	if _, err := RenderGoProtocols(c, ""); err == nil {
		t.Fatal("empty package name must fail")
	}
	ts := string(RenderTSProtocols(c))
	for _, want := range []string{
		"export type Protocol = \"mieru\" | \"hy2\" | \"awg\";",
		"export const PROTOCOLS: Protocol[] = [\"mieru\", \"hy2\", \"awg\"];",
		"export const PROTOCOL_LABELS: Record<Protocol, string> = {mieru: \"Mieru\", hy2: \"Hysteria 2\", awg: \"AmneziaWG\"};",
		"export const PROTOCOL_CODES: Record<Protocol, string> = {mieru: \"mi\", hy2: \"hy2\", awg: \"awg\"};",
		"export function isProtocol(value: string): value is Protocol",
		"export function isRoute(value: string): value is Route",
	} {
		if !strings.Contains(ts, want) {
			t.Fatalf("generated TS missing %q:\n%s", want, ts)
		}
	}
}

func TestPatchOpenAPI(t *testing.T) {
	c, err := Parse([]byte(validCatalogYAML))
	if err != nil {
		t.Fatal(err)
	}
	input := `paths:
  /cascades/{protocol}:
    parameters:
      - name: protocol
        in: path
        schema:
          type: string
          enum: [old]
    get:
      operationId: getCascade
      parameters:
        - name: days
          schema:
            type: string
            enum: [1, 7, 30]
components:
  schemas:
    Protocol:
      type: string
      enum: [old]
    Route:
      type: string
      enum: [old]
    ProfileFormat:
      type: string
      enum: [old]
    UsageEntry:
      type: object
      properties:
        protocol:
          type: string
          enum: [old]
        route:
          type: string
          enum: [old]
    QuotaSummary:
      type: object
      properties:
        profiles_by_protocol:
          type: object
          required: [old]
          properties:
            mieru:
              type: integer
        source:
          type: string
`
	patched, err := PatchOpenAPI(c, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	out := string(patched)
	for _, want := range []string{
		"enum: [mieru, hy2, awg]",
		"enum: [direct, cascade]",
		"enum: [mieru_json, hysteria2_uri, hysteria2_yaml, awg_conf]",
		"enum: [1, 7, 30]",
		"required: [mieru, hy2, awg]",
		"            mieru:\n              type: integer\n            hy2:\n              type: integer\n            awg:\n              type: integer",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("patched OpenAPI missing %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "enum: [mieru, hy2, awg]") != 3 {
		t.Fatalf("unexpected protocol enum replacements:\n%s", out)
	}
	if _, err := PatchOpenAPI(c, []byte("not: [valid")); err == nil {
		t.Fatal("invalid YAML must fail")
	}
}

func TestRenderWebAndGoFormatMetadataForSyntheticCatalog(t *testing.T) {
	c := syntheticCatalog(t)
	ts := string(RenderTSProtocols(c))
	for _, want := range []string{
		`export type Format = "mieru_json" | "hysteria2_uri" | "hysteria2_yaml" | "awg_conf" | "testproto_uri";`,
		`export const CASCADE_ROUTE: Route = "cascade";`,
		`"testproto_uri": "Test Protocol URI"`,
		`"testproto_uri": "Test .uri"`,
		`"testproto_uri": "uri"`,
		`"testproto_uri": true`,
		`"awg_conf": "AmneziaWG .conf"`,
		`"awg_conf": "AWG .conf"`,
		`export const PROTOCOL_FORMATS: Record<Protocol, Format[]> = {mieru: ["mieru_json"], hy2: ["hysteria2_uri", "hysteria2_yaml"], awg: ["awg_conf"], testproto: ["testproto_uri"]};`,
		`export function supportsRoute(protocol: Protocol, route: Route): boolean`,
	} {
		if !strings.Contains(ts, want) {
			t.Fatalf("generated TS missing %q:\n%s", want, ts)
		}
	}
	goSrc, err := RenderGoProtocols(c, "protocolcatalog")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"testproto_uri": "uri"`,
		`func FormatExtension(format string) string`,
		`func CascadeRouteID() string`,
	} {
		if !strings.Contains(string(goSrc), want) {
			t.Fatalf("generated Go missing %q:\n%s", want, goSrc)
		}
	}
}

func TestCatalogResolvesCascadeRouteIDFromRoutesList(t *testing.T) {
	raw := strings.ReplaceAll(validCatalogYAML, "- id: cascade", "- id: casc")
	raw = strings.ReplaceAll(raw, "routes: [direct, cascade]", "routes: [direct, casc]")
	c, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parse renamed cascade route: %v", err)
	}
	if got := c.CascadeRouteID(); got != "casc" {
		t.Fatalf("CascadeRouteID = %q, want casc", got)
	}
	if got := strings.Join(c.CascadeProtocolIDs(), ","); got != "mieru,hy2,awg" {
		t.Fatalf("CascadeProtocolIDs = %q", got)
	}
	ts := string(RenderTSProtocols(c))
	if !strings.Contains(ts, `export const CASCADE_ROUTE: Route = "casc";`) {
		t.Fatalf("TS did not use catalog cascade route id:\n%s", ts)
	}
	goSrc, err := RenderGoProtocols(c, "protocolcatalog")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(goSrc), `const cascadeRouteID = "casc"`) {
		t.Fatalf("Go did not use catalog cascade route id:\n%s", goSrc)
	}
}

func TestPatchOpenAPIQuotaRequiresBothHalvesAndValidContents(t *testing.T) {
	c := syntheticCatalog(t)
	base := `components:
  schemas:
    Protocol:
      type: string
      enum: [old]
    QuotaSummary:
      type: object
      properties:
        profiles_by_protocol:
          type: object
          required: [old]
          properties:
            mieru:
              type: integer
`
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "missing required",
			raw:  strings.Replace(base, "          required: [old]\n", "", 1),
			want: "must define both required and properties",
		},
		{
			name: "missing properties",
			raw: strings.Replace(base,
				"          properties:\n            mieru:\n              type: integer\n", "", 1),
			want: "must define both required and properties",
		},
		{
			name: "required not sequence",
			raw:  strings.Replace(base, "          required: [old]", "          required: old)", 1),
			want: "required must be a sequence",
		},
		{
			name: "required non string",
			raw:  strings.Replace(base, "          required: [old]", "          required: [1]", 1),
			want: "required must be a sequence of strings",
		},
		{
			name: "properties not mapping",
			raw: strings.Replace(base,
				"          properties:\n            mieru:\n              type: integer\n", "          properties: []\n", 1),
			want: "properties must be a mapping",
		},
		{
			name: "property wrong type",
			raw:  strings.Replace(base, "              type: integer", "              type: string", 1),
			want: "must have type integer",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := PatchOpenAPI(c, []byte(tc.raw)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("PatchOpenAPI error = %v, want %q", err, tc.want)
			}
		})
	}
	patched, err := PatchOpenAPI(c, []byte(base))
	if err != nil {
		t.Fatalf("valid quota patch: %v", err)
	}
	for _, want := range []string{
		"required: [mieru, hy2, awg, testproto]",
		"            mieru:\n              type: integer\n            hy2:\n              type: integer\n            awg:\n              type: integer\n            testproto:\n              type: integer",
	} {
		if !strings.Contains(string(patched), want) {
			t.Fatalf("patched quota missing %q:\n%s", want, patched)
		}
	}
}

func TestPatchMCPManifestPreservesUnknownFields(t *testing.T) {
	c, err := Parse([]byte(validCatalogYAML))
	if err != nil {
		t.Fatal(err)
	}
	input := `{
  "manifest": "avari-mcp-tools-v2",
  "x_manifest_extra": {"keep": [1, 2, 3]},
  "tools": [
    {
      "name": "prepare_create_profile",
      "description": "keep description",
      "x_tool_extra": "tool-value",
      "inputSchema": {
        "type": "object",
        "$schema": "https://json-schema.org/draft/2020-12/schema",
        "properties": {
          "protocol": {
            "type": "string",
            "enum": ["stale"],
            "description": "stale",
            "x_protocol_extra": true
          },
          "route": {
            "type": "string",
            "enum": ["stale"],
            "default": "direct"
          },
          "x_other_property": {"type": "string"}
        },
        "required": ["protocol", "route"]
      },
      "annotations": {
        "readOnlyHint": false,
        "x_annotation_extra": {"nested": "ok"}
      }
    }
  ]
}
`
	patched, err := PatchMCPManifest(c, []byte(input))
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(patched, &doc); err != nil {
		t.Fatalf("patched JSON invalid: %v\n%s", err, patched)
	}
	if got := doc["x_manifest_extra"].(map[string]any)["keep"]; !reflect.DeepEqual(got, []any{float64(1), float64(2), float64(3)}) {
		t.Fatalf("manifest extra = %#v", got)
	}
	tool := doc["tools"].([]any)[0].(map[string]any)
	if tool["x_tool_extra"] != "tool-value" || tool["description"] != "keep description" {
		t.Fatalf("tool unknown/description changed: %#v", tool)
	}
	schema := tool["inputSchema"].(map[string]any)
	if schema["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
		t.Fatalf("inputSchema extra lost: %#v", schema)
	}
	props := schema["properties"].(map[string]any)
	protocol := props["protocol"].(map[string]any)
	if protocol["x_protocol_extra"] != true {
		t.Fatalf("protocol extra lost: %#v", protocol)
	}
	if got := stringSlice(t, protocol["enum"]); !reflect.DeepEqual(got, []string{"mieru", "hy2", "awg"}) {
		t.Fatalf("protocol enum = %v", got)
	}
	if protocol["description"] != "VPN protocol: mieru, hy2 (Hysteria 2) or awg (AmneziaWG)." {
		t.Fatalf("protocol description = %v", protocol["description"])
	}
	route := props["route"].(map[string]any)
	if route["default"] != "direct" || props["x_other_property"] == nil {
		t.Fatalf("route/other property extra lost: %#v", props)
	}
	if got := stringSlice(t, route["enum"]); !reflect.DeepEqual(got, []string{"direct", "cascade"}) {
		t.Fatalf("route enum = %v", got)
	}
	ann := tool["annotations"].(map[string]any)
	if !reflect.DeepEqual(ann["x_annotation_extra"], map[string]any{"nested": "ok"}) {
		t.Fatalf("annotation extra lost: %#v", ann)
	}
	if !strings.Contains(string(patched), `"x_manifest_extra"`) || strings.Index(string(patched), `"manifest"`) > strings.Index(string(patched), `"x_manifest_extra"`) {
		t.Fatalf("manifest field order changed:\n%s", patched)
	}
}

func TestManifestOrderedJSONEdgeCases(t *testing.T) {
	c := syntheticCatalog(t)
	for _, raw := range []string{
		"[]",
		"{} {}",
		"{}{",
		"{",
		`{"a":`,
		"[1",
		"[1,]",
		"null",
		"true",
	} {
		if _, err := PatchMCPManifest(c, []byte(raw)); err == nil {
			t.Fatalf("malformed manifest %q accepted", raw)
		}
	}
	skipped := `{"manifest":"m","tools":[1,{"name":"no-schema","inputSchema":1},{"name":"no-props","inputSchema":{"properties":1}},{"name":"ok","inputSchema":{"properties":{"protocol":{"type":"string"},"route":{"type":"string"}}}}]}`
	patched, err := PatchMCPManifest(c, []byte(skipped))
	if err != nil {
		t.Fatalf("append-fields manifest: %v", err)
	}
	if !strings.Contains(string(patched), `"enum"`) || !strings.Contains(string(patched), `"description": "VPN protocol:`) {
		t.Fatalf("appended fields missing:\n%s", patched)
	}
	var buf bytes.Buffer
	if err := encodeOrderedJSON(&buf, orderedArray{}); err != nil || buf.String() != "[]" {
		t.Fatalf("empty ordered array = %q err=%v", buf.String(), err)
	}
	buf.Reset()
	obj := &orderedObject{Fields: []orderedField{{Key: "n", Value: nil}, {Key: "a", Value: orderedArray{}}, {Key: "b", Value: true}, {Key: "num", Value: json.Number("42")}}}
	if err := encodeOrderedJSON(&buf, obj); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\"n\": null", "\"a\": []", "\"b\": true", "\"num\": 42"} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("encoded object missing %q:\n%s", want, buf.String())
		}
	}
	if err := encodeOrderedJSON(&buf, map[string]any{}); err == nil {
		t.Fatal("unsupported top-level JSON value accepted")
	}
	if err := encodeOrderedJSON(&buf, &orderedObject{Fields: []orderedField{{Key: "nested", Value: orderedArray{make(chan int)}}}}); err == nil {
		t.Fatal("unsupported nested array value accepted")
	}
	if err := encodeOrderedJSON(&buf, &orderedObject{Fields: []orderedField{{Key: "nested", Value: &orderedObject{Fields: []orderedField{{Key: "bad", Value: make(chan int)}}}}}}); err == nil {
		t.Fatal("unsupported nested object value accepted")
	}
}

func TestCatalogAndRenderEdgeBranches(t *testing.T) {
	invalid := &Catalog{
		Version: 1,
		Routes:  []RouteDef{{ID: "direct", Label: "Direct"}},
		Protocols: []ProtocolDef{{
			ID: "x", DisplayName: "", ShortName: "x", ProfileCode: "xx",
			Routes: []string{"direct"}, Capabilities: []string{"c"}, DefaultMaxCredentials: 1, Formats: []string{"x_json"},
		}},
	}
	if err := invalid.Validate(); err == nil || !strings.Contains(err.Error(), "display_name") {
		t.Fatalf("Validate missing names = %v", err)
	}
	noCredential := &Catalog{
		Version: 1,
		Routes:  []RouteDef{{ID: "direct", Label: "Direct"}},
		Protocols: []ProtocolDef{{
			ID: "vless", DisplayName: "VLESS", ShortName: "VLESS", ProfileCode: "vless",
			CredentialAPI: boolPtr(false), Routes: []string{"direct"}, Capabilities: []string{"vless_clients"},
		}},
	}
	if err := noCredential.Validate(); err == nil || !strings.Contains(err.Error(), "at least one credential_api") {
		t.Fatalf("Validate no credential = %v", err)
	}
	fallbackRoute := &Catalog{
		Version: 1,
		Routes:  []RouteDef{{ID: "direct", Label: "Direct"}, {ID: "cascade", Label: "Tunnel"}},
		Protocols: []ProtocolDef{{
			ID: "x", DisplayName: "X", ShortName: "X", ProfileCode: "xx",
			Routes: []string{"direct", "cascade"}, Capabilities: []string{"c"}, DefaultMaxCredentials: 1, Formats: []string{"x_plain"},
		}},
	}
	if got := fallbackRoute.CascadeRouteID(); got != "cascade" {
		t.Fatalf("CascadeRouteID fallback = %q", got)
	}
	if got := strings.Join(fallbackRoute.CascadeProtocolIDs(), ","); got != "x" {
		t.Fatalf("fallback CascadeProtocolIDs = %q", got)
	}
	if got := formatExtension("plain"); got != "plain" {
		t.Fatalf("formatExtension plain = %q", got)
	}
	if got := formatLabel(ProtocolDef{DisplayName: "X"}, ""); got != "X " {
		t.Fatalf("formatLabel empty = %q", got)
	}
	if got := formatShortLabel(ProtocolDef{ShortName: "X"}, ""); got != "X " {
		t.Fatalf("formatShortLabel empty = %q", got)
	}
	noCascade := Catalog{
		Version: 1,
		Routes:  []RouteDef{{ID: "plain", Label: "Plain"}},
		Protocols: []ProtocolDef{{
			ID: "x", DisplayName: "X", ShortName: "X", ProfileCode: "xx",
			Routes: []string{"plain"}, Capabilities: []string{"c"}, DefaultMaxCredentials: 1, Formats: []string{"x_json"},
		}},
	}
	ts := string(RenderTSProtocols(&noCascade))
	if !strings.Contains(ts, `export const CASCADE_ROUTE: Route = "plain";`) {
		t.Fatalf("RenderTS fallback cascade route missing:\n%s", ts)
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte("a: 1\n"), &root); err != nil {
		t.Fatal(err)
	}
	doc := root.Content[0]
	if mappingNodeValue(nil, "a") != nil || mappingNodeValue(doc, "missing") != nil {
		t.Fatal("mappingNodeValue nil/missing mismatch")
	}
	if mappingNodePath(doc, "missing") != nil {
		t.Fatal("mappingNodePath missing mismatch")
	}
	if _, err := PatchOpenAPIForFile(syntheticCatalog(t), "api/openapi.yaml", []byte("not: [valid")); err == nil {
		t.Fatal("PatchOpenAPIForFile invalid YAML accepted")
	}
}

func boolPtr(v bool) *bool { return &v }

func TestValidateQuotaPatchedRejectsInvalidContents(t *testing.T) {
	validQuota := `components:
  schemas:
    QuotaSummary:
      properties:
        profiles_by_protocol:
          type: object
          required: [mieru, hy2]
          properties:
            mieru:
              type: integer
            hy2:
              type: integer
`
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"scalar root", "scalar\n", "root must be a mapping"},
		{"missing quota", "components: {}\n", "lost QuotaSummary.profiles_by_protocol"},
		{"invalid quota mapping", strings.Replace(validQuota, "          required: [mieru, hy2]\n", "", 1), "must define both required and properties"},
		{"required length", strings.Replace(validQuota, "required: [mieru, hy2]", "required: [mieru]", 1), "required = 1 entries"},
		{"required order", strings.Replace(validQuota, "required: [mieru, hy2]", "required: [hy2, mieru]", 1), "required[0]"},
		{"properties length", strings.Replace(validQuota, "            hy2:\n              type: integer\n", "", 1), "properties = 1 entries"},
		{"properties order", strings.Replace(validQuota, "            mieru:\n              type: integer\n            hy2:\n              type: integer\n", "            hy2:\n              type: integer\n            mieru:\n              type: integer\n", 1), "properties[0]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte(tc.raw), &doc); err != nil {
				t.Fatal(err)
			}
			if err := validateQuotaPatched(&doc, []string{"mieru", "hy2"}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("validateQuotaPatched error = %v, want %q", err, tc.want)
			}
		})
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(validQuota), &doc); err != nil {
		t.Fatal(err)
	}
	if err := validateQuotaPatched(&doc, []string{"mieru", "hy2"}); err != nil {
		t.Fatalf("valid quota rejected: %v", err)
	}
	// Non-mapping property schema is rejected by validateQuotaMappingNode.
	badProp := strings.Replace(validQuota, "            hy2:\n              type: integer\n", "            hy2: 1\n", 1)
	if err := yaml.Unmarshal([]byte(badProp), &doc); err != nil {
		t.Fatal(err)
	}
	if err := validateQuotaPatched(&doc, []string{"mieru", "hy2"}); err == nil || !strings.Contains(err.Error(), "must be an integer schema") {
		t.Fatalf("non-mapping property schema error = %v", err)
	}
}
