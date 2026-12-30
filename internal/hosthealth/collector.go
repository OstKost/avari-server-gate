// Package hosthealth collects bounded, read-only host observations for Gate.
package hosthealth

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"avari-server-gate/internal/platform/sys"
	"golang.org/x/sys/unix"
)

const Interval = time.Minute

type Sample struct {
	CheckedAt          time.Time      `json:"checked_at"`
	CPUPercent         *float64       `json:"cpu_percent,omitempty"`
	MemoryPercent      *float64       `json:"memory_percent,omitempty"`
	CPU5mMinPercent    *float64       `json:"cpu_5m_min_percent,omitempty"`
	Memory5mMinPercent *float64       `json:"memory_5m_min_percent,omitempty"`
	DiskPercent        *float64       `json:"disk_percent,omitempty"`
	InodesPercent      *float64       `json:"inodes_percent,omitempty"`
	SwapPercent        *float64       `json:"swap_percent,omitempty"`
	SwapTotalBytes     *uint64        `json:"swap_total_bytes,omitempty"`
	Load1              *float64       `json:"load_1,omitempty"`
	UptimeSeconds      *float64       `json:"uptime_seconds,omitempty"`
	BootedAt           *time.Time     `json:"booted_at,omitempty"`
	RebootRequired     *bool          `json:"reboot_required,omitempty"`
	NtpSynchronized    *bool          `json:"ntp_synchronized,omitempty"`
	OOMKills           *uint64        `json:"oom_kills,omitempty"`
	ConntrackPercent   *float64       `json:"conntrack_percent,omitempty"`
	Network            []Network      `json:"network"`
	Services           []Unit         `json:"services"`
	FailedUnitCount    *uint64        `json:"failed_unit_count,omitempty"`
	Interfaces         []AWGInterface `json:"awg_interfaces"`
	QeliPort           int            `json:"qeli_port,omitempty"`
	TrustTunnelPort    int            `json:"trusttunnel_port,omitempty"`
}

type Network struct {
	Name      string `json:"name"`
	RxDropped uint64 `json:"rx_dropped"`
	TxDropped uint64 `json:"tx_dropped"`
}

type Unit struct {
	Name        string     `json:"name"`
	State       string     `json:"state"`
	Restarts    *uint64    `json:"restarts,omitempty"`
	ActiveSince *time.Time `json:"active_since,omitempty"`
}

type AWGInterface struct {
	Name       string `json:"name"`
	ListenPort int    `json:"listen_port"`
}

type Config struct {
	Units           []string
	QeliPort        int
	TrustTunnelPort int
}

type collectorReading struct {
	at          time.Time
	cpu, memory *float64
}

type Collector struct {
	cfg    Config
	runner sys.Runner
	read   func(string) ([]byte, error)
	statfs func(string, *unix.Statfs_t) error
	stat   func(string) (os.FileInfo, error)

	mu       sync.RWMutex
	latest   *Sample
	idle     uint64
	total    uint64
	readings []collectorReading
}

func NewCollector(cfg Config, runner sys.Runner) *Collector {
	return &Collector{cfg: cfg, runner: runner, read: os.ReadFile, statfs: unix.Statfs, stat: os.Stat}
}

func (c *Collector) Latest() *Sample {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.latest
}

func (c *Collector) Run(ctx context.Context) {
	ticker := time.NewTicker(Interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		c.collect(ctx, time.Now().UTC())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func address[T any](value T) *T { return &value }

func percent(part, whole uint64) *float64 {
	if whole == 0 || part > whole {
		return nil
	}
	return address(100 * float64(part) / float64(whole))
}

func intField(s string) (uint64, bool) {
	n, err := strconv.ParseUint(s, 10, 64)
	return n, err == nil
}

func (c *Collector) text(path string) string {
	out, _ := c.read(path)
	return string(out)
}

func (c *Collector) command(ctx context.Context, name string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := c.runner.Run(ctx, "", name, args...)
	return out, err == nil
}

func counters(text string) map[string]uint64 {
	out := map[string]uint64{}
	for line := range strings.SplitSeq(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			if n, ok := intField(fields[1]); ok {
				out[strings.TrimSuffix(fields[0], ":")] = n
			}
		}
	}
	return out
}

func firstFloat(s string) *float64 {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return nil
	}
	value, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || !(value >= 0 && value <= 1e12) {
		return nil
	}
	return &value
}

