package credential

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	filelock "avari-server-gate/internal/platform/lock"
	"avari-server-gate/internal/platform/sys"
	"gopkg.in/yaml.v3"
)

// CredentialCommandRunner is the injected command abstraction used by node
// adapters. Tests supply a fake implementation; production uses sys.ExecRunner.
type CredentialCommandRunner = sys.Runner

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

	// AWGModesMarkerPath gates per-credential AWG cascade modes (split/full).
	// When the marker file exists and the Gate-owned nft set is available, Gate
	// maintains split-client membership; otherwise legacy all-split behavior
	// is preserved and full mode is rejected.
	AWGModesMarkerPath string

	// Qeli integration API (loopback panel) and direct profile defaults.
	QeliAPIURL    string
	QeliTokenFile string
	QeliProfile   string
	QeliPort      int

	// TrustTunnel endpoint files are Gate-owned; the endpoint binary is used
	// only to render ready-to-use client profiles.
	TrustTunnelDir             string
	TrustTunnelVpnFile         string
	TrustTunnelHostsFile       string
	TrustTunnelCredentialsFile string
	TrustTunnelEndpointBin     string
	TrustTunnelPort            int
	TrustTunnelUnit            string
}

func DefaultCredentialNodeConfig() CredentialNodeConfig {
	return CredentialNodeConfig{
		// Domain intentionally has no default: client profiles must never point
		// at localhost. It is set from --node-domain / AVARI_NODE_DOMAIN.
		Domain:                     "",
		MieruDirectPath:            "/etc/mita/server_config.json",
		MieruDirectPort:            28443,
		MieruCascadePath:           "/etc/avari-cascade/mieru-cascade/server_config.json",
		MieruCascadePort:           28500,
		MieruCascadeSock:           "/run/avari-mieru-cascade/mita.sock",
		HysteriaDir:                "/etc/avari-cascade/hysteria",
		HysteriaDirectFile:         "direct.yaml",
		HysteriaCascadeFile:        "cascade-target.yaml",
		HysteriaServiceFile:        "service.yaml",
		HysteriaDirectPort:         8443,
		HysteriaCascadePort:        8450,
		HysteriaServicePort:        8461,
		HysteriaAuthURL:            defaultCredentialHysteriaAuthURL,
		HysteriaDirectUnit:         "avari-hysteria-direct",
		HysteriaCascadeUnit:        "avari-hysteria-cascade",
		HysteriaServiceUnit:        "avari-hysteria-service",
		HysteriaCertPath:           "/etc/avari-cascade/tls/node/fullchain.pem",
		HysteriaKeyPath:            "/etc/avari-cascade/tls/node/key.pem",
		AWGConfigPath:              defaultCredentialAWGServerConfig,
		AWGInterface:               "awg0",
		AWGPort:                    defaultCredentialAWGPort,
		AWGDNS:                     "1.1.1.1",
		AWGMTU:                     1280,
		AWGModesMarkerPath:         DefaultAWGCascadeModesMarkerPath,
		QeliAPIURL:                 "https://127.0.0.1:8080",
		QeliTokenFile:              "/etc/avari-server-gate/qeli-api.token",
		QeliProfile:                "default",
		QeliPort:                   4553,
		TrustTunnelDir:             "/etc/avari-trusttunnel",
		TrustTunnelVpnFile:         "vpn.toml",
		TrustTunnelHostsFile:       "hosts.toml",
		TrustTunnelCredentialsFile: "credentials.toml",
		TrustTunnelEndpointBin:     "/opt/trusttunnel/trusttunnel_endpoint",
		TrustTunnelPort:            8444,
		TrustTunnelUnit:            "avari-trusttunnel",
	}
}

