package service

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"
)

// CredentialCommandRunner is the injected command abstraction used by node
// adapters. Tests supply a fake implementation; production uses exec.
type CredentialCommandRunner interface {
	Run(ctx context.Context, stdin, name string, args ...string) (string, error)
}

type execCredentialCommandRunner struct{}

func (execCredentialCommandRunner) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return out, fmt.Errorf("%w: %s", err, msg)
		}
		return out, err
	}
	return out, nil
}

// CredentialAdapter applies one protocol/route credential to the node and
// renders the ready-to-use client profile from node/local secrets.
type CredentialAdapter interface {
	Apply(ctx context.Context, rec credentialRecord, previous *credentialRecord) error
	Remove(ctx context.Context, rec credentialRecord) error
	RenderSecret(rec credentialRecord, format ProfileFormat) (*SecretResponse, error)
}

type credentialAdapterKey struct {
	protocol CredentialProtocol
	route    CredentialRoute
}

func credentialAdapterKeyOf(protocol CredentialProtocol, route CredentialRoute) credentialAdapterKey {
	return credentialAdapterKey{protocol: protocol, route: route}
}

type CredentialAdapters struct {
	adapters map[credentialAdapterKey]CredentialAdapter
}

func (a *CredentialAdapters) Lookup(protocol CredentialProtocol, route CredentialRoute) (CredentialAdapter, bool) {
	if a == nil || a.adapters == nil {
		return nil, false
	}
	adapter, ok := a.adapters[credentialAdapterKeyOf(protocol, route)]
	return adapter, ok
}

func (a *CredentialAdapters) Register(protocol CredentialProtocol, route CredentialRoute, adapter CredentialAdapter) {
	if a.adapters == nil {
		a.adapters = make(map[credentialAdapterKey]CredentialAdapter)
	}
	a.adapters[credentialAdapterKeyOf(protocol, route)] = adapter
}

// CredentialNodeConfig describes the local node paths/endpoints used by the
// adapters and profile renderers. Defaults follow the launch layout; tests may
// override paths/ports and inject a fake command runner.
type CredentialNodeConfig struct {
	Domain string

	MieruDirectPath  string
	MieruDirectPort  int
	MieruCascadePath string
	MieruCascadePort int
	MieruCascadeSock string

	HysteriaDir         string
	HysteriaDirectFile  string
	HysteriaCascadeFile string
	HysteriaServiceFile string
	HysteriaDirectPort  int
	HysteriaCascadePort int
	HysteriaServicePort int
	HysteriaAuthURL     string
	HysteriaDirectUnit  string
	HysteriaCascadeUnit string
	HysteriaServiceUnit string
	HysteriaCertPath    string
	HysteriaKeyPath     string

	AWGConfigPath string
	AWGInterface  string
	AWGPort       int
	AWGDNS        string
	AWGMTU        int
}

func DefaultCredentialNodeConfig() CredentialNodeConfig {
	return CredentialNodeConfig{
		Domain:              "localhost",
		MieruDirectPath:     "/etc/mita/server_config.json",
		MieruDirectPort:     28443,
		MieruCascadePath:    "/etc/avari-cascade/mieru-cascade/server_config.json",
		MieruCascadePort:    28500,
		MieruCascadeSock:    "/run/avari-mieru-cascade/mita.sock",
		HysteriaDir:         "/etc/avari-cascade/hysteria",
		HysteriaDirectFile:  "direct.yaml",
		HysteriaCascadeFile: "cascade-target.yaml",
		HysteriaServiceFile: "service.yaml",
		HysteriaDirectPort:  8443,
		HysteriaCascadePort: 8450,
		HysteriaServicePort: 8461,
		HysteriaAuthURL:     SlaveHysteriaAuthURL,
		HysteriaDirectUnit:  "avari-hysteria-direct",
		HysteriaCascadeUnit: "avari-hysteria-cascade",
		HysteriaServiceUnit: "avari-hysteria-service",
		HysteriaCertPath:    "/etc/avari-cascade/tls/node/fullchain.pem",
		HysteriaKeyPath:     "/etc/avari-cascade/tls/node/key.pem",
		AWGConfigPath:       DefaultAWGServerConfig,
		AWGInterface:        "awg0",
		AWGPort:             DefaultAWGPort,
		AWGDNS:              "1.1.1.1",
		AWGMTU:              1280,
	}
}

