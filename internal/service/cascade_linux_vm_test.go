//go:build linux

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func linuxVMCommand(t *testing.T, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %v: %v: %s %s", name, args, err, out.String(), stderr.String())
	}
	return strings.TrimSpace(out.String())
}

func linuxVMCommandStdin(t *testing.T, name, stdin string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %v: %v: %s %s", name, args, err, out.String(), stderr.String())
	}
}

func TestCascadeLinuxSocketMark(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("SO_MARK test requires root/CAP_NET_ADMIN")
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	if err := setCascadeSocketMark(fd, 2211); err != nil {
		t.Fatalf("set SO_MARK: %v", err)
	}
	mark, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_MARK)
	if err != nil || mark != 2211 {
		t.Fatalf("SO_MARK = %d, %v", mark, err)
	}
}

func TestSystemCascadeActuatorRealLinuxCommands(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("real nft/ip actuator test requires root")
	}
	if _, err := exec.LookPath("nft"); err != nil {
		t.Skip("nft not installed")
	}
	if _, err := exec.LookPath("ip"); err != nil {
		t.Skip("ip not installed")
	}
	// Isolated table and links inside the disposable Linux VM.
	_, _ = exec.Command("nft", "delete", "table", "inet", "avari_cascade").CombinedOutput()
	_, _ = exec.Command("ip", "link", "del", "awg-narsil").CombinedOutput()
	_, _ = exec.Command("ip", "link", "del", "awg-bree").CombinedOutput()
	_, _ = exec.Command("ip", "-4", "rule", "del", "pref", "2199").CombinedOutput()
	defer func() {
		_, _ = exec.Command("nft", "delete", "table", "inet", "avari_cascade").CombinedOutput()
		_, _ = exec.Command("ip", "link", "del", "awg-narsil").CombinedOutput()
		_, _ = exec.Command("ip", "link", "del", "awg-bree").CombinedOutput()
		_, _ = exec.Command("ip", "-4", "rule", "del", "pref", "2199").CombinedOutput()
	}()

	nftConfig := `table inet avari_cascade {
  map cascade_marks_mieru {
    type uid : mark;
  }
  map cascade_marks_hy2 {
    type uid : mark;
  }
  chain output {
    type route hook output priority -200; policy accept;
    meta skuid 9100 meta mark set meta skuid map @cascade_marks_mieru
    meta skuid 9200 meta mark set meta skuid map @cascade_marks_hy2
    meta skuid { 9100, 9200 } meta mark 0 ct direction original drop
  }
}`
	linuxVMCommandStdin(t, "nft", nftConfig, "-f", "-")
	linuxVMCommand(t, "ip", "link", "add", "awg-narsil", "type", "veth", "peer", "name", "peer-narsil")
	linuxVMCommand(t, "ip", "link", "add", "awg-bree", "type", "veth", "peer", "name", "peer-bree")
	for _, iface := range []string{"awg-narsil", "peer-narsil", "awg-bree", "peer-bree"} {
		linuxVMCommand(t, "ip", "link", "set", iface, "up")
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "cascade-actuator.json")
	cfg := SystemCascadeConfig{
		Mieru: &CascadeUIDBinding{UID: 9100, ExitTables: map[string]int{"narsil": 2211, "bree": 2212}},
		Hy2:   &CascadeUIDBinding{UID: 9200, ExitTables: map[string]int{"narsil": 2221, "bree": 2222}},
		AWG: &CascadeAWGBinding{
			PeerCIDR:       "10.66.66.99/32",
			Table:          2199,
			ExitInterfaces: map[string]string{"narsil": "awg-narsil", "bree": "awg-bree"},
			ExitTables:     map[string]int{"narsil": 2101, "bree": 2102},
		},
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	actuator := &SystemCascadeActuator{ConfigPath: cfgPath, NftPath: "nft", IPPath: "ip"}
	ctx := context.Background()

	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolMieru, "narsil"); err != nil {
		t.Fatalf("real nft apply mieru: %v", err)
	}
	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolMieru); err != nil || observed != "narsil" {
		t.Fatalf("real nft observe mieru = %q, %v", observed, err)
	}
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolHysteria2, "bree"); err != nil {
		t.Fatalf("real nft apply hy2: %v", err)
	}
	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolHysteria2); err != nil || observed != "bree" {
		t.Fatalf("real nft observe hy2 = %q, %v", observed, err)
	}
	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolMieru); err != nil || observed != "narsil" {
		t.Fatalf("hy2 changed mieru: %q, %v", observed, err)
	}
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolMieru, ""); err != nil {
		t.Fatalf("real nft block mieru: %v", err)
	}
	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolMieru); err != nil || observed != "" {
		t.Fatalf("real nft blocked observe = %q, %v", observed, err)
	}
	if observed, _ := actuator.ObserveCascadeRoute(ctx, CascadeProtocolHysteria2); observed != "bree" {
		t.Fatalf("blocking mieru changed hy2: %q", observed)
	}
	chain := linuxVMCommand(t, "nft", "list", "chain", "inet", "avari_cascade", "output")
	if !strings.Contains(chain, "ct direction original drop") || !strings.Contains(chain, "meta mark 0x") {
		t.Fatalf("real nft chain lacks fail-closed drop: %s", chain)
	}

	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolAmneziaWG, "narsil"); err != nil {
		t.Fatalf("real ip apply awg narsil: %v", err)
	}
	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolAmneziaWG); err != nil || observed != "narsil" {
		t.Fatalf("real ip observe awg narsil = %q, %v", observed, err)
	}
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolAmneziaWG, "bree"); err != nil {
		t.Fatalf("real ip apply awg bree: %v", err)
	}
	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolAmneziaWG); err != nil || observed != "bree" {
		t.Fatalf("real ip observe awg bree = %q, %v", observed, err)
	}
	routes := linuxVMCommand(t, "ip", "-4", "route", "show", "table", "2199")
	if strings.Count(routes, "default dev ") != 1 || !strings.Contains(routes, "default dev awg-bree") || !strings.Contains(routes, "unreachable default") {
		t.Fatalf("unexpected AWG route table after switch: %s", routes)
	}
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolAmneziaWG, ""); err != nil {
		t.Fatalf("real ip block awg: %v", err)
	}
	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolAmneziaWG); err != nil || observed != "" {
		t.Fatalf("real ip blocked observe = %q, %v", observed, err)
	}
	routes = linuxVMCommand(t, "ip", "-4", "route", "show", "table", "2199")
	if strings.Contains(routes, "default dev ") || !strings.Contains(routes, "unreachable default") {
		t.Fatalf("AWG block is not fail closed: %s", routes)
	}
	rules := linuxVMCommand(t, "ip", "-4", "rule", "show", "pref", "2199")
	if !strings.Contains(rules, "from 10.66.66.99") || !strings.Contains(rules, "lookup 2199") {
		t.Fatalf("AWG rule missing: %s", rules)
	}

	// Real SO_MARK probe against a local Linux TCP listener.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	probeCfg := cfg
	probeCfg.ProbeTargets = []string{listener.Addr().String()}
	probeData, _ := json.Marshal(probeCfg)
	probePath := filepath.Join(dir, "probe-actuator.json")
	if err := os.WriteFile(probePath, probeData, 0600); err != nil {
		t.Fatal(err)
	}
	probe := &SystemCascadeProbe{ConfigPath: probePath, Timeout: 2 * time.Second}
	if err := probe.ProbeCascadeExit(ctx, CascadeProtocolMieru, CascadeExit{ID: "narsil"}); err != nil {
		t.Fatalf("real SO_MARK probe: %v", err)
	}
	// A closed port is a failed probe, not a false success.
	probeCfg.ProbeTargets = []string{"127.0.0.1:1"}
	probeData, _ = json.Marshal(probeCfg)
	if err := os.WriteFile(probePath, probeData, 0600); err != nil {
		t.Fatal(err)
	}
	if err := probe.ProbeCascadeExit(ctx, CascadeProtocolMieru, CascadeExit{ID: "narsil"}); !errors.Is(err, ErrCascadeProbeFailed) {
		t.Fatalf("closed probe target = %v", err)
	}
}