func cpuCounters(text string) (idle, total uint64, valid bool) {
	line, _, _ := strings.Cut(text, "\n")
	fields := strings.Fields(line)
	if len(fields) < 6 || fields[0] != "cpu" {
		return 0, 0, false
	}
	// guest and guest_nice are already included in user and nice.
	for i, field := range fields[1:min(len(fields), 9)] {
		n, ok := intField(field)
		if !ok {
			return 0, 0, false
		}
		total += n
		if i == 3 || i == 4 {
			idle += n
		}
	}
	return idle, total, total > 0
}

func (c *Collector) collect(ctx context.Context, now time.Time) {
	s := &Sample{
		CheckedAt: now, Network: []Network{}, Services: []Unit{}, Interfaces: []AWGInterface{},
		QeliPort: c.cfg.QeliPort, TrustTunnelPort: c.cfg.TrustTunnelPort,
	}
	proc := c.text("/proc/stat")
	idle, total, valid := cpuCounters(proc)
	if valid && c.total > 0 && total > c.total && idle >= c.idle && idle-c.idle <= total-c.total {
		s.CPUPercent = percent(total-c.total-(idle-c.idle), total-c.total)
	}
	c.idle, c.total = idle, total
	if btime, ok := counters(proc)["btime"]; ok && btime > 0 {
		s.BootedAt = address(time.Unix(int64(btime), 0).UTC())
	}
	memory := counters(c.text("/proc/meminfo"))
	if available, ok := memory["MemAvailable"]; ok && memory["MemTotal"] >= available {
		s.MemoryPercent = percent(memory["MemTotal"]-available, memory["MemTotal"])
	}
	if total, ok := memory["SwapTotal"]; ok {
		s.SwapTotalBytes = address(total * 1024)
		if free, ok := memory["SwapFree"]; ok && total >= free {
			s.SwapPercent = percent(total-free, total)
		}
	}
	s.Load1 = firstFloat(c.text("/proc/loadavg"))
	s.UptimeSeconds = firstFloat(c.text("/proc/uptime"))
	if n, ok := counters(c.text("/proc/vmstat"))["oom_kill"]; ok {
		s.OOMKills = &n
	}
	var fs unix.Statfs_t
	if c.statfs("/", &fs) == nil {
		if uint64(fs.Blocks) >= uint64(fs.Bfree) {
			used := uint64(fs.Blocks) - uint64(fs.Bfree)
			s.DiskPercent = percent(used, used+uint64(fs.Bavail))
		}
		if uint64(fs.Files) >= uint64(fs.Ffree) {
			s.InodesPercent = percent(uint64(fs.Files)-uint64(fs.Ffree), uint64(fs.Files))
		}
	}
	if _, err := c.stat("/run/reboot-required"); err == nil || os.IsNotExist(err) {
		s.RebootRequired = address(err == nil)
	}
	n, ok := intField(strings.TrimSpace(c.text("/proc/sys/net/netfilter/nf_conntrack_count")))
	maximum, _ := intField(strings.TrimSpace(c.text("/proc/sys/net/netfilter/nf_conntrack_max")))
	if ok {
		s.ConntrackPercent = percent(n, maximum)
	}
	s.Network = networkStats(c.text("/proc/net/dev"))
	c.collectServices(ctx, s)
	c.collectInterfaces(ctx, s)
	if len(c.readings) > 0 && now.Sub(c.readings[len(c.readings)-1].at) > 90*time.Second {
		c.readings = nil
	}
	c.readings = append(c.readings, collectorReading{at: now, cpu: s.CPUPercent, memory: s.MemoryPercent})
	for len(c.readings) > 1 && now.Sub(c.readings[1].at) >= 5*time.Minute {
		c.readings = c.readings[1:]
	}
	if now.Sub(c.readings[0].at) >= 5*time.Minute {
		s.CPU5mMinPercent = minimum(c.readings, func(r collectorReading) *float64 { return r.cpu })
		s.Memory5mMinPercent = minimum(c.readings, func(r collectorReading) *float64 { return r.memory })
	}
	if ctx.Err() == nil {
		c.mu.Lock()
		c.latest = s
		c.mu.Unlock()
	}
}

