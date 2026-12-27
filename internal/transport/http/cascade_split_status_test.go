package http

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"avari-server-gate/internal/gateclient"
	"avari-server-gate/internal/service"
)

func fakeNftRunner(t *testing.T, output string) {
	t.Helper()
	dir := t.TempDir()
	outPath := filepath.Join(dir, "nft.json")
	if err := os.WriteFile(outPath, []byte(output), 0600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncat \"$FAKE_NFT_OUT\"\n"
	nftPath := filepath.Join(dir, "nft")
	if err := os.WriteFile(nftPath, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_NFT_OUT", outPath)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func splitHTTPTestNft(table bool) string {
	if !table {
		return `{"nftables":[]}`
	}
	return `{"nftables":[
	  {"table":{"family":"inet","name":"avari_cascade","handle":4}},
	  {"chain":{"family":"inet","table":"avari_cascade","name":"prerouting","type":"filter","hook":"prerouting","prio":-200,"policy":"accept"}},
	  {"set":{"family":"inet","table":"avari_cascade","name":"ru_nets","type":"ipv4_addr","flags":["interval"],"auto-merge":true,"elem":["10.0.0.0/8"]}},
	  {"set":{"family":"inet","table":"avari_cascade","name":"extra_ru_nets","type":"ipv4_addr","flags":["interval"],"auto-merge":true}},
	  {"set":{"family":"inet","table":"avari_cascade","name":"extra_foreign_nets","type":"ipv4_addr","flags":["interval"],"auto-merge":true}},
	  {"rule":{"family":"inet","table":"avari_cascade","chain":"prerouting","handle":10,"expr":[
	    {"match":{"op":"==","left":{"meta":{"key":"iifname"}},"right":"awg0"}},
	    {"match":{"op":"==","left":{"payload":{"protocol":"ip","field":"saddr"}},"right":{"prefix":{"addr":"10.66.66.128","len":25}}}},
	    {"match":{"op":"==","left":{"payload":{"protocol":"ip","field":"daddr"}},"right":"@extra_foreign_nets"}},
	    {"mangle":{"key":{"meta":{"key":"mark"}},"value":0}},
	    {"accept":null}
	  ]}},
	  {"rule":{"family":"inet","table":"avari_cascade","chain":"prerouting","handle":11,"expr":[
	    {"match":{"op":"==","left":{"meta":{"key":"iifname"}},"right":"awg0"}},
	    {"match":{"op":"==","left":{"payload":{"protocol":"ip","field":"saddr"}},"right":{"prefix":{"addr":"10.66.66.128","len":25}}}},
	    {"match":{"op":"==","left":{"payload":{"protocol":"ip","field":"daddr"}},"right":"@ru_nets"}},
	    {"mangle":{"key":{"meta":{"key":"mark"}},"value":81}},
	    {"accept":null}
	  ]}},
	  {"rule":{"family":"inet","table":"avari_cascade","chain":"prerouting","handle":12,"expr":[
	    {"match":{"op":"==","left":{"meta":{"key":"iifname"}},"right":"awg0"}},
	    {"match":{"op":"==","left":{"payload":{"protocol":"ip","field":"saddr"}},"right":{"prefix":{"addr":"10.66.66.128","len":25}}}},
	    {"match":{"op":"==","left":{"payload":{"protocol":"ip","field":"daddr"}},"right":"@extra_ru_nets"}},
	    {"mangle":{"key":{"meta":{"key":"mark"}},"value":81}},
	    {"accept":null}
	  ]}}
	]}`
}

func setupSplitHTTPTest(t *testing.T) (*gateclient.ClientWithResponses, *Server, context.Context) {
	t.Helper()
	srv, old, token := setupTestServer(t)
	store := service.NewCascadeStore(filepath.Join(t.TempDir(), "cascades.json"))
	ctrl := service.NewCascadeController(store, newHTTPCascadeActuator())
	ctrl.SetProbe(&httpCascadeProbe{failures: map[string]bool{}})
	srv.adminSvc.SetCascadeController(ctrl)
	client, err := gateclient.NewClientWithResponses(old.BaseURL, gateclient.WithRequestEditorFn(func(ctx context.Context, r *http.Request) error {
		r.Header.Set("Authorization", "Bearer "+token)
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	for _, protocol := range []service.CascadeProtocol{service.CascadeProtocolMieru, service.CascadeProtocolAmneziaWG} {
		if _, err := ctrl.ApplyCascade("split-"+string(protocol), protocol, service.CascadeApplySpec{
			Version: 1,
			Exits:   []service.CascadeExit{{ID: "bree", Endpoint: "bree.example.invalid:28621", Priority: 1, Enabled: true}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	return client, srv, context.Background()
}

func TestHTTP_CascadeListIncludesAWGSplitStatusOnlyForAWG(t *testing.T) {
	now := time.Now().UTC()
	configPath := filepath.Join(t.TempDir(), "cascade-actuator.json")
	if err := os.WriteFile(configPath, []byte(`{"awg":{"peer_cidr":"10.66.66.128/25","ru_mark":81}}`), 0600); err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(t.TempDir(), "ru-split-status.json")
	status := `{"result":"ok","source":"ipdeny","loaded_prefixes":1024,"last_attempt_at":"` +
		now.Add(-time.Minute).Format(time.RFC3339Nano) + `","last_applied_at":"` +
		now.Add(-time.Minute).Format(time.RFC3339Nano) + `","data_at":"` +
		now.Add(-time.Hour).Format(time.RFC3339Nano) + `"}`
	if err := os.WriteFile(statusPath, []byte(status), 0600); err != nil {
		t.Fatal(err)
	}
	fakeNftRunner(t, splitHTTPTestNft(true))
	client, srv, ctx := setupSplitHTTPTest(t)
	srv.split = service.NewAWGSplitObserverWithPaths(statusPath, configPath)

	list, err := client.ListCascadesWithResponse(ctx)
	if err != nil || list.StatusCode() != 200 || list.JSON200 == nil {
		t.Fatalf("list cascades = %+v, %v", list, err)
	}
	for _, cascade := range list.JSON200.Cascades {
		switch cascade.Protocol {
		case gateclient.CascadeProtocol("awg"):
			if cascade.SplitStatus == nil {
				t.Fatal("awg cascade missing split_status")
			}
			got := cascade.SplitStatus
			if got.State != gateclient.AWGSplitStatusStateOk ||
				got.SetsState != gateclient.AWGSplitStatusSetsStateOk ||
				got.RouteState != gateclient.AWGSplitStatusRouteStateUnknown {
				t.Fatalf("awg split status = %+v", got)
			}
			if got.Source == nil || *got.Source != gateclient.Ipdeny || got.LoadedPrefixes == nil || *got.LoadedPrefixes != 1024 {
				t.Fatalf("awg split source/prefixes = %+v", got)
			}
			if got.CheckedAt.IsZero() || got.DataAt == nil || got.LastAppliedAt == nil {
				t.Fatalf("awg split timestamps = %+v", got)
			}
		default:
			if cascade.SplitStatus != nil {
				t.Fatalf("non-AWG cascade leaked split_status: %+v", cascade.Protocol)
			}
		}
	}
}

func TestHTTP_CascadeListReportsMissingAWGSetsAndUnknownRouteWhenControllerLacksSnapshot(t *testing.T) {
	now := time.Now().UTC()
	configPath := filepath.Join(t.TempDir(), "cascade-actuator.json")
	if err := os.WriteFile(configPath, []byte(`{"awg":{"peer_cidr":"10.66.66.128/25","ru_mark":81}}`), 0600); err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(t.TempDir(), "ru-split-status.json")
	status := `{"result":"ok","source":"ipdeny","loaded_prefixes":1024,"last_applied_at":"` +
		now.Add(-time.Minute).Format(time.RFC3339Nano) + `","data_at":"` +
		now.Add(-time.Hour).Format(time.RFC3339Nano) + `"}`
	if err := os.WriteFile(statusPath, []byte(status), 0600); err != nil {
		t.Fatal(err)
	}
	fakeNftRunner(t, splitHTTPTestNft(false))
	client, srv, ctx := setupSplitHTTPTest(t)
	srv.split = service.NewAWGSplitObserverWithPaths(statusPath, configPath)

	list, err := client.ListCascadesWithResponse(ctx)
	if err != nil || list.StatusCode() != 200 || list.JSON200 == nil {
		t.Fatalf("list cascades = %+v, %v", list, err)
	}
	for _, cascade := range list.JSON200.Cascades {
		if cascade.Protocol != gateclient.CascadeProtocol("awg") {
			continue
		}
		if cascade.SplitStatus == nil {
			t.Fatal("awg cascade missing split_status")
		}
		got := cascade.SplitStatus
		if got.State != gateclient.AWGSplitStatusStateMissing ||
			got.SetsState != gateclient.AWGSplitStatusSetsStateMissing ||
			got.RouteState != gateclient.AWGSplitStatusRouteStateUnknown {
			t.Fatalf("awg split status = %+v", got)
		}
		if got.LastError != nil {
			t.Fatalf("unexpected last_error: %+v", got.LastError)
		}
		return
	}
	t.Fatal("awg cascade not returned")
}
