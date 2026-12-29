package cascade

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"reflect"
	"sync"
	"time"

	"avari-server-gate/internal/platform/sys"
)

const (
	splitTable    = "avari_cascade"
	splitChain    = "prerouting"
	splitCacheTTL = 10 * time.Second
	splitMaxAge   = 48 * time.Hour
)

// AWGSplitStatus is an observation of Entry runtime, independent of cascade policy.
type AWGSplitStatus struct {
	State          string     `json:"state"`
	SetsState      string     `json:"sets_state"`
	CheckedAt      time.Time  `json:"checked_at"`
	LastAttemptAt  *time.Time `json:"last_attempt_at,omitempty"`
	LastAppliedAt  *time.Time `json:"last_applied_at,omitempty"`
	DataAt         *time.Time `json:"data_at,omitempty"`
	Source         string     `json:"source,omitempty"`
	LoadedPrefixes int        `json:"loaded_prefixes,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	RouteState     string     `json:"route_state"`
	RouteCheckedAt *time.Time `json:"route_checked_at,omitempty"`
}

type awgRouteObserver interface {
	AWGRouteStatus() (state string, checkedAt time.Time)
}

// AWGSplitObserver reads only. The launch loader remains responsible for updating nftables.
type AWGSplitObserver struct {
	mu         sync.Mutex
	cached     AWGSplitStatus
	now        func() time.Time
	configPath string
	statusPath string
	runner     cascadeCommandRunner
}

func NewAWGSplitObserver() *AWGSplitObserver {
	return NewAWGSplitObserverWithPaths("/var/lib/avari/ru-split-status.json", DefaultCascadeActuatorConfigPath)
}

// NewAWGSplitObserverWithPaths is used by tests and isolated harnesses that
// need the same read-only observation against temporary files.
func NewAWGSplitObserverWithPaths(statusPath, configPath string) *AWGSplitObserver {
	o := &AWGSplitObserver{
		now:        time.Now,
		configPath: DefaultCascadeActuatorConfigPath,
		statusPath: "/var/lib/avari/ru-split-status.json",
		runner:     sys.ExecRunner{},
	}
	if statusPath != "" {
		o.statusPath = statusPath
	}
	if configPath != "" {
		o.configPath = configPath
	}
	return o
}

func (o *AWGSplitObserver) Observe(ctx context.Context, controller any) AWGSplitStatus {
	if ctx == nil {
		ctx = context.Background()
	}
	o.mu.Lock()
	now := o.now()
	if age := now.Sub(o.cached.CheckedAt); age < 0 || age >= splitCacheTTL {
		// A disconnected client must not poison the shared observation.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		o.cached = o.read(ctx, now)
		cancel()
	}
	status := o.cached
	o.mu.Unlock()

	status.RouteState = "unknown"
	if observer, ok := controller.(awgRouteObserver); ok {
		state, checkedAt := observer.AWGRouteStatus()
		if !checkedAt.IsZero() && (state == "ok" || state == "drift" || state == "unknown") {
			checkedAt = checkedAt.UTC()
			status.RouteState = state
			status.RouteCheckedAt = &checkedAt
		}
	}
	return status
}

type splitLoaderStatus struct {
	LastAttemptAt  *time.Time `json:"last_attempt_at"`
	LastAppliedAt  *time.Time `json:"last_applied_at"`
	DataAt         *time.Time `json:"data_at"`
	Source         string     `json:"source"`
	LoadedPrefixes int        `json:"loaded_prefixes"`
	LastError      string     `json:"last_error"`
	Result         string     `json:"result"`
}

func (o *AWGSplitObserver) read(ctx context.Context, now time.Time) AWGSplitStatus {
	status := AWGSplitStatus{State: "unknown", SetsState: "unknown", CheckedAt: now.UTC()}
	var loader splitLoaderStatus
	data, err := os.ReadFile(o.statusPath)
	switch {
	case err == nil:
		if json.Unmarshal(data, &loader) != nil || (loader.Result != "ok" && loader.Result != "error") {
			return status
		}
		status.LastAttemptAt = loader.LastAttemptAt
		status.LastAppliedAt = loader.LastAppliedAt
		status.DataAt = loader.DataAt
		status.LoadedPrefixes = max(loader.LoadedPrefixes, 0)
		switch loader.Source {
		case "ipdeny", "bundled", "cache":
			status.Source = loader.Source
		}
		switch loader.LastError {
		case "list_unavailable", "nft_table_unavailable", "nft_apply_failed", "io_failed":
			status.LastError = loader.LastError
		}
	case !errors.Is(err, os.ErrNotExist):
		return status
	}
	status.SetsState = o.readSets(ctx)
	switch {
	case status.SetsState != "ok":
		status.State = status.SetsState
	case status.DataAt != nil && now.Sub(*status.DataAt) > splitMaxAge:
		status.State = "stale"
	case status.Source != "ipdeny", status.DataAt == nil, status.DataAt.After(now),
		status.LastAppliedAt == nil, status.LoadedPrefixes == 0, loader.Result != "ok":
		status.State = "degraded"
	default:
		status.State = "ok"
	}
	return status
}

type splitNFTObject struct {
	Family string            `json:"family"`
	Table  string            `json:"table"`
	Name   string            `json:"name"`
	Type   string            `json:"type"`
	Hook   string            `json:"hook"`
	Chain  string            `json:"chain"`
	Elem   []json.RawMessage `json:"elem"`
	Expr   []map[string]any  `json:"expr"`
}

func (o *AWGSplitObserver) readNFT(ctx context.Context, args ...string) ([]map[string]splitNFTObject, error) {
	raw, err := o.runner.Run(ctx, "", "nft", append([]string{"-j", "-n", "list"}, args...)...)
	if err != nil {
		return nil, err
	}
	var result struct {
		Objects []map[string]splitNFTObject `json:"nftables"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return nil, err
	}
	if result.Objects == nil {
		return nil, errors.New("missing nftables objects")
	}
	return result.Objects, nil
}

