package service

import (
	"crypto/ecdh"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVlessKeyGeneration(t *testing.T) {
	priv, pub, sid, err := GenerateVlessKeys()
	if err != nil {
		t.Fatalf("GenerateVlessKeys failed: %v", err)
	}

	if priv == "" || pub == "" || sid == "" {
		t.Fatalf("empty keys generated: priv=%q, pub=%q, sid=%q", priv, pub, sid)
	}

	// Curve25519 keys are 32 bytes. In base64.RawURLEncoding, len is 43.
	privBytes, err := base64.RawURLEncoding.DecodeString(priv)
	if err != nil {
		t.Fatalf("decode priv failed: %v", err)
	}
	if len(privBytes) != 32 {
		t.Errorf("expected 32 bytes private key, got %d", len(privBytes))
	}

	pubBytes, err := base64.RawURLEncoding.DecodeString(pub)
	if err != nil {
		t.Fatalf("decode pub failed: %v", err)
	}
	if len(pubBytes) != 32 {
		t.Errorf("expected 32 bytes public key, got %d", len(pubBytes))
	}

	// Verify shortId is 8 bytes in hex (16 hex chars)
	sidBytes, err := hex.DecodeString(sid)
	if err != nil {
		t.Fatalf("decode shortId failed: %v", err)
	}
	if len(sidBytes) != 8 {
		t.Errorf("expected 8 bytes shortId, got %d", len(sidBytes))
	}

	// Verify derived public key matches
	derivedPub, err := DerivePublicKeyFromPrivate(priv)
	if err != nil {
		t.Fatalf("DerivePublicKeyFromPrivate failed: %v", err)
	}
	if derivedPub != pub {
		t.Errorf("derived public key %q does not match %q", derivedPub, pub)
	}

	// Verify it loads in ecdh.X25519
	curve := ecdh.X25519()
	k, err := curve.NewPrivateKey(privBytes)
	if err != nil {
		t.Fatalf("ecdh.X25519 NewPrivateKey failed: %v", err)
	}
	if base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()) != pub {
		t.Errorf("ecdh public key mismatch")
	}
}

func TestVlessUUIDGeneration(t *testing.T) {
	uuid1, err := GenerateUUID()
	if err != nil {
		t.Fatalf("GenerateUUID failed: %v", err)
	}
	uuid2, err := GenerateUUID()
	if err != nil {
		t.Fatalf("GenerateUUID 2 failed: %v", err)
	}
	if uuid1 == "" || uuid2 == "" || uuid1 == uuid2 {
		t.Errorf("expected unique non-empty UUIDs: %s, %s", uuid1, uuid2)
	}
	if len(uuid1) != 36 {
		t.Errorf("expected 36 chars UUID, got %d (%s)", len(uuid1), uuid1)
	}
}

func TestVlessSaveAndGetConfig(t *testing.T) {
	tmpDir := t.TempDir()
	confPath := filepath.Join(tmpDir, "config.json")

	fakeXray := filepath.Join(tmpDir, "xray")
	if err := os.WriteFile(fakeXray, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	ctrl := &SystemVlessController{
		BinaryPath:  fakeXray,
		ConfigPath:  confPath,
		ServicePath: filepath.Join(tmpDir, "xray.service"),
		ServiceName: "xray",
	}

	// 1. Save config with auto-generated values
	cfg := &VlessConfig{
		Port: 443,
		SNI:  "dl.google.com",
	}
	if err := ctrl.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}

	// Verify file was created
	if _, err := os.Stat(confPath); err != nil {
		t.Fatalf("config file was not created: %v", err)
	}

	// 2. Read back config
	loaded, err := ctrl.GetConfig()
	if err != nil {
		t.Fatalf("GetConfig failed: %v", err)
	}

	if loaded.Port != 443 {
		t.Errorf("expected port 443, got %d", loaded.Port)
	}
	if loaded.SNI != "dl.google.com" {
		t.Errorf("expected SNI dl.google.com, got %s", loaded.SNI)
	}
	if loaded.UUID == "" {
		t.Errorf("expected auto-generated UUID")
	}
	if loaded.PrivateKey == "" || loaded.PublicKey == "" || loaded.ShortID == "" {
		t.Errorf("expected auto-generated keys: %+v", loaded)
	}
	if loaded.Flow != DefaultVlessFlow {
		t.Errorf("expected flow %s, got %s", DefaultVlessFlow, loaded.Flow)
	}

	// 3. Status check
	status, err := ctrl.GetStatus()
	if err != nil {
		t.Fatalf("GetStatus failed: %v", err)
	}
	if !status.Configured {
		t.Errorf("expected status.Configured = true")
	}
	if status.Port != 443 {
		t.Errorf("expected status.Port = 443, got %d", status.Port)
	}
	if status.PublicKey != loaded.PublicKey {
		t.Errorf("expected status.PublicKey %s, got %s", loaded.PublicKey, status.PublicKey)
	}

	// 4. Export client
	export, err := ctrl.ExportClient("alice", "203.0.113.10")
	if err != nil {
		t.Fatalf("ExportClient failed: %v", err)
	}

	if export.Port != 443 {
		t.Errorf("expected export port 443, got %d", export.Port)
	}
	if export.ServerHost != "203.0.113.10" {
		t.Errorf("expected export server 203.0.113.10, got %s", export.ServerHost)
	}
	if export.UUID != loaded.UUID {
		t.Errorf("expected export UUID %s, got %s", loaded.UUID, export.UUID)
	}

	expectedPrefix := "vless://" + loaded.UUID + "@203.0.113.10:443?security=reality&encryption=none&pbk=" + loaded.PublicKey + "&fp=chrome&sni=dl.google.com&sid=" + loaded.ShortID + "&flow=xtls-rprx-vision#alice"
	if export.URI != expectedPrefix {
		t.Errorf("unexpected URI:\nGot:  %s\nWant: %s", export.URI, expectedPrefix)
	}

	if !strings.Contains(export.ConfigJSON, `"protocol_type": "vless"`) {
		t.Errorf("ConfigJSON missing protocol_type: %s", export.ConfigJSON)
	}
}

