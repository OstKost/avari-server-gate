package protocolcatalog_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"avari-server-gate/internal/cascade"
	"avari-server-gate/internal/contractsgen"
	"avari-server-gate/internal/credential"
	"avari-server-gate/internal/probesensor"
	"avari-server-gate/internal/protocolcatalog"
)

func anyStringSlice(t *testing.T, value any) []string {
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

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestGeneratedProtocolCatalogHelpers(t *testing.T) {
	if !protocolcatalog.IsProtocol("mieru") || !protocolcatalog.IsProtocol("vless") || protocolcatalog.IsProtocol("unknown") {
		t.Fatal("IsProtocol mismatch")
	}
	if !protocolcatalog.IsCredentialProtocol("hy2") || protocolcatalog.IsCredentialProtocol("vless") {
		t.Fatal("IsCredentialProtocol mismatch")
	}
	if !protocolcatalog.IsCascadeProtocol("awg") || protocolcatalog.IsCascadeProtocol("vless") {
		t.Fatal("IsCascadeProtocol mismatch")
	}
	if !protocolcatalog.IsRoute("direct") || protocolcatalog.IsRoute("double") {
		t.Fatal("IsRoute mismatch")
	}
	if !protocolcatalog.SupportsRoute("awg", "cascade") || protocolcatalog.SupportsRoute("vless", "cascade") || protocolcatalog.SupportsRoute("missing", "direct") {
		t.Fatal("SupportsRoute mismatch")
	}
	if !protocolcatalog.IsCredentialFormat("hysteria2_yaml") || protocolcatalog.IsCredentialFormat("vless_uri") {
		t.Fatal("IsCredentialFormat mismatch")
	}
	if !protocolcatalog.HasCapability("awg", "awg_pools") || protocolcatalog.HasCapability("awg", "vless_clients") || protocolcatalog.HasCapability("missing", "cascade") {
		t.Fatal("HasCapability mismatch")
	}

	all := protocolcatalog.AllProtocols()
	if len(all) != 6 {
		t.Fatalf("AllProtocols = %v", all)
	}
	all[0] = "mutated"
	if protocolcatalog.AllProtocols()[0] != protocolcatalog.ProtocolMieru {
		t.Fatal("AllProtocols must return a copy")
	}
	credProtocols := protocolcatalog.CredentialProtocols()
	if len(credProtocols) != 5 {
		t.Fatalf("CredentialProtocols = %v", credProtocols)
	}
	credProtocols[0] = "mutated"
	if protocolcatalog.CredentialProtocols()[0] != protocolcatalog.ProtocolMieru {
		t.Fatal("CredentialProtocols must return a copy")
	}
	credIDs := protocolcatalog.CredentialProtocolIDs()
	if !reflect.DeepEqual(credIDs, []string{"mieru", "hy2", "awg", "qeli", "trusttunnel"}) {
		t.Fatalf("CredentialProtocolIDs = %v", credIDs)
	}
	credIDs[0] = "mutated"
	if protocolcatalog.CredentialProtocolIDs()[0] != "mieru" {
		t.Fatal("CredentialProtocolIDs must return a copy")
	}
	credSet := protocolcatalog.CredentialProtocolSet()
	if !credSet["awg"] || credSet["vless"] {
		t.Fatalf("CredentialProtocolSet = %v", credSet)
	}
	credSet["awg"] = false
	if !protocolcatalog.CredentialProtocolSet()["awg"] {
		t.Fatal("CredentialProtocolSet must return a copy")
	}

	cascadeProtocols := protocolcatalog.CascadeProtocols()
	if len(cascadeProtocols) != 3 {
		t.Fatalf("CascadeProtocols = %v", cascadeProtocols)
	}
	cascadeProtocols[0] = "mutated"
	if protocolcatalog.CascadeProtocols()[0] != protocolcatalog.ProtocolMieru {
		t.Fatal("CascadeProtocols must return a copy")
	}
	cascadeIDs := protocolcatalog.CascadeProtocolIDs()
	if !reflect.DeepEqual(cascadeIDs, []string{"mieru", "hy2", "awg"}) {
		t.Fatalf("CascadeProtocolIDs = %v", cascadeIDs)
	}
	cascadeIDs[0] = "mutated"
	if protocolcatalog.CascadeProtocolIDs()[0] != "mieru" {
		t.Fatal("CascadeProtocolIDs must return a copy")
	}
	cascadeSet := protocolcatalog.CascadeProtocolSet()
	if !cascadeSet["hy2"] {
		t.Fatalf("CascadeProtocolSet = %v", cascadeSet)
	}
	cascadeSet["hy2"] = false
	if !protocolcatalog.CascadeProtocolSet()["hy2"] {
		t.Fatal("CascadeProtocolSet must return a copy")
	}
	if protocolcatalog.CascadeProtocolRank("mieru") != 0 || protocolcatalog.CascadeProtocolRank("awg") != 2 || protocolcatalog.CascadeProtocolRank("missing") != 3 {
		t.Fatal("CascadeProtocolRank mismatch")
	}

	routes := protocolcatalog.Routes()
	if len(routes) != 2 {
		t.Fatalf("Routes = %v", routes)
	}
	routes[0] = "mutated"
	if protocolcatalog.Routes()[0] != protocolcatalog.RouteDirect {
		t.Fatal("Routes must return a copy")
	}
	routeIDs := protocolcatalog.RouteIDs()
	if !reflect.DeepEqual(routeIDs, []string{"direct", "cascade"}) {
		t.Fatalf("RouteIDs = %v", routeIDs)
	}
	routeIDs[0] = "mutated"
	if protocolcatalog.RouteIDs()[0] != "direct" {
		t.Fatal("RouteIDs must return a copy")
	}
	routeSet := protocolcatalog.RouteSet()
	if !routeSet["cascade"] {
		t.Fatalf("RouteSet = %v", routeSet)
	}
	routeSet["cascade"] = false
	if !protocolcatalog.RouteSet()["cascade"] {
		t.Fatal("RouteSet must return a copy")
	}

	formats := protocolcatalog.CredentialFormats()
	if !reflect.DeepEqual(formats, []string{"mieru_json", "hysteria2_uri", "hysteria2_yaml", "awg_conf", "qeli_uri", "trusttunnel_uri", "trusttunnel_toml"}) {
		t.Fatalf("CredentialFormats = %v", formats)
	}
	formats[0] = "mutated"
	if protocolcatalog.CredentialFormats()[0] != "mieru_json" {
		t.Fatal("CredentialFormats must return a copy")
	}

	caps := protocolcatalog.CapabilitiesFor("hy2")
	if !reflect.DeepEqual(caps, []string{"credential_api", "hysteria_http_auth", "cascade"}) {
		t.Fatalf("CapabilitiesFor = %v", caps)
	}
	caps[0] = "mutated"
	if protocolcatalog.CapabilitiesFor("hy2")[0] != "credential_api" {
		t.Fatal("CapabilitiesFor must copy slice")
	}
	if got, ok := protocolcatalog.DefaultMaxCredential("awg"); !ok || got != 100 {
		t.Fatalf("DefaultMaxCredential(awg) = %d, %v", got, ok)
	}
	if _, ok := protocolcatalog.DefaultMaxCredential("vless"); ok {
		t.Fatal("vless must not have credential quota")
	}
	defaults := protocolcatalog.DefaultMaxCredentials()
	defaults["awg"] = 1
	if protocolcatalog.DefaultMaxCredentials()["awg"] != 100 {
		t.Fatal("DefaultMaxCredentials must return a copy")
	}
	if protocolcatalog.DefaultFormatFor("mieru") != "mieru_json" || protocolcatalog.DefaultFormatFor("vless") != "" {
		t.Fatal("DefaultFormatFor mismatch")
	}
	if protocolcatalog.RouteLabel("direct") != "Direct" || protocolcatalog.RouteLabel("missing") != "" {
		t.Fatal("RouteLabel mismatch")
	}
	if protocolcatalog.DisplayName("awg") != "AmneziaWG" || protocolcatalog.DisplayName("vless") != "VLESS + REALITY" {
		t.Fatal("DisplayName mismatch")
	}
	if protocolcatalog.ShortName("hy2") != "Hy2" || protocolcatalog.ShortName("vless") != "VLESS" {
		t.Fatal("ShortName mismatch")
	}
	if protocolcatalog.ProfileCode("mieru") != "mi" || protocolcatalog.ProfileCode("vless") != "vless" {
		t.Fatal("ProfileCode mismatch")
	}
	if code, ok := protocolcatalog.CredentialProfileCode("mieru"); !ok || code != "mi" {
		t.Fatalf("CredentialProfileCode(mieru) = %q, %v", code, ok)
	}
	if _, ok := protocolcatalog.CredentialProfileCode("vless"); ok {
		t.Fatal("vless must not be a credential profile code")
	}
	if !protocolcatalog.HasProbePort("hysteria2", 8443) || protocolcatalog.HasProbePort("hysteria2", 9443) || protocolcatalog.HasProbePort("missing", 8443) {
		t.Fatal("HasProbePort mismatch")
	}
	if got := protocolcatalog.ProbePortsFor("hysteria2"); !reflect.DeepEqual(got, []int{8443}) {
		t.Fatalf("ProbePortsFor(hysteria2) = %v", got)
	}
	if got := protocolcatalog.ProbePortsFor("missing"); len(got) != 0 {
		t.Fatalf("ProbePortsFor(missing) = %v", got)
	}
	ports := protocolcatalog.ProbePorts()
	ports["mieru"][0] = 1
	if protocolcatalog.ProbePorts()["mieru"][0] != 28443 {
		t.Fatal("ProbePorts must return a deep copy")
	}
	if protocolcatalog.FormatContentType("mieru_json") != "application/json" ||
		protocolcatalog.FormatContentType("hysteria2_yaml") != "text/yaml; charset=utf-8" ||
		protocolcatalog.FormatContentType("hysteria2_uri") != "text/plain; charset=utf-8" ||
		protocolcatalog.FormatContentType("unknown") != "" {
		t.Fatal("FormatContentType mismatch")
	}
	if protocolcatalog.FormatExtension("mieru_json") != "json" ||
		protocolcatalog.FormatExtension("hysteria2_yaml") != "yaml" ||
		protocolcatalog.FormatExtension("hysteria2_uri") != "uri" ||
		protocolcatalog.FormatExtension("awg_conf") != "conf" ||
		protocolcatalog.FormatExtension("unknown") != "" {
		t.Fatal("FormatExtension mismatch")
	}
	if protocolcatalog.CascadeRouteID() != "cascade" {
		t.Fatalf("CascadeRouteID = %q", protocolcatalog.CascadeRouteID())
	}
	if protocolcatalog.CredentialProtocolSentence() != "mieru, hy2, awg, qeli or trusttunnel" ||
		protocolcatalog.CredentialProtocolPipeList() != "mieru|hy2|awg|qeli|trusttunnel" ||
		protocolcatalog.CredentialProtocolDescription() != "mieru, hy2 (Hysteria 2), awg (AmneziaWG), qeli or trusttunnel" ||
		protocolcatalog.RouteSentence() != "direct or cascade" ||
		protocolcatalog.RoutePipeList() != "direct|cascade" {
		t.Fatal("text helpers mismatch")
	}
}

func TestGateLayersUseCredentialCatalog(t *testing.T) {
	for _, protocol := range protocolcatalog.CredentialProtocolIDs() {
		if !credential.CredentialProtocol(protocol).Valid() {
			t.Fatalf("credential protocol %q rejected", protocol)
		}
		if cascade.CascadeProtocol(protocol).Valid() != protocolcatalog.IsCascadeProtocol(protocol) {
			t.Fatalf("cascade membership mismatch for %q", protocol)
		}
	}
	if credential.CredentialProtocol("vless").Valid() || cascade.CascadeProtocol("vless").Valid() {
		t.Fatal("vless must stay outside generic credential/cascade protocols")
	}
	for _, protocol := range []string{"qeli", "trusttunnel"} {
		if cascade.CascadeProtocol(protocol).Valid() || protocolcatalog.SupportsRoute(protocol, "cascade") {
			t.Fatalf("direct-only protocol %q must not be a cascade protocol", protocol)
		}
	}
	if !credential.CredentialRouteDirect.Valid() || !credential.CredentialRouteCascade.Valid() || credential.CredentialRoute("double").Valid() {
		t.Fatal("credential routes mismatch")
	}
	for _, format := range protocolcatalog.CredentialFormats() {
		if !credential.ProfileFormat(format).Valid() {
			t.Fatalf("format %q rejected", format)
		}
	}
	if credential.ProfileFormat("vless_uri").Valid() {
		t.Fatal("vless format must not be accepted")
	}
	if got := probesensor.ProtocolForPort(28443, []string{"mieru"}); got != "mieru" {
		t.Fatalf("ProtocolForPort mieru = %q", got)
	}
	if got := probesensor.ProtocolForPort(8443, []string{"hysteria2"}); got != "hysteria2" {
		t.Fatalf("ProtocolForPort alias = %q", got)
	}
}

func TestAllGeneratedProtocolArtifactsMatchCatalog(t *testing.T) {
	root := repoRoot(t)
	catalog, err := contractsgen.Load(filepath.Join(root, "api", "protocols.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	checkFile := func(rel string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if string(got) != string(want) {
			t.Fatalf("%s is not generated from api/protocols.yaml", rel)
		}
	}
	goSource, err := contractsgen.RenderGoProtocols(catalog, "protocolcatalog")
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{
		"internal/protocolcatalog/protocols.gen.go",
		"control-plane/internal/protocolcatalog/protocols.gen.go",
		"mcp/internal/protocolcatalog/protocols.gen.go",
	} {
		checkFile(rel, goSource)
	}
	checkFile("web/src/generated/protocols.ts", contractsgen.RenderTSProtocols(catalog))

	for _, rel := range []string{
		"api/openapi.yaml",
		"api/gate-credentials.openapi.yaml",
		"api/control-plane.openapi.yaml",
	} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		patched, err := contractsgen.PatchOpenAPIForFile(catalog, rel, raw)
		if err != nil {
			t.Fatalf("patch %s: %v", rel, err)
		}
		checkFile(rel, patched)
	}

	for _, rel := range []string{"mcp/api/tools-v1.json", "mcp/api/tools-v2.json"} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		patched, err := contractsgen.PatchMCPManifest(catalog, raw)
		if err != nil {
			t.Fatalf("patch %s: %v", rel, err)
		}
		checkFile(rel, patched)
		var manifest contractsgen.MCPManifest
		if err := json.Unmarshal(raw, &manifest); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, tool := range manifest.Tools {
			if tool.Name != "prepare_create_profile" {
				continue
			}
			found = true
			properties := tool.InputSchema["properties"].(map[string]any)
			protocol := properties["protocol"].(map[string]any)
			route := properties["route"].(map[string]any)
			if !reflect.DeepEqual(anyStringSlice(t, protocol["enum"]), catalog.CredentialProtocolIDs()) {
				t.Fatalf("%s protocol enum = %v", rel, protocol["enum"])
			}
			if protocol["description"] != "VPN protocol: "+catalog.CredentialProtocolDescription()+"." {
				t.Fatalf("%s protocol description = %v", rel, protocol["description"])
			}
			if !reflect.DeepEqual(anyStringSlice(t, route["enum"]), catalog.RouteIDs()) {
				t.Fatalf("%s route enum = %v", rel, route["enum"])
			}
		}
		if !found {
			t.Fatalf("%s missing prepare_create_profile", rel)
		}
	}
}