func (o *AWGSplitObserver) readSets(ctx context.Context) string {
	objects, err := o.readNFT(ctx, "table", "inet", splitTable)
	if err != nil {
		// A successful table listing distinguishes a deleted table from a read failure.
		tables, listErr := o.readNFT(ctx, "tables")
		if listErr == nil {
			for _, object := range tables {
				if table := object["table"]; table.Family == "inet" && table.Name == splitTable {
					return "unknown"
				}
			}
			return "missing"
		}
		return "unknown"
	}

	sets := make(map[string]splitNFTObject)
	hasChain := false
	var rules [][]map[string]any
	for _, object := range objects {
		if set := object["set"]; set.Family == "inet" && set.Table == splitTable {
			sets[set.Name] = set
		}
		if chain := object["chain"]; chain.Family == "inet" && chain.Table == splitTable &&
			chain.Name == splitChain && chain.Type == "filter" && chain.Hook == splitChain {
			hasChain = true
		}
		if rule := object["rule"]; rule.Family == "inet" && rule.Table == splitTable && rule.Chain == splitChain {
			rules = append(rules, rule.Expr)
		}
	}
	for _, name := range []string{"ru_nets", "extra_ru_nets", "extra_foreign_nets"} {
		if sets[name].Type != "ipv4_addr" {
			return "missing"
		}
	}
	// nftables merges intervals. The loader's prefix count describes its input.
	if !hasChain || len(sets["ru_nets"].Elem) == 0 {
		return "missing"
	}
	peer, mark, ok := o.splitBinding()
	if !ok {
		return "unknown"
	}
	positions := make(map[string]int)
	for i, rule := range rules {
		for _, name := range []string{"extra_foreign_nets", "ru_nets", "extra_ru_nets"} {
			wantMark := mark
			if name == "extra_foreign_nets" {
				wantMark = 0
			}
			if _, found := positions[name]; !found && matchesSplitRule(rule, peer, name, wantMark) {
				positions[name] = i
			}
		}
	}
	if len(positions) != 3 || positions["extra_foreign_nets"] > min(positions["ru_nets"], positions["extra_ru_nets"]) {
		return "missing"
	}
	return "ok"
}

func (o *AWGSplitObserver) splitBinding() (netip.Prefix, int, bool) {
	// Read just the fields needed here. The actuator owns validation of its full config.
	var config struct {
		AWG struct {
			PeerCIDR string `json:"peer_cidr"`
			RUMark   int    `json:"ru_mark"`
		} `json:"awg"`
	}
	data, err := os.ReadFile(o.configPath)
	if err != nil || json.Unmarshal(data, &config) != nil {
		return netip.Prefix{}, 0, false
	}
	peer, err := netip.ParsePrefix(config.AWG.PeerCIDR)
	mark := config.AWG.RUMark
	if mark == 0 {
		mark = 0x51 // Launch configs rendered before ru_mark became explicit.
	}
	return peer, mark, err == nil && peer.Addr().Is4()
}

func matchesSplitRule(rule []map[string]any, peer netip.Prefix, set string, mark int) bool {
	type object = map[string]any
	match := func(left object, right any) object {
		return object{"match": object{"left": left, "op": "==", "right": right}}
	}
	meta := func(key string) object { return object{"meta": object{"key": key}} }
	ip := func(field string) object { return object{"payload": object{"protocol": "ip", "field": field}} }
	var source any = peer.Addr().String()
	if peer.Bits() != 32 {
		source = object{"prefix": object{"addr": source, "len": float64(peer.Bits())}}
	}
	want := []object{
		match(meta("iifname"), "awg0"),
		match(ip("saddr"), source),
		match(ip("daddr"), "@"+set),
		{"mangle": object{"key": meta("mark"), "value": float64(mark)}},
		{"accept": nil},
	}
	i := 0
	for _, statement := range rule {
		if _, counter := statement["counter"]; counter && len(statement) == 1 {
			continue
		}
		if i >= len(want) || !reflect.DeepEqual(statement, want[i]) {
			return false
		}
		i++
	}
	return i == len(want)
}