func normalizeCredentialNodeDomain(value string) (string, error) {
	domain := strings.ToLower(strings.TrimSpace(value))
	if domain == "" {
		return "", fmt.Errorf("%w: set --node-domain or AVARI_NODE_DOMAIN", ErrCredentialNodeDomain)
	}
	if domain == "localhost" || strings.HasSuffix(domain, ".localhost") {
		return "", fmt.Errorf("%w: %q is a loopback host", ErrCredentialNodeDomain, value)
	}
	if strings.ContainsAny(domain, " \t\r\n/:@?#[]") {
		return "", fmt.Errorf("%w: %q must be a hostname or IPv4 address without scheme, port or path", ErrCredentialNodeDomain, value)
	}
	if ip := net.ParseIP(domain); ip != nil {
		if ip.To4() == nil {
			return "", fmt.Errorf("%w: %q must be a hostname or IPv4 address", ErrCredentialNodeDomain, value)
		}
		if ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
			return "", fmt.Errorf("%w: %q is not a reachable public node address", ErrCredentialNodeDomain, value)
		}
		return domain, nil
	}
	if domain == "." || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return "", fmt.Errorf("%w: %q is not a valid node domain", ErrCredentialNodeDomain, value)
	}
	return domain, nil
}

// ValidateCredentialNodeDomain reports whether value can be used as the public
// endpoint host in exported client profiles.
func ValidateCredentialNodeDomain(value string) error {
	_, err := normalizeCredentialNodeDomain(value)
	return err
}

func (c CredentialNodeConfig) withDefaults() CredentialNodeConfig {
	d := DefaultCredentialNodeConfig()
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
	if c.AWGModesMarkerPath == "" {
		c.AWGModesMarkerPath = d.AWGModesMarkerPath
	}
	if c.QeliAPIURL == "" {
		c.QeliAPIURL = d.QeliAPIURL
	}
	if c.QeliTokenFile == "" {
		c.QeliTokenFile = d.QeliTokenFile
	}
	if c.QeliProfile == "" {
		c.QeliProfile = d.QeliProfile
	}
	if c.QeliPort <= 0 {
		c.QeliPort = d.QeliPort
	}
	if c.TrustTunnelDir == "" {
		c.TrustTunnelDir = d.TrustTunnelDir
	}
	if c.TrustTunnelVpnFile == "" {
		c.TrustTunnelVpnFile = d.TrustTunnelVpnFile
	}
	if c.TrustTunnelHostsFile == "" {
		c.TrustTunnelHostsFile = d.TrustTunnelHostsFile
	}
	if c.TrustTunnelCredentialsFile == "" {
		c.TrustTunnelCredentialsFile = d.TrustTunnelCredentialsFile
	}
	if c.TrustTunnelEndpointBin == "" {
		c.TrustTunnelEndpointBin = d.TrustTunnelEndpointBin
	}
	if c.TrustTunnelPort <= 0 {
		c.TrustTunnelPort = d.TrustTunnelPort
	}
	if c.TrustTunnelUnit == "" {
		c.TrustTunnelUnit = d.TrustTunnelUnit
	}
	return c
}

func NewSystemCredentialAdapters(cfg CredentialNodeConfig, runner CredentialCommandRunner) *CredentialAdapters {
	cfg = cfg.withDefaults()
	runner = sys.DefaultRunner(runner)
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
	out.Register(CredentialProtocolQeli, CredentialRouteDirect, &QeliCredentialAdapter{
		APIURL: cfg.QeliAPIURL, TokenFile: cfg.QeliTokenFile, Profile: cfg.QeliProfile,
		Port: cfg.QeliPort, Domain: cfg.Domain,
	})
	out.Register(CredentialProtocolTrustTunnel, CredentialRouteDirect, &TrustTunnelCredentialAdapter{
		cfg: cfg, runner: runner,
	})
	return out
}

// credentialFileDefaults describes the ownership/permissions for a newly
// created adapter config file. Existing files always keep their current owner
// and mode across atomic rewrites.
type credentialFileDefaults struct {
	mode  os.FileMode
	user  string
	group string
}

type credentialFileMetadata struct {
	mode     os.FileMode
	uid      int
	gid      int
	hasOwner bool
	hasMode  bool
}

type credentialFileSnapshot struct {
	data    []byte
	existed bool
	meta    credentialFileMetadata
}

