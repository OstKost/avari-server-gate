package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// migrationSwitchRunner is intentionally injected and has no production implementation.
// The internal switch stage is exercised only against synthetic files and test doubles.
type migrationSwitchRunner interface {
	ValidateCandidate(context.Context, string) error
	VerifyWriterControl(context.Context, string, string) error
	InspectServices(context.Context) (migrationServiceSnapshot, error)
	StopOld(context.Context) error
	StopNew(context.Context) error
	StartNew(context.Context) error
	StartOld(context.Context) error
	WaitNewListener(context.Context) error
	WaitOldListener(context.Context) error
}

type migrationServiceSnapshot struct {
	OldActive        bool
	OldListenerReady bool
	OldListenerPort  int
	NewActive        bool
	NewListenerReady bool
	NewListenerPort  int
}

var ErrMigrationSwitchRolledBack = errors.New("interrupted VLESS switch was rolled back; a new plan is required")

// runPreparedVlessMigrationSwitch is a testable, internal-only transition. It is not
// called by public prepare/commit APIs. Every external side effect is bracketed by
// durable journal phases; any uncertain state remains fail-closed for normal CRUD.
func runPreparedVlessMigrationSwitch(ctx context.Context, legacyPath, gatePath, planID, expectedLegacySHA, expectedGateSHA string, candidate []byte, runner migrationSwitchRunner, fault migrationFault) error {
	if runner == nil || !filepath.IsAbs(legacyPath) || !filepath.IsAbs(gatePath) || filepath.Clean(legacyPath) != legacyPath || filepath.Clean(gatePath) != gatePath || legacyPath == gatePath || len(planID) != 64 || !validSHA256(planID) || !validSHA256(expectedLegacySHA) || !validSHA256(expectedGateSHA) || len(candidate) == 0 || len(candidate) > 1<<20 {
		return errors.New("invalid migration switch request")
	}
	lock, err := acquireMigrationLock(ctx, legacyPath)
	if err != nil {
		return fmt.Errorf("legacy writer busy: %w", err)
	}
	defer releaseMigrationLock(lock)

	journalPath := legacyPath + ".migration-journal"
	entry, err := readMigrationJournal(journalPath)
	if err != nil {
		return fmt.Errorf("prepared migration journal unavailable: %w", err)
	}
	if entry.PlanID != planID || entry.LegacyPath != legacyPath || entry.GatePath != gatePath || entry.LegacySHA256 != expectedLegacySHA || entry.GateSHA256 != expectedGateSHA {
		return errors.New("migration plan identity or digest mismatch")
	}
	if err := validateMigrationBackupSet(*entry); err != nil {
		return err
	}
	if err := validateMigrationOwnership(*entry); err != nil {
		return err
	}
	if err := validateMigrationFence(legacyPath, expectedLegacySHA); err != nil {
		return err
	}
	if err := runner.VerifyWriterControl(ctx, planID, expectedLegacySHA); err != nil {
		return fmt.Errorf("legacy writers are not independently controlled: %w", err)
	}
	legacy, err := readMigrationConfig(legacyPath)
	if err != nil || hashMigrationBytes(legacy) != expectedLegacySHA {
		return errors.New("legacy configuration digest changed")
	}
	currentGate, err := readMigrationConfig(gatePath)
	if err != nil {
		return errors.New("Gate configuration digest changed")
	}
	if err := ensureMigrationProfilesPreserved(legacy, candidate); err != nil {
		return err
	}
	if err := ensureMigrationProfilesPreserved(currentGate, candidate); err != nil {
		return fmt.Errorf("candidate would not preserve existing Gate profiles: %w", err)
	}

	candidateSHA := hashMigrationBytes(candidate)
	if entry.Phase == "switch_complete" {
		if entry.CandidateSHA256 != candidateSHA || hashMigrationBytes(currentGate) != candidateSHA {
			return errors.New("completed migration retry does not match installed candidate")
		}
		return confirmVlessMigrationTerminal(ctx, *entry, legacy, currentGate, runner, "switch_complete")
	}
	if entry.Phase == "rolled_back" {
		if entry.CandidateSHA256 != candidateSHA {
			return errors.New("rollback retry does not match journal candidate")
		}
		if err := confirmVlessMigrationTerminal(ctx, *entry, legacy, currentGate, runner, "rolled_back"); err != nil {
			return err
		}
		return ErrMigrationSwitchRolledBack
	}
	if hashMigrationBytes(currentGate) != expectedGateSHA {
		return errors.New("Gate configuration digest changed")
	}
	if entry.Phase != "prepared" {
		if isMigrationSwitchPhase(entry.Phase) {
			if err := recoverVlessMigrationSwitchUnderLock(ctx, legacyPath, gatePath, planID, expectedLegacySHA, expectedGateSHA, runner, fault); err != nil {
				return err
			}
			return ErrMigrationSwitchRolledBack
		}
		return fmt.Errorf("migration phase %q cannot start a switch", entry.Phase)
	}

	entry.CandidateSHA256 = candidateSHA
	if err := persistSwitchState(journalPath, entry, "candidate_validation_started", "before:candidate_validation"); err != nil {
		return err
	}
	candidatePath, err := writeMigrationCandidate(filepath.Dir(gatePath), candidate)
	if err != nil {
		if journalErr := persistSwitchState(journalPath, entry, "candidate_validation_failed", "failed:candidate_materialize"); journalErr != nil {
			return errors.Join(err, journalErr)
		}
		return err
	}
	defer os.Remove(candidatePath)
	if err := runner.ValidateCandidate(ctx, candidatePath); err != nil {
		if journalErr := persistSwitchState(journalPath, entry, "candidate_validation_failed", "failed:candidate_validation"); journalErr != nil {
			return errors.Join(fmt.Errorf("candidate Xray validation failed: %w", err), journalErr)
		}
		return fmt.Errorf("candidate Xray validation failed: %w", err)
	}
	if err := persistSwitchState(journalPath, entry, "candidate_validated", "after:candidate_validation"); err != nil {
		return err
	}

	sideEffectAttempted := false
	step := func(op, before, after string, action func() error) error {
		if err := persistSwitchState(journalPath, entry, before, "before:"+op); err != nil {
			return err
		}
		if fault != nil {
			if err := fault("before_" + op); err != nil {
				return err
			}
		}
		sideEffectAttempted = true
		if err := action(); err != nil {
			return fmt.Errorf("%s failed: %w", op, err)
		}
		if err := persistSwitchState(journalPath, entry, after, "after:"+op); err != nil {
			return err
		}
		if fault != nil {
			if err := fault("after_" + op); err != nil {
				return err
			}
		}
		return nil
	}

	// Old service stop is the first externally visible side effect. Once attempted,
	// any error invokes a best-effort, journaled rollback and retains its outcome.
	switchErr := step("old_stop", "old_stop_started", "old_stopped", func() error { return runner.StopOld(ctx) })
	if switchErr == nil {
		switchErr = step("gate_install", "gate_install_started", "gate_installed", func() error { return replaceConfigAtomically(gatePath, candidate) })
	}
	if switchErr == nil {
		switchErr = step("new_start", "gate_start_started", "gate_started", func() error { return runner.StartNew(ctx) })
	}
	if switchErr == nil {
		switchErr = step("new_listener", "listener_check_started", "listener_ready", func() error { return runner.WaitNewListener(ctx) })
	}
	if switchErr == nil {
		switchErr = persistSwitchState(journalPath, entry, "switch_state_check_started", "before:verify_switched_state")
		if switchErr == nil {
			port, portErr := migrationConfigPort(candidate)
			state, stateErr := runner.InspectServices(ctx)
			writerErr := runner.VerifyWriterControl(ctx, planID, expectedLegacySHA)
			switchErr = errors.Join(portErr, stateErr, writerErr)
			if switchErr == nil {
				switchErr = requireMigrationServiceState(state, false, 0, true, port)
			}
			if switchErr != nil {
				journalErr := persistSwitchState(journalPath, entry, "switch_state_check_failed", "failed:verify_switched_state")
				switchErr = errors.Join(switchErr, journalErr)
			} else {
				switchErr = persistSwitchState(journalPath, entry, "switch_state_checked", "after:verify_switched_state")
			}
		}
	}
	if switchErr == nil {
		if err := persistSwitchState(journalPath, entry, "switch_complete", "switch_complete"); err != nil {
			switchErr = err
		}
	}
	if switchErr == nil {
		return nil
	}
	if !sideEffectAttempted {
		return switchErr
	}
	rollbackErr := rollbackVlessMigrationSwitch(ctx, journalPath, gatePath, *entry, runner, fault)
	if rollbackErr != nil {
		return errors.Join(switchErr, fmt.Errorf("migration rollback incomplete: %w", rollbackErr))
	}
	return fmt.Errorf("migration switch failed and was rolled back: %w", switchErr)
}

