package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type splitTestRunner struct {
	mu        sync.Mutex
	calls     []string
	tableJSON string
	tableErr  error
	tables    string
	tablesErr error
}

func (r *splitTestRunner) Run(_ context.Context, stdin, name string, args ...string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	command := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, command)
	if stdin != "" {
		r.calls = append(r.calls, "stdin="+stdin)
	}
	switch strings.Join(args, " ") {
	case "-j -n list table inet avari_cascade":
		return r.tableJSON, r.tableErr
	case "-j -n list tables":
		return r.tables, r.tablesErr
	default:
		return "", fmt.Errorf("unexpected command: %s", command)
	}
}

func (r *splitTestRunner) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *splitTestRunner) setTableError(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tableErr = err
}

type splitTestRoute struct {
	state string
	at    time.Time
}

func (r splitTestRoute) AWGRouteStatus() (string, time.Time) { return r.state, r.at }

func splitNftJSON(objects ...any) string {
	data, err := json.Marshal(map[string]any{"nftables": objects})
	if err != nil {
		panic(err)
	}
	return string(data)
}

func splitTableObject() map[string]any {
	return map[string]any{"table": map[string]any{"family": "inet", "name": "avari_cascade", "handle": 4}}
}

func splitSetObject(name, setType string, elems []any) map[string]any {
	set := map[string]any{"family": "inet", "table": "avari_cascade", "name": name, "type": setType, "handle": 5}
	if elems != nil {
		set["flags"] = []string{"interval"}
		set["auto-merge"] = true
		set["elem"] = elems
	}
	return map[string]any{"set": set}
}

func splitChainObject() map[string]any {
	return map[string]any{"chain": map[string]any{
		"family": "inet", "table": "avari_cascade", "name": "prerouting",
		"type": "filter", "hook": "prerouting", "prio": -200, "policy": "accept",
	}}
}

func splitRuleObject(set string, mark any, peer any, withCounter bool) map[string]any {
	expr := []any{}
	if withCounter {
		expr = append(expr, map[string]any{"counter": map[string]any{"packets": 1, "bytes": 64}})
	}
	expr = append(expr,
		map[string]any{"match": map[string]any{"op": "==", "left": map[string]any{"meta": map[string]any{"key": "iifname"}}, "right": "awg0"}},
		map[string]any{"match": map[string]any{"op": "==", "left": map[string]any{"payload": map[string]any{"protocol": "ip", "field": "saddr"}}, "right": peer}},
		map[string]any{"match": map[string]any{"op": "==", "left": map[string]any{"payload": map[string]any{"protocol": "ip", "field": "daddr"}}, "right": "@" + set}},
		map[string]any{"mangle": map[string]any{"key": map[string]any{"meta": map[string]any{"key": "mark"}}, "value": mark}},
		map[string]any{"accept": nil},
	)
	return map[string]any{"rule": map[string]any{
		"family": "inet", "table": "avari_cascade", "chain": "prerouting", "handle": 10, "expr": expr,
	}}
}

func splitValidNft(mark int, peer any) string {
	return splitNftJSON(
		map[string]any{"metainfo": map[string]any{"version": "1.0.9", "json_schema_version": 1}},
		splitTableObject(),
		splitChainObject(),
		splitSetObject("ru_nets", "ipv4_addr", []any{"10.0.0.0/8"}),
		splitSetObject("extra_ru_nets", "ipv4_addr", nil),
		splitSetObject("extra_foreign_nets", "ipv4_addr", []any{}),
		splitRuleObject("extra_foreign_nets", 0, peer, true),
		splitRuleObject("ru_nets", mark, peer, false),
		splitRuleObject("extra_ru_nets", mark, peer, false),
	)
}

func splitPeer25() any {
	return map[string]any{"prefix": map[string]any{"addr": "10.66.66.128", "len": 25}}
}