// credentialFileOps makes ownership resolution/chown injectable for tests run
// without root privileges. Production uses the sys defaults.
type credentialFileOps struct {
	chown           func(path string, uid, gid int) error
	lookupUserGroup func(user, group string) (uid, gid int, err error)
}

func (o *credentialFileOps) sysOps() *sys.FileOps {
	if o == nil {
		return nil
	}
	return &sys.FileOps{Chown: o.chown, LookupUserGroup: o.lookupUserGroup}
}

func credentialFileMetadataFromSys(meta sys.FileMetadata) credentialFileMetadata {
	return credentialFileMetadata{mode: meta.Mode, uid: meta.UID, gid: meta.GID, hasOwner: meta.HasOwner, hasMode: meta.HasMode}
}

func credentialFileMetadataToSys(meta credentialFileMetadata) sys.FileMetadata {
	return sys.FileMetadata{Mode: meta.mode, UID: meta.uid, GID: meta.gid, HasOwner: meta.hasOwner, HasMode: meta.hasMode}
}

func credentialFileSnapshotFromSys(snap sys.FileSnapshot) credentialFileSnapshot {
	return credentialFileSnapshot{data: snap.Data, existed: snap.Existed, meta: credentialFileMetadataFromSys(snap.Meta)}
}

func credentialFileSnapshotToSys(snap credentialFileSnapshot) sys.FileSnapshot {
	return sys.FileSnapshot{Data: snap.data, Existed: snap.existed, Meta: credentialFileMetadataToSys(snap.meta)}
}

func credentialFileDefaultsToSys(defaults credentialFileDefaults) sys.FileDefaults {
	return sys.FileDefaults{Mode: defaults.mode, User: defaults.user, Group: defaults.group}
}

func mapCredentialFileError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sys.ErrUnsafeFile) {
		return ErrCredentialStateUnsafe
	}
	if errors.Is(err, sys.ErrFileTooLarge) {
		return errors.New("file exceeds size limit")
	}
	return err
}

func credentialFileOwner(info os.FileInfo) (int, int, bool) {
	return sys.FileOwner(info)
}

func lstatCredentialFile(path string) (os.FileInfo, bool, error) {
	info, existed, err := sys.LstatRegular(path)
	return info, existed, mapCredentialFileError(err)
}

func readCredentialFileSnapshot(path string) (credentialFileSnapshot, error) {
	snap, err := sys.ReadFileSnapshot(path)
	if err != nil {
		return credentialFileSnapshot{}, mapCredentialFileError(err)
	}
	return credentialFileSnapshotFromSys(snap), nil
}

func readCredentialFile(path string) ([]byte, bool, error) {
	snap, err := readCredentialFileSnapshot(path)
	if err != nil {
		return nil, false, err
	}
	return snap.data, snap.existed, nil
}

func writeCredentialFileAtomic(path string, data []byte, defaults credentialFileDefaults, ops *credentialFileOps) error {
	return writeCredentialFileAtomicWithMeta(path, data, defaults, nil, ops)
}

func writeCredentialFileAtomicWithMeta(path string, data []byte, defaults credentialFileDefaults, forced *credentialFileMetadata, ops *credentialFileOps) error {
	var forcedSys *sys.FileMetadata
	if forced != nil {
		meta := credentialFileMetadataToSys(*forced)
		forcedSys = &meta
	}
	return mapCredentialFileError(sys.WriteFileAtomicWithMeta(path, data, credentialFileDefaultsToSys(defaults), forcedSys, ops.sysOps()))
}

func restoreCredentialFile(path string, snap credentialFileSnapshot, defaults credentialFileDefaults, ops *credentialFileOps) error {
	return mapCredentialFileError(sys.RestoreFileSnapshot(path, credentialFileSnapshotToSys(snap), credentialFileDefaultsToSys(defaults), ops.sysOps()))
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
	fileOps       *credentialFileOps
}

func (a *MieruCredentialAdapter) commandRunner() CredentialCommandRunner {
	return sys.DefaultRunner(a.runner)
}