// recoverVlessMigrationSwitch is deliberately separate from Gate startup recovery.
// Public startup continues to reject all switch phases; this injected path is only
// available to synthetic recovery tests until Linux acceptance supplies real proof.
func recoverVlessMigrationSwitch(ctx context.Context, legacyPath, gatePath, planID, expectedLegacySHA, expectedGateSHA string, runner migrationSwitchRunner, fault migrationFault) error {
	if runner == nil || !filepath.IsAbs(legacyPath) || !filepath.IsAbs(gatePath) || filepath.Clean(legacyPath) != legacyPath || filepath.Clean(gatePath) != gatePath || legacyPath == gatePath || len(planID) != 64 || !validSHA256(planID) || !validSHA256(expectedLegacySHA) || !validSHA256(expectedGateSHA) {
		return errors.New("invalid migration switch recovery identity")
	}
	lock, err := acquireMigrationLock(ctx, legacyPath)
	if err != nil {
		return fmt.Errorf("legacy writer busy: %w", err)
	}
	defer releaseMigrationLock(lock)
	return recoverVlessMigrationSwitchUnderLock(ctx, legacyPath, gatePath, planID, expectedLegacySHA, expectedGateSHA, runner, fault)
}

func recoverVlessMigrationSwitchUnderLock(ctx context.Context, legacyPath, gatePath, planID, expectedLegacySHA, expectedGateSHA string, runner migrationSwitchRunner, fault migrationFault) error {
	journalPath := legacyPath + ".migration-journal"
	entry, err := readMigrationJournal(journalPath)
	if err != nil {
		return fmt.Errorf("switch recovery journal unavailable: %w", err)
	}
	if entry.PlanID != planID || entry.LegacyPath != legacyPath || entry.GatePath != gatePath || entry.LegacySHA256 != expectedLegacySHA || entry.GateSHA256 != expectedGateSHA {
		return errors.New("switch recovery plan identity or digest mismatch")
	}
	if err := validateMigrationBackupSet(*entry); err != nil {
		return err
	}
	if err := validateMigrationOwnership(*entry); err != nil {
		return err
	}
	if err := validateMigrationFence(legacyPath, expectedLegacySHA); err != nil {
		return err
	}
	legacy, err := readMigrationConfig(legacyPath)
	if err != nil || hashMigrationBytes(legacy) != expectedLegacySHA {
		return errors.New("switch recovery legacy digest mismatch")
	}
	gate, err := readMigrationConfig(gatePath)
	if err != nil {
		return errors.New("switch recovery Gate config unavailable")
	}
	if err := runner.VerifyWriterControl(ctx, planID, expectedLegacySHA); err != nil {
		return fmt.Errorf("cannot recover while writers are not independently controlled: %w", err)
	}
	if entry.Phase == "switch_complete" || entry.Phase == "rolled_back" {
		return confirmVlessMigrationTerminal(ctx, *entry, legacy, gate, runner, entry.Phase)
	}
	if !isMigrationSwitchPhase(entry.Phase) {
		return fmt.Errorf("journal phase %q is not a switch recovery phase", entry.Phase)
	}
	gateSHA := hashMigrationBytes(gate)
	if gateSHA != expectedGateSHA && (!hasMigrationEvent(entry.Events, "before:gate_install") || gateSHA != entry.CandidateSHA256) {
		return errors.New("in-flight Gate config is neither the original nor the journaled candidate")
	}
	gateBackup, err := os.ReadFile(entry.GateBackup)
	if err != nil || hashMigrationBytes(gateBackup) != expectedGateSHA {
		return errors.New("switch recovery Gate backup identity mismatch")
	}
	if gateSHA == entry.CandidateSHA256 {
		if err := ensureMigrationProfilesPreserved(legacy, gate); err != nil {
			return fmt.Errorf("in-flight candidate profile mismatch: %w", err)
		}
		if err := ensureMigrationProfilesPreserved(gateBackup, gate); err != nil {
			return fmt.Errorf("in-flight candidate changed backed-up profiles: %w", err)
		}
	}
	state, err := runner.InspectServices(ctx)
	if err != nil {
		return fmt.Errorf("cannot inspect services before rollback: %w", err)
	}
	oldPort, err := migrationConfigPort(gateBackup)
	if err != nil {
		return err
	}
	if err := validateInFlightServiceState(state, oldPort, hasMigrationEvent(entry.Events, "before:old_stop"), hasMigrationEvent(entry.Events, "before:new_start"), hasMigrationEvent(entry.Events, "before:rollback_start_old")); err != nil {
		return err
	}
	if err := rollbackVlessMigrationSwitch(ctx, journalPath, gatePath, *entry, runner, fault); err != nil {
		return fmt.Errorf("in-flight switch rollback failed: %w", err)
	}
	finalEntry, err := readMigrationJournal(journalPath)
	if err != nil || finalEntry.Phase != "rolled_back" {
		return errors.New("switch rollback terminal journal is unavailable")
	}
	finalLegacy, legacyErr := readMigrationConfig(legacyPath)
	finalGate, gateErr := readMigrationConfig(gatePath)
	if legacyErr != nil || gateErr != nil || hashMigrationBytes(finalLegacy) != expectedLegacySHA || hashMigrationBytes(finalGate) != expectedGateSHA {
		return errors.New("switch rollback did not restore both expected revisions")
	}
	return confirmVlessMigrationTerminal(ctx, *finalEntry, finalLegacy, finalGate, runner, "rolled_back")
}