func (c CredentialNodeConfig) withDefaults() CredentialNodeConfig {
	d := DefaultCredentialNodeConfig()
	if c.Domain == "" {
		c.Domain = d.Domain
	}
	if c.MieruDirectPath == "" {
		c.MieruDirectPath = d.MieruDirectPath
	}
	if c.MieruDirectPort <= 0 {
		c.MieruDirectPort = d.MieruDirectPort
	}
	if c.MieruCascadePath == "" {
		c.MieruCascadePath = d.MieruCascadePath
	}
	if c.MieruCascadePort <= 0 {
		c.MieruCascadePort = d.MieruCascadePort
	}
	if c.MieruCascadeSock == "" {
		c.MieruCascadeSock = d.MieruCascadeSock
	}
	if c.HysteriaDir == "" {
		c.HysteriaDir = d.HysteriaDir
	}
	if c.HysteriaDirectFile == "" {
		c.HysteriaDirectFile = d.HysteriaDirectFile
	}
	if c.HysteriaCascadeFile == "" {
		c.HysteriaCascadeFile = d.HysteriaCascadeFile
	}
	if c.HysteriaServiceFile == "" {
		c.HysteriaServiceFile = d.HysteriaServiceFile
	}
	if c.HysteriaDirectPort <= 0 {
		c.HysteriaDirectPort = d.HysteriaDirectPort
	}
	if c.HysteriaCascadePort <= 0 {
		c.HysteriaCascadePort = d.HysteriaCascadePort
	}
	if c.HysteriaServicePort <= 0 {
		c.HysteriaServicePort = d.HysteriaServicePort
	}
	if c.HysteriaAuthURL == "" {
		c.HysteriaAuthURL = d.HysteriaAuthURL
	}
	if c.HysteriaDirectUnit == "" {
		c.HysteriaDirectUnit = d.HysteriaDirectUnit
	}
	if c.HysteriaCascadeUnit == "" {
		c.HysteriaCascadeUnit = d.HysteriaCascadeUnit
	}
	if c.HysteriaServiceUnit == "" {
		c.HysteriaServiceUnit = d.HysteriaServiceUnit
	}
	if c.HysteriaCertPath == "" {
		c.HysteriaCertPath = d.HysteriaCertPath
	}
	if c.HysteriaKeyPath == "" {
		c.HysteriaKeyPath = d.HysteriaKeyPath
	}
	if c.AWGConfigPath == "" {
		c.AWGConfigPath = d.AWGConfigPath
	}
	if c.AWGInterface == "" {
		c.AWGInterface = d.AWGInterface
	}
	if c.AWGPort <= 0 {
		c.AWGPort = d.AWGPort
	}
	if c.AWGDNS == "" {
		c.AWGDNS = d.AWGDNS
	}
	if c.AWGMTU <= 0 {
		c.AWGMTU = d.AWGMTU
	}
	return c
}

func NewSystemCredentialAdapters(cfg CredentialNodeConfig, runner CredentialCommandRunner) *CredentialAdapters {
	cfg = cfg.withDefaults()
	if runner == nil {
		runner = execCredentialCommandRunner{}
	}
	out := &CredentialAdapters{}
	out.Register(CredentialProtocolMieru, CredentialRouteDirect, &MieruCredentialAdapter{
		Path: cfg.MieruDirectPath, Port: cfg.MieruDirectPort, Domain: cfg.Domain, runner: runner,
	})
	out.Register(CredentialProtocolMieru, CredentialRouteCascade, &MieruCredentialAdapter{
		Path: cfg.MieruCascadePath, Port: cfg.MieruCascadePort, Domain: cfg.Domain, Cascade: true,
		CascadeSocket: cfg.MieruCascadeSock, runner: runner,
	})
	out.Register(CredentialProtocolHy2, CredentialRouteDirect, &HysteriaCredentialAdapter{
		cfg: cfg, Route: CredentialRouteDirect, runner: runner,
	})
	out.Register(CredentialProtocolHy2, CredentialRouteCascade, &HysteriaCredentialAdapter{
		cfg: cfg, Route: CredentialRouteCascade, runner: runner,
	})
	out.Register(CredentialProtocolAWG, CredentialRouteDirect, &AWGCredentialAdapter{
		cfg: cfg, Route: CredentialRouteDirect, runner: runner,
	})
	out.Register(CredentialProtocolAWG, CredentialRouteCascade, &AWGCredentialAdapter{
		cfg: cfg, Route: CredentialRouteCascade, runner: runner,
	})
	return out
}

func readCredentialFile(path string) ([]byte, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, false, ErrCredentialStateUnsafe
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, false, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, false, ErrCredentialStateUnsafe
	}
	data, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil {
		return nil, false, err
	}
	if len(data) > 1<<20 {
		return nil, false, errors.New("file exceeds size limit")
	}
	return data, true, nil
}

func writeCredentialFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return ErrCredentialStateUnsafe
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return ErrCredentialStateUnsafe
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := os.CreateTemp(dir, ".avari-credential-*")
	if err != nil {
		return err
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if err := file.Chmod(perm); err != nil {
		file.Close()
		return err
	}
	if err := writeAll(file, data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func restoreCredentialFile(path string, old []byte, existed bool) error {
	if existed {
		return writeCredentialFileAtomic(path, old, 0600)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func generatedCredentialUsername(credentialID string) string {
	compact := strings.ReplaceAll(credentialID, "-", "")
	if len(compact) > 12 {
		compact = compact[:12]
	}
	if compact == "" {
		compact = "cred"
	}
	return "u-" + strings.ToLower(compact)
}

func credentialUsername(rec credentialRecord) string {
	if rec.Spec.Username != "" {
		return rec.Spec.Username
	}
	return generatedCredentialUsername(rec.CredentialID)
}

func credentialRouteLabel(route CredentialRoute) string {
	if route == CredentialRouteCascade {
		return "cascade"
	}
	return "direct"
}

// --- Mieru direct/cascade adapter ---

type MieruCredentialAdapter struct {
	Path          string
	Port          int
	Domain        string
	Cascade       bool
	CascadeSocket string
	runner        CredentialCommandRunner
}

func (a *MieruCredentialAdapter) commandRunner() CredentialCommandRunner {
	if a.runner != nil {
		return a.runner
	}
	return execCredentialCommandRunner{}
}

func (a *MieruCredentialAdapter) runApply(ctx context.Context) error {
	if a.Cascade {
		sock := a.CascadeSocket
		if sock == "" {
			sock = DefaultCredentialNodeConfig().MieruCascadeSock
		}
		_, err := a.commandRunner().Run(ctx, "", "env", "MITA_UDS_PATH="+sock, "mita", "replace", "config", a.Path)
		return err
	}
	_, err := a.commandRunner().Run(ctx, "", "mita", "replace", "config", a.Path)
	return err
}

func (a *MieruCredentialAdapter) loadDoc() (map[string]any, bool, []byte, error) {
	data, existed, err := readCredentialFile(a.Path)
	if err != nil {
		return nil, false, nil, err
	}
	if !existed {
		doc := map[string]any{
			"portBindings": []any{map[string]any{"port": a.Port, "protocol": "TCP"}},
			"users":        []any{},
			"loggingLevel": "INFO",
			"mtu":          1400,
		}
		return doc, false, nil, nil
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil || doc == nil {
		return nil, true, data, errors.New("cannot parse Mieru server config")
	}
	if _, ok := doc["users"]; !ok {
		doc["users"] = []any{}
	}
	return doc, true, data, nil
}

func mieruUsers(doc map[string]any) ([]any, error) {
	raw, ok := doc["users"]
	if !ok || raw == nil {
		return []any{}, nil
	}
	users, ok := raw.([]any)
	if !ok {
		return nil, errors.New("invalid Mieru users array")
	}
	return users, nil
}

func mieruUserName(entry any) string {
	obj, ok := entry.(map[string]any)
	if !ok {
		return ""
	}
	name, _ := obj["name"].(string)
	return name
}

func (a *MieruCredentialAdapter) setUser(username, password string) ([]byte, []byte, bool, error) {
	doc, existed, oldBytes, err := a.loadDoc()
	if err != nil {
		return nil, nil, false, err
	}
	users, err := mieruUsers(doc)
	if err != nil {
		return nil, nil, false, err
	}
	replaced := false
	for i, entry := range users {
		if mieruUserName(entry) == username {
			users[i] = map[string]any{"name": username, "password": password}
			replaced = true
			break
		}
	}
	if !replaced {
		users = append(users, map[string]any{"name": username, "password": password})
	}
	doc["users"] = users
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, nil, false, err
	}
	data = append(data, '\n')
	if err := writeCredentialFileAtomic(a.Path, data, 0600); err != nil {
		return nil, nil, false, err
	}
	return oldBytes, data, existed, nil
}

func (a *MieruCredentialAdapter) Apply(ctx context.Context, rec credentialRecord, previous *credentialRecord) error {
	username := credentialUsername(rec)
	if rec.Secret.Password == "" {
		return ErrCredentialApplyFailed
	}
	oldBytes, _, existed, err := a.setUser(username, rec.Secret.Password)
	if err != nil {
		return fmt.Errorf("%w: mieru config update failed", ErrCredentialApplyFailed)
	}
	if err := a.runApply(ctx); err != nil {
		_ = restoreCredentialFile(a.Path, oldBytes, existed)
		_ = a.runApply(ctx)
		return fmt.Errorf("%w: mita replace config failed", ErrCredentialApplyFailed)
	}
	return nil
}

func (a *MieruCredentialAdapter) Remove(ctx context.Context, rec credentialRecord) error {
	username := credentialUsername(rec)
	doc, existed, oldBytes, err := a.loadDoc()
	if err != nil {
		return fmt.Errorf("%w: mieru config read failed", ErrCredentialApplyFailed)
	}
	if !existed {
		return nil
	}
	users, err := mieruUsers(doc)
	if err != nil {
		return fmt.Errorf("%w: mieru users invalid", ErrCredentialApplyFailed)
	}
	out := make([]any, 0, len(users))
	removed := false
	for _, entry := range users {
		if mieruUserName(entry) == username {
			removed = true
			continue
		}
		out = append(out, entry)
	}
	if !removed {
		return nil
	}
	doc["users"] = out
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: mieru config encode failed", ErrCredentialApplyFailed)
	}
	data = append(data, '\n')
	if err := writeCredentialFileAtomic(a.Path, data, 0600); err != nil {
		return fmt.Errorf("%w: mieru config write failed", ErrCredentialApplyFailed)
	}
	if err := a.runApply(ctx); err != nil {
		_ = restoreCredentialFile(a.Path, oldBytes, true)
		_ = a.runApply(ctx)
		return fmt.Errorf("%w: mita replace config failed", ErrCredentialApplyFailed)
	}
	verify, _, err := readCredentialFile(a.Path)
	if err != nil {
		_ = restoreCredentialFile(a.Path, oldBytes, true)
		_ = a.runApply(ctx)
		return fmt.Errorf("%w: mieru config verification failed", ErrCredentialApplyFailed)
	}
	var check map[string]any
	if err := json.Unmarshal(verify, &check); err != nil {
		return fmt.Errorf("%w: mieru config verification failed", ErrCredentialApplyFailed)
	}
	verifyUsers, err := mieruUsers(check)
	if err != nil {
		return fmt.Errorf("%w: mieru config verification failed", ErrCredentialApplyFailed)
	}
	for _, entry := range verifyUsers {
		if mieruUserName(entry) == username {
			return fmt.Errorf("%w: mieru user is still present", ErrCredentialApplyFailed)
		}
	}
	return nil
}

func (a *MieruCredentialAdapter) RenderSecret(rec credentialRecord, format ProfileFormat) (*SecretResponse, error) {
	if format == "" {
		format = ProfileFormatMieruJSON
	}
	if format != ProfileFormatMieruJSON {
		return nil, fmt.Errorf("%w: format is not compatible with mieru", ErrCredentialInvalid)
	}
	port := a.Port
	if port <= 0 {
		port = DefaultCredentialNodeConfig().MieruDirectPort
	}
	domain := a.Domain
	if domain == "" {
		domain = "localhost"
	}
	payload, err := json.MarshalIndent(map[string]any{
		"server":      domain,
		"server_port": port,
		"transport":   "TCP",
		"username":    credentialUsername(rec),
		"password":    rec.Secret.Password,
	}, "", "  ")
	if err != nil {
		return nil, ErrCredentialApplyFailed
	}
	return &SecretResponse{Format: format, ContentType: "application/json", Payload: string(payload) + "\n"}, nil
}

// --- Hysteria 2 adapter (Gate-owned loopback HTTP auth endpoint) ---

type HysteriaCredentialAdapter struct {
	cfg    CredentialNodeConfig
	Route  CredentialRoute
	runner CredentialCommandRunner
}

func (a *HysteriaCredentialAdapter) commandRunner() CredentialCommandRunner {
	if a.runner != nil {
		return a.runner
	}
	return execCredentialCommandRunner{}
}

func (a *HysteriaCredentialAdapter) targetFile() string {
	if a.Route == CredentialRouteCascade {
		return filepath.Join(a.cfg.HysteriaDir, a.cfg.HysteriaCascadeFile)
	}
	return filepath.Join(a.cfg.HysteriaDir, a.cfg.HysteriaDirectFile)
}

type hysteriaSnapshot struct {
	path    string
	old     []byte
	existed bool
	unit    string
}

func hysteriaAsMap(doc map[string]any, key string) map[string]any {
	if doc == nil {
		return map[string]any{}
	}
	if m, ok := doc[key].(map[string]any); ok && m != nil {
		return m
	}
	m := map[string]any{}
	doc[key] = m
	return m
}

func (a *HysteriaCredentialAdapter) configFor(file string, port int) ([]byte, error) {
	data, existed, err := readCredentialFile(file)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if existed {
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return nil, errors.New("cannot parse Hysteria config")
		}
		if doc == nil {
			doc = map[string]any{}
		}
	} else {
		doc = map[string]any{
			"listen": fmt.Sprintf(":%d", port),
			"tls":    map[string]any{"cert": a.cfg.HysteriaCertPath, "key": a.cfg.HysteriaKeyPath},
		}
	}
	if _, ok := doc["listen"]; !ok {
		doc["listen"] = fmt.Sprintf(":%d", port)
	}
	if _, ok := doc["tls"]; !ok {
		doc["tls"] = map[string]any{"cert": a.cfg.HysteriaCertPath, "key": a.cfg.HysteriaKeyPath}
	}
	auth := hysteriaAsMap(doc, "auth")
	delete(auth, "password")
	delete(auth, "url")
	auth["type"] = "http"
	httpCfg := map[string]any{}
	if existing, ok := auth["http"].(map[string]any); ok && existing != nil {
		httpCfg = existing
	}
	httpCfg["url"] = a.cfg.HysteriaAuthURL
	auth["http"] = httpCfg
	doc["auth"] = auth
	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (a *HysteriaCredentialAdapter) syncConfigs(ctx context.Context) error {
	known := []struct {
		file string
		port int
		unit string
	}{
		{filepath.Join(a.cfg.HysteriaDir, a.cfg.HysteriaDirectFile), a.cfg.HysteriaDirectPort, a.cfg.HysteriaDirectUnit},
		{filepath.Join(a.cfg.HysteriaDir, a.cfg.HysteriaCascadeFile), a.cfg.HysteriaCascadePort, a.cfg.HysteriaCascadeUnit},
		{filepath.Join(a.cfg.HysteriaDir, a.cfg.HysteriaServiceFile), a.cfg.HysteriaServicePort, a.cfg.HysteriaServiceUnit},
	}
	target := a.targetFile()
	var snapshots []hysteriaSnapshot
	var units []string
	for _, item := range known {
		isTarget := item.file == target
		old, existed, err := readCredentialFile(item.file)
		if err != nil {
			return err
		}
		if !existed && !isTarget {
			continue
		}
		newData, err := a.configFor(item.file, item.port)
		if err != nil {
			return err
		}
		changed := !existed || !bytes.Equal(old, newData)
		if !changed {
			continue
		}
		if err := writeCredentialFileAtomic(item.file, newData, 0600); err != nil {
			for _, snap := range snapshots {
				_ = restoreCredentialFile(snap.path, snap.old, snap.existed)
			}
			return err
		}
		snapshots = append(snapshots, hysteriaSnapshot{path: item.file, old: old, existed: existed, unit: item.unit})
		if item.unit != "" && !slices.Contains(units, item.unit) {
			units = append(units, item.unit)
		}
	}
	for _, unit := range units {
		if _, err := a.commandRunner().Run(ctx, "", "systemctl", "restart", unit); err != nil {
			for _, snap := range snapshots {
				_ = restoreCredentialFile(snap.path, snap.old, snap.existed)
			}
			for _, unit := range units {
				_, _ = a.commandRunner().Run(ctx, "", "systemctl", "restart", unit)
			}
			return fmt.Errorf("%w: hysteria service restart failed", ErrCredentialApplyFailed)
		}
	}
	return nil
}

func (a *HysteriaCredentialAdapter) Apply(ctx context.Context, rec credentialRecord, previous *credentialRecord) error {
	if err := a.syncConfigs(ctx); err != nil {
		if errors.Is(err, ErrCredentialApplyFailed) {
			return err
		}
		return fmt.Errorf("%w: hysteria config update failed", ErrCredentialApplyFailed)
	}
	return nil
}

func (a *HysteriaCredentialAdapter) Remove(ctx context.Context, rec credentialRecord) error {
	// Tokens live only in the Gate store; invalidating the store record makes
	// the loopback auth endpoint reject the token immediately. Still ensure
	// the listener configuration uses the Gate HTTP auth hook.
	if err := a.syncConfigs(ctx); err != nil {
		if errors.Is(err, ErrCredentialApplyFailed) {
			return err
		}
		return fmt.Errorf("%w: hysteria config update failed", ErrCredentialApplyFailed)
	}
	return nil
}

func (a *HysteriaCredentialAdapter) RenderSecret(rec credentialRecord, format ProfileFormat) (*SecretResponse, error) {
	port := a.cfg.HysteriaDirectPort
	if a.Route == CredentialRouteCascade {
		port = a.cfg.HysteriaCascadePort
	}
	domain := a.cfg.Domain
	if domain == "" {
		domain = "localhost"
	}
	if format == "" {
		format = ProfileFormatHysteria2URI
	}
	token := url.QueryEscape(rec.Secret.Password)
	switch format {
	case ProfileFormatHysteria2URI:
		uri := fmt.Sprintf("hy2://%s@%s:%d/?sni=%s#Avari%%20%s%%20%s", token, domain, port, domain, credentialRouteLabel(a.Route), rec.CredentialID[:8])
		return &SecretResponse{Format: format, ContentType: "text/plain; charset=utf-8", Payload: uri + "\n"}, nil
	case ProfileFormatHysteria2YAML:
		payload := fmt.Sprintf("server: %s:%d\nauth: %q\ntls:\n  sni: %s\n  insecure: false\n", domain, port, rec.Secret.Password, domain)
		return &SecretResponse{Format: format, ContentType: "text/yaml; charset=utf-8", Payload: payload}, nil
	default:
		return nil, fmt.Errorf("%w: format is not compatible with hy2", ErrCredentialInvalid)
	}
}

// --- AmneziaWG direct/cascade adapter ---

type AWGCredentialAdapter struct {
	cfg    CredentialNodeConfig
	Route  CredentialRoute
	runner CredentialCommandRunner
}

func (a *AWGCredentialAdapter) commandRunner() CredentialCommandRunner {
	if a.runner != nil {
		return a.runner
	}
	return execCredentialCommandRunner{}
}

var awgParamNames = []string{
	"Jc", "Jmin", "Jmax", "S1", "S2", "S3", "S4", "H1", "H2", "H3", "H4",
	"I1", "I2", "I3", "I4", "I5", "HeaderProtectionKey", "ContentPaddingAddition",
}

type awgServerInfo struct {
	privateKey string
	publicKey  string
	listenPort int
	params     map[string]string
}

func parseAWGServerInfo(content string) (*awgServerInfo, error) {
	lines := strings.Split(content, "\n")
	inInterface := false
	sawInterface := false
	info := &awgServerInfo{params: map[string]string{}}
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "[") {
			inInterface = strings.EqualFold(line, "[Interface]")
			if inInterface {
				sawInterface = true
			}
			continue
		}
		if !inInterface {
			continue
		}
		left, right, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(left)
		value := strings.TrimSpace(strings.SplitN(right, "#", 2)[0])
		switch key {
		case "PrivateKey":
			info.privateKey = value
		case "ListenPort":
			if port, err := parseIntStrict(value); err == nil {
				info.listenPort = port
			}
		default:
			if slices.Contains(awgParamNames, key) {
				info.params[key] = value
			}
		}
	}
	if !sawInterface || !validAWGKey(info.privateKey) {
		return nil, errors.New("AmneziaWG server config has no valid interface key")
	}
	pub, err := awgPublicKey(info.privateKey)
	if err != nil {
		return nil, err
	}
	info.publicKey = pub
	return info, nil
}

func parseIntStrict(s string) (int, error) {
	n := 0
	if s == "" {
		return 0, errors.New("empty")
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, errors.New("bad int")
		}
		n = n*10 + int(r-'0')
		if n > 1<<30 {
			return 0, errors.New("too large")
		}
	}
	return n, nil
}