func writeSplitObserverFiles(t *testing.T, config string, status any) (string, string) {
	t.Helper()
	dir := t.TempDir()
	statusPath := filepath.Join(dir, "ru-split-status.json")
	configPath := filepath.Join(dir, "cascade-actuator.json")
	if status != nil {
		var data []byte
		switch v := status.(type) {
		case string:
			data = []byte(v)
		default:
			var err error
			data, err = json.Marshal(status)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(statusPath, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	return statusPath, configPath
}

func splitObserver(now time.Time, statusPath, configPath string, runner *splitTestRunner) *AWGSplitObserver {
	o := NewAWGSplitObserverWithPaths(statusPath, configPath)
	o.now = func() time.Time { return now }
	o.runner = runner
	return o
}

func TestAWGSplitObserverStatesAndRouteStatus(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	iso := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339Nano) }
	config := `{"awg":{"peer_cidr":"10.66.66.128/25","ru_mark":81}}`

	cases := []struct {
		name       string
		status     any
		tableJSON  string
		tableErr   error
		tablesJSON string
		tablesErr  error
		route      any
		wantState  string
		wantSets   string
		wantRoute  string
		wantError  string
	}{
		{
			name: "ok",
			status: map[string]any{
				"result": "ok", "source": "ipdeny", "loaded_prefixes": 1200,
				"last_attempt_at": iso(-2 * time.Hour), "last_applied_at": iso(-2 * time.Hour), "data_at": iso(-2 * time.Hour),
			},
			tableJSON: splitValidNft(81, splitPeer25()),
			route:     splitTestRoute{state: "ok", at: now.Add(-time.Minute)},
			wantState: "ok", wantSets: "ok", wantRoute: "ok",
		},
		{
			name: "missing because ru set is empty",
			status: map[string]any{
				"result": "ok", "source": "ipdeny", "loaded_prefixes": 1200,
				"last_applied_at": iso(-time.Hour), "data_at": iso(-time.Hour),
			},
			tableJSON: splitNftJSON(
				splitTableObject(), splitChainObject(),
				splitSetObject("ru_nets", "ipv4_addr", nil),
				splitSetObject("extra_ru_nets", "ipv4_addr", nil),
				splitSetObject("extra_foreign_nets", "ipv4_addr", nil),
				splitRuleObject("extra_foreign_nets", 0, splitPeer25(), false),
				splitRuleObject("ru_nets", 81, splitPeer25(), false),
				splitRuleObject("extra_ru_nets", 81, splitPeer25(), false),
			),
			wantState: "missing", wantSets: "missing", wantRoute: "unknown",
		},
		{
			name: "missing after table disappeared despite successful loader snapshot",
			status: map[string]any{
				"result": "ok", "source": "ipdeny", "loaded_prefixes": 1200,
				"last_applied_at": iso(-time.Hour), "data_at": iso(-time.Hour),
			},
			tableJSON:  "",
			tableErr:   errors.New("no such table"),
			tablesJSON: splitNftJSON(map[string]any{"table": map[string]any{"family": "inet", "name": "other_table"}}),
			wantState:  "missing", wantSets: "missing", wantRoute: "unknown",
		},
		{
			name: "stale list older than 48 hours",
			status: map[string]any{
				"result": "ok", "source": "ipdeny", "loaded_prefixes": 1200,
				"last_applied_at": iso(-time.Hour), "data_at": iso(-49 * time.Hour),
			},
			tableJSON: splitValidNft(81, splitPeer25()),
			wantState: "stale", wantSets: "ok", wantRoute: "unknown",
		},
		{
			name: "degraded bundled fallback without date",
			status: map[string]any{
				"result": "ok", "source": "bundled", "loaded_prefixes": 1200,
				"last_applied_at": iso(-time.Hour),
			},
			tableJSON: splitValidNft(81, splitPeer25()),
			wantState: "degraded", wantSets: "ok", wantRoute: "unknown",
		},
		{
			name: "degraded cache source",
			status: map[string]any{
				"result": "ok", "source": "cache", "loaded_prefixes": 1200,
				"last_applied_at": iso(-time.Hour), "data_at": iso(-2 * time.Hour),
			},
			tableJSON: splitValidNft(81, splitPeer25()),
			wantState: "degraded", wantSets: "ok", wantRoute: "unknown",
		},
		{
			name: "degraded latest load attempt failed while last success is preserved",
			status: map[string]any{
				"result": "error", "source": "ipdeny", "loaded_prefixes": 1200,
				"last_attempt_at": iso(-time.Minute), "last_applied_at": iso(-time.Hour), "data_at": iso(-time.Hour),
				"last_error": "nft_apply_failed",
			},
			tableJSON: splitValidNft(81, splitPeer25()),
			wantState: "degraded", wantSets: "ok", wantRoute: "unknown", wantError: "nft_apply_failed",
		},
		{
			name: "unknown when nft read fails",
			status: map[string]any{
				"result": "ok", "source": "ipdeny", "loaded_prefixes": 1200,
				"last_applied_at": iso(-time.Hour), "data_at": iso(-time.Hour),
			},
			tableErr: errors.New("permission denied"), tablesErr: errors.New("timeout"),
			wantState: "unknown", wantSets: "unknown", wantRoute: "unknown",
		},
		{
			name:      "unknown when snapshot is corrupt",
			status:    "{broken",
			tableJSON: splitValidNft(81, splitPeer25()),
			wantState: "unknown", wantSets: "unknown", wantRoute: "unknown",
		},
		{
			name: "missing config keeps rules unconfirmed as unknown",
			status: map[string]any{
				"result": "ok", "source": "ipdeny", "loaded_prefixes": 1200,
				"last_applied_at": iso(-time.Hour), "data_at": iso(-time.Hour),
			},
			tableJSON: splitValidNft(81, splitPeer25()),
			wantState: "unknown", wantSets: "unknown", wantRoute: "unknown",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config
			if tc.name == "missing config keeps rules unconfirmed as unknown" {
				cfg = "{}"
			}
			statusPath, configPath := writeSplitObserverFiles(t, cfg, tc.status)
			runner := &splitTestRunner{
				tableJSON: tc.tableJSON, tableErr: tc.tableErr,
				tables: tc.tablesJSON, tablesErr: tc.tablesErr,
			}
			obs := splitObserver(now, statusPath, configPath, runner)
			var controller any
			if tc.route != nil {
				controller = tc.route
			}
			got := obs.Observe(context.Background(), controller)
			if got.State != tc.wantState || got.SetsState != tc.wantSets || got.RouteState != tc.wantRoute {
				t.Fatalf("status = %+v, want state=%s sets=%s route=%s", got, tc.wantState, tc.wantSets, tc.wantRoute)
			}
			if got.LastError != tc.wantError {
				t.Fatalf("last_error = %q, want %q", got.LastError, tc.wantError)
			}
			if !got.CheckedAt.Equal(now) {
				t.Fatalf("checked_at = %v, want %v", got.CheckedAt, now)
			}
			if tc.wantRoute != "unknown" {
				if got.RouteCheckedAt == nil || !got.RouteCheckedAt.Equal(tc.route.(splitTestRoute).at) {
					t.Fatalf("route_checked_at = %v", got.RouteCheckedAt)
				}
			}
			if fc, ok := tc.route.(splitTestRoute); ok && fc.state == "ok" && got.RouteState != "ok" {
				t.Fatalf("expected ok route, got %+v", got)
			}
			for _, call := range runner.calls {
				if strings.Contains(call, "curl") || strings.Contains(call, "ru-list-load") {
					t.Fatalf("observation must not launch list loader: %v", runner.calls)
				}
			}
		})
	}
}

