package credential

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	// DefaultAWGCascadeModesMarkerPath opts an AWG cascade entry into Gate
	// managed split/full modes. Without this marker Gate preserves legacy
	// all-split behavior and never touches the nft set.
	DefaultAWGCascadeModesMarkerPath = "/etc/avari-server-gate/awg-modes.enabled"

	awgSplitClientsTable = "avari_cascade"
	awgSplitClientsSet   = "awg_split_clients"

	DefaultAWGCascadeModesRepairInterval = 30 * time.Second
)

type awgCascadeModeController interface {
	AWGCascadeModesEnabled() bool
	AWGCascadeModesReady(context.Context) bool
	syncAWGSplitClients(context.Context, map[string]bool, bool) error
}

func (a *AWGCredentialAdapter) markerPath() string {
	if a == nil {
		return ""
	}
	if p := a.cfg.AWGModesMarkerPath; p != "" {
		return p
	}
	return DefaultAWGCascadeModesMarkerPath
}

// AWGCascadeModesEnabled reports whether this adapter is an AWG cascade
// adapter on a node opted into managed modes by the marker file.
func (a *AWGCredentialAdapter) AWGCascadeModesEnabled() bool {
	if a == nil || a.Route != CredentialRouteCascade {
		return false
	}
	path := a.markerPath()
	if path == "" {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular()
}

func cloneAWGSplitClients(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for ip, present := range in {
		if present {
			out[ip] = true
		}
	}
	return out
}

func equalAWGSplitClients(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for ip := range a {
		if !b[ip] {
			return false
		}
	}
	return true
}

func canonicalAWGClientIP(ip string) (string, bool) {
	parsed := net.ParseIP(ip)
	if parsed == nil || parsed.To4() == nil || parsed.String() != ip {
		return "", false
	}
	return ip, true
}

func parseAWGSplitClientsSet(raw string) (map[string]bool, error) {
	var result struct {
		Objects []map[string]json.RawMessage `json:"nftables"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return nil, err
	}
	if result.Objects == nil {
		return nil, errors.New("missing nftables objects")
	}
	found := false
	members := map[string]bool{}
	for _, object := range result.Objects {
		rawSet, ok := object["set"]
		if !ok {
			continue
		}
		var set struct {
			Family string            `json:"family"`
			Table  string            `json:"table"`
			Name   string            `json:"name"`
			Type   string            `json:"type"`
			Elem   []json.RawMessage `json:"elem"`
		}
		if err := json.Unmarshal(rawSet, &set); err != nil {
			continue
		}
		if set.Family != "inet" || set.Table != awgSplitClientsTable || set.Name != awgSplitClientsSet {
			continue
		}
		if set.Type != "ipv4_addr" {
			return nil, errors.New("AWG split clients set has unexpected type")
		}
		found = true
		for _, rawElem := range set.Elem {
			var value string
			if err := json.Unmarshal(rawElem, &value); err != nil {
				return nil, errors.New("invalid AWG split clients element")
			}
			ip, ok := canonicalAWGClientIP(value)
			if !ok {
				return nil, errors.New("invalid AWG split clients address")
			}
			members[ip] = true
		}
	}
	if !found {
		return nil, errors.New("AWG split clients set not found")
	}
	return members, nil
}

func (a *AWGCredentialAdapter) readAWGSplitClients(ctx context.Context) (map[string]bool, error) {
	if a == nil {
		return nil, fmt.Errorf("%w: AWG cascade modes unavailable", ErrCredentialApplyFailed)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	raw, err := a.commandRunner().Run(ctx, "", "nft", "-j", "-n", "list", "set", "inet", awgSplitClientsTable, awgSplitClientsSet)
	if err != nil {
		return nil, fmt.Errorf("%w: AWG split clients set unavailable", ErrCredentialApplyFailed)
	}
	members, err := parseAWGSplitClientsSet(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: AWG split clients set unavailable", ErrCredentialApplyFailed)
	}
	return members, nil
}

func (a *AWGCredentialAdapter) rebuildAWGSplitClients(ctx context.Context, members map[string]bool) error {
	if a == nil {
		return fmt.Errorf("%w: AWG cascade modes unavailable", ErrCredentialApplyFailed)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	addresses := make([]string, 0, len(members))
	for ip, present := range members {
		if !present {
			continue
		}
		canonical, ok := canonicalAWGClientIP(ip)
		if !ok {
			return fmt.Errorf("%w: invalid AWG split client address", ErrCredentialApplyFailed)
		}
		addresses = append(addresses, canonical)
	}
	slices.Sort(addresses)
	lines := []string{"flush set inet " + awgSplitClientsTable + " " + awgSplitClientsSet}
	for start := 0; start < len(addresses); start += 512 {
		end := min(start+512, len(addresses))
		lines = append(lines, "add element inet "+awgSplitClientsTable+" "+awgSplitClientsSet+" { "+strings.Join(addresses[start:end], ", ")+" }")
	}
	script := strings.Join(lines, "\n") + "\n"
	if _, err := a.commandRunner().Run(ctx, script, "nft", "-f", "-"); err != nil {
		return fmt.Errorf("%w: AWG split clients set update failed", ErrCredentialApplyFailed)
	}
	return nil
}

// AWGCascadeModesReady requires both the opt-in marker and the Gate-owned nft
// set to be reachable. It is used for the capability flag and never creates
// the set when it is absent.
func (a *AWGCredentialAdapter) AWGCascadeModesReady(ctx context.Context) bool {
	if !a.AWGCascadeModesEnabled() {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	a.modeMu.Lock()
	defer a.modeMu.Unlock()
	_, err := a.readAWGSplitClients(ctx)
	return err == nil
}

func (a *AWGCredentialAdapter) syncAWGSplitClients(ctx context.Context, desired map[string]bool, force bool) error {
	if a == nil || a.Route != CredentialRouteCascade || !a.AWGCascadeModesEnabled() {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	want := map[string]bool{}
	for ip, present := range desired {
		if !present {
			continue
		}
		canonical, ok := canonicalAWGClientIP(ip)
		if !ok {
			return fmt.Errorf("%w: invalid AWG split client address", ErrCredentialApplyFailed)
		}
		want[canonical] = true
	}
	a.modeMu.Lock()
	defer a.modeMu.Unlock()
	current, err := a.readAWGSplitClients(ctx)
	if err != nil {
		return err
	}
	if !force && equalAWGSplitClients(current, want) {
		return nil
	}
	return a.rebuildAWGSplitClients(ctx, want)
}

func (s *CredentialService) awgCascadeModeController() (awgCascadeModeController, bool) {
	if s == nil {
		return nil, false
	}
	adapter, ok := s.lookupAdapter(CredentialProtocolAWG, CredentialRouteCascade)
	if !ok || adapter == nil {
		return nil, false
	}
	ctrl, ok := adapter.(awgCascadeModeController)
	return ctrl, ok
}

// AWGCascadeModesEnabled reports whether the node opted into AWG cascade
// split/full modes. It does not perform nft I/O.
func (s *CredentialService) AWGCascadeModesEnabled() bool {
	ctrl, ok := s.awgCascadeModeController()
	return ok && ctrl.AWGCascadeModesEnabled()
}

// AWGCascadeModesReady reports whether the capability may be advertised.
func (s *CredentialService) AWGCascadeModesReady(ctx context.Context) bool {
	ctrl, ok := s.awgCascadeModeController()
	return ok && ctrl.AWGCascadeModesReady(ctx)
}

func awgSplitClientsFromState(state *credentialState) map[string]bool {
	desired := map[string]bool{}
	if state == nil {
		return desired
	}
	for i := range state.Credentials {
		rec := state.Credentials[i]
		if rec.State != CredentialStateActive || rec.Protocol != CredentialProtocolAWG || rec.Route != CredentialRouteCascade {
			continue
		}
		if effectiveAWGCascadeMode(rec.Spec.CascadeMode) != AWGCascadeModeSplit {
			continue
		}
		if ip, ok := canonicalAWGClientIP(rec.Spec.ClientIP); ok {
			desired[ip] = true
		}
	}
	return desired
}

// SyncAWGCascadeModes atomically rebuilds the Gate-owned split clients set
// from active split AWG cascade credentials. It is intended for startup.
func (s *CredentialService) SyncAWGCascadeModes(ctx context.Context) error {
	return s.reconcileAWGCascadeModes(ctx, true)
}

// RepairAWGCascadeModes repairs drift when the live set differs from active
// split AWG cascade credentials. It is safe to run periodically.
func (s *CredentialService) RepairAWGCascadeModes(ctx context.Context) error {
	return s.reconcileAWGCascadeModes(ctx, false)
}

func (s *CredentialService) reconcileAWGCascadeModes(ctx context.Context, force bool) error {
	if s == nil || s.store == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	ctrl, ok := s.awgCascadeModeController()
	if !ok || !ctrl.AWGCascadeModesEnabled() {
		return nil
	}
	state, err := s.store.Load()
	if err != nil {
		return mapCredentialStoreError(err)
	}
	return ctrl.syncAWGSplitClients(ctx, awgSplitClientsFromState(state), force)
}