func minimum(readings []collectorReading, read func(collectorReading) *float64) *float64 {
	value := 100.0
	for _, sample := range readings {
		n := read(sample)
		if n == nil {
			return nil
		}
		value = min(value, *n)
	}
	return &value
}

func networkStats(raw string) []Network {
	out := []Network{}
	for line := range strings.SplitSeq(raw, "\n") {
		name, values, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		fields := strings.Fields(values)
		if len(fields) < 16 || name == "lo" || name == "" || len(out) >= 32 {
			continue
		}
		rx, rxOK := intField(fields[3])
		tx, txOK := intField(fields[11])
		if rxOK && txOK {
			out = append(out, Network{Name: name, RxDropped: rx, TxDropped: tx})
		}
	}
	return out
}

func (c *Collector) collectServices(ctx context.Context, s *Sample) {
	if out, ok := c.command(ctx, "timedatectl", "show", "--property=NTPSynchronized", "--value"); ok && (out == "yes" || out == "no") {
		s.NtpSynchronized = address(out == "yes")
	}
	if out, ok := c.command(ctx, "systemctl", "list-units", "--state=failed", "--type=service", "--no-legend", "--no-pager", "--plain"); ok {
		count := uint64(0)
		for line := range strings.SplitSeq(out, "\n") {
			if strings.TrimSpace(line) != "" {
				count++
			}
		}
		s.FailedUnitCount = &count
	}
	args := []string{"show", "--no-pager", "--property=Id,LoadState,ActiveState,NRestarts,ActiveEnterTimestampMonotonic", "--"}
	args = append(args, c.cfg.Units...)
	// Some versions return non-zero for a missing unit and still describe installed units.
	out, _ := c.command(ctx, "systemctl", args...)
	for unit := range strings.SplitSeq(out, "\n\n") {
		props := map[string]string{}
		for line := range strings.SplitSeq(unit, "\n") {
			if key, value, ok := strings.Cut(line, "="); ok {
				props[key] = value
			}
		}
		if props["Id"] == "" || props["LoadState"] == "not-found" {
			continue
		}
		switch state := props["ActiveState"]; state {
		case "active", "inactive", "failed", "activating", "deactivating", "reloading":
			info := Unit{Name: props["Id"], State: state}
			if restarts, ok := intField(props["NRestarts"]); ok {
				info.Restarts = &restarts
			}
			if monotonic, ok := intField(props["ActiveEnterTimestampMonotonic"]); ok && monotonic > 0 && s.BootedAt != nil {
				at := s.BootedAt.Add(time.Duration(monotonic) * time.Microsecond)
				if !at.After(s.CheckedAt.Add(time.Minute)) {
					info.ActiveSince = &at
				}
			}
			s.Services = append(s.Services, info)
		}
	}
}

func (c *Collector) collectInterfaces(ctx context.Context, s *Sample) {
	out, _ := c.command(ctx, "awg", "show", "interfaces")
	for _, name := range strings.Fields(out) {
		if name != "awg0" && name != "awg1" {
			continue
		}
		port, ok := c.command(ctx, "awg", "show", name, "listen-port")
		if n, valid := intField(strings.TrimSpace(port)); ok && valid && n > 0 && n <= 65535 {
			s.Interfaces = append(s.Interfaces, AWGInterface{Name: name, ListenPort: int(n)})
		}
	}
}