func (a *MieruCredentialAdapter) fileDefaults() credentialFileDefaults {
	if a.Cascade {
		return credentialFileDefaults{mode: 0600, user: "avari-mc", group: "avari-mc"}
	}
	return credentialFileDefaults{mode: 0600, user: "mita", group: "mita"}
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

// ensureStarted starts the proxy after a config apply. A daemon that booted
// with an empty managed config (no users yet) stays in STOPPED state after
// `mita replace config`; `mita start` is idempotent when it is already running.
func (a *MieruCredentialAdapter) ensureStarted(ctx context.Context) error {
	if a.Cascade {
		sock := a.CascadeSocket
		if sock == "" {
			sock = DefaultCredentialNodeConfig().MieruCascadeSock
		}
		_, err := a.commandRunner().Run(ctx, "", "env", "MITA_UDS_PATH="+sock, "mita", "start")
		return err
	}
	_, err := a.commandRunner().Run(ctx, "", "mita", "start")
	return err
}

func (a *MieruCredentialAdapter) loadDoc() (map[string]any, credentialFileSnapshot, error) {
	snap, err := readCredentialFileSnapshot(a.Path)
	if err != nil {
		return nil, credentialFileSnapshot{}, err
	}
	if !snap.existed {
		doc := map[string]any{
			"portBindings": []any{map[string]any{"port": a.Port, "protocol": "TCP"}},
			"users":        []any{},
			"loggingLevel": "INFO",
			"mtu":          1400,
		}
		return doc, snap, nil
	}
	var doc map[string]any
	if err := json.Unmarshal(snap.data, &doc); err != nil || doc == nil {
		return nil, snap, errors.New("cannot parse Mieru server config")
	}
	if _, ok := doc["users"]; !ok {
		doc["users"] = []any{}
	}
	return doc, snap, nil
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

func (a *MieruCredentialAdapter) setUser(username, password string) (credentialFileSnapshot, error) {
	doc, snap, err := a.loadDoc()
	if err != nil {
		return credentialFileSnapshot{}, err
	}
	users, err := mieruUsers(doc)
	if err != nil {
		return credentialFileSnapshot{}, err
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
		return credentialFileSnapshot{}, err
	}
	data = append(data, '\n')
	if err := writeCredentialFileAtomic(a.Path, data, a.fileDefaults(), a.fileOps); err != nil {
		return credentialFileSnapshot{}, err
	}
	return snap, nil
}

func (a *MieruCredentialAdapter) Apply(ctx context.Context, rec credentialRecord, previous *credentialRecord) error {
	username := credentialUsername(rec)
	if rec.Secret.Password == "" {
		return ErrCredentialApplyFailed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := os.MkdirAll(filepath.Dir(a.Path), 0755); err != nil {
		return fmt.Errorf("%w: mieru config lock failed", ErrCredentialApplyFailed)
	}
	held, err := filelock.Acquire(ctx, a.Path)
	if err != nil {
		return fmt.Errorf("%w: mieru config lock failed", ErrCredentialApplyFailed)
	}
	defer held.Release()
	snap, err := a.setUser(username, rec.Secret.Password)
	if err != nil {
		return fmt.Errorf("%w: mieru config update failed", ErrCredentialApplyFailed)
	}
	if err := a.runApply(ctx); err != nil {
		_ = restoreCredentialFile(a.Path, snap, a.fileDefaults(), a.fileOps)
		_ = a.runApply(ctx)
		return fmt.Errorf("%w: mita replace config failed", ErrCredentialApplyFailed)
	}
	if err := a.ensureStarted(ctx); err != nil {
		_ = restoreCredentialFile(a.Path, snap, a.fileDefaults(), a.fileOps)
		_ = a.runApply(ctx)
		_ = a.ensureStarted(ctx)
		return fmt.Errorf("%w: mita start failed", ErrCredentialApplyFailed)
	}
	return nil
}

func (a *MieruCredentialAdapter) Remove(ctx context.Context, rec credentialRecord) error {
	username := credentialUsername(rec)
	if ctx == nil {
		ctx = context.Background()
	}
	if info, statErr := os.Lstat(filepath.Dir(a.Path)); errors.Is(statErr, os.ErrNotExist) {
		return nil
	} else if statErr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: mieru config lock failed", ErrCredentialApplyFailed)
	}
	held, err := filelock.Acquire(ctx, a.Path)
	if err != nil {
		return fmt.Errorf("%w: mieru config lock failed", ErrCredentialApplyFailed)
	}
	defer held.Release()
	doc, snap, err := a.loadDoc()
	if err != nil {
		return fmt.Errorf("%w: mieru config read failed", ErrCredentialApplyFailed)
	}
	if !snap.existed {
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
	if err := writeCredentialFileAtomic(a.Path, data, a.fileDefaults(), a.fileOps); err != nil {
		return fmt.Errorf("%w: mieru config write failed", ErrCredentialApplyFailed)
	}
	if err := a.runApply(ctx); err != nil {
		_ = restoreCredentialFile(a.Path, snap, a.fileDefaults(), a.fileOps)
		_ = a.runApply(ctx)
		return fmt.Errorf("%w: mita replace config failed", ErrCredentialApplyFailed)
	}
	verify, _, err := readCredentialFile(a.Path)
	if err != nil {
		_ = restoreCredentialFile(a.Path, snap, a.fileDefaults(), a.fileOps)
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
	domain, err := normalizeCredentialNodeDomain(a.Domain)
	if err != nil {
		return nil, err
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
	cfg     CredentialNodeConfig
	Route   CredentialRoute
	runner  CredentialCommandRunner
	fileOps *credentialFileOps
}

func (a *HysteriaCredentialAdapter) commandRunner() CredentialCommandRunner {
	return sys.DefaultRunner(a.runner)
}

func (a *HysteriaCredentialAdapter) fileDefaults() credentialFileDefaults {
	return credentialFileDefaults{mode: 0640, user: "root", group: "avari-cert"}
}

func (a *HysteriaCredentialAdapter) targetFile() string {
	if a.Route == CredentialRouteCascade {
		return filepath.Join(a.cfg.HysteriaDir, a.cfg.HysteriaCascadeFile)
	}
	return filepath.Join(a.cfg.HysteriaDir, a.cfg.HysteriaDirectFile)
}

type hysteriaSnapshot struct {
	path string
	snap credentialFileSnapshot
	unit string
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
		snap, err := readCredentialFileSnapshot(item.file)
		if err != nil {
			return err
		}
		if !snap.existed && !isTarget {
			continue
		}
		newData, err := a.configFor(item.file, item.port)
		if err != nil {
			return err
		}
		changed := !snap.existed || !bytes.Equal(snap.data, newData)
		if !changed {
			continue
		}
		if err := writeCredentialFileAtomic(item.file, newData, a.fileDefaults(), a.fileOps); err != nil {
			for _, saved := range snapshots {
				_ = restoreCredentialFile(saved.path, saved.snap, a.fileDefaults(), a.fileOps)
			}
			return err
		}
		snapshots = append(snapshots, hysteriaSnapshot{path: item.file, snap: snap, unit: item.unit})
		if item.unit != "" && !slices.Contains(units, item.unit) {
			units = append(units, item.unit)
		}
	}
	for _, unit := range units {
		if _, err := a.commandRunner().Run(ctx, "", "systemctl", "restart", unit); err != nil {
			for _, saved := range snapshots {
				_ = restoreCredentialFile(saved.path, saved.snap, a.fileDefaults(), a.fileOps)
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
	domain, err := normalizeCredentialNodeDomain(a.cfg.Domain)
	if err != nil {
		return nil, err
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
	cfg     CredentialNodeConfig
	Route   CredentialRoute
	runner  CredentialCommandRunner
	fileOps *credentialFileOps
	modeMu  sync.Mutex
}

func (a *AWGCredentialAdapter) commandRunner() CredentialCommandRunner {
	return sys.DefaultRunner(a.runner)
}

func (a *AWGCredentialAdapter) fileDefaults() credentialFileDefaults {
	return credentialFileDefaults{mode: 0600, user: "root", group: "root"}
}

var awgParamNames = []string{
	"Jc", "Jmin", "Jmax", "S1", "S2", "S3", "S4", "H1", "H2", "H3", "H4",
	"I1", "I2", "I3", "I4", "I5", "HeaderProtectionKey", "ContentPaddingAddition",
}

type awgServerInfo struct {
	mtu        int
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
		case "MTU":
			if mtu, err := parseIntStrict(value); err == nil && mtu >= 1280 && mtu <= 1500 {
				info.mtu = mtu
			}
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
	if !sawInterface || !sys.ValidBase64Key32(info.privateKey) {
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
	name, err := sys.WriteTempFile(dir, ".awg-psk-*", []byte(psk+"\n"), 0600)
	if err != nil {
		return "", func() {}, err
	}
	return name, func() { _ = os.Remove(name) }, nil
}

func (a *AWGCredentialAdapter) clientPublic(rec credentialRecord) (string, error) {
	return awgPublicKey(rec.Secret.PrivateKey)
}

func (a *AWGCredentialAdapter) Apply(ctx context.Context, rec credentialRecord, previous *credentialRecord) error {
	if rec.Secret.PrivateKey == "" || rec.Secret.PresharedKey == "" || rec.Spec.ClientIP == "" {
		return ErrCredentialApplyFailed
	}
	if rec.Spec.CascadeMode != "" && !rec.Spec.CascadeMode.Valid() {
		return fmt.Errorf("%w: invalid AWG cascade_mode", ErrCredentialInvalidSpec)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	held, err := filelock.Acquire(ctx, a.cfg.AWGConfigPath)
	if err != nil {
		return fmt.Errorf("%w: AWG config lock failed", ErrCredentialApplyFailed)
	}
	defer held.Release()
	modeManaged := a.Route == CredentialRouteCascade && a.AWGCascadeModesEnabled()
	wantSplit := effectiveAWGCascadeMode(rec.Spec.CascadeMode) == AWGCascadeModeSplit
	if !wantSplit && !modeManaged {
		return fmt.Errorf("%w: full mode requires managed AWG entry", ErrCredentialApplyFailed)
	}
	ip := rec.Spec.ClientIP
	var members map[string]bool
	var originalMembers map[string]bool
	splitChanged := false
	if modeManaged {
		canonical, ok := canonicalAWGClientIP(ip)
		if !ok {
			return fmt.Errorf("%w: invalid AWG client_ip", ErrCredentialInvalidSpec)
		}
		ip = canonical
		a.modeMu.Lock()
		defer a.modeMu.Unlock()
		var err error
		members, err = a.readAWGSplitClients(ctx)
		if err != nil {
			return err
		}
		originalMembers = cloneAWGSplitClients(members)
	}
	updateMembership := func(want bool) error {
		if !modeManaged || members[ip] == want {
			return nil
		}
		next := cloneAWGSplitClients(members)
		if want {
			next[ip] = true
		} else {
			delete(next, ip)
		}
		if err := a.rebuildAWGSplitClients(ctx, next); err != nil {
			return err
		}
		members = next
		splitChanged = true
		return nil
	}
	restoreMembership := func() bool {
		if !modeManaged || !splitChanged {
			return true
		}
		if err := a.rebuildAWGSplitClients(ctx, originalMembers); err == nil {
			splitChanged = false
		}
		return !splitChanged
	}

	snap, err := readCredentialFileSnapshot(a.cfg.AWGConfigPath)
	if err != nil || !snap.existed {
		return fmt.Errorf("%w: AWG server config unavailable", ErrCredentialApplyFailed)
	}
	oldContent := string(snap.data)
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
	// A Full peer must never inherit stale split membership. Remove it before
	// any peer state is written.
	if modeManaged && !wantSplit {
		if err := updateMembership(false); err != nil {
			return err
		}
	}
	if err := writeCredentialFileAtomic(a.cfg.AWGConfigPath, []byte(newContent), a.fileDefaults(), a.fileOps); err != nil {
		restoreMembership()
		return fmt.Errorf("%w: AWG config write failed", ErrCredentialApplyFailed)
	}
	rollback := func() {
		// A cancelled request must not leave the replacement peer enabled.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		ctx = cleanupCtx
		if newPub != oldPub {
			if err := a.awgRemovePeer(ctx, newPub); err != nil && modeManaged {
				// Do not grant Split to a possibly live Full replacement.
				_ = restoreCredentialFile(a.cfg.AWGConfigPath, snap, a.fileDefaults(), a.fileOps)
				return
			}
		}
		_ = restoreCredentialFile(a.cfg.AWGConfigPath, snap, a.fileDefaults(), a.fileOps)
		if !restoreMembership() {
			return
		}
		if oldPub != "" && oldPub != newPub && previous != nil {
			if pskPath, cleanup, err := a.writePSKTemp(previous.Secret.PresharedKey); err == nil {
				_ = a.awgSetPeer(ctx, oldPub, pskPath, previous.Spec.ClientIP)
				cleanup()
			}
		}
	}
	if oldPub != "" && oldPub != newPub {
		if err := a.awgRemovePeer(ctx, oldPub); err != nil {
			rollback()
			return fmt.Errorf("%w: AWG old peer removal failed", ErrCredentialApplyFailed)
		}
	}
	// Add split membership only after any old Full peer has been removed and
	// before the new split peer becomes active.
	if modeManaged && wantSplit {
		if err := updateMembership(true); err != nil {
			rollback()
			return err
		}
	}
	pskPath, cleanup, err := a.writePSKTemp(rec.Secret.PresharedKey)
	if err != nil {
		rollback()
		return fmt.Errorf("%w: AWG preshared key staging failed", ErrCredentialApplyFailed)
	}
	defer cleanup()
	if err := a.awgSetPeer(ctx, newPub, pskPath, ip); err != nil {
		rollback()
		return fmt.Errorf("%w: awg set peer failed", ErrCredentialApplyFailed)
	}
	return nil
}

func (a *AWGCredentialAdapter) Remove(ctx context.Context, rec credentialRecord) error {
	if ctx == nil {
		ctx = context.Background()
	}
	held, err := filelock.Acquire(ctx, a.cfg.AWGConfigPath)
	if err != nil {
		return fmt.Errorf("%w: AWG config lock failed", ErrCredentialApplyFailed)
	}
	defer held.Release()
	modeManaged := a.Route == CredentialRouteCascade && a.AWGCascadeModesEnabled()
	ip := rec.Spec.ClientIP
	var members map[string]bool
	if modeManaged {
		canonical, ok := canonicalAWGClientIP(ip)
		if !ok {
			return fmt.Errorf("%w: invalid AWG client_ip", ErrCredentialApplyFailed)
		}
		ip = canonical
		a.modeMu.Lock()
		defer a.modeMu.Unlock()
		var err error
		members, err = a.readAWGSplitClients(ctx)
		if err != nil {
			return err
		}
	}
	snap, err := readCredentialFileSnapshot(a.cfg.AWGConfigPath)
	if err != nil || !snap.existed {
		return fmt.Errorf("%w: AWG server config unavailable", ErrCredentialApplyFailed)
	}
	oldContent := string(snap.data)
	pub, err := a.clientPublic(rec)
	if err != nil {
		return fmt.Errorf("%w: invalid AWG client key", ErrCredentialApplyFailed)
	}
	name := credentialUsername(rec)
	newContent, removedInConfig := a.removePeer(oldContent, name, pub)
	if removedInConfig {
		if err := writeCredentialFileAtomic(a.cfg.AWGConfigPath, []byte(newContent), a.fileDefaults(), a.fileOps); err != nil {
			return fmt.Errorf("%w: AWG config write failed", ErrCredentialApplyFailed)
		}
	}
	if err := a.awgRemovePeer(ctx, pub); err != nil {
		_ = restoreCredentialFile(a.cfg.AWGConfigPath, snap, a.fileDefaults(), a.fileOps)
		return fmt.Errorf("%w: awg set peer remove failed", ErrCredentialApplyFailed)
	}
	liveOut, err := a.commandRunner().Run(ctx, "", "awg", "show", a.cfg.AWGInterface, "peers")
	if err != nil {
		_ = restoreCredentialFile(a.cfg.AWGConfigPath, snap, a.fileDefaults(), a.fileOps)
		return fmt.Errorf("%w: AWG runtime verification failed", ErrCredentialApplyFailed)
	}
	for _, field := range strings.Fields(liveOut) {
		if field == pub {
			_ = restoreCredentialFile(a.cfg.AWGConfigPath, snap, a.fileDefaults(), a.fileOps)
			return fmt.Errorf("%w: AWG peer is still present in runtime", ErrCredentialApplyFailed)
		}
	}
	verify, existedVerify, err := readCredentialFile(a.cfg.AWGConfigPath)
	if err == nil && existedVerify {
		blocks := parseAWGPeerBlocks(strings.Split(string(verify), "\n"))
		for _, block := range blocks {
			if block.name == name || block.pub == pub {
				_ = restoreCredentialFile(a.cfg.AWGConfigPath, snap, a.fileDefaults(), a.fileOps)
				return fmt.Errorf("%w: AWG peer is still present in config", ErrCredentialApplyFailed)
			}
		}
	}
	if modeManaged && members[ip] {
		next := cloneAWGSplitClients(members)
		delete(next, ip)
		if err := a.rebuildAWGSplitClients(ctx, next); err != nil {
			// The set update is atomic and unchanged on failure. Restore the
			// active credential's config and runtime peer so revoke can retry.
			_ = restoreCredentialFile(a.cfg.AWGConfigPath, snap, a.fileDefaults(), a.fileOps)
			if pskPath, cleanup, pskErr := a.writePSKTemp(rec.Secret.PresharedKey); pskErr == nil {
				_ = a.awgSetPeer(ctx, pub, pskPath, ip)
				cleanup()
			}
			return err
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
	domain, err := normalizeCredentialNodeDomain(a.cfg.Domain)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("[Interface]\n")
	b.WriteString("PrivateKey = " + rec.Secret.PrivateKey + "\n")
	b.WriteString("Address = " + rec.Spec.ClientIP + "/32\n")
	b.WriteString("DNS = " + a.cfg.AWGDNS + "\n")
	mtu := info.mtu
	if mtu == 0 {
		mtu = a.cfg.AWGMTU
	}
	b.WriteString(fmt.Sprintf("MTU = %d\n", mtu))
	for _, key := range awgParamNames {
		if val, ok := info.params[key]; ok && val != "" {
			b.WriteString(key + " = " + val + "\n")
		}
	}
	b.WriteString("\n[Peer]\n")
	b.WriteString("PublicKey = " + info.publicKey + "\n")
	b.WriteString("PresharedKey = " + rec.Secret.PresharedKey + "\n")
	b.WriteString(fmt.Sprintf("Endpoint = %s:%d\n", domain, port))
	b.WriteString("AllowedIPs = 0.0.0.0/0, ::/0\n")
	b.WriteString("PersistentKeepalive = 25\n")
	return &SecretResponse{Format: format, ContentType: "text/plain; charset=utf-8", Payload: b.String()}, nil
}

// generateCredentialSecret creates fresh secret material for one credential.
func generateCredentialSecret(protocol CredentialProtocol, clientIP string) (credentialSecret, error) {
	switch protocol {
	case CredentialProtocolMieru, CredentialProtocolHy2, CredentialProtocolQeli, CredentialProtocolTrustTunnel:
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

const defaultCredentialHysteriaAuthURL = "http://127.0.0.1:8081/api/v1/hysteria/auth"

const (
	defaultCredentialAWGServerConfig = "/etc/amnezia/amneziawg/awg0.conf"
	defaultCredentialAWGPort         = 51820
)
