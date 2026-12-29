package hysteria

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestHysteriaHookPreservesConfig(t *testing.T) {
	dir := t.TempDir()
	cert := filepath.Join(dir, "cert")
	key := filepath.Join(dir, "key")
	path := filepath.Join(dir, "config.yaml")
	for _, p := range []string{cert, key} {
		if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	initial := "listen: :443\ntls:\n  cert: " + cert + "\n  key: " + key + "\n  sniGuard: strict\nauth:\n  type: password\n  password: old\nmasquerade:\n  type: proxy\n  proxy:\n    url: https://example.test\n    rewriteHost: true\nextra: keep\n"
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	c := &SystemHysteriaController{ConfigPath: path}
	cfg := &HysteriaConfig{Port: 443, AuthType: "http", AuthURL: SlaveHysteriaAuthURL, CertPath: cert, KeyPath: key}
	if err := c.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveConfig(&HysteriaConfig{Port: 443}); err != nil {
		t.Fatal(err)
	}
	got, err := c.GetConfig()
	if err != nil || got.AuthType != "http" || got.AuthURL != SlaveHysteriaAuthURL || got.MasqueradeURL != "https://example.test" {
		t.Fatalf("config: %+v %v", got, err)
	}
	doc := readHysteriaYAML(t, path)
	auth := doc["auth"].(map[string]any)
	if auth["type"] != "http" || auth["url"] != nil || auth["http"].(map[string]any)["url"] != SlaveHysteriaAuthURL {
		t.Fatalf("HTTP auth was not written canonically: %#v", auth)
	}
	tlsConfig := doc["tls"].(map[string]any)
	if tlsConfig["cert"] != cert || tlsConfig["key"] != key || tlsConfig["sniGuard"] != "strict" {
		t.Fatalf("TLS config was overwritten: %#v", tlsConfig)
	}
	masquerade := doc["masquerade"].(map[string]any)["proxy"].(map[string]any)
	if masquerade["url"] != "https://example.test" || masquerade["rewriteHost"] != true || doc["extra"] != "keep" {
		t.Fatalf("unrelated config was overwritten: %#v", doc)
	}
	if err := c.SaveConfig(&HysteriaConfig{Port: 443, AuthType: "http", AuthURL: "http://outside.test"}); err == nil {
		t.Fatal("unsafe hook accepted")
	}
}

func TestHysteriaInitialHTTPAuthUsesCanonicalSchema(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
	for _, path := range []string{cert, key} {
		if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(dir, "config.yaml")
	controller := &SystemHysteriaController{ConfigPath: configPath}
	if err := controller.SaveConfig(&HysteriaConfig{Port: 7443, AuthType: "http", AuthURL: SlaveHysteriaAuthURL, CertPath: cert, KeyPath: key}); err != nil {
		t.Fatal(err)
	}
	doc := readHysteriaYAML(t, configPath)
	auth := doc["auth"].(map[string]any)
	if auth["type"] != "http" || auth["url"] != nil || auth["http"].(map[string]any)["url"] != SlaveHysteriaAuthURL {
		t.Fatalf("initial HTTP auth is not canonical: %#v", auth)
	}
	if doc["listen"] != ":7443" {
		t.Fatalf("listen changed: %#v", doc["listen"])
	}
	tlsConfig := doc["tls"].(map[string]any)
	if tlsConfig["cert"] != cert || tlsConfig["key"] != key {
		t.Fatalf("initial TLS config mismatch: %#v", tlsConfig)
	}
}

func TestHysteriaReapplyMigratesLegacyHTTPAuthAndPreservesFields(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "legacy.crt"), filepath.Join(dir, "legacy.key")
	for _, path := range []string{cert, key} {
		if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(dir, "config.yaml")
	legacy := fmt.Sprintf("listen: :8443\ntls:\n  cert: %q\n  key: %q\n  sniGuard: strict\nauth:\n  type: http\n  url: %q\nmasquerade:\n  type: proxy\n  proxy:\n    url: https://masquerade.example.test\n    rewriteHost: false\nextra: keep\n", cert, key, SlaveHysteriaAuthURL)
	if err := os.WriteFile(configPath, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	controller := &SystemHysteriaController{ConfigPath: configPath}
	legacyRead, err := controller.GetConfig()
	if err != nil || legacyRead.AuthType != "http" || legacyRead.AuthURL != SlaveHysteriaAuthURL {
		t.Fatalf("legacy auth.url was not readable: config=%+v err=%v", legacyRead, err)
	}
	if err := controller.SaveConfig(&HysteriaConfig{Port: 7443}); err != nil {
		t.Fatal(err)
	}
	got, err := controller.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.AuthType != "http" || got.AuthURL != SlaveHysteriaAuthURL || got.Port != 7443 || got.CertPath != cert || got.KeyPath != key || got.MasqueradeURL != "https://masquerade.example.test" {
		t.Fatalf("legacy reapply lost settings: %+v", got)
	}
	doc := readHysteriaYAML(t, configPath)
	auth := doc["auth"].(map[string]any)
	if auth["type"] != "http" || auth["url"] != nil || auth["http"].(map[string]any)["url"] != SlaveHysteriaAuthURL {
		t.Fatalf("legacy HTTP auth did not migrate to canonical form: %#v", auth)
	}
	tlsConfig := doc["tls"].(map[string]any)
	if tlsConfig["cert"] != cert || tlsConfig["key"] != key || tlsConfig["sniGuard"] != "strict" {
		t.Fatalf("TLS fields changed: %#v", tlsConfig)
	}
	proxy := doc["masquerade"].(map[string]any)["proxy"].(map[string]any)
	if proxy["url"] != "https://masquerade.example.test" || proxy["rewriteHost"] != false || doc["extra"] != "keep" {
		t.Fatalf("other fields changed: %#v", doc)
	}
}

func TestHysteriaPasswordAuthRemainsPasswordOnReapply(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
	for _, path := range []string{cert, key} {
		if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(dir, "config.yaml")
	controller := &SystemHysteriaController{ConfigPath: configPath}
	if err := controller.SaveConfig(&HysteriaConfig{Port: 443, Password: "single-secret", CertPath: cert, KeyPath: key}); err != nil {
		t.Fatal(err)
	}
	if err := controller.SaveConfig(&HysteriaConfig{Port: 443}); err != nil {
		t.Fatal(err)
	}
	doc := readHysteriaYAML(t, configPath)
	auth := doc["auth"].(map[string]any)
	if auth["type"] != "password" || auth["password"] != "single-secret" || auth["http"] != nil {
		t.Fatalf("single-password auth changed: %#v", auth)
	}
}

func readHysteriaYAML(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}
