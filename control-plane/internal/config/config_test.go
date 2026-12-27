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