func confirmVlessMigrationTerminal(ctx context.Context, entry MigrationJournal, legacy, gate []byte, runner migrationSwitchRunner, phase string) error {
	if entry.Phase != phase || !validSHA256(entry.CandidateSHA256) {
		return errors.New("terminal switch journal identity is invalid")
	}
	if err := runner.VerifyWriterControl(ctx, entry.PlanID, entry.LegacySHA256); err != nil {
		return fmt.Errorf("terminal confirmation lacks writer control: %w", err)
	}
	if hashMigrationBytes(legacy) != entry.LegacySHA256 {
		return errors.New("terminal confirmation legacy digest mismatch")
	}
	gateBackup, err := os.ReadFile(entry.GateBackup)
	if err != nil || hashMigrationBytes(gateBackup) != entry.GateSHA256 {
		return errors.New("terminal confirmation Gate backup mismatch")
	}
	state, err := runner.InspectServices(ctx)
	if err != nil {
		return fmt.Errorf("terminal service inspection failed: %w", err)
	}
	switch phase {
	case "switch_complete":
		if hashMigrationBytes(gate) != entry.CandidateSHA256 {
			return errors.New("completed Gate digest mismatch")
		}
		if err := ensureMigrationProfilesPreserved(legacy, gate); err != nil {
			return err
		}
		if err := ensureMigrationProfilesPreserved(gateBackup, gate); err != nil {
			return err
		}
		port, err := migrationConfigPort(gate)
		if err != nil {
			return err
		}
		return requireMigrationServiceState(state, false, 0, true, port)
	case "rolled_back":
		if hashMigrationBytes(gate) != entry.GateSHA256 {
			return errors.New("rolled-back Gate digest mismatch")
		}
		if err := ensureMigrationProfilesPreserved(legacy, gate); err != nil {
			return fmt.Errorf("rolled-back profile identity mismatch: %w", err)
		}
		port, err := migrationConfigPort(gateBackup)
		if err != nil {
			return err
		}
		return requireMigrationServiceState(state, true, port, false, 0)
	default:
		return errors.New("unsupported terminal migration phase")
	}
}

