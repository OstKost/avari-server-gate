package cascade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type fakeSystemRunner struct {
	mu          sync.Mutex
	maps        map[string]map[int]uint64
	rules       map[int]string
	unreachable map[int]bool
	defaults    map[int]map[string]bool
	failOn      string
	calls       []string
}

func newFakeSystemRunner() *fakeSystemRunner {
	return &fakeSystemRunner{
		maps:        make(map[string]map[int]uint64),
		rules:       make(map[int]string),
		unreachable: make(map[int]bool),
		defaults:    make(map[int]map[string]bool),
	}
}

func (f *fakeSystemRunner) setFail(substr string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failOn = substr
}

func (f *fakeSystemRunner) Run(_ context.Context, stdin, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	command := name + " " + strings.Join(args, " ")
	if stdin != "" {
		command += " stdin=" + stdin
	}
	f.calls = append(f.calls, command)
	if f.failOn != "" && strings.Contains(command, f.failOn) {
		return "", errors.New("synthetic command failure")
	}
	switch name {
	case "nft":
		return f.runNFT(args, stdin)
	case "ip":
		return f.runIP(args)
	default:
		return "", fmt.Errorf("unexpected command %s", name)
	}
}

func (f *fakeSystemRunner) runNFT(args []string, stdin string) (string, error) {
	if len(args) == 2 && args[0] == "-f" && args[1] == "-" {
		for _, line := range strings.Split(stdin, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "flush map inet ") {
				fields := strings.Fields(line)
				if len(fields) != 5 {
					return "", errors.New("invalid nft flush map")
				}
				f.maps[fields[3]+"/"+fields[4]] = make(map[int]uint64)
				continue
			}
			if strings.HasPrefix(line, "add element inet ") {
				fields := strings.Fields(line)
				if len(fields) < 5 {
					return "", errors.New("invalid nft add element")
				}
				key := fields[3] + "/" + fields[4]
				if f.maps[key] == nil {
					f.maps[key] = make(map[int]uint64)
				}
				open := strings.Index(line, "{")
				close := strings.Index(line, "}")
				if open < 0 || close < open {
					return "", errors.New("invalid nft element")
				}
				body := strings.TrimSpace(line[open+1 : close])
				parts := strings.SplitN(body, ":", 2)
				if len(parts) != 2 {
					return "", errors.New("invalid nft element body")
				}
				uid, err := strconv.Atoi(strings.TrimSpace(parts[0]))
				if err != nil {
					return "", err
				}
				value, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(parts[1]), "0x"), 16, 32)
				if err != nil {
					return "", err
				}
				f.maps[key][uid] = value
				continue
			}
			return "", fmt.Errorf("unexpected nft script line %q", line)
		}
		return "", nil
	}
	if len(args) == 5 && args[0] == "list" && args[1] == "map" && args[2] == "inet" {
		var elements []string
		entries := f.maps[args[3]+"/"+args[4]]
		uids := make([]int, 0, len(entries))
		for uid := range entries {
			uids = append(uids, uid)
		}
		sort.Ints(uids)
		for _, uid := range uids {
			elements = append(elements, fmt.Sprintf("%d : 0x%x", uid, entries[uid]))
		}
		return fmt.Sprintf("table inet %s {\n  map %s {\n    type skuid : mark\n    elements = { %s }\n  }\n}\n", args[3], args[4], strings.Join(elements, ", ")), nil
	}
	return "", fmt.Errorf("unexpected nft command %v", args)
}