func writeFakeXrayVersion(t *testing.T, dir, output string) string {
	t.Helper()
	path := filepath.Join(dir, "xray")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' %q\n", output)
	if err := os.WriteFile(path, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestVlessXrayCompatibilityMatrix(t *testing.T) {
	accepted := []string{
		"Xray 25.10.15 (Xray, Penetrates Everything.) b69a376 (go1.25.3 linux/amd64)",
		"Xray 26.11.9 (Xray, Penetrates Everything.) 676eaf6 (go1.27.3 linux/amd64)",
	}
	for _, output := range accepted {
		version, err := parseVlessXrayVersion(output)
		if err != nil {
			t.Fatalf("parse %q: %v", output, err)
		}
		if err := checkVlessXrayCompatibility(output); err != nil {
			t.Fatalf("verified version %s rejected: %v", version, err)
		}
	}
	if _, err := parseVlessXrayVersion("not an xray release"); err == nil {
		t.Fatal("unparseable version accepted")
	}
	err := checkVlessXrayCompatibility("Xray 27.1.0 (Xray, Penetrates Everything.) deadbeef")
	if err == nil {
		t.Fatal("unverified Xray version accepted")
	}
	for _, want := range []string{"v27.1.0", "v25.10.15", "v26.11.9", "--version v26.11.9"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err, want)
		}
	}
}

func TestVlessInstallPinsVerifiedXrayVersion(t *testing.T) {
	command := vlessXrayInstallCommand()
	if !strings.HasSuffix(command, "install --version v26.11.9") {
		t.Fatalf("install command is not pinned: %q", command)
	}
	if strings.Contains(command, "--beta") {
		t.Fatalf("install command may not use prerelease: %q", command)
	}
}

func TestVlessInstallChecksInstalledXrayVersion(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		output  string
		wantErr bool
	}{
		{name: "legacy", output: "Xray 25.10.15 (Xray, Penetrates Everything.) b69a376"},
		{name: "pinned", output: "Xray 26.11.9 (Xray, Penetrates Everything.) 676eaf6"},
		{name: "unverified", output: "Xray 27.1.0 (Xray, Penetrates Everything.) deadbeef", wantErr: true},
		{name: "unparseable", output: "unknown build", wantErr: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			binary := writeFakeXrayVersion(t, dir, testCase.output)
			c := &SystemVlessController{
				BinaryPath:          binary,
				ConfigPath:          filepath.Join(dir, "config.json"),
				LegacyConfigPath:    filepath.Join(dir, "legacy.json"),
				ServicePath:         filepath.Join(dir, "xray.service"),
				ServiceName:         "xray",
				recoveryLockTimeout: 200 * time.Millisecond,
			}
			err := c.Install()
			if testCase.wantErr && err == nil {
				t.Fatal("Install accepted incompatible Xray")
			}
			if !testCase.wantErr && err != nil {
				t.Fatalf("Install rejected verified Xray: %v", err)
			}
			if testCase.wantErr && err != nil && !strings.Contains(err.Error(), "compatibility matrix") && !strings.Contains(err.Error(), "cannot determine Xray version") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