func awgPublicKey(privateB64 string) (string, error) {
	raw, err := base64.StdEncoding.Strict().DecodeString(privateB64)
	if err != nil || len(raw) != 32 {
		return "", errors.New("invalid private key")
	}
	priv, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()), nil
}

type awgPeerBlock struct {
	name  string
	pub   string
	start int // inclusive line index of [Peer]
	end   int // exclusive
}

func parseAWGPeerBlocks(lines []string) []awgPeerBlock {
	var out []awgPeerBlock
	for i := 0; i < len(lines); i++ {
		if strings.EqualFold(strings.TrimSpace(lines[i]), "[Peer]") {
			start := i
			j := i + 1
			for j < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[j]), "[") {
				j++
			}
			block := awgPeerBlock{start: start, end: j}
			for k := start + 1; k < j; k++ {
				line := strings.TrimSpace(lines[k])
				left, right, ok := strings.Cut(line, "=")
				if !ok {
					continue
				}
				key := strings.TrimSpace(left)
				val := strings.TrimSpace(strings.SplitN(right, "#", 2)[0])
				if strings.HasPrefix(key, "#_Name") {
					block.name = val
				}
				if key == "PublicKey" {
					block.pub = val
				}
			}
			out = append(out, block)
			i = j - 1
		}
	}
	return out
}

