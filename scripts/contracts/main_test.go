package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"avari-server-gate/internal/contractsgen"
)

const testCatalog = `version: 1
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
    capabilities: [credential_api, cascade]
    default_max_credentials: 500
    formats: [mieru_json]
    probe_ports: [28443]
  - id: hy2
    display_name: Hysteria 2
    short_name: Hy2
    profile_code: hy2
    credential_api: true
    routes: [direct, cascade]
    capabilities: [credential_api, cascade]
    default_max_credentials: 500
    formats: [hysteria2_uri]
    probe_ports: [8443]
  - id: awg
    display_name: AmneziaWG
    short_name: AWG
    profile_code: awg
    credential_api: true
    routes: [direct, cascade]
    capabilities: [credential_api, cascade]
    default_max_credentials: 100
    formats: [awg_conf]
    probe_ports: [51820]
  - id: testproto
    display_name: Test Protocol
    short_name: Test
    profile_code: tp
    credential_api: true
    routes: [direct]
    capabilities: [credential_api, test_capability]
    default_max_credentials: 25
    formats: [testproto_uri]
    probe_ports: [9443]
`

func writeTestFile(t *testing.T, root, rel string, data []byte) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSyncFilesAndArtifactsDrift(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "api/protocols.yaml", []byte(testCatalog))
	writeTestFile(t, root, "api/openapi.yaml", []byte(`paths:
  /cascades/{protocol}:
    parameters:
      - name: protocol
        in: path
        schema:
          type: string
          enum: [old]
  /cascades/{protocol}/switch:
    parameters:
      - name: protocol
        in: path
        schema:
          type: string
          enum: [old]
  /cascades/{protocol}/block:
    parameters:
      - name: protocol
        in: path
        schema:
          type: string
          enum: [old]
  /cascades/{protocol}/refresh:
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
    UsageEntry:
      type: object
      properties:
        protocol:
          type: string
          enum: [old]
        route:
          type: string
          enum: [old]
`))
	writeTestFile(t, root, "api/gate-credentials.openapi.yaml", []byte(`components:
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
`))
	writeTestFile(t, root, "api/control-plane.openapi.yaml", []byte(`components:
  schemas:
    Protocol:
      type: string
      enum: [old]
    Route:
      type: string
      enum: [old]
    SecretResponse:
      type: object
      properties:
        format:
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
`))
	catalog, err := contractsgen.Load(filepath.Join(root, "api", "protocols.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := syncProtocolArtifacts(root, catalog, true); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("expected missing generated drift, got %v", err)
	}
	if err := syncOpenAPICatalogs(root, catalog, true); err == nil || !strings.Contains(err.Error(), "api/openapi.yaml") {
		t.Fatalf("expected OpenAPI drift, got %v", err)
	}
	if err := syncProtocolArtifacts(root, catalog, false); err != nil {
		t.Fatal(err)
	}
	if err := syncOpenAPICatalogs(root, catalog, false); err != nil {
		t.Fatal(err)
	}
	if err := syncProtocolArtifacts(root, catalog, true); err != nil {
		t.Fatalf("clean protocol artifacts reported drift: %v", err)
	}
	if err := syncOpenAPICatalogs(root, catalog, true); err != nil {
		t.Fatalf("clean OpenAPI reported drift: %v", err)
	}
	rootSpec, err := os.ReadFile(filepath.Join(root, "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(rootSpec), "enum: [mieru, hy2, awg]") != 5 ||
		strings.Count(string(rootSpec), "enum: [mieru, hy2, awg, testproto]") != 2 {
		t.Fatalf("stale Cascade protocol enum was not patched with cascade subset: %s", rootSpec)
	}
	cpSpec, err := os.ReadFile(filepath.Join(root, "api", "control-plane.openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cpSpec), "enum: [mieru_json, hysteria2_uri, awg_conf, testproto_uri]") {
		t.Fatalf("stale SecretResponse format enum was not patched: %s", cpSpec)
	}
	staleRoot := strings.Replace(string(rootSpec), "enum: [mieru, hy2, awg, testproto]", "enum: [stale]", 1)
	if err := os.WriteFile(filepath.Join(root, "api", "openapi.yaml"), []byte(staleRoot), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syncOpenAPICatalogs(root, catalog, true); err == nil || !strings.Contains(err.Error(), "api/openapi.yaml") {
		t.Fatalf("stale inline OpenAPI enum drift not detected: %v", err)
	}
	if err := syncOpenAPICatalogs(root, catalog, false); err != nil {
		t.Fatalf("regenerate stale OpenAPI failed: %v", err)
	}
	tsPath := filepath.Join(root, "web", "src", "generated", "protocols.ts")
	if err := os.WriteFile(tsPath, []byte("// tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syncProtocolArtifacts(root, catalog, true); err == nil || !strings.Contains(err.Error(), "web/src/generated/protocols.ts") {
		t.Fatalf("expected protocol TS drift, got %v", err)
	}
}

func TestSyncMCPManifestsDriftAndRegeneration(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "api/protocols.yaml", []byte(testCatalog))
	catalog, err := contractsgen.Load(filepath.Join(root, "api", "protocols.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"mcp/api/tools-v1.json", "mcp/api/tools-v2.json"} {
		writeTestFile(t, root, rel, []byte(`{
  "manifest": "`+rel+`",
  "tools": [
    {"name":"get_me","description":"legacy read-only","inputSchema":{"type":"object","properties":{}}},
    {"name":"prepare_create_profile","description":"legacy prepare","inputSchema":{"type":"object","properties":{"protocol":{"type":"string","enum":["stale"],"description":"stale"},"route":{"type":"string","enum":["stale"]}}}}
  ]
}
`))
	}
	if err := syncMCPManifests(root, catalog, true); err == nil || !strings.Contains(err.Error(), "mcp/api/tools-v1.json") {
		t.Fatalf("expected stale manifest drift, got %v", err)
	}
	if err := syncMCPManifests(root, catalog, false); err != nil {
		t.Fatalf("regenerate stale manifests: %v", err)
	}
	if err := syncMCPManifests(root, catalog, true); err != nil {
		t.Fatalf("clean manifests reported drift: %v", err)
	}
	for _, rel := range []string{"mcp/api/tools-v1.json", "mcp/api/tools-v2.json"} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"mieru",`) || !strings.Contains(string(raw), `"awg"`) ||
			!strings.Contains(string(raw), "VPN protocol: mieru, hy2 (Hysteria 2), awg (AmneziaWG) or testproto (Test Protocol).") {
			t.Fatalf("%s not regenerated from catalog: %s", rel, raw)
		}
		if strings.Count(string(raw), `"name":`) != 2 {
			t.Fatalf("%s tool list changed: %s", rel, raw)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "mcp", "api", "tools-v1.json"), []byte(`{"manifest":"avari-mcp-tools-v1","tools":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syncMCPManifests(root, catalog, true); err == nil || !strings.Contains(err.Error(), "mcp/api/tools-v1.json") {
		t.Fatalf("tampered legacy manifest not detected: %v", err)
	}
}

func TestSyncFilesWritesAndDetectsDrift(t *testing.T) {
	root := t.TempDir()
	files := map[string][]byte{"generated/a.txt": []byte("expected\n")}
	if err := syncFiles(root, true, files); err == nil || !strings.Contains(err.Error(), "generated/a.txt") {
		t.Fatalf("missing file must fail check: %v", err)
	}
	if err := syncFiles(root, false, files); err != nil {
		t.Fatal(err)
	}
	if err := syncFiles(root, true, files); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "generated", "a.txt"), []byte("drifted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syncFiles(root, true, files); err == nil || !strings.Contains(err.Error(), "generated/a.txt") {
		t.Fatalf("drifted file must fail check: %v", err)
	}
}

func TestSyncExternalGeneratorCheckAndDrift(t *testing.T) {
	root := t.TempDir()
	tmp := filepath.Join(root, "tmp")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "fakegen.sh")
	scriptBody := "#!/bin/sh\nprintf 'generated-content\\n' > \"$2\"\n"
	if err := os.WriteFile(script, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, "generated/out.txt", []byte("generated-content\n"))
	args := []string{"/bin/sh", script, "-o", "ignored"}
	if err := syncExternalGenerator(root, true, tmp, "generated/out.txt", ".", args); err != nil {
		t.Fatalf("matching generated file failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "generated", "out.txt"), []byte("stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syncExternalGenerator(root, true, tmp, "generated/out.txt", ".", args); err == nil || !strings.Contains(err.Error(), "generated/out.txt") {
		t.Fatalf("external drift not detected: %v", err)
	}
	if err := syncExternalGenerator(root, false, tmp, "generated/out.txt", ".", args); err != nil {
		t.Fatalf("generate write failed: %v", err)
	}
	badArgs := []string{"/bin/sh", "-c", "exit 7", "-o", "ignored"}
	if err := syncExternalGenerator(root, false, tmp, "generated/out.txt", ".", badArgs); err == nil || !strings.Contains(err.Error(), "generator failed") {
		t.Fatalf("command failure not reported: %v", err)
	}
}

func TestRequireWebGenerator(t *testing.T) {
	root := t.TempDir()
	if err := requireWebGenerator(root); err == nil || !strings.Contains(err.Error(), "npm ci") {
		t.Fatalf("missing web generator error = %v", err)
	}
	writeTestFile(t, root, "web/node_modules/.bin/openapi-typescript", []byte("#!/bin/sh\n"))
	if err := requireWebGenerator(root); err != nil {
		t.Fatalf("present web generator rejected: %v", err)
	}
}

func TestArgumentBuildersAndSort(t *testing.T) {
	rootArgs := oapiCodegenArgs("out.go")
	if !strings.Contains(strings.Join(rootArgs, " "), oapiCodegenVersion) || rootArgs[0] != "go" {
		t.Fatalf("root args = %v", rootArgs)
	}
	cpArgs := oapiCodegenConfigArgs("out.go")
	if !strings.Contains(strings.Join(cpArgs, " "), "oapi-codegen.yaml") || !strings.Contains(strings.Join(cpArgs, " "), oapiCodegenVersion) {
		t.Fatalf("cp args = %v", cpArgs)
	}
	webArgs := webTypeArgs("out.ts")
	if len(webArgs) != 4 || webArgs[0] != "web/node_modules/.bin/openapi-typescript" {
		t.Fatalf("web args = %v", webArgs)
	}
	if got := sorted([]string{"c", "a", "b"}); strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("sorted = %v", got)
	}
}
