package architecture

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate test source")
	}
	return filepath.Join(filepath.Dir(file), "..", "..")
}

func TestGateProtocolBoundaries(t *testing.T) {
	imports, err := ScanImports(repoRoot(t), true)
	if err != nil {
		t.Fatalf("ScanImports: %v", err)
	}
	if violations := CheckProtocolImports(imports); len(violations) != 0 {
		t.Fatalf("protocol import boundary violations: %+v", violations)
	}
	calls, err := ScanWireUpCallSites(repoRoot(t))
	if err != nil {
		t.Fatalf("ScanWireUpCallSites: %v", err)
	}
	if violations := CheckWireUpCallSites(calls); len(violations) != 0 {
		t.Fatalf("wire-up boundary violations: %+v", violations)
	}
	cmdCalls := map[string]bool{}
	for _, call := range calls {
		if call.Package == "cmd/avari-server-gate" {
			cmdCalls[call.Function] = true
		}
	}
	for _, required := range []string{
		"NewAdminServiceWithDependencies",
		"NewAWGSplitObserver",
		"NewCascadeController",
		"NewCascadeMonitor",
		"NewCredentialService",
		"NewSystemMitaController",
		"NewUsageCollector",
	} {
		if !cmdCalls[required] {
			t.Fatalf("cmd composition root must wire %s (got %+v)", required, cmdCalls)
		}
	}
}

func TestProtocolBoundaryNegativeCasesAreDetected(t *testing.T) {
	forbidden := map[string][]string{
		ModulePath + "/internal/protocol/mieru": {
			ModulePath + "/internal/protocol/vless",
			ModulePath + "/internal/transport/http",
			ModulePath + "/internal/service",
		},
		ModulePath + "/internal/protocol/awg": {
			ModulePath + "/internal/platform/sys",
		},
	}
	violations := CheckProtocolImports(forbidden)
	rules := map[string]string{}
	for _, violation := range violations {
		if violation.Package == ModulePath+"/internal/protocol/mieru" {
			rules[violation.Target] = violation.Rule
		}
		if violation.Package == ModulePath+"/internal/protocol/awg" {
			t.Fatalf("platform import falsely flagged: %+v", violation)
		}
	}
	if rules[ModulePath+"/internal/protocol/vless"] == "" {
		t.Fatal("cross-protocol dependency was not detected")
	}
	if rules[ModulePath+"/internal/transport/http"] == "" {
		t.Fatal("protocol-to-HTTP dependency was not detected")
	}
	if rules[ModulePath+"/internal/service"] == "" {
		t.Fatal("protocol-to-service dependency was not detected")
	}
	if len(violations) != 3 {
		t.Fatalf("unexpected violations: %+v", violations)
	}
}

func TestWireUpBoundaryNegativeCasesAreDetected(t *testing.T) {
	allowed := []WireCall{
		{Package: "cmd/avari-server-gate", Enclosing: "runServe", Function: "NewAWGSplitObserver", TargetPackage: "internal/service"},
		{Package: "internal/service", Enclosing: "NewCredentialService", Function: "NewCredentialService", TargetPackage: "internal/credential", ForwardingWrapper: true},
		{Package: "internal/credential", Enclosing: "NewSystemCredentialService", Function: "NewCredentialService", TargetPackage: ""},
	}
	if violations := CheckWireUpCallSites(allowed); len(violations) != 0 {
		t.Fatalf("legitimate wiring falsely flagged: %+v", violations)
	}
	violations := CheckWireUpCallSites([]WireCall{
		{Package: "internal/transport/http", Enclosing: "NewServer", Function: "NewAWGSplitObserver", TargetPackage: "internal/service"},
		{Package: "internal/service", Enclosing: "wire", Function: "NewCredentialService", TargetPackage: "internal/credential"},
		{Package: "internal/service", Enclosing: "NewCredentialService", Function: "NewCredentialService", TargetPackage: "internal/credential"},
		{Package: "internal/credential", Enclosing: "wire", Function: "NewUsageCollector", TargetPackage: "internal/credential"},
	})
	if len(violations) != 4 {
		t.Fatalf("wire-up violations = %+v, want 4", violations)
	}
}