func (a *AWGCredentialAdapter) replacePeer(content string, rec credentialRecord, pub, psk string) (string, string, error) {
	name := credentialUsername(rec)
	ip := rec.Spec.ClientIP
	if ip == "" {
		return "", "", ErrCredentialInvalidSpec
	}
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	blocks := parseAWGPeerBlocks(lines)
	replacement := []string{
		"[Peer]",
		"#_Name = " + name,
		"PublicKey = " + pub,
		"PresharedKey = " + psk,
		"AllowedIPs = " + ip + "/32",
	}
	var oldPub string
	for _, block := range blocks {
		if block.name == name {
			if block.pub != "" {
				oldPub = block.pub
			}
			lines = append(append(append([]string{}, lines[:block.start]...), replacement...), lines[block.end:]...)
			return strings.Join(lines, "\n") + "\n", oldPub, nil
		}
	}
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return content + "\n" + strings.Join(replacement, "\n") + "\n", "", nil
}

func (a *AWGCredentialAdapter) removePeer(content string, name, pub string) (string, bool) {
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	blocks := parseAWGPeerBlocks(lines)
	for i := len(blocks) - 1; i >= 0; i-- {
		block := blocks[i]
		if (name != "" && block.name == name) || (pub != "" && block.pub == pub) {
			lines = append(append([]string{}, lines[:block.start]...), lines[block.end:]...)
			return strings.Join(lines, "\n") + "\n", true
		}
	}
	return content, false
}