func TestAWGSplitObserverRuleValidationLegacyPeerAndCache(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	status := map[string]any{
		"result": "ok", "source": "ipdeny", "loaded_prefixes": 1200,
		"last_applied_at": now.Add(-time.Hour).Format(time.RFC3339Nano),
		"data_at":         now.Add(-time.Hour).Format(time.RFC3339Nano),
	}
	statusPath, configPath := writeSplitObserverFiles(t, `{"awg":{"peer_cidr":"10.66.66.200/32"}}`, status)
	valid := splitValidNft(81, "10.66.66.200")
	runner := &splitTestRunner{tableJSON: valid}
	obs := splitObserver(now, statusPath, configPath, runner)
	routeCalls := 0
	controller := splitTestRouteFunc(func() (string, time.Time) {
		routeCalls++
		return "drift", now
	})
	got := obs.Observe(context.Background(), controller)
	if got.State != "ok" || got.SetsState != "ok" || got.RouteState != "drift" {
		t.Fatalf("legacy /32 status = %+v", got)
	}
	firstCalls := runner.callCount()
	if firstCalls != 1 {
		t.Fatalf("expected one cached nft probe, got %d (%v)", firstCalls, runner.calls)
	}
	// Within cache TTL the nft snapshot is reused, while the route snapshot is read fresh.
	runner.setTableError(errors.New("should not be called within TTL"))
	got = obs.Observe(context.Background(), controller)
	if got.State != "ok" || got.SetsState != "ok" || got.RouteState != "drift" {
		t.Fatalf("cached status = %+v", got)
	}
	if runner.callCount() != firstCalls || routeCalls != 2 {
		t.Fatalf("calls after cached observe: nft=%d route=%d", runner.callCount(), routeCalls)
	}
	obs.now = func() time.Time { return now.Add(splitCacheTTL) }
	got = obs.Observe(context.Background(), controller)
	if got.SetsState != "unknown" || got.State != "unknown" {
		t.Fatalf("expired cache should refresh and fail: %+v", got)
	}
	if runner.callCount() <= firstCalls {
		t.Fatalf("expired cache did not refresh: %v", runner.calls)
	}

	// Foreign rule after RU rules or with a wrong mark is not a valid split layout.
	wrongOrder := splitNftJSON(
		splitTableObject(), splitChainObject(),
		splitSetObject("ru_nets", "ipv4_addr", []any{"10.0.0.0/8"}),
		splitSetObject("extra_ru_nets", "ipv4_addr", nil),
		splitSetObject("extra_foreign_nets", "ipv4_addr", nil),
		splitRuleObject("ru_nets", 81, "10.66.66.200", false),
		splitRuleObject("extra_ru_nets", 81, "10.66.66.200", false),
		splitRuleObject("extra_foreign_nets", 0, "10.66.66.200", false),
	)
	for name, fixture := range map[string]string{
		"wrong order": wrongOrder,
		"wrong mark": splitNftJSON(
			splitTableObject(), splitChainObject(),
			splitSetObject("ru_nets", "ipv4_addr", []any{"10.0.0.0/8"}),
			splitSetObject("extra_ru_nets", "ipv4_addr", nil),
			splitSetObject("extra_foreign_nets", "ipv4_addr", nil),
			splitRuleObject("extra_foreign_nets", 0, "10.66.66.200", false),
			splitRuleObject("ru_nets", 82, "10.66.66.200", false),
			splitRuleObject("extra_ru_nets", 81, "10.66.66.200", false),
		),
	} {
		t.Run(name, func(t *testing.T) {
			sp, cp := writeSplitObserverFiles(t, `{"awg":{"peer_cidr":"10.66.66.200/32"}}`, status)
			o := splitObserver(now, sp, cp, &splitTestRunner{tableJSON: fixture})
			got := o.Observe(context.Background(), nil)
			if got.SetsState != "missing" || got.State != "missing" || got.RouteState != "unknown" {
				t.Fatalf("status = %+v", got)
			}
		})
	}
}

type splitTestRouteFunc func() (string, time.Time)

func (f splitTestRouteFunc) AWGRouteStatus() (string, time.Time) { return f() }

func TestAWGSplitObserverDoesNotRunLoaderAndUsesCancelledRequestContextSafely(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	statusPath, configPath := writeSplitObserverFiles(t, `{"awg":{"peer_cidr":"10.66.66.128/25","ru_mark":81}}`, map[string]any{
		"result": "ok", "source": "ipdeny", "loaded_prefixes": 1200,
		"last_applied_at": now.Format(time.RFC3339Nano), "data_at": now.Format(time.RFC3339Nano),
	})
	runner := &splitTestRunner{tableJSON: splitValidNft(81, splitPeer25())}
	obs := splitObserver(now, statusPath, configPath, runner)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got := obs.Observe(ctx, nil)
	if got.State != "ok" || got.SetsState != "ok" {
		t.Fatalf("cancelled request poisoned observation: %+v", got)
	}
	if len(runner.calls) != 1 || runner.calls[0] != "nft -j -n list table inet avari_cascade" {
		t.Fatalf("unexpected observer commands: %v", runner.calls)
	}
}
