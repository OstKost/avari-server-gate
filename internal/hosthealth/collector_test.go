package hosthealth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"avari-server-gate/internal/platform/sys"
	"golang.org/x/sys/unix"
)

func TestCollectHostHealthAcrossFiveMinutes(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	tick := uint64(0)
	cfg := Config{Units: []string{"mita.service"}, QeliPort: 4553}
	c := NewCollector(cfg, sys.RunnerFunc(func(_ context.Context, _, command string, args ...string) (string, error) {
		switch command + " " + strings.Join(args, " ") {
		case "timedatectl show --property=NTPSynchronized --value":
			return "yes", nil
		case "systemctl list-units --state=failed --type=service --no-legend --no-pager --plain":
			return "example.service loaded failed failed", nil
		case "systemctl show --no-pager --property=Id,LoadState,ActiveState,NRestarts,ActiveEnterTimestampMonotonic -- mita.service":
			return "Id=mita.service\nLoadState=loaded\nActiveState=active\nNRestarts=3\nActiveEnterTimestampMonotonic=1000000", nil
		case "awg show interfaces":
			return "awg0 awg1 customer-device", nil
		case "awg show awg0 listen-port":
			return "45820", nil
		case "awg show awg1 listen-port":
			return "54101", nil
		default:
			return "", fmt.Errorf("unexpected command %s %v", command, args)
		}
	}))
	c.read = func(path string) ([]byte, error) {
		files := map[string]string{
			"/proc/stat":    fmt.Sprintf("cpu %d 0 0 %d 0 0 0 0 40 0\nbtime %d\n", 100+85*tick, 100+15*tick, now.Add(-time.Hour).Unix()),
			"/proc/meminfo": "MemTotal: 100 kB\nMemAvailable: 4 kB\nSwapTotal: 10 kB\nSwapFree: 3 kB\n",
			"/proc/loadavg": "1.20 0.30 1.50 1/100 10",
			"/proc/uptime":  "3600.00 1400.00",
			"/proc/vmstat":  "oom_kill 4\n",
			"/proc/net/dev": "eth0: 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16\n",
			"/proc/sys/net/netfilter/nf_conntrack_count": "95\n",
			"/proc/sys/net/netfilter/nf_conntrack_max":   "100\n",
		}
		if value, ok := files[path]; ok {
			return []byte(value), nil
		}
		return nil, os.ErrNotExist
	}
	c.statfs = func(_ string, stat *unix.Statfs_t) error {
		stat.Blocks, stat.Bfree, stat.Bavail = 100, 25, 20
		stat.Files, stat.Ffree = 100, 8
		return nil
	}
	c.stat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	for tick = 0; tick <= 6; tick++ {
		c.collect(context.Background(), now.Add(time.Duration(tick)*time.Minute))
		sample := c.Latest()
		if tick < 6 && sample.CPU5mMinPercent != nil {
			t.Fatalf("committed sustained CPU before five valid minutes: %+v", sample)
		}
	}
	s := c.Latest()
	if s.CPU5mMinPercent == nil || *s.CPU5mMinPercent != 85 || s.Memory5mMinPercent == nil || *s.Memory5mMinPercent != 96 {
		t.Fatalf("sustained percentages = %+v", s)
	}
	if len(s.Services) != 1 || *s.Services[0].Restarts != 3 || s.Services[0].ActiveSince == nil ||
		len(s.Interfaces) != 2 || s.Interfaces[0].ListenPort != 45820 || s.Interfaces[1].ListenPort != 54101 {
		t.Fatalf("service/interface observations = %v / %v", s.Services, s.Interfaces)
	}
	if len(s.Network) != 1 || s.Network[0].RxDropped != 4 || s.Network[0].TxDropped != 12 ||
		*s.OOMKills != 4 || *s.FailedUnitCount != 1 || *s.ConntrackPercent != 95 || *s.InodesPercent != 92 {
		t.Fatalf("counters = %+v", s)
	}
	c.read = func(string) ([]byte, error) { return nil, errors.New("unavailable") }
	c.collect(context.Background(), now.Add(10*time.Minute))
	s = c.Latest()
	if s.CPUPercent != nil || s.CPU5mMinPercent != nil || s.Memory5mMinPercent != nil || s.OOMKills != nil || s.ConntrackPercent != nil {
		t.Fatalf("missing readings became measurements: %+v", s)
	}
}