func (f *fakeSystemRunner) runIP(args []string) (string, error) {
	if len(args) > 1 && args[1] == "-N" {
		args = append([]string{args[0]}, args[2:]...)
	}
	if len(args) < 3 || args[0] != "-4" {
		return "", fmt.Errorf("unexpected ip args %v", args)
	}
	switch args[1] {
	case "rule":
		switch args[2] {
		case "show":
			if len(args) != 5 || args[3] != "pref" {
				return "", fmt.Errorf("unexpected rule show %v", args)
			}
			table, err := strconv.Atoi(args[4])
			if err != nil {
				return "", err
			}
			return f.rules[table], nil
		case "add":
			if len(args) == 9 && args[3] == "fwmark" && args[5] == "lookup" && args[6] == "main" && args[7] == "pref" {
				pref, err := strconv.Atoi(args[8])
				if err != nil {
					return "", err
				}
				if f.rules[pref] != "" {
					return "", errors.New("RTNETLINK answers: File exists")
				}
				f.rules[pref] = fmt.Sprintf("%d:\tfrom all fwmark %s lookup 254", pref, args[4])
				return "", nil
			}
			if len(args) != 9 || args[3] != "from" || args[5] != "lookup" || args[7] != "pref" || args[6] != args[8] {
				return "", fmt.Errorf("unexpected rule add %v", args)
			}
			table, err := strconv.Atoi(args[6])
			if err != nil {
				return "", err
			}
			if f.rules[table] != "" {
				return "", errors.New("RTNETLINK answers: File exists")
			}
			f.rules[table] = fmt.Sprintf("%d:\tfrom %s lookup %d", table, args[4], table)
			return "", nil
		default:
			return "", fmt.Errorf("unexpected rule command %v", args)
		}
	case "route":
		if len(args) < 4 {
			return "", fmt.Errorf("unexpected route command %v", args)
		}
		tableIndex := -1
		for i := range args {
			if args[i] == "table" && i+1 < len(args) {
				tableIndex = i + 1
				break
			}
		}
		if tableIndex < 0 {
			return "", fmt.Errorf("missing table in %v", args)
		}
		table, err := strconv.Atoi(args[tableIndex])
		if err != nil {
			return "", err
		}
		rest := append([]string{}, args[3:tableIndex-1]...)
		switch args[2] {
		case "add", "replace":
			if len(rest) >= 2 && rest[0] == "unreachable" && rest[1] == "default" {
				f.unreachable[table] = true
				return "", nil
			}
			if len(rest) >= 1 && rest[0] == "default" {
				devIndex := -1
				for i := range rest {
					if rest[i] == "dev" && i+1 < len(rest) {
						devIndex = i + 1
						break
					}
				}
				if devIndex < 0 {
					return "", fmt.Errorf("missing dev in %v", args)
				}
				if f.defaults[table] == nil {
					f.defaults[table] = make(map[string]bool)
				}
				f.defaults[table][rest[devIndex]] = true
				return "", nil
			}
		case "del":
			if len(rest) >= 3 && rest[0] == "default" && rest[1] == "dev" {
				if f.defaults[table] != nil {
					delete(f.defaults[table], rest[2])
				}
				return "", nil
			}
		case "show":
			var lines []string
			if f.unreachable[table] {
				lines = append(lines, "unreachable default metric 1000")
			}
			ifaces := make([]string, 0, len(f.defaults[table]))
			for iface := range f.defaults[table] {
				ifaces = append(ifaces, iface)
			}
			sort.Strings(ifaces)
			for _, iface := range ifaces {
				lines = append(lines, fmt.Sprintf("default dev %s scope link metric 100", iface))
			}
			return strings.Join(lines, "\n"), nil
		}
	}
	return "", fmt.Errorf("unexpected ip command %v", args)
}

