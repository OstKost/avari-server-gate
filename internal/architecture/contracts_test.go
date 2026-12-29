package architecture_test

import (
	"testing"

	"avari-server-gate/internal/credential"
	"avari-server-gate/internal/protocol/awg"
	"avari-server-gate/internal/protocol/hysteria"
)

func TestCredentialNodeDefaultsMatchProtocolContracts(t *testing.T) {
	cfg := credential.DefaultCredentialNodeConfig()
	if cfg.HysteriaAuthURL != hysteria.SlaveHysteriaAuthURL {
		t.Fatalf("credential Hysteria auth URL = %q, protocol contract = %q", cfg.HysteriaAuthURL, hysteria.SlaveHysteriaAuthURL)
	}
	if cfg.AWGConfigPath != awg.DefaultAWGServerConfig {
		t.Fatalf("credential AWG config path = %q, protocol contract = %q", cfg.AWGConfigPath, awg.DefaultAWGServerConfig)
	}
	if cfg.AWGPort != awg.DefaultAWGPort {
		t.Fatalf("credential AWG port = %d, protocol contract = %d", cfg.AWGPort, awg.DefaultAWGPort)
	}
}