func requireMigrationServiceState(state migrationServiceSnapshot, oldActive bool, oldPort int, newActive bool, newPort int) error {
	if state.OldActive != oldActive || state.NewActive != newActive || state.OldListenerReady != oldActive || state.NewListenerReady != newActive || state.OldListenerPort != oldPort || state.NewListenerPort != newPort {
		return fmt.Errorf("service/listener state does not match terminal phase: %+v", state)
	}
	return nil
}

func validateInFlightServiceState(state migrationServiceSnapshot, oldPort int, oldStopAttempted, newStartAttempted, oldStartAttempted bool) error {
	if (state.OldListenerReady && (!state.OldActive || state.OldListenerPort != oldPort)) || (!state.OldListenerReady && state.OldListenerPort != 0) {
		return errors.New("in-flight legacy service/listener state is inconsistent")
	}
	if state.NewListenerReady && (!state.NewActive || state.NewListenerPort != oldPort) || (!state.NewListenerReady && state.NewListenerPort != 0) {
		return errors.New("in-flight Gate service/listener state is inconsistent")
	}
	if state.OldActive && state.NewActive {
		return errors.New("both legacy and Gate services are active during recovery")
	}
	if !oldStopAttempted && !oldStartAttempted && !state.OldActive {
		return errors.New("legacy service is unexpectedly stopped before switch")
	}
	if state.NewActive && !newStartAttempted {
		return errors.New("Gate service is active before its journaled start")
	}
	return nil
}