func writeSystemCascadeConfig(t *testing.T, cfg SystemCascadeConfig, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cascade-actuator.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func systemCascadeTestConfig() SystemCascadeConfig {
	return SystemCascadeConfig{
		Mieru: &CascadeUIDBinding{UID: 9100, ExitTables: map[string]int{"narsil": 2211, "bree": 2212}},
		Hy2:   &CascadeUIDBinding{UID: 9200, ExitTables: map[string]int{"narsil": 2221, "bree": 2222}},
		AWG: &CascadeAWGBinding{
			PeerCIDR:       "10.66.66.99/32",
			Table:          2199,
			ExitInterfaces: map[string]string{"narsil": "awg-narsil", "bree": "awg-bree"},
			ExitTables:     map[string]int{"narsil": 2101, "bree": 2102},
		},
		ProbeTargets: []string{"198.51.100.10:443", "198.51.100.11:443"},
	}
}

func TestSystemCascadeConfigValidation(t *testing.T) {
	if _, err := loadSystemCascadeConfig(filepath.Join(t.TempDir(), "missing.json")); !errors.Is(err, ErrCascadeSystemConfig) {
		t.Fatalf("missing config = %v", err)
	}
	validPath := writeSystemCascadeConfig(t, systemCascadeTestConfig(), 0600)
	cfg, err := loadSystemCascadeConfig(validPath)
	if err != nil {
		t.Fatalf("valid config: %v", err)
	}
	if cfg.Mieru.NftTable != defaultCascadeActuatorNftTable || cfg.Mieru.NftMap != defaultCascadeActuatorMieruNftMap || cfg.Hy2.NftMap != defaultCascadeActuatorHy2NftMap || cfg.AWG.PeerCIDR != "10.66.66.99/32" || cfg.AWG.ExitTables["narsil"] != 2101 || len(cfg.ProbeTargets) != 2 {
		t.Fatalf("normalized config = %+v", cfg)
	}

	insecurePath := writeSystemCascadeConfig(t, systemCascadeTestConfig(), 0644)
	if _, err := loadSystemCascadeConfig(insecurePath); !errors.Is(err, ErrCascadeSystemConfig) {
		t.Fatalf("insecure config = %v", err)
	}
	symlinkPath := filepath.Join(t.TempDir(), "cascade-actuator.json")
	if err := os.Symlink(validPath, symlinkPath); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSystemCascadeConfig(symlinkPath); !errors.Is(err, ErrCascadeSystemConfig) {
		t.Fatalf("symlink config = %v", err)
	}

	secretPath := filepath.Join(t.TempDir(), "secret.json")
	if err := os.WriteFile(secretPath, []byte(`{"mieru":{"uid":9100,"exit_tables":{"narsil":2211},"password":"x"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSystemCascadeConfig(secretPath); !errors.Is(err, ErrCascadeSystemConfig) {
		t.Fatalf("secret field config = %v", err)
	}

	bad := []SystemCascadeConfig{
		{},
		{Mieru: &CascadeUIDBinding{UID: 0, ExitTables: map[string]int{"narsil": 2211}}},
		{Mieru: &CascadeUIDBinding{UID: 9100, ExitTables: map[string]int{"../bad": 2211}}},
		{Mieru: &CascadeUIDBinding{UID: 9100, ExitTables: map[string]int{"narsil": 0}}},
		{Mieru: &CascadeUIDBinding{UID: 9100, ExitTables: map[string]int{"narsil": 2211}, NftTable: "Bad-Table"}},
		{Mieru: &CascadeUIDBinding{UID: 9100, ExitTables: map[string]int{"narsil": 2211, "bree": 2211}}},
		{Mieru: &CascadeUIDBinding{UID: 9100, ExitTables: map[string]int{"narsil": 2211}}, Hy2: &CascadeUIDBinding{UID: 9100, ExitTables: map[string]int{"bree": 2221}}},
		{AWG: &CascadeAWGBinding{PeerCIDR: "10.66.66.0/24", Table: 2199, ExitInterfaces: map[string]string{"narsil": "awg-narsil"}}},
		{AWG: &CascadeAWGBinding{PeerCIDR: "10.66.66.99/32", Table: 2199, ExitInterfaces: map[string]string{"narsil": "bad iface"}}},
		{AWG: &CascadeAWGBinding{PeerCIDR: "10.66.66.99/32", Table: 2199, ExitInterfaces: map[string]string{"narsil": "awg0", "bree": "awg0"}}},
	}
	for i, cfg := range bad {
		path := writeSystemCascadeConfig(t, cfg, 0600)
		if _, err := loadSystemCascadeConfig(path); !errors.Is(err, ErrCascadeSystemConfig) {
			t.Errorf("bad config %d accepted: %v", i, err)
		}
	}
}

func TestSystemCascadeUIDActuatorApplyObserveBlock(t *testing.T) {
	path := writeSystemCascadeConfig(t, systemCascadeTestConfig(), 0600)
	runner := newFakeSystemRunner()
	actuator := &SystemCascadeActuator{ConfigPath: path, NftPath: "nft", IPPath: "ip", runner: runner}
	ctx := context.Background()

	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolMieru); err != nil || observed != "" {
		t.Fatalf("empty observe = %q, %v", observed, err)
	}
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolMieru, "narsil"); err != nil {
		t.Fatalf("apply narsil: %v", err)
	}
	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolMieru); err != nil || observed != "narsil" {
		t.Fatalf("observe narsil = %q, %v", observed, err)
	}
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolMieru, "bree"); err != nil {
		t.Fatalf("apply bree: %v", err)
	}
	if observed, _ := actuator.ObserveCascadeRoute(ctx, CascadeProtocolMieru); observed != "bree" {
		t.Fatalf("observe bree = %q", observed)
	}
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolHysteria2, "narsil"); err != nil {
		t.Fatalf("apply hy2: %v", err)
	}
	if observed, _ := actuator.ObserveCascadeRoute(ctx, CascadeProtocolHysteria2); observed != "narsil" {
		t.Fatalf("observe hy2 = %q", observed)
	}
	if observed, _ := actuator.ObserveCascadeRoute(ctx, CascadeProtocolMieru); observed != "bree" {
		t.Fatalf("hy2 apply changed mieru = %q", observed)
	}
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolMieru, ""); err != nil {
		t.Fatalf("block mieru: %v", err)
	}
	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolMieru); err != nil || observed != "" {
		t.Fatalf("blocked observe = %q, %v", observed, err)
	}
	if observed, _ := actuator.ObserveCascadeRoute(ctx, CascadeProtocolHysteria2); observed != "narsil" {
		t.Fatalf("blocking mieru changed hy2 = %q", observed)
	}
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolMieru, "missing"); !errors.Is(err, ErrCascadeSystemConfig) {
		t.Fatalf("unknown target = %v", err)
	}

	runner.mu.Lock()
	runner.maps[defaultCascadeActuatorNftTable+"/"+defaultCascadeActuatorMieruNftMap][9100] = 0x9999
	runner.mu.Unlock()
	if _, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolMieru); !errors.Is(err, ErrCascadeSystemConfig) {
		t.Fatalf("unknown mark = %v", err)
	}
	runner.setFail("nft -f -")
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolMieru, "narsil"); err == nil {
		t.Fatal("nft apply failure was ignored")
	}
	runner.setFail("list map")
	if _, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolMieru); err == nil {
		t.Fatal("nft observe failure was ignored")
	}
}

func TestSystemCascadeAWGActuatorApplyObserveBlock(t *testing.T) {
	path := writeSystemCascadeConfig(t, systemCascadeTestConfig(), 0600)
	runner := newFakeSystemRunner()
	actuator := &SystemCascadeActuator{ConfigPath: path, NftPath: "nft", IPPath: "ip", runner: runner}
	ctx := context.Background()

	if _, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolAmneziaWG); !errors.Is(err, ErrCascadeSystemConfig) {
		t.Fatalf("unconfirmed AWG observe = %v", err)
	}
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolAmneziaWG, "narsil"); err != nil {
		t.Fatalf("apply awg narsil: %v", err)
	}
	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolAmneziaWG); err != nil || observed != "narsil" {
		t.Fatalf("observe awg narsil = %q, %v", observed, err)
	}
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolAmneziaWG, "bree"); err != nil {
		t.Fatalf("apply awg bree: %v", err)
	}
	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolAmneziaWG); err != nil || observed != "bree" {
		t.Fatalf("observe awg bree = %q, %v", observed, err)
	}
	runner.mu.Lock()
	defaults := len(runner.defaults[2199])
	runner.mu.Unlock()
	if defaults != 1 {
		t.Fatalf("stale AWG defaults remain: %d", defaults)
	}
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolAmneziaWG, ""); err != nil {
		t.Fatalf("block awg: %v", err)
	}
	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolAmneziaWG); err != nil || observed != "" {
		t.Fatalf("blocked awg observe = %q, %v", observed, err)
	}
	runner.mu.Lock()
	unreachable := runner.unreachable[2199]
	rule := runner.rules[2199]
	runner.mu.Unlock()
	if !unreachable || !strings.Contains(rule, "10.66.66.99/32") {
		t.Fatalf("fail-closed AWG state missing: unreachable=%v rule=%q", unreachable, rule)
	}

	runner.mu.Lock()
	runner.unreachable[2199] = false
	runner.mu.Unlock()
	if _, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolAmneziaWG); !errors.Is(err, ErrCascadeSystemConfig) {
		t.Fatalf("missing fail-closed route accepted: %v", err)
	}
	runner.mu.Lock()
	runner.unreachable[2199] = true
	runner.defaults[2199] = map[string]bool{"unknown0": true}
	runner.mu.Unlock()
	if _, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolAmneziaWG); !errors.Is(err, ErrCascadeSystemConfig) {
		t.Fatalf("unknown interface accepted: %v", err)
	}
	runner.mu.Lock()
	runner.defaults[2199] = map[string]bool{}
	runner.mu.Unlock()

	runner.setFail("rule add")
	runner.mu.Lock()
	delete(runner.rules, 2199)
	runner.mu.Unlock()
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolAmneziaWG, "narsil"); err == nil {
		t.Fatal("AWG rule failure was ignored")
	}
}

func TestSystemCascadeActuatorWithController(t *testing.T) {
	path := writeSystemCascadeConfig(t, systemCascadeTestConfig(), 0600)
	runner := newFakeSystemRunner()
	actuator := &SystemCascadeActuator{ConfigPath: path, NftPath: "nft", IPPath: "ip", runner: runner}
	store := NewCascadeStore(filepathJoinTemp(t, "cascades.json"))
	ctrl := NewCascadeController(store, actuator)
	health := &CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: 30}
	exits := []CascadeExit{
		{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
		{ID: "bree", Endpoint: "bree.example.net:28621", Priority: 2, Enabled: true},
	}
	if _, err := ctrl.ApplyCascade("system-http-0001", CascadeProtocolMieru, CascadeApplySpec{Version: 1, Exits: exits, HealthPolicy: health}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.RecordHealth(CascadeProtocolMieru, "bree", true, ctrl.currentTime()); err != nil {
		t.Fatal(err)
	}
	switched, err := ctrl.ManualSwitch(context.Background(), CascadeProtocolMieru, "bree", false)
	if err != nil {
		t.Fatalf("manual switch through system actuator: %v", err)
	}
	if switched.Phase != CascadePhaseActive || switched.ActiveExit != "bree" {
		t.Fatalf("switched state = %+v", switched)
	}
	if observed, err := actuator.ObserveCascadeRoute(context.Background(), CascadeProtocolMieru); err != nil || observed != "bree" {
		t.Fatalf("system observe = %q, %v", observed, err)
	}
	blocked, err := ctrl.Block(context.Background(), CascadeProtocolMieru)
	if err != nil || blocked.Phase != CascadePhaseUnavailable {
		t.Fatalf("block through system actuator = %+v, %v", blocked, err)
	}
	if observed, err := actuator.ObserveCascadeRoute(context.Background(), CascadeProtocolMieru); err != nil || observed != "" {
		t.Fatalf("system blocked observe = %q, %v", observed, err)
	}
}
