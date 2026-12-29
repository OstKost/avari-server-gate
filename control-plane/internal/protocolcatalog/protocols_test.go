package protocolcatalog_test

import (
	"reflect"
	"testing"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/profilename"
	"avari-control-plane/internal/protocolcatalog"
)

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
	all[0] = "mutated"
	if len(protocolcatalog.AllProtocols()) != 6 || protocolcatalog.AllProtocols()[0] != protocolcatalog.ProtocolMieru {
		t.Fatal("AllProtocols copy mismatch")
	}
	credProtocols := protocolcatalog.CredentialProtocols()
	credProtocols[0] = "mutated"
	if len(protocolcatalog.CredentialProtocols()) != 5 || protocolcatalog.CredentialProtocols()[0] != protocolcatalog.ProtocolMieru {
		t.Fatal("CredentialProtocols copy mismatch")
	}
	credIDs := protocolcatalog.CredentialProtocolIDs()
	if !reflect.DeepEqual(credIDs, []string{"mieru", "hy2", "awg", "qeli", "trusttunnel"}) {
		t.Fatalf("CredentialProtocolIDs = %v", credIDs)
	}
	credIDs[0] = "mutated"
	if protocolcatalog.CredentialProtocolIDs()[0] != "mieru" {
		t.Fatal("CredentialProtocolIDs copy mismatch")
	}
	credSet := protocolcatalog.CredentialProtocolSet()
	credSet["awg"] = false
	if !protocolcatalog.CredentialProtocolSet()["awg"] || protocolcatalog.CredentialProtocolSet()["vless"] {
		t.Fatal("CredentialProtocolSet copy mismatch")
	}
	cascadeProtocols := protocolcatalog.CascadeProtocols()
	cascadeProtocols[0] = "mutated"
	if len(protocolcatalog.CascadeProtocols()) != 3 || protocolcatalog.CascadeProtocols()[0] != protocolcatalog.ProtocolMieru {
		t.Fatal("CascadeProtocols copy mismatch")
	}
	cascadeIDs := protocolcatalog.CascadeProtocolIDs()
	cascadeIDs[0] = "mutated"
	if protocolcatalog.CascadeProtocolIDs()[0] != "mieru" {
		t.Fatal("CascadeProtocolIDs copy mismatch")
	}
	cascadeSet := protocolcatalog.CascadeProtocolSet()
	cascadeSet["hy2"] = false
	if !protocolcatalog.CascadeProtocolSet()["hy2"] {
		t.Fatal("CascadeProtocolSet copy mismatch")
	}
	if protocolcatalog.CascadeProtocolRank("awg") != 2 || protocolcatalog.CascadeProtocolRank("missing") != 3 {
		t.Fatal("CascadeProtocolRank mismatch")
	}
	routes := protocolcatalog.Routes()
	routes[0] = "mutated"
	if len(protocolcatalog.Routes()) != 2 || protocolcatalog.Routes()[0] != protocolcatalog.RouteDirect {
		t.Fatal("Routes copy mismatch")
	}
	routeIDs := protocolcatalog.RouteIDs()
	routeIDs[0] = "mutated"
	if protocolcatalog.RouteIDs()[0] != "direct" {
		t.Fatal("RouteIDs copy mismatch")
	}
	routeSet := protocolcatalog.RouteSet()
	routeSet["direct"] = false
	if !protocolcatalog.RouteSet()["direct"] {
		t.Fatal("RouteSet copy mismatch")
	}
	formats := protocolcatalog.CredentialFormats()
	if !reflect.DeepEqual(formats, []string{"mieru_json", "hysteria2_uri", "hysteria2_yaml", "awg_conf", "qeli_uri", "trusttunnel_uri", "trusttunnel_toml"}) {
		t.Fatalf("CredentialFormats = %v", formats)
	}
	formats[0] = "mutated"
	if protocolcatalog.CredentialFormats()[0] != "mieru_json" {
		t.Fatal("CredentialFormats copy mismatch")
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
		t.Fatal("DefaultMaxCredentials copy mismatch")
	}
	if protocolcatalog.DefaultFormatFor("mieru") != "mieru_json" || protocolcatalog.DefaultFormatFor("vless") != "" {
		t.Fatal("DefaultFormatFor mismatch")
	}
	if protocolcatalog.RouteLabel("direct") != "Direct" || protocolcatalog.RouteLabel("missing") != "" {
		t.Fatal("RouteLabel mismatch")
	}
	if protocolcatalog.DisplayName("awg") != "AmneziaWG" || protocolcatalog.ShortName("hy2") != "Hy2" ||
		protocolcatalog.ProfileCode("vless") != "vless" {
		t.Fatal("metadata mismatch")
	}
	if code, ok := protocolcatalog.CredentialProfileCode("mieru"); !ok || code != "mi" {
		t.Fatalf("CredentialProfileCode(mieru) = %q, %v", code, ok)
	}
	if _, ok := protocolcatalog.CredentialProfileCode("vless"); ok {
		t.Fatal("vless must not have credential profile code")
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

func TestControlPlaneLayersUseGeneratedCatalog(t *testing.T) {
	if !reflect.DeepEqual(shared.ValidProtocols, protocolcatalog.CredentialProtocolSet()) {
		t.Fatalf("shared valid protocols = %v", shared.ValidProtocols)
	}
	if !reflect.DeepEqual(shared.ValidRoutes, protocolcatalog.RouteSet()) {
		t.Fatalf("shared valid routes = %v", shared.ValidRoutes)
	}
	if !reflect.DeepEqual(shared.DefaultMaxCredentials, protocolcatalog.DefaultMaxCredentials()) {
		t.Fatalf("shared defaults = %v", shared.DefaultMaxCredentials)
	}
	if shared.ValidProtocols["vless"] {
		t.Fatal("vless must not be a CP profile protocol")
	}
	for _, protocol := range protocolcatalog.CredentialProtocolIDs() {
		want, ok := protocolcatalog.CredentialProfileCode(protocol)
		if !ok || profilename.ProtocolCode(protocol) != want {
			t.Fatalf("ProtocolCode(%s) = %q, want %q", protocol, profilename.ProtocolCode(protocol), want)
		}
	}
	for _, code := range []string{"awg", "hy2", "mi"} {
		base := "rv-" + code + "-d-ph"
		if !profilename.Valid(base + "01") {
			t.Fatalf("profile name for code %s is invalid", code)
		}
	}
	if profilename.Valid("rv-vless-d-ph01") || profilename.ProtocolCode("unknown") != "xx" {
		t.Fatal("unexpected profile code handling")
	}
}