func TestScanImportsRedGreenSyntheticTreeDetectsAliasedImports(t *testing.T) {
	root := t.TempDir()
	awgDir := filepath.Join(root, "internal", "protocol", "awg")
	if err := os.MkdirAll(awgDir, 0755); err != nil {
		t.Fatal(err)
	}
	body := `package awg

import (
	vlessalias "avari-server-gate/internal/protocol/vless"
	httptransport "avari-server-gate/internal/transport/http"
)

var _ = vlessalias.VlessConfig{}
var _ = httptransport.MethodGet
`
	path := filepath.Join(awgDir, "bad.go")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	imports, err := ScanImports(root, true)
	if err != nil {
		t.Fatal(err)
	}
	if violations := CheckProtocolImports(imports); len(violations) != 2 {
		t.Fatalf("red case aliased import violations = %+v, want 2", violations)
	}
	if err := os.WriteFile(path, []byte(`package awg

import platform "avari-server-gate/internal/platform/sys"

var _ platform.Runner
`), 0600); err != nil {
		t.Fatal(err)
	}
	imports, err = ScanImports(root, true)
	if err != nil {
		t.Fatal(err)
	}
	if violations := CheckProtocolImports(imports); len(violations) != 0 {
		t.Fatalf("green case violations = %+v", violations)
	}
}

func TestScanWireUpCallsSyntheticTreeDetectsAliasesAndWrappers(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"cmd/avari-server-gate/main.go": `package main

import svc "avari-server-gate/internal/service"

func runServe() {
	_ = svc.NewAWGSplitObserver()
	_ = svc.NewCredentialService(nil, nil)
}
`,
		"internal/service/facade.go": `package service

import cascade "avari-server-gate/internal/cascade"

func NewAWGSplitObserver() *cascade.AWGSplitObserver {
	return cascade.NewAWGSplitObserver()
}

func badWire() {
	NewCredentialService(nil, nil)
}
`,
		"internal/service/facade_credential.go": `package service

import credential "avari-server-gate/internal/credential"

func NewCredentialService(store *credential.CredentialStore, adapters *credential.CredentialAdapters) *credential.CredentialService {
	return credential.NewCredentialService(store, adapters)
}
`,
		"internal/credential/credential_service.go": `package credential

func NewSystemCredentialService() *CredentialService {
	return NewCredentialService(nil, nil)
}

func NewCredentialService(store *CredentialStore, adapters *CredentialAdapters) *CredentialService {
	return nil
}
`,
		"internal/transport/http/server.go": `package http

import svc "avari-server-gate/internal/service"

type local struct{}

func (local) NewCredentialService() {}

func NewServer() {
	_ = svc.NewAWGSplitObserver()
	_ = svc.NewUsageCollector("", nil, nil, svc.DefaultCredentialNodeConfig())
	var l local
	l.NewCredentialService()
}
`,
	}
	for rel, content := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	calls, err := ScanWireUpCallSites(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range calls {
		if call.Package == "internal/transport/http" && call.Function == "NewCredentialService" {
			t.Fatalf("selector on local value was falsely treated as wiring: %+v", call)
		}
	}
	violations := CheckWireUpCallSites(calls)
	if len(violations) != 3 {
		t.Fatalf("synthetic wiring violations = %+v, want 3 (HTTP split, HTTP usage, service badWire)", violations)
	}
	seen := map[string]bool{}
	for _, violation := range violations {
		if violation.Package == ModulePath+"/internal/transport/http" {
			seen["http"] = true
		}
		if violation.Package == ModulePath+"/internal/service" {
			seen["service"] = true
		}
	}
	if !seen["http"] || !seen["service"] {
		t.Fatalf("missing expected violation packages: %+v", violations)
	}
}
