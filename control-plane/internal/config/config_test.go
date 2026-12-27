package config

import "testing"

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