func migrationConfigPort(data []byte) (int, error) {
	var cfg migrationSourceConfig
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil || len(cfg.Inbounds) != 1 || cfg.Inbounds[0].Port < 1 || cfg.Inbounds[0].Port > 65535 {
		return 0, errors.New("migration config has no verified VLESS listener port")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return 0, errors.New("migration config contains trailing data")
	}
	return cfg.Inbounds[0].Port, nil
}

func persistSwitchState(journalPath string, entry *MigrationJournal, phase, event string) error {
	current, err := ReadMigrationJournal(journalPath)
	candidateMatches := err == nil && current.CandidateSHA256 == entry.CandidateSHA256
	if err == nil && entry.Phase == "prepared" && phase == "candidate_validation_started" && current.CandidateSHA256 == "" && validSHA256(entry.CandidateSHA256) {
		candidateMatches = true
	}
	if err != nil || current.PlanID != entry.PlanID || current.Phase != entry.Phase || current.LegacySHA256 != entry.LegacySHA256 || current.GateSHA256 != entry.GateSHA256 || !candidateMatches || !reflect.DeepEqual(current.Events, entry.Events) {
		return errors.New("migration journal changed during switch")
	}
	entry.Phase = phase
	entry.Events = append(entry.Events, event)
	if len(entry.Events) > 128 {
		return errors.New("migration switch event history limit exceeded")
	}
	if err := writeMigrationJournalUnlocked(journalPath, *entry); err != nil {
		return err
	}
	return nil
}

func rollbackVlessMigrationSwitch(ctx context.Context, journalPath, gatePath string, entry MigrationJournal, runner migrationSwitchRunner, fault migrationFault) error {
	var failures []error
	rollbackStep := func(op, before, after string, action func() error) {
		if err := persistSwitchState(journalPath, &entry, before, "before:"+op); err != nil {
			failures = append(failures, err)
			return
		}
		if fault != nil {
			if err := fault("before_" + op); err != nil {
				failures = append(failures, err)
				return
			}
		}
		if err := action(); err != nil {
			failures = append(failures, fmt.Errorf("%s failed: %w", op, err))
			return
		}
		if err := persistSwitchState(journalPath, &entry, after, "after:"+op); err != nil {
			failures = append(failures, err)
			return
		}
		if fault != nil {
			if err := fault("after_" + op); err != nil {
				failures = append(failures, err)
			}
		}
	}

	if hasMigrationEvent(entry.Events, "before:new_start") {
		rollbackStep("rollback_stop_new", "rollback_new_stop_started", "rollback_new_stopped", func() error { return runner.StopNew(ctx) })
	}
	oldConfig, err := os.ReadFile(entry.GateBackup)
	if err != nil || hashMigrationBytes(oldConfig) != entry.GateSHA256 {
		failures = append(failures, errors.New("Gate recovery copy is unavailable or corrupt"))
	} else if hasMigrationEvent(entry.Events, "before:gate_install") {
		rollbackStep("rollback_restore_config", "rollback_config_started", "rollback_config_restored", func() error { return replaceConfigAtomically(gatePath, oldConfig) })
	}
	rollbackStep("rollback_start_old", "rollback_old_start_started", "rollback_old_started", func() error { return runner.StartOld(ctx) })
	rollbackStep("rollback_old_listener", "rollback_listener_check_started", "rollback_listener_checked", func() error { return runner.WaitOldListener(ctx) })
	if len(failures) == 0 {
		if err := runner.VerifyWriterControl(ctx, entry.PlanID, entry.LegacySHA256); err != nil {
			failures = append(failures, fmt.Errorf("writer control lost during rollback: %w", err))
		}
		oldConfig, err := os.ReadFile(entry.GateBackup)
		if err != nil || hashMigrationBytes(oldConfig) != entry.GateSHA256 {
			failures = append(failures, errors.New("rollback backup is unavailable or corrupt"))
		} else if port, err := migrationConfigPort(oldConfig); err != nil {
			failures = append(failures, err)
		} else if state, err := runner.InspectServices(ctx); err != nil {
			failures = append(failures, fmt.Errorf("rollback service inspection failed: %w", err))
		} else if err := requireMigrationServiceState(state, true, port, false, 0); err != nil {
			failures = append(failures, err)
		}
		if len(failures) == 0 {
			return persistSwitchState(journalPath, &entry, "rolled_back", "confirmed:rolled_back")
		}
	}
	_ = persistSwitchState(journalPath, &entry, "rollback_failed", "rollback_failed")
	return errors.Join(failures...)
}

