package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

const (
	DefaultCascadeActuatorConfigPath  = "/etc/avari-server-gate/cascade-actuator.json"
	defaultCascadeActuatorNftTable    = "avari_cascade"
	defaultCascadeActuatorMieruNftMap = "cascade_marks_mieru"
	defaultCascadeActuatorHy2NftMap   = "cascade_marks_hy2"
	maxCascadeActuatorConfigBytes     = 64 << 10
)

var (
	ErrCascadeSystemConfig = errors.New("invalid or unavailable cascade system actuator configuration")
	cascadeSystemName      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	cascadeInterfaceName   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,14}$`)
)

type CascadeUIDBinding struct {
	UID        int            `json:"uid"`
	ExitTables map[string]int `json:"exit_tables"`
	NftTable   string         `json:"nft_table,omitempty"`
	NftMap     string         `json:"nft_map,omitempty"`
}

type CascadeAWGBinding struct {
	PeerCIDR       string            `json:"peer_cidr"`
	Table          int               `json:"table"`
	ExitInterfaces map[string]string `json:"exit_interfaces"`
	ExitTables     map[string]int    `json:"exit_tables"`
}

type SystemCascadeConfig struct {
	Mieru        *CascadeUIDBinding `json:"mieru,omitempty"`
	Hy2          *CascadeUIDBinding `json:"hy2,omitempty"`
	AWG          *CascadeAWGBinding `json:"awg,omitempty"`
	ProbeTargets []string           `json:"probe_targets,omitempty"`
}

var DefaultCascadeProbeTargets = []string{"1.1.1.1:443", "8.8.8.8:443"}

type cascadeCommandRunner interface {
	Run(ctx context.Context, stdin, name string, args ...string) (string, error)
}

type execCascadeCommandRunner struct{}

func (execCascadeCommandRunner) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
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

// SystemCascadeActuator applies the active Exit through Linux policy routing
// and nftables maps. Its local configuration contains only public identifiers,
// UID/table/interface mappings and no credentials. The nftables base table,
// map with a mark-0 catch-all drop and egress tunnels are provisioned
// separately; this actuator only swaps the map element for one listener UID or
// the dedicated AWG policy table.
type SystemCascadeActuator struct {
	ConfigPath string
	NftPath    string
	IPPath     string
	runner     cascadeCommandRunner
}

func NewSystemCascadeActuator() *SystemCascadeActuator {
	return &SystemCascadeActuator{
		ConfigPath: DefaultCascadeActuatorConfigPath,
		NftPath:    "nft",
		IPPath:     "ip",
	}
}

func (a *SystemCascadeActuator) commandRunner() cascadeCommandRunner {
	if a != nil && a.runner != nil {
		return a.runner
	}
	return execCascadeCommandRunner{}
}

func (a *SystemCascadeActuator) run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return a.commandRunner().Run(ctx, stdin, name, args...)
}

func (a *SystemCascadeActuator) nftPath() string {
	if a != nil && a.NftPath != "" {
		return a.NftPath
	}
	return "nft"
}

func (a *SystemCascadeActuator) ipPath() string {
	if a != nil && a.IPPath != "" {
		return a.IPPath
	}
	return "ip"
}

func (a *SystemCascadeActuator) configPath() string {
	if a != nil && a.ConfigPath != "" {
		return a.ConfigPath
	}
	return DefaultCascadeActuatorConfigPath
}

func loadSystemCascadeConfig(path string) (*SystemCascadeConfig, error) {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, ErrCascadeSystemConfig
	}
	dirInfo, err := os.Lstat(filepath.Dir(path))
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return nil, ErrCascadeSystemConfig
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Mode()&os.ModeSymlink != 0 {
		return nil, ErrCascadeSystemConfig
	}
	if os.Geteuid() == 0 {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Uid != 0 {
			return nil, ErrCascadeSystemConfig
		}
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, ErrCascadeSystemConfig
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, ErrCascadeSystemConfig
	}
	data, err := io.ReadAll(io.LimitReader(file, maxCascadeActuatorConfigBytes+1))
	if err != nil || len(data) > maxCascadeActuatorConfigBytes {
		return nil, ErrCascadeSystemConfig
	}
	var cfg SystemCascadeConfig
	if err := decodeStrictCascadeJSON(data, &cfg); err != nil {
		return nil, ErrCascadeSystemConfig
	}
	return normalizeSystemCascadeConfig(&cfg)
}

func normalizeUIDBinding(binding *CascadeUIDBinding, defaultMap string) (*CascadeUIDBinding, error) {
	if binding == nil {
		return nil, nil
	}
	if binding.UID < 1 || binding.UID > 1<<31-1 || len(binding.ExitTables) == 0 || len(binding.ExitTables) > maxCascadeExits {
		return nil, ErrCascadeSystemConfig
	}
	table, mapName := binding.NftTable, binding.NftMap
	if table == "" {
		table = defaultCascadeActuatorNftTable
	}
	if mapName == "" {
		mapName = defaultMap
	}
	if !cascadeSystemName.MatchString(table) || !cascadeSystemName.MatchString(mapName) {
		return nil, ErrCascadeSystemConfig
	}
	out := &CascadeUIDBinding{UID: binding.UID, ExitTables: make(map[string]int, len(binding.ExitTables)), NftTable: table, NftMap: mapName}
	usedTables := make(map[int]bool, len(binding.ExitTables))
	for exitID, tableID := range binding.ExitTables {
		if err := validateCascadeExitID(exitID); err != nil || tableID < 1 || tableID > 1<<31-1 || usedTables[tableID] {
			return nil, ErrCascadeSystemConfig
		}
		usedTables[tableID] = true
		out.ExitTables[exitID] = tableID
	}
	return out, nil
}

func normalizeAWGBinding(binding *CascadeAWGBinding) (*CascadeAWGBinding, error) {
	if binding == nil {
		return nil, nil
	}
	if binding.Table < 1 || binding.Table > 1<<31-1 || len(binding.ExitInterfaces) == 0 || len(binding.ExitInterfaces) > maxCascadeExits ||
		len(binding.ExitTables) != len(binding.ExitInterfaces) {
		return nil, ErrCascadeSystemConfig
	}
	trimmed := strings.TrimSpace(binding.PeerCIDR)
	peerCIDR := ""
	if peer := net.ParseIP(trimmed); peer != nil && peer.To4() != nil {
		peerCIDR = peer.String() + "/32"
	} else {
		_, network, err := net.ParseCIDR(trimmed)
		if err != nil || network.IP.To4() == nil || trimmed != network.String() {
			return nil, ErrCascadeSystemConfig
		}
		ones, _ := network.Mask.Size()
		// Legacy single-peer configs use /32; CP-2 AWG cascade peers share the
		// dedicated 10.66.66.128/25 cascade pool. Other subnets stay rejected.
		if ones == 32 {
			peerCIDR = network.IP.String() + "/32"
		} else if ones == 25 && network.String() == awgCascadeNetwork {
			peerCIDR = awgCascadeNetwork
		} else {
			return nil, ErrCascadeSystemConfig
		}
	}
	out := &CascadeAWGBinding{
		PeerCIDR:       peerCIDR,
		Table:          binding.Table,
		ExitInterfaces: make(map[string]string, len(binding.ExitInterfaces)),
		ExitTables:     make(map[string]int, len(binding.ExitTables)),
	}
	usedInterfaces := make(map[string]bool, len(binding.ExitInterfaces))
	usedTables := make(map[int]bool, len(binding.ExitTables))
	for exitID, iface := range binding.ExitInterfaces {
		if err := validateCascadeExitID(exitID); err != nil || !cascadeInterfaceName.MatchString(iface) ||
			iface == "." || iface == ".." || usedInterfaces[iface] {
			return nil, ErrCascadeSystemConfig
		}
		usedInterfaces[iface] = true
		out.ExitInterfaces[exitID] = iface
		table, ok := binding.ExitTables[exitID]
		if !ok || table < 1 || table > 1<<31-1 || table == binding.Table || usedTables[table] {
			return nil, ErrCascadeSystemConfig
		}
		usedTables[table] = true
		out.ExitTables[exitID] = table
	}
	if len(out.ExitTables) != len(out.ExitInterfaces) {
		return nil, ErrCascadeSystemConfig
	}
	return out, nil
}

func normalizeSystemCascadeConfig(cfg *SystemCascadeConfig) (*SystemCascadeConfig, error) {
	if cfg == nil {
		return nil, ErrCascadeSystemConfig
	}
	mieru, err := normalizeUIDBinding(cfg.Mieru, defaultCascadeActuatorMieruNftMap)
	if err != nil {
		return nil, err
	}
	hy2, err := normalizeUIDBinding(cfg.Hy2, defaultCascadeActuatorHy2NftMap)
	if err != nil {
		return nil, err
	}
	awg, err := normalizeAWGBinding(cfg.AWG)
	if err != nil {
		return nil, err
	}
	if mieru == nil && hy2 == nil && awg == nil {
		return nil, ErrCascadeSystemConfig
	}
	targets, err := normalizeCascadeProbeTargets(cfg.ProbeTargets)
	if err != nil {
		return nil, err
	}
	if mieru != nil && hy2 != nil {
		if mieru.UID == hy2.UID {
			return nil, ErrCascadeSystemConfig
		}
		if mieru.NftTable == hy2.NftTable && mieru.NftMap == hy2.NftMap {
			return nil, ErrCascadeSystemConfig
		}
	}
	return &SystemCascadeConfig{Mieru: mieru, Hy2: hy2, AWG: awg, ProbeTargets: targets}, nil
}

func normalizeCascadeProbeTargets(targets []string) ([]string, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	if len(targets) > 16 {
		return nil, ErrCascadeSystemConfig
	}
	out := make([]string, 0, len(targets))
	seen := make(map[string]bool, len(targets))
	for _, target := range targets {
		if strings.TrimSpace(target) != target || strings.ContainsAny(target, " \t\r\n/@?#\\") {
			return nil, ErrCascadeSystemConfig
		}
		host, portText, err := net.SplitHostPort(target)
		if err != nil || validateCascadeHost(host) != nil {
			return nil, ErrCascadeSystemConfig
		}
		port, err := strconv.Atoi(portText)
		if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != portText {
			return nil, ErrCascadeSystemConfig
		}
		if seen[target] {
			return nil, ErrCascadeSystemConfig
		}
		seen[target] = true
		out = append(out, target)
	}
	return out, nil
}

func (a *SystemCascadeActuator) loadConfiguration() (*SystemCascadeConfig, error) {
	cfg, err := loadSystemCascadeConfig(a.configPath())
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

func (a *SystemCascadeActuator) ApplyCascadeRoute(ctx context.Context, protocol CascadeProtocol, targetExit string) error {
	cfg, err := a.loadConfiguration()
	if err != nil {
		return err
	}
	switch protocol {
	case CascadeProtocolMieru:
		return a.applyUID(ctx, cfg.Mieru, targetExit)
	case CascadeProtocolHysteria2:
		return a.applyUID(ctx, cfg.Hy2, targetExit)
	case CascadeProtocolAmneziaWG:
		return a.applyAWG(ctx, cfg.AWG, targetExit)
	default:
		return ErrCascadeSystemConfig
	}
}

func (a *SystemCascadeActuator) ObserveCascadeRoute(ctx context.Context, protocol CascadeProtocol) (string, error) {
	cfg, err := a.loadConfiguration()
	if err != nil {
		return "", err
	}
	switch protocol {
	case CascadeProtocolMieru:
		return a.observeUID(ctx, cfg.Mieru)
	case CascadeProtocolHysteria2:
		return a.observeUID(ctx, cfg.Hy2)
	case CascadeProtocolAmneziaWG:
		return a.observeAWG(ctx, cfg.AWG)
	default:
		return "", ErrCascadeSystemConfig
	}
}

func (a *SystemCascadeActuator) applyUID(ctx context.Context, binding *CascadeUIDBinding, targetExit string) error {
	if binding == nil {
		return ErrCascadeSystemConfig
	}
	mark := 0
	if targetExit != "" {
		table, ok := binding.ExitTables[targetExit]
		if !ok {
			return ErrCascadeSystemConfig
		}
		mark = table
	}
	var script strings.Builder
	fmt.Fprintf(&script, "flush map inet %s %s\n", binding.NftTable, binding.NftMap)
	if mark != 0 {
		fmt.Fprintf(&script, "add element inet %s %s { %d : 0x%x }\n", binding.NftTable, binding.NftMap, binding.UID, mark)
	}
	_, err := a.run(ctx, script.String(), a.nftPath(), "-f", "-")
	return err
}

func (a *SystemCascadeActuator) observeUID(ctx context.Context, binding *CascadeUIDBinding) (string, error) {
	if binding == nil {
		return "", ErrCascadeSystemConfig
	}
	out, err := a.run(ctx, "", a.nftPath(), "list", "map", "inet", binding.NftTable, binding.NftMap)
	if err != nil {
		return "", fmt.Errorf("%w: nftables map observation failed", ErrCascadeSystemConfig)
	}
	pattern := regexp.MustCompile(fmt.Sprintf(`(?m)(?:^|[{,\s])%d\s*:\s*(0x[0-9a-fA-F]+)`, binding.UID))
	matches := pattern.FindAllStringSubmatch(out, -1)
	if len(matches) == 0 {
		return "", nil
	}
	if len(matches) > 1 {
		return "", ErrCascadeSystemConfig
	}
	value, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(matches[0][1]), "0x"), 16, 32)
	if err != nil {
		return "", ErrCascadeSystemConfig
	}
	for exitID, table := range binding.ExitTables {
		if uint64(table) == value {
			return exitID, nil
		}
	}
	return "", ErrCascadeSystemConfig
}

func (a *SystemCascadeActuator) ruleOutput(ctx context.Context, binding *CascadeAWGBinding) (string, error) {
	out, err := a.run(ctx, "", a.ipPath(), "-4", "rule", "show", "pref", strconv.Itoa(binding.Table))
	if err != nil {
		return "", err
	}
	return out, nil
}

func awgRulePresent(output string, binding *CascadeAWGBinding) bool {
	fields := strings.Fields(output)
	peer := binding.PeerCIDR
	peerHost := strings.TrimSuffix(peer, "/32")
	for i := 0; i+3 < len(fields); i++ {
		if fields[i] == "from" && (fields[i+1] == peer || fields[i+1] == peerHost) &&
			fields[i+2] == "lookup" && fields[i+3] == strconv.Itoa(binding.Table) {
			return true
		}
	}
	return false
}

func (a *SystemCascadeActuator) applyAWG(ctx context.Context, binding *CascadeAWGBinding, targetExit string) error {
	if binding == nil {
		return ErrCascadeSystemConfig
	}
	iface := ""
	if targetExit != "" {
		var ok bool
		iface, ok = binding.ExitInterfaces[targetExit]
		if !ok {
			return ErrCascadeSystemConfig
		}
	}
	table := strconv.Itoa(binding.Table)
	// Establish the fail-closed route before changing the rule or deleting any
	// active default route. A missing rule cannot point cascade traffic to WAN
	// because the peer is routed only by this dedicated table.
	if _, err := a.run(ctx, "", a.ipPath(), "-4", "route", "replace", "unreachable", "default", "table", table, "metric", "1000"); err != nil {
		return err
	}
	ruleOut, ruleErr := a.ruleOutput(ctx, binding)
	if ruleErr != nil || !awgRulePresent(ruleOut, binding) {
		_, addErr := a.run(ctx, "", a.ipPath(), "-4", "rule", "add", "from", binding.PeerCIDR, "lookup", table, "pref", table)
		if addErr != nil {
			ruleOut, ruleErr = a.ruleOutput(ctx, binding)
			if ruleErr != nil || !awgRulePresent(ruleOut, binding) {
				return fmt.Errorf("%w: AWG policy rule is unavailable", ErrCascadeSystemConfig)
			}
		}
	}
	for _, exitIface := range binding.ExitInterfaces {
		_, _ = a.run(ctx, "", a.ipPath(), "-4", "route", "del", "default", "dev", exitIface, "table", table, "metric", "100")
	}
	if iface != "" {
		if _, err := a.run(ctx, "", a.ipPath(), "-4", "route", "replace", "default", "dev", iface, "table", table, "metric", "100"); err != nil {
			return err
		}
	}
	return nil
}

func parseAWGTableRoutes(output string) (map[string]int, bool) {
	interfaces := make(map[string]int)
	unreachable := false
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "unreachable" {
			if len(fields) > 1 && fields[1] == "default" {
				unreachable = true
			}
			continue
		}
		if fields[0] != "default" {
			continue
		}
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "dev" {
				interfaces[fields[i+1]]++
				break
			}
		}
	}
	return interfaces, unreachable
}

func (a *SystemCascadeActuator) observeAWG(ctx context.Context, binding *CascadeAWGBinding) (string, error) {
	if binding == nil {
		return "", ErrCascadeSystemConfig
	}
	table := strconv.Itoa(binding.Table)
	ruleOut, err := a.ruleOutput(ctx, binding)
	if err != nil || !awgRulePresent(ruleOut, binding) {
		return "", fmt.Errorf("%w: AWG policy rule is not confirmed", ErrCascadeSystemConfig)
	}
	routeOut, err := a.run(ctx, "", a.ipPath(), "-4", "route", "show", "table", table)
	if err != nil {
		return "", fmt.Errorf("%w: AWG route observation failed", ErrCascadeSystemConfig)
	}
	interfaces, unreachable := parseAWGTableRoutes(routeOut)
	if len(interfaces) == 0 {
		if unreachable {
			return "", nil
		}
		return "", fmt.Errorf("%w: AWG fail-closed route is not confirmed", ErrCascadeSystemConfig)
	}
	if len(interfaces) != 1 {
		return "", fmt.Errorf("%w: ambiguous AWG default route", ErrCascadeSystemConfig)
	}
	for iface, count := range interfaces {
		if count != 1 {
			return "", fmt.Errorf("%w: duplicate AWG default route", ErrCascadeSystemConfig)
		}
		for exitID, configured := range binding.ExitInterfaces {
			if configured == iface {
				return exitID, nil
			}
		}
		return "", fmt.Errorf("%w: unknown AWG exit interface", ErrCascadeSystemConfig)
	}
	return "", ErrCascadeSystemConfig
}
