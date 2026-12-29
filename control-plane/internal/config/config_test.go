package config

import (
	"os"
	"testing"
)

func TestDefaultPublicOrigins(t *testing.T) {
	cfg := Default()
	if cfg.PublicBaseURL != "https://cp.avari.dev" {
		t.Fatalf("public_base_url = %q, want cp.avari.dev for WebAuthn", cfg.PublicBaseURL)
	}
	if cfg.WebAuthnRPID != "cp.avari.dev" || cfg.WebAuthnRPName != "Avari Keys" {
		t.Fatalf("webauthn = (%q, %q)", cfg.WebAuthnRPID, cfg.WebAuthnRPName)
	}
	allowed := map[string]bool{}
	for _, origin := range cfg.AllowedOrigins {
		allowed[origin] = true
	}
	for _, origin := range []string{"https://keys.avari.dev", "https://cp.avari.dev"} {
		if !allowed[origin] {
			t.Fatalf("allowed_origins missing %s: %v", origin, cfg.AllowedOrigins)
		}
	}
}

func TestDefaultProfileQuotas(t *testing.T) {
	cfg := Default()
	if cfg.Settings.MaxActiveProfiles != 99 || cfg.Settings.MaxPerProtocol != 99 {
		t.Fatalf("user quotas = %d/%d, want 99/99", cfg.Settings.MaxActiveProfiles, cfg.Settings.MaxPerProtocol)
	}
	if cfg.Settings.AdminMaxActiveProfiles != 99 || cfg.Settings.AdminMaxPerProtocol != 99 {
		t.Fatalf("admin quotas = %d/%d, want 99/99", cfg.Settings.AdminMaxActiveProfiles, cfg.Settings.AdminMaxPerProtocol)
	}
}

func writeConfigFile(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	jwtPath := dir + "/jwt.key"
	if err := os.WriteFile(jwtPath, []byte("EXAMPLE_ONLY_JWT_KEY_FOR_TESTS_0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := dir + "/config.yaml"
	if err := os.WriteFile(path, []byte("jwt_key_file: "+jwtPath+"\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadJumpFallbackConfig(t *testing.T) {
	path := writeConfigFile(t, `
ssh_jump:
  host: 192.0.2.40
  key_file: /etc/avari-control-plane/ssh/jump.key
  host_key_pin: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEXAMPLEONLYREPLACEJUMPKEYPIN000000000000000 example"
gate:
  use_jump_fallback: true
diagnostics:
  probe_fallback:
    enabled: true
    id: m1nas
    vantage_kind: ru
    timeout_ms: 2000
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SSHJump.Port != 22 || cfg.SSHJump.User != "avari-cp" || cfg.SSHJump.ConnectTimeoutMS != 3000 {
		t.Fatalf("jump defaults = %+v", cfg.SSHJump)
	}
	if !cfg.Gate.UseJumpFallback || !cfg.Diagnostics.ProbeFallback.Enabled {
		t.Fatalf("fallback flags = gate:%v diag:%+v", cfg.Gate.UseJumpFallback, cfg.Diagnostics.ProbeFallback)
	}
	if cfg.Diagnostics.ProbeFallback.ID != "m1nas" || cfg.Diagnostics.ProbeFallback.VantageKind != "ru" || cfg.Diagnostics.ProbeFallback.TimeoutMS != 2000 {
		t.Fatalf("probe fallback = %+v", cfg.Diagnostics.ProbeFallback)
	}
}

func TestLoadProbeFallbackDefaultsAndMissingJump(t *testing.T) {
	path := writeConfigFile(t, `
diagnostics:
  timeout_ms: 1700
  probe_fallback:
    enabled: true
`)
	if _, err := Load(path); err == nil {
		t.Fatal("expected error when probe_fallback enabled without ssh_jump")
	}
	path = writeConfigFile(t, `
ssh_jump:
  host: 192.0.2.40
  key_file: /etc/avari-control-plane/ssh/jump.key
  host_key_pin: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEXAMPLEONLYREPLACEJUMPKEYPIN000000000000000 example"
diagnostics:
  timeout_ms: 1700
  probe_fallback:
    enabled: true
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	pf := cfg.Diagnostics.ProbeFallback
	if pf.ID != "m1nas" || pf.VantageKind != "ru" || pf.TimeoutMS != 1700 {
		t.Fatalf("probe fallback defaults = %+v", pf)
	}
	// Disabled fallback does not require ssh_jump.
	path = writeConfigFile(t, `diagnostics:
  probe_fallback:
    enabled: false
`)
	if _, err := Load(path); err != nil {
		t.Fatalf("disabled fallback should load: %v", err)
	}
}

func TestHealthThresholdDefaultsAndValidation(t *testing.T) {
	cfg := Default()
	if cfg.Gate.HealthFailureThreshold != 3 || cfg.Gate.HealthSuccessThreshold != 2 {
		t.Fatalf("health thresholds = %d/%d, want 3/2", cfg.Gate.HealthFailureThreshold, cfg.Gate.HealthSuccessThreshold)
	}
	path := writeConfigFile(t, `
gate:
  use_jump_fallback: false
`)
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Gate.HealthFailureThreshold != 3 || loaded.Gate.HealthSuccessThreshold != 2 {
		t.Fatalf("loaded defaults = %d/%d, want 3/2", loaded.Gate.HealthFailureThreshold, loaded.Gate.HealthSuccessThreshold)
	}

	path = writeConfigFile(t, `
gate:
  health_failure_threshold: 5
  health_success_threshold: 4
`)
	loaded, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Gate.HealthFailureThreshold != 5 || loaded.Gate.HealthSuccessThreshold != 4 {
		t.Fatalf("loaded thresholds = %d/%d, want 5/4", loaded.Gate.HealthFailureThreshold, loaded.Gate.HealthSuccessThreshold)
	}

	for _, body := range []string{
		"gate:\n  health_failure_threshold: 0\n",
		"gate:\n  health_failure_threshold: -1\n",
		"gate:\n  health_success_threshold: 0\n",
		"gate:\n  health_success_threshold: -2\n",
	} {
		if _, err := Load(writeConfigFile(t, body)); err == nil {
			t.Fatalf("expected validation error for config:\n%s", body)
		}
	}
}