func (a *AWGCredentialAdapter) awgSetPeer(ctx context.Context, pub, pskPath, ip string) error {
	_, err := a.commandRunner().Run(ctx, "", "awg", "set", a.cfg.AWGInterface, "peer", pub, "preshared-key", pskPath, "allowed-ips", ip+"/32")
	return err
}

func (a *AWGCredentialAdapter) awgRemovePeer(ctx context.Context, pub string) error {
	_, err := a.commandRunner().Run(ctx, "", "awg", "set", a.cfg.AWGInterface, "peer", pub, "remove")
	return err
}

func (a *AWGCredentialAdapter) writePSKTemp(psk string) (string, func(), error) {
	dir := filepath.Dir(a.cfg.AWGConfigPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", func() {}, err
	}
	f, err := os.CreateTemp(dir, ".awg-psk-*")
	if err != nil {
		return "", func() {}, err
	}
	name := f.Name()
	cleanup := func() { _ = os.Remove(name) }
	if err := f.Chmod(0600); err != nil {
		f.Close()
		cleanup()
		return "", func() {}, err
	}
	if _, err := f.WriteString(psk + "\n"); err != nil {
		f.Close()
		cleanup()
		return "", func() {}, err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return name, cleanup, nil
}

func (a *AWGCredentialAdapter) clientPublic(rec credentialRecord) (string, error) {
	return awgPublicKey(rec.Secret.PrivateKey)
}

func (a *AWGCredentialAdapter) Apply(ctx context.Context, rec credentialRecord, previous *credentialRecord) error {
	if rec.Secret.PrivateKey == "" || rec.Secret.PresharedKey == "" || rec.Spec.ClientIP == "" {
		return ErrCredentialApplyFailed
	}
	data, existed, err := readCredentialFile(a.cfg.AWGConfigPath)
	if err != nil || !existed {
		return fmt.Errorf("%w: AWG server config unavailable", ErrCredentialApplyFailed)
	}
	oldContent := string(data)
	if _, err := parseAWGServerInfo(oldContent); err != nil {
		return fmt.Errorf("%w: AWG server config is invalid", ErrCredentialApplyFailed)
	}
	newPub, err := a.clientPublic(rec)
	if err != nil {
		return fmt.Errorf("%w: invalid AWG client key", ErrCredentialApplyFailed)
	}
	newContent, oldPubInConfig, err := a.replacePeer(oldContent, rec, newPub, rec.Secret.PresharedKey)
	if err != nil {
		return fmt.Errorf("%w: AWG peer update failed", ErrCredentialApplyFailed)
	}
	oldPub := oldPubInConfig
	if oldPub == "" && previous != nil {
		oldPub, _ = a.clientPublic(*previous)
	}
	if err := writeCredentialFileAtomic(a.cfg.AWGConfigPath, []byte(newContent), 0600); err != nil {
		return fmt.Errorf("%w: AWG config write failed", ErrCredentialApplyFailed)
	}
	rollback := func() {
		_ = writeCredentialFileAtomic(a.cfg.AWGConfigPath, data, 0600)
		if oldPub != "" && oldPub != newPub && previous != nil {
			if pskPath, cleanup, err := a.writePSKTemp(previous.Secret.PresharedKey); err == nil {
				_ = a.awgSetPeer(ctx, oldPub, pskPath, previous.Spec.ClientIP)
				cleanup()
			}
		} else if oldPub == "" {
			_ = a.awgRemovePeer(ctx, newPub)
		}
	}
	if oldPub != "" && oldPub != newPub {
		if err := a.awgRemovePeer(ctx, oldPub); err != nil {
			rollback()
			return fmt.Errorf("%w: AWG old peer removal failed", ErrCredentialApplyFailed)
		}
	}
	pskPath, cleanup, err := a.writePSKTemp(rec.Secret.PresharedKey)
	if err != nil {
		rollback()
		return fmt.Errorf("%w: AWG preshared key staging failed", ErrCredentialApplyFailed)
	}
	defer cleanup()
	if err := a.awgSetPeer(ctx, newPub, pskPath, rec.Spec.ClientIP); err != nil {
		rollback()
		return fmt.Errorf("%w: awg set peer failed", ErrCredentialApplyFailed)
	}
	return nil
}

func (a *AWGCredentialAdapter) Remove(ctx context.Context, rec credentialRecord) error {
	data, existed, err := readCredentialFile(a.cfg.AWGConfigPath)
	if err != nil || !existed {
		return fmt.Errorf("%w: AWG server config unavailable", ErrCredentialApplyFailed)
	}
	oldContent := string(data)
	pub, err := a.clientPublic(rec)
	if err != nil {
		return fmt.Errorf("%w: invalid AWG client key", ErrCredentialApplyFailed)
	}
	name := credentialUsername(rec)
	newContent, removedInConfig := a.removePeer(oldContent, name, pub)
	if removedInConfig {
		if err := writeCredentialFileAtomic(a.cfg.AWGConfigPath, []byte(newContent), 0600); err != nil {
			return fmt.Errorf("%w: AWG config write failed", ErrCredentialApplyFailed)
		}
	}
	if err := a.awgRemovePeer(ctx, pub); err != nil {
		_ = writeCredentialFileAtomic(a.cfg.AWGConfigPath, data, 0600)
		return fmt.Errorf("%w: awg set peer remove failed", ErrCredentialApplyFailed)
	}
	liveOut, err := a.commandRunner().Run(ctx, "", "awg", "show", a.cfg.AWGInterface, "peers")
	if err != nil {
		_ = writeCredentialFileAtomic(a.cfg.AWGConfigPath, data, 0600)
		return fmt.Errorf("%w: AWG runtime verification failed", ErrCredentialApplyFailed)
	}
	for _, field := range strings.Fields(liveOut) {
		if field == pub {
			_ = writeCredentialFileAtomic(a.cfg.AWGConfigPath, data, 0600)
			return fmt.Errorf("%w: AWG peer is still present in runtime", ErrCredentialApplyFailed)
		}
	}
	verify, existedVerify, err := readCredentialFile(a.cfg.AWGConfigPath)
	if err == nil && existedVerify {
		blocks := parseAWGPeerBlocks(strings.Split(string(verify), "\n"))
		for _, block := range blocks {
			if block.name == name || block.pub == pub {
				return fmt.Errorf("%w: AWG peer is still present in config", ErrCredentialApplyFailed)
			}
		}
	}
	return nil
}

func (a *AWGCredentialAdapter) RenderSecret(rec credentialRecord, format ProfileFormat) (*SecretResponse, error) {
	if format == "" {
		format = ProfileFormatAWGConf
	}
	if format != ProfileFormatAWGConf {
		return nil, fmt.Errorf("%w: format is not compatible with awg", ErrCredentialInvalid)
	}
	if rec.Secret.PrivateKey == "" || rec.Secret.PresharedKey == "" || rec.Spec.ClientIP == "" {
		return nil, ErrCredentialSecretUnavailable
	}
	data, existed, err := readCredentialFile(a.cfg.AWGConfigPath)
	if err != nil || !existed {
		return nil, ErrCredentialSecretUnavailable
	}
	info, err := parseAWGServerInfo(string(data))
	if err != nil {
		return nil, ErrCredentialSecretUnavailable
	}
	port := info.listenPort
	if port <= 0 {
		port = a.cfg.AWGPort
	}
	domain := a.cfg.Domain
	if domain == "" {
		domain = "localhost"
	}
	var b strings.Builder
	b.WriteString("[Interface]\n")
	b.WriteString("PrivateKey = " + rec.Secret.PrivateKey + "\n")
	b.WriteString("Address = " + rec.Spec.ClientIP + "/32\n")
	b.WriteString("DNS = " + a.cfg.AWGDNS + "\n")
	b.WriteString(fmt.Sprintf("MTU = %d\n", a.cfg.AWGMTU))
	for _, key := range awgParamNames {
		if val, ok := info.params[key]; ok && val != "" {
			b.WriteString(key + " = " + val + "\n")
		}
	}
	b.WriteString("\n[Peer]\n")
	b.WriteString("PublicKey = " + info.publicKey + "\n")
	b.WriteString("PresharedKey = " + rec.Secret.PresharedKey + "\n")
	b.WriteString(fmt.Sprintf("Endpoint = %s:%d\n", domain, port))
	b.WriteString("AllowedIPs = 0.0.0.0/0\n")
	b.WriteString("PersistentKeepalive = 25\n")
	return &SecretResponse{Format: format, ContentType: "text/plain; charset=utf-8", Payload: b.String()}, nil
}

// generateCredentialSecret creates fresh secret material for one credential.
func generateCredentialSecret(protocol CredentialProtocol, clientIP string) (credentialSecret, error) {
	switch protocol {
	case CredentialProtocolMieru, CredentialProtocolHy2:
		raw := make([]byte, 24)
		if _, err := rand.Read(raw); err != nil {
			return credentialSecret{}, err
		}
		return credentialSecret{Password: base64.RawURLEncoding.EncodeToString(raw)}, nil
	case CredentialProtocolAWG:
		privRaw := make([]byte, 32)
		if _, err := rand.Read(privRaw); err != nil {
			return credentialSecret{}, err
		}
		privRaw[0] &= 248
		privRaw[31] &= 127
		privRaw[31] |= 64
		priv, err := ecdh.X25519().NewPrivateKey(privRaw)
		if err != nil {
			return credentialSecret{}, err
		}
		_ = priv
		pskRaw := make([]byte, 32)
		if _, err := rand.Read(pskRaw); err != nil {
			return credentialSecret{}, err
		}
		return credentialSecret{
			PrivateKey:   base64.StdEncoding.EncodeToString(privRaw),
			PresharedKey: base64.StdEncoding.EncodeToString(pskRaw),
		}, nil
	default:
		return credentialSecret{}, ErrCredentialProtocolUnsupport
	}
}