func hasMigrationEvent(events []string, expected string) bool {
	for _, event := range events {
		if event == expected {
			return true
		}
	}
	return false
}

func writeMigrationCandidate(dir string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, ".vless-migration-candidate-*.json")
	if err != nil {
		return "", err
	}
	path := f.Name()
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := writeAll(f, data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func replaceConfigAtomically(path string, data []byte) error {
	dirInfo, dirErr := os.Lstat(filepath.Dir(path))
	if dirErr != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("unsafe Gate configuration directory")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return errors.New("unsafe Gate configuration target")
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".vless-migration-config-*.json")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		return err
	}
	if err := writeAll(f, data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if err := syncDirectory(filepath.Dir(path)); err != nil {
		return err
	}
	installed, err := readMigrationConfig(path)
	if err != nil || hashMigrationBytes(installed) != hashMigrationBytes(data) {
		return errors.New("Gate configuration write verification failed")
	}
	return nil
}

func ensureMigrationProfilesPreserved(source, candidate []byte) error {
	decode := func(raw []byte) (*migrationSourceConfig, error) {
		var cfg migrationSourceConfig
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&cfg); err != nil {
			return nil, err
		}
		if err := dec.Decode(new(any)); err != io.EOF {
			return nil, errors.New("trailing config data")
		}
		if len(cfg.Inbounds) != 1 {
			return nil, errors.New("expected one VLESS inbound")
		}
		return &cfg, nil
	}
	old, err := decode(source)
	if err != nil {
		return fmt.Errorf("legacy profile parse failed: %w", err)
	}
	newCfg, err := decode(candidate)
	if err != nil {
		return fmt.Errorf("candidate profile parse failed: %w", err)
	}
	oldInbound, newInbound := old.Inbounds[0], newCfg.Inbounds[0]
	oldReality, newReality := oldInbound.Stream.Reality, newInbound.Stream.Reality
	oldPublic, oldErr := DerivePublicKeyFromPrivate(oldReality.Private)
	newPublic, newErr := DerivePublicKeyFromPrivate(newReality.Private)
	if oldErr != nil || newErr != nil || oldPublic != newPublic {
		return errors.New("candidate changes Reality key material")
	}
	if oldInbound.Port != newInbound.Port || oldInbound.Protocol != newInbound.Protocol || oldInbound.Settings.Decryption != newInbound.Settings.Decryption || oldInbound.Stream.Network != newInbound.Stream.Network || oldInbound.Stream.Security != newInbound.Stream.Security || oldReality.Dest != newReality.Dest || !reflect.DeepEqual(oldReality.Names, newReality.Names) || !reflect.DeepEqual(oldReality.ShortIDs, newReality.ShortIDs) {
		return errors.New("candidate changes VLESS listener or Reality profile")
	}
	oldClients, newClients := make(map[string]string), make(map[string]string)
	for _, client := range oldInbound.Settings.Clients {
		id := strings.ToLower(client.ID)
		if id == "" || oldClients[id] != "" {
			return errors.New("legacy UUID set is invalid")
		}
		oldClients[id] = client.Flow
	}
	for _, client := range newInbound.Settings.Clients {
		id := strings.ToLower(client.ID)
		if id == "" || newClients[id] != "" {
			return errors.New("candidate UUID set is invalid")
		}
		newClients[id] = client.Flow
	}
	if !reflect.DeepEqual(oldClients, newClients) {
		return errors.New("candidate changes client UUID or flow set")
	}
	return nil
}
