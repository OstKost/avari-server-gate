package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestVlessMigrationDisposableVMRecovery is opt-in and is only run from the
// disposable Ubuntu ARM64 QEMU image by run_vless_migration_recovery_vm.sh.
func TestVlessMigrationDisposableVMRecovery(t *testing.T) {
	if os.Getenv("VLESS_MIGRATION_VM_OPTIN") != "1" {
		t.Skip("requires the opt-in disposable Ubuntu ARM64 VM runner")
	}
	if runtime.GOOS != "linux" || runtime.GOARCH != "arm64" || os.Geteuid() != 0 {
		t.Fatal("VM test requires root on Linux ARM64")
	}
	marker := "/run/avari-vless-migration-vm"
	markerBytes, err := os.ReadFile(marker)
	if err != nil || !strings.HasPrefix(string(markerBytes), "avari-vless-migration-disposable-v1\n") {
		t.Fatal("missing disposable VM marker; refusing to run systemd adapter")
	}
	if os.Getenv("VLESS_MIGRATION_VM_WRITER_CHILD") != "" {
		runVlessMigrationVMWriterChild(t)
		return
	}
	if os.Getenv("VLESS_MIGRATION_VM_CHILD") == "1" {
		runVlessMigrationVMKillChild(t)
		return
	}

	xrayPath := "/usr/local/bin/xray"
	if info, err := os.Stat(xrayPath); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		t.Fatal("verified Linux ARM64 Xray is not installed in disposable guest")
	}
	if _, err := exec.LookPath("systemd-run"); err != nil {
		t.Fatal("systemd-run is unavailable in disposable guest")
	}
	if !t.Run("writer_control_model", func(t *testing.T) {
		runVlessMigrationVMWriterControlProbe(t, xrayPath, marker)
	}) {
		t.FailNow()
	}
	cases := []migrationVMKillCase{
		{name: "after_gate_install", killPhase: "after_gate_install", journalPhase: "gate_installed", gateIsCandidate: true},
		{name: "after_old_stop_before_gate_write", killPhase: "after_old_stop", journalPhase: "old_stopped"},
		{name: "after_new_start_before_listener_confirmation", killPhase: "after_new_start", journalPhase: "gate_started", gateIsCandidate: true, newActiveAtStop: true},
		{name: "interrupted_rollback_after_new_stop", returnFaultPhase: "after_new_start", killPhase: "after_rollback_stop_new", journalPhase: "rollback_new_stopped", gateIsCandidate: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			runVlessMigrationVMCase(t, xrayPath, marker, testCase)
		})
	}
}

type migrationVMKillCase struct {
	name             string
	killPhase        string
	returnFaultPhase string
	journalPhase     string
	gateIsCandidate  bool
	newActiveAtStop  bool
}

func runVlessMigrationVMCase(t *testing.T, xrayPath, marker string, testCase migrationVMKillCase) {
	t.Helper()
	sourcePath, gatePath, _, cfg := migrationFixture(t)
	port, err := reserveMigrationVMPort()
	if err != nil {
		t.Fatal(err)
	}
	inbounds := cfg["inbounds"].([]any)
	inbound := inbounds[0].(map[string]any)
	inbound["port"] = port
	writeMigrationFixture(t, sourcePath, cfg)
	legacy, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gatePath, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	planID := hashMigrationBytes([]byte(fmt.Sprintf("vless-vm-%d-%d", os.Getpid(), time.Now().UnixNano())))
	legacySHA, gateSHA := hashMigrationBytes(legacy), hashMigrationBytes(legacy)
	runner := newLinuxSystemdMigrationRunner(t, xrayPath, sourcePath, gatePath, marker)
	runner.port = port
	runner.proofPath = filepath.Join(filepath.Dir(sourcePath), "writer-control.json")
	runner.writerCapabilityPath = filepath.Join(filepath.Dir(sourcePath), "writer-capability.json")
	runner.writerActivityPath = filepath.Join(filepath.Dir(sourcePath), "writer-activity.log")
	t.Cleanup(runner.cleanup)
	if err := runner.assertNoPersistentWriterUnits(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(sourcePath + ".writer-fence"); err != nil {
		t.Fatal(err)
	}
	if err := runner.startWriterFixture(context.Background(), sourcePath, planID, legacySHA, "cooperative"); err != nil {
		t.Fatal(err)
	}
	if err := waitForVMWriterActivity(runner.writerCapabilityPath, runner.writerActivityPath, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := writeVMWriterFence(sourcePath, legacySHA); err != nil {
		t.Fatal(err)
	}
	if err := runner.quiesceDeclaredWriters(context.Background(), planID, legacySHA, []vmWriterDeclaration{{
		ID: runner.writerID, Unit: runner.writerUnit, Protocol: vmWriterProtocol, CapabilityPath: runner.writerCapabilityPath,
	}}); err != nil {
		t.Fatalf("testbed writer control failed: %v", err)
	}
	if err := writeVMPrivateDurable(marker, []byte("avari-vless-migration-disposable-v1\n"+planID+"\n"+legacySHA+"\n")); err != nil {
		t.Fatal(err)
	}
	if err := runner.VerifyWriterControl(context.Background(), planID, legacySHA); err != nil {
		t.Fatalf("testbed writer control proof did not verify: %v", err)
	}
	if err := persistMigrationIntent(context.Background(), sourcePath, gatePath, planID, legacySHA, gateSHA, nil); err != nil {
		t.Fatal(err)
	}
	if err := runner.StartOld(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := runner.WaitOldListener(context.Background()); err != nil {
		t.Fatal(err)
	}
	candidate, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	candidatePath := filepath.Join(filepath.Dir(sourcePath), "candidate.json")
	if err := os.WriteFile(candidatePath, candidate, 0600); err != nil {
		t.Fatal(err)
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, self, "-test.run=^TestVlessMigrationDisposableVMRecovery$", "-test.v")
	child.Env = append(os.Environ(),
		"VLESS_MIGRATION_VM_CHILD=1",
		"VLESS_MIGRATION_VM_KILL_PHASE="+testCase.killPhase,
		"VLESS_MIGRATION_VM_RETURN_FAULT_PHASE="+testCase.returnFaultPhase,
		"VLESS_MIGRATION_VM_LEGACY="+sourcePath,
		"VLESS_MIGRATION_VM_GATE="+gatePath,
		"VLESS_MIGRATION_VM_PLAN="+planID,
		"VLESS_MIGRATION_VM_LEGACY_SHA="+legacySHA,
		"VLESS_MIGRATION_VM_GATE_SHA="+gateSHA,
		"VLESS_MIGRATION_VM_CANDIDATE="+candidatePath,
		"VLESS_MIGRATION_VM_XRAY="+xrayPath,
		"VLESS_MIGRATION_VM_OLD_UNIT="+runner.oldUnit,
		"VLESS_MIGRATION_VM_NEW_UNIT="+runner.newUnit,
		"VLESS_MIGRATION_VM_OLD_CONFIG="+sourcePath,
		"VLESS_MIGRATION_VM_NEW_CONFIG="+gatePath,
		"VLESS_MIGRATION_VM_PORT="+fmt.Sprint(port),
		"VLESS_MIGRATION_VM_MARKER="+marker,
		"VLESS_MIGRATION_VM_WRITER_UNIT="+runner.writerUnit,
		"VLESS_MIGRATION_VM_WRITER_ID="+runner.writerID,
		"VLESS_MIGRATION_VM_PROOF="+runner.proofPath,
		"VLESS_MIGRATION_VM_WRITER_CAPABILITY="+runner.writerCapabilityPath,
	)
	childOut, childErr := child.CombinedOutput()
	if childErr == nil {
		t.Fatalf("fault-injected child unexpectedly exited successfully: %s", childOut)
	}
	var exitErr *exec.ExitError
	if !errors.As(childErr, &exitErr) {
		t.Fatalf("fault-injected child failed before SIGKILL: %v: %s", childErr, childOut)
	}
	status, ok := exitErr.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatalf("child was not killed at the injected phase: %v: %s", childErr, childOut)
	}

	journal, err := readMigrationJournal(sourcePath + ".migration-journal")
	if err != nil || journal.Phase != testCase.journalPhase {
		t.Fatalf("child stopped at unexpected journal phase, want %s: %+v %v", testCase.journalPhase, journal, err)
	}
	currentGate, err := os.ReadFile(gatePath)
	expectedGateSHA := gateSHA
	if testCase.gateIsCandidate {
		expectedGateSHA = journal.CandidateSHA256
	}
	if err != nil || hashMigrationBytes(currentGate) != expectedGateSHA {
		t.Fatalf("Gate digest at injected phase is not the expected revision: %v", err)
	}
	state, err := runner.InspectServices(context.Background())
	if err != nil || state.OldActive || state.OldListenerReady || state.NewActive != testCase.newActiveAtStop {
		t.Fatalf("unexpected units/listeners at process interruption: %+v %v", state, err)
	}
	if testCase.newActiveAtStop {
		if state.NewListenerReady && state.NewListenerPort != port || !state.NewListenerReady && state.NewListenerPort != 0 {
			t.Fatalf("listener snapshot is inconsistent before listener confirmation: %+v", state)
		}
	} else if state.NewListenerReady || state.NewListenerPort != 0 {
		t.Fatalf("listener remained after unit stop: %+v", state)
	}
	if testCase.journalPhase == "gate_started" && hasMigrationEvent(journal.Events, "after:new_listener") {
		t.Fatal("new listener was marked confirmed before injected kill")
	}
	if testCase.journalPhase == "rollback_new_stopped" && (!hasMigrationEvent(journal.Events, "after:rollback_stop_new") || hasMigrationEvent(journal.Events, "before:rollback_restore_config")) {
		t.Fatalf("rollback checkpoint journal does not match the interrupted boundary: %v", journal.Events)
	}

	if err := recoverVlessMigrationSwitch(context.Background(), sourcePath, gatePath, planID, legacySHA, gateSHA, runner, nil); err != nil {
		t.Fatalf("second-process recovery failed: %v", err)
	}
	journal, err = readMigrationJournal(sourcePath + ".migration-journal")
	if err != nil || journal.Phase != "rolled_back" {
		t.Fatalf("recovery terminal state missing: %+v %v", journal, err)
	}
	if err := verifyMigrationBackup(journal.LegacyBackup, legacySHA); err != nil {
		t.Fatalf("legacy backup digest lost: %v", err)
	}
	if err := verifyMigrationBackup(journal.GateBackup, gateSHA); err != nil {
		t.Fatalf("Gate backup digest lost: %v", err)
	}
	currentLegacy, _ := os.ReadFile(sourcePath)
	currentGate, _ = os.ReadFile(gatePath)
	if hashMigrationBytes(currentLegacy) != legacySHA || hashMigrationBytes(currentGate) != gateSHA {
		t.Fatal("recovery failed to restore both original digests")
	}
	state, err = runner.InspectServices(context.Background())
	if err != nil || !state.OldActive || !state.OldListenerReady || state.OldListenerPort != port || state.NewActive || state.NewListenerReady {
		t.Fatalf("rollback did not restore old unit and listener: %+v %v", state, err)
	}
	terminal := *journal
	if err := recoverVlessMigrationSwitch(context.Background(), sourcePath, gatePath, planID, legacySHA, gateSHA, runner, nil); err != nil {
		t.Fatalf("terminal recovery confirmation failed: %v", err)
	}
	if err := recoverVlessMigrationSwitch(context.Background(), sourcePath, gatePath, planID, legacySHA, gateSHA, runner, nil); err != nil {
		t.Fatalf("repeated terminal confirmation failed: %v", err)
	}
	terminalAgain, err := readMigrationJournal(sourcePath + ".migration-journal")
	if err != nil || !reflect.DeepEqual(terminal, *terminalAgain) {
		t.Fatalf("terminal journal confirmation was not idempotent: %+v %v", terminalAgain, err)
	}
	controller := &SystemVlessController{LegacyConfigPath: sourcePath, ConfigPath: gatePath, recoveryLockTimeout: 75 * time.Millisecond}
	if err := controller.withVlessMutationLock(func() error { return nil }); err == nil {
		t.Fatal("public Gate mutation guard accepted switch recovery terminal state")
	}
	t.Logf("PASS SIGKILL at %s; second process restored both original digests and old Xray listener; public mutations remain fail-closed", testCase.killPhase)
}

func runVlessMigrationVMKillChild(t *testing.T) {
	t.Helper()
	get := func(key string) string {
		value := os.Getenv(key)
		if value == "" {
			t.Fatalf("child missing %s", key)
		}
		return value
	}
	legacyPath, gatePath := get("VLESS_MIGRATION_VM_LEGACY"), get("VLESS_MIGRATION_VM_GATE")
	candidate, err := os.ReadFile(get("VLESS_MIGRATION_VM_CANDIDATE"))
	if err != nil {
		t.Fatal(err)
	}
	runner := &linuxSystemdMigrationRunner{
		xrayPath: get("VLESS_MIGRATION_VM_XRAY"),
		oldUnit:  get("VLESS_MIGRATION_VM_OLD_UNIT"), newUnit: get("VLESS_MIGRATION_VM_NEW_UNIT"),
		writerUnit: get("VLESS_MIGRATION_VM_WRITER_UNIT"), writerID: get("VLESS_MIGRATION_VM_WRITER_ID"),
		oldConfig: get("VLESS_MIGRATION_VM_OLD_CONFIG"), newConfig: get("VLESS_MIGRATION_VM_NEW_CONFIG"),
		marker: get("VLESS_MIGRATION_VM_MARKER"), proofPath: get("VLESS_MIGRATION_VM_PROOF"),
		writerCapabilityPath: get("VLESS_MIGRATION_VM_WRITER_CAPABILITY"),
		port:                 mustMigrationVMPort(t, get("VLESS_MIGRATION_VM_PORT")),
	}
	fault := func(stage string) error {
		if stage == os.Getenv("VLESS_MIGRATION_VM_RETURN_FAULT_PHASE") && stage != "" {
			return errors.New("synthetic interruption before rollback recovery")
		}
		if stage == os.Getenv("VLESS_MIGRATION_VM_KILL_PHASE") {
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
			return errors.New("SIGKILL injection unexpectedly returned")
		}
		return nil
	}
	err = runPreparedVlessMigrationSwitch(context.Background(), legacyPath, gatePath, get("VLESS_MIGRATION_VM_PLAN"), get("VLESS_MIGRATION_VM_LEGACY_SHA"), get("VLESS_MIGRATION_VM_GATE_SHA"), candidate, runner, fault)
	t.Fatalf("switch returned without reaching SIGKILL phase: %v", err)
}

func runVlessMigrationVMWriterControlProbe(t *testing.T, xrayPath, marker string) {
	t.Run("cooperative_writer_stop_and_restart_fence", func(t *testing.T) {
		sourcePath, gatePath, _, _ := migrationFixture(t)
		legacy, err := os.ReadFile(sourcePath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(gatePath, legacy, 0600); err != nil {
			t.Fatal(err)
		}
		planID := hashMigrationBytes([]byte(fmt.Sprintf("writer-control-%d", time.Now().UnixNano())))
		sourceSHA := hashMigrationBytes(legacy)
		runner := newLinuxSystemdMigrationRunner(t, xrayPath, sourcePath, gatePath, marker)
		runner.proofPath = filepath.Join(filepath.Dir(sourcePath), "writer-control.json")
		runner.writerCapabilityPath = filepath.Join(filepath.Dir(sourcePath), "writer-capability.json")
		runner.writerActivityPath = filepath.Join(filepath.Dir(sourcePath), "writer-activity.log")
		t.Cleanup(runner.cleanup)
		if err := os.Remove(sourcePath + ".writer-fence"); err != nil {
			t.Fatal(err)
		}
		if err := runner.startWriterFixture(context.Background(), sourcePath, planID, sourceSHA, "cooperative"); err != nil {
			t.Fatal(err)
		}
		if err := waitForVMWriterActivity(runner.writerCapabilityPath, runner.writerActivityPath, 5*time.Second); err != nil {
			t.Fatal(err)
		}
		beforeFence, err := vmWriterActivityLines(runner.writerActivityPath)
		if err != nil || beforeFence == 0 {
			t.Fatalf("cooperative writer did not exercise the shared lock before fencing: lines=%d err=%v", beforeFence, err)
		}
		if err := writeVMWriterFence(sourcePath, sourceSHA); err != nil {
			t.Fatal(err)
		}
		time.Sleep(350 * time.Millisecond)
		afterFence, err := vmWriterActivityLines(runner.writerActivityPath)
		if err != nil || afterFence != beforeFence {
			t.Fatalf("cooperative writer ignored durable fence: before=%d after=%d err=%v", beforeFence, afterFence, err)
		}
		if err := runner.quiesceDeclaredWriters(context.Background(), planID, sourceSHA, []vmWriterDeclaration{{
			ID: runner.writerID, Unit: runner.writerUnit, Protocol: vmWriterProtocol, CapabilityPath: runner.writerCapabilityPath,
		}}); err != nil {
			t.Fatalf("cooperative writer could not be stopped and runtime-masked: %v", err)
		}
		if err := writeVMPrivateDurable(marker, []byte("avari-vless-migration-disposable-v1\n"+planID+"\n"+sourceSHA+"\n")); err != nil {
			t.Fatal(err)
		}
		if err := runner.VerifyWriterControl(context.Background(), planID, sourceSHA); err != nil {
			t.Fatalf("writer capability/control proof failed independent verification: %v", err)
		}
		t.Log("PASS known cooperative fixture published plan-bound capability, honored shared lock and durable fence, stopped, runtime-masked, and rejected restart")
	})

	t.Run("unknown_writer_blocks_migration", func(t *testing.T) {
		sourcePath, gatePath, _, _ := migrationFixture(t)
		legacy, err := os.ReadFile(sourcePath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(gatePath, legacy, 0600); err != nil {
			t.Fatal(err)
		}
		planID := hashMigrationBytes([]byte(fmt.Sprintf("writer-control-unknown-%d", time.Now().UnixNano())))
		sourceSHA, gateSHA := hashMigrationBytes(legacy), hashMigrationBytes(legacy)
		runner := newLinuxSystemdMigrationRunner(t, xrayPath, sourcePath, gatePath, marker)
		runner.proofPath = filepath.Join(filepath.Dir(sourcePath), "writer-control.json")
		runner.writerCapabilityPath = filepath.Join(filepath.Dir(sourcePath), "writer-capability.json")
		runner.writerActivityPath = filepath.Join(filepath.Dir(sourcePath), "cooperative-activity.log")
		t.Cleanup(runner.cleanup)
		if err := os.Remove(sourcePath + ".writer-fence"); err != nil {
			t.Fatal(err)
		}
		if err := runner.startWriterFixture(context.Background(), sourcePath, planID, sourceSHA, "cooperative"); err != nil {
			t.Fatal(err)
		}
		if err := waitForVMWriterActivity(runner.writerCapabilityPath, runner.writerActivityPath, 5*time.Second); err != nil {
			t.Fatal(err)
		}
		unknown := newLinuxSystemdMigrationRunner(t, xrayPath, sourcePath, gatePath, marker)
		unknown.writerID = "uncooperative-legacy-v0"
		unknown.writerCapabilityPath = filepath.Join(filepath.Dir(sourcePath), "unknown-writer-capability.json")
		unknown.writerActivityPath = filepath.Join(filepath.Dir(sourcePath), "unknown-writer-activity.log")
		t.Cleanup(unknown.cleanup)
		if err := unknown.startWriterFixture(context.Background(), sourcePath, planID, sourceSHA, "noncooperating"); err != nil {
			t.Fatal(err)
		}
		if err := waitForVMActivityOnly(unknown.writerActivityPath, 5*time.Second); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(unknown.writerCapabilityPath); !os.IsNotExist(err) {
			t.Fatalf("non-cooperating fixture unexpectedly published a capability: %v", err)
		}
		if err := writeVMWriterFence(sourcePath, sourceSHA); err != nil {
			t.Fatal(err)
		}
		beforeUnknown, err := vmWriterActivityLines(unknown.writerActivityPath)
		if err != nil || beforeUnknown == 0 {
			t.Fatalf("non-cooperating writer did not run: lines=%d err=%v", beforeUnknown, err)
		}
		if err := runner.quiesceDeclaredWriters(context.Background(), planID, sourceSHA, []vmWriterDeclaration{
			{ID: runner.writerID, Unit: runner.writerUnit, Protocol: vmWriterProtocol, CapabilityPath: runner.writerCapabilityPath},
			{ID: unknown.writerID, Unit: unknown.writerUnit, Protocol: "legacy-v0"},
		}); err == nil {
			t.Fatal("unknown legacy writer was accepted by the testbed adapter")
		}
		if active, err := runner.unitActive(context.Background(), runner.writerUnit); err != nil || !active {
			t.Fatalf("adapter performed side effects before rejecting unknown inventory: trusted active=%v err=%v", active, err)
		}
		if active, err := unknown.unitActive(context.Background(), unknown.writerUnit); err != nil || !active {
			t.Fatalf("non-cooperating writer was unexpectedly considered controlled: active=%v err=%v", active, err)
		}
		time.Sleep(350 * time.Millisecond)
		afterUnknown, err := vmWriterActivityLines(unknown.writerActivityPath)
		if err != nil || afterUnknown <= beforeUnknown {
			t.Fatalf("non-cooperating writer did not demonstrate writes past fence: before=%d after=%d err=%v", beforeUnknown, afterUnknown, err)
		}
		if _, err := os.Lstat(runner.proofPath); !os.IsNotExist(err) {
			t.Fatalf("unknown writer produced a success attestation: %v", err)
		}
		if err := writeVMPrivateDurable(marker, []byte("avari-vless-migration-disposable-v1\n"+planID+"\n"+sourceSHA+"\n")); err != nil {
			t.Fatal(err)
		}
		if err := persistMigrationIntent(context.Background(), sourcePath, gatePath, planID, sourceSHA, gateSHA, nil); err != nil {
			t.Fatal(err)
		}
		if err := runPreparedVlessMigrationSwitch(context.Background(), sourcePath, gatePath, planID, sourceSHA, gateSHA, legacy, runner, nil); err == nil {
			t.Fatal("migration switch proceeded without confirmed control of every declared writer")
		}
		entry, journalErr := readMigrationJournal(sourcePath + ".migration-journal")
		currentLegacy, _ := os.ReadFile(sourcePath)
		currentGate, _ := os.ReadFile(gatePath)
		if journalErr != nil || entry.Phase != "prepared" || hashMigrationBytes(currentLegacy) != sourceSHA || hashMigrationBytes(currentGate) != gateSHA {
			t.Fatalf("unknown writer did not leave migration untouched and prepared: entry=%+v err=%v", entry, journalErr)
		}
		state, err := runner.InspectServices(context.Background())
		if err != nil || state.OldActive || state.NewActive {
			t.Fatalf("migration started Gate or legacy units despite unknown writer: %+v %v", state, err)
		}
		t.Log("PASS old/non-cooperating fixture had no capability, wrote past the fence, and left switch blocked before service/config side effects")
	})
}

func mustMigrationVMPort(t *testing.T, value string) int {
	t.Helper()
	var port int
	if _, err := fmt.Sscanf(value, "%d", &port); err != nil || port < 1 || port > 65535 {
		t.Fatalf("invalid test listener port %q", value)
	}
	return port
}

// linuxSystemdMigrationRunner is a test-only adapter for the fresh VM fixture.
// Its positive writer claim is limited to the exact transient-unit inventory
// created below; absence from the host unit manager is never treated as proof
// that all root-owned writers have been enumerated.
type linuxSystemdMigrationRunner struct {
	xrayPath             string
	oldUnit              string
	newUnit              string
	writerUnit           string
	writerID             string
	oldConfig            string
	newConfig            string
	marker               string
	proofPath            string
	writerCapabilityPath string
	writerActivityPath   string
	port                 int
}

const vmWriterProtocol = "avari-vless-writer-fence-v1"

type vmWriterCapability struct {
	Protocol     string `json:"protocol"`
	WriterID     string `json:"writer_id"`
	Unit         string `json:"unit"`
	PlanID       string `json:"plan_id"`
	SourceSHA256 string `json:"source_sha256"`
}

type vmWriterDeclaration struct {
	ID             string
	Unit           string
	Protocol       string
	CapabilityPath string
}

type vmWriterControlProof struct {
	Version      int             `json:"version"`
	Protocol     string          `json:"protocol"`
	PlanID       string          `json:"plan_id"`
	SourceSHA256 string          `json:"source_sha256"`
	Inventory    []string        `json:"inventory"`
	Writers      []vmWriterProof `json:"writers"`
}

type vmWriterProof struct {
	ID               string `json:"id"`
	Unit             string `json:"unit"`
	CapabilitySHA256 string `json:"capability_sha256"`
	UnitFileState    string `json:"unit_file_state"`
	ActiveState      string `json:"active_state"`
	Restart          string `json:"restart"`
	KillMode         string `json:"kill_mode"`
	StartDenied      bool   `json:"start_denied"`
}

func newLinuxSystemdMigrationRunner(t *testing.T, xrayPath, oldConfig, newConfig, marker string) *linuxSystemdMigrationRunner {
	t.Helper()
	identity := hashMigrationBytes([]byte(fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())))[:12]
	return &linuxSystemdMigrationRunner{
		xrayPath: xrayPath, oldUnit: "avari-vless-mig-old-" + identity + ".service",
		newUnit: "avari-vless-mig-new-" + identity + ".service", oldConfig: oldConfig,
		writerUnit: "avari-vless-test-writer-" + identity + ".service", writerID: "legacy-test-writer-v1",
		newConfig: newConfig, marker: marker,
	}
}

func (r *linuxSystemdMigrationRunner) command(ctx context.Context, args ...string) error {
	cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, args[0], args[1:]...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s failed: %w: %s", args[0], err, strings.TrimSpace(string(output)))
	}
	return nil
}

func (r *linuxSystemdMigrationRunner) startWriterFixture(ctx context.Context, sourcePath, planID, sourceSHA, role string) error {
	if role != "cooperative" && role != "noncooperating" {
		return errors.New("unknown disposable writer fixture role")
	}
	if err := r.ensureUnitFree(ctx, r.writerUnit); err != nil {
		return err
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	description := writerDescription(role, r.writerID, planID, sourceSHA)
	args := []string{
		"systemd-run", "--quiet", "--collect", "--unit", r.writerUnit,
		"--property=Type=simple", "--property=Restart=no", "--property=KillMode=control-group",
		"--property=RuntimeMaxSec=180s", "--property=Description=" + description,
		"--setenv=VLESS_MIGRATION_VM_OPTIN=1", "--setenv=VLESS_MIGRATION_VM_MARKER=" + r.marker,
		"--setenv=VLESS_MIGRATION_VM_WRITER_CHILD=" + role,
		"--setenv=VLESS_MIGRATION_VM_WRITER_ID=" + r.writerID,
		"--setenv=VLESS_MIGRATION_VM_WRITER_UNIT=" + r.writerUnit,
		"--setenv=VLESS_MIGRATION_VM_WRITER_PLAN=" + planID,
		"--setenv=VLESS_MIGRATION_VM_WRITER_SHA=" + sourceSHA,
		"--setenv=VLESS_MIGRATION_VM_WRITER_SOURCE=" + sourcePath,
		"--setenv=VLESS_MIGRATION_VM_WRITER_CAPABILITY=" + r.writerCapabilityPath,
		"--setenv=VLESS_MIGRATION_VM_WRITER_ACTIVITY=" + r.writerActivityPath,
		"--", binary, "-test.run=^TestVlessMigrationDisposableVMRecovery$",
	}
	if err := r.command(ctx, args...); err != nil {
		return err
	}
	deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		active, err := r.unitActive(deadline, r.writerUnit)
		if err != nil {
			return err
		}
		if active {
			return nil
		}
		select {
		case <-deadline.Done():
			return fmt.Errorf("writer fixture %s did not become active: %s", r.writerUnit, r.journal(r.writerUnit))
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (r *linuxSystemdMigrationRunner) quiesceDeclaredWriters(ctx context.Context, planID, sourceSHA string, inventory []vmWriterDeclaration) error {
	// Validate the full declared inventory before stopping anything. Unknown or
	// legacy-v0 entries have no usable capability and therefore block the plan.
	if len(inventory) == 0 || !validSHA256(planID) || !validSHA256(sourceSHA) {
		return errors.New("disposable writer inventory is empty or has an invalid identity")
	}
	seenUnits := make(map[string]bool, len(inventory))
	capabilities := make([][]byte, 0, len(inventory))
	for _, writer := range inventory {
		if writer.ID == "" || writer.Unit == "" || seenUnits[writer.Unit] {
			return errors.New("disposable writer inventory contains an empty or duplicate identity")
		}
		seenUnits[writer.Unit] = true
		if writer.Protocol != vmWriterProtocol || writer.CapabilityPath == "" {
			return fmt.Errorf("writer %q has no recognized cooperative protocol capability", writer.ID)
		}
		data, err := readPrivateRegularFile(writer.CapabilityPath)
		if err != nil {
			return fmt.Errorf("writer %q capability unavailable: %w", writer.ID, err)
		}
		var capability vmWriterCapability
		if json.Unmarshal(data, &capability) != nil || capability.Protocol != vmWriterProtocol || capability.WriterID != writer.ID || capability.Unit != writer.Unit || capability.PlanID != planID || capability.SourceSHA256 != sourceSHA {
			return fmt.Errorf("writer %q capability does not match the requested plan", writer.ID)
		}
		active, err := r.unitActive(ctx, writer.Unit)
		if err != nil || !active {
			return fmt.Errorf("writer %q is not verifiably active before quiesce: %v", writer.ID, err)
		}
		description, err := r.unitProperty(ctx, writer.Unit, "Description")
		if err != nil || description != writerDescription("cooperative", writer.ID, planID, sourceSHA) {
			return fmt.Errorf("writer %q systemd identity does not match its capability", writer.ID)
		}
		restart, err := r.unitProperty(ctx, writer.Unit, "Restart")
		if err != nil || restart != "no" {
			return fmt.Errorf("writer %q restart policy is not bounded and disabled", writer.ID)
		}
		killMode, err := r.unitProperty(ctx, writer.Unit, "KillMode")
		if err != nil || killMode != "control-group" {
			return fmt.Errorf("writer %q is not controlled as a complete systemd cgroup", writer.ID)
		}
		fragment, err := r.unitProperty(ctx, writer.Unit, "FragmentPath")
		if err != nil || !strings.HasPrefix(fragment, "/run/systemd/transient/") {
			return fmt.Errorf("writer %q is not the expected test-only transient unit", writer.ID)
		}
		execStart, err := r.unitProperty(ctx, writer.Unit, "ExecStart")
		binary, binaryErr := os.Executable()
		if err != nil || binaryErr != nil || !strings.Contains(execStart, binary) {
			return fmt.Errorf("writer %q executable identity cannot be verified", writer.ID)
		}
		capabilities = append(capabilities, data)
	}

	proof := vmWriterControlProof{Version: 1, Protocol: vmWriterProtocol, PlanID: planID, SourceSHA256: sourceSHA, Inventory: make([]string, 0, len(inventory))}
	for i, writer := range inventory {
		if err := r.command(ctx, "systemctl", "stop", writer.Unit); err != nil {
			return fmt.Errorf("cannot stop controlled writer %q: %w", writer.ID, err)
		}
		if err := r.command(ctx, "systemctl", "mask", "--runtime", writer.Unit); err != nil {
			return fmt.Errorf("cannot runtime-mask controlled writer %q: %w", writer.ID, err)
		}
		if active, err := r.unitActive(ctx, writer.Unit); err != nil || active {
			return fmt.Errorf("writer %q remains active after stop", writer.ID)
		}
		unitFileState, err := r.unitProperty(ctx, writer.Unit, "UnitFileState")
		if err != nil || unitFileState != "masked-runtime" {
			return fmt.Errorf("writer %q runtime mask is not confirmed", writer.ID)
		}
		activeState, err := r.unitProperty(ctx, writer.Unit, "ActiveState")
		if err != nil || activeState != "inactive" {
			return fmt.Errorf("writer %q inactive state is not confirmed", writer.ID)
		}
		if err := r.command(ctx, "systemctl", "start", writer.Unit); err == nil {
			return fmt.Errorf("runtime mask did not block restart of writer %q", writer.ID)
		}
		if active, err := r.unitActive(ctx, writer.Unit); err != nil || active {
			return fmt.Errorf("writer %q restarted despite runtime mask", writer.ID)
		}
		unitFileState, err = r.unitProperty(ctx, writer.Unit, "UnitFileState")
		if err != nil || unitFileState != "masked-runtime" {
			return fmt.Errorf("writer %q lost its runtime mask after restart attempt", writer.ID)
		}
		proof.Inventory = append(proof.Inventory, writer.Unit)
		proof.Writers = append(proof.Writers, vmWriterProof{
			ID: writer.ID, Unit: writer.Unit, CapabilitySHA256: hashMigrationBytes(capabilities[i]),
			UnitFileState: unitFileState, ActiveState: "inactive", Restart: "no", KillMode: "control-group", StartDenied: true,
		})
	}
	return writeVMWriterControlProof(r.proofPath, proof)
}

func (r *linuxSystemdMigrationRunner) unitProperty(ctx context.Context, unit, property string) (string, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	output, err := exec.CommandContext(cmdCtx, "systemctl", "show", "-p", property, "--value", unit).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("read %s for %s: %w: %s", property, unit, err, strings.TrimSpace(string(output)))
	}
	return strings.TrimSpace(string(output)), nil
}

func writerDescription(role, writerID, planID, sourceSHA string) string {
	return "avari-test-writer-protocol=" + role + ";id=" + writerID + ";plan=" + planID + ";sha256=" + sourceSHA
}

func readPrivateRegularFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, errors.New("file is missing, non-regular or not mode 0600")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, errors.New("file identity changed while opening")
	}
	return os.ReadFile(path)
}

func writeVMWriterControlProof(path string, proof vmWriterControlProof) error {
	data, err := json.MarshalIndent(proof, "", "  ")
	if err != nil {
		return err
	}
	return writeVMPrivateDurable(path, data)
}

func verifyVMWriterControlProof(ctx context.Context, proofPath, capabilityPath, unit, writerID, planID, sourceSHA string) error {
	proofData, err := readPrivateRegularFile(proofPath)
	if err != nil {
		return fmt.Errorf("writer-control attestation unavailable: %w", err)
	}
	var proof vmWriterControlProof
	if json.Unmarshal(proofData, &proof) != nil || proof.Version != 1 || proof.Protocol != vmWriterProtocol || proof.PlanID != planID || proof.SourceSHA256 != sourceSHA || len(proof.Inventory) != 1 || len(proof.Writers) != 1 || proof.Inventory[0] != unit {
		return errors.New("writer-control attestation identity or inventory mismatch")
	}
	capabilityData, err := readPrivateRegularFile(capabilityPath)
	if err != nil {
		return fmt.Errorf("writer capability unavailable: %w", err)
	}
	var capability vmWriterCapability
	if json.Unmarshal(capabilityData, &capability) != nil || capability.Protocol != vmWriterProtocol || capability.WriterID != writerID || capability.Unit != unit || capability.PlanID != planID || capability.SourceSHA256 != sourceSHA {
		return errors.New("writer capability does not match the migration plan")
	}
	writer := proof.Writers[0]
	if writer.ID != writerID || writer.Unit != unit || writer.CapabilitySHA256 != hashMigrationBytes(capabilityData) || writer.UnitFileState != "masked-runtime" || writer.ActiveState != "inactive" || writer.Restart != "no" || writer.KillMode != "control-group" || !writer.StartDenied {
		return errors.New("writer-control attestation lacks required stop/restart protection signals")
	}
	runner := &linuxSystemdMigrationRunner{}
	unitFileState, err := runner.unitProperty(ctx, unit, "UnitFileState")
	if err != nil || unitFileState != "masked-runtime" {
		return errors.New("writer runtime mask is no longer present")
	}
	activeState, err := runner.unitProperty(ctx, unit, "ActiveState")
	if err != nil || activeState != "inactive" {
		return errors.New("writer is active after control attestation")
	}
	if active, err := runner.unitActive(ctx, unit); err != nil || active {
		return errors.New("writer process is active after control attestation")
	}
	return nil
}

func writeVMPrivateDurable(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".avari-writer-proof-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func writeVMWriterFence(sourcePath, sourceSHA string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lock, err := acquireMigrationLock(ctx, sourcePath)
	if err != nil {
		return err
	}
	defer releaseMigrationLock(lock)
	data, err := json.Marshal(map[string]any{"version": 1, "sha256": sourceSHA})
	if err != nil {
		return err
	}
	return writeVMPrivateDurable(sourcePath+".writer-fence", data)
}

func waitForVMWriterActivity(capabilityPath, activityPath string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		capability, capErr := readPrivateRegularFile(capabilityPath)
		activity, activityErr := readPrivateRegularFile(activityPath)
		if capErr == nil && activityErr == nil && len(capability) > 0 && len(activity) > 0 {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("writer capability/activity did not appear before timeout: %s", capabilityPath)
}

func waitForVMActivityOnly(activityPath string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if count, err := vmWriterActivityLines(activityPath); err == nil && count > 0 {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("writer activity did not appear before timeout: %s", activityPath)
}

func vmWriterActivityLines(path string) (int, error) {
	data, err := readPrivateRegularFile(path)
	if err != nil {
		return 0, err
	}
	return strings.Count(string(data), "attempt\n"), nil
}

func runVlessMigrationVMWriterChild(t *testing.T) {
	t.Helper()
	get := func(key string) string {
		value := os.Getenv(key)
		if value == "" {
			t.Fatalf("writer child missing %s", key)
		}
		return value
	}
	role := get("VLESS_MIGRATION_VM_WRITER_CHILD")
	writerID, unit, planID, sourceSHA := get("VLESS_MIGRATION_VM_WRITER_ID"), get("VLESS_MIGRATION_VM_WRITER_UNIT"), get("VLESS_MIGRATION_VM_WRITER_PLAN"), get("VLESS_MIGRATION_VM_WRITER_SHA")
	sourcePath := get("VLESS_MIGRATION_VM_WRITER_SOURCE")
	capabilityPath, activityPath := get("VLESS_MIGRATION_VM_WRITER_CAPABILITY"), get("VLESS_MIGRATION_VM_WRITER_ACTIVITY")
	if role == "cooperative" {
		capability, err := json.Marshal(vmWriterCapability{Protocol: vmWriterProtocol, WriterID: writerID, Unit: unit, PlanID: planID, SourceSHA256: sourceSHA})
		if err != nil || writeVMPrivateDurable(capabilityPath, capability) != nil {
			t.Fatal("could not publish cooperative writer capability")
		}
	}
	for {
		if role == "cooperative" {
			ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
			lock, err := acquireMigrationLock(ctx, sourcePath)
			cancel()
			if err == nil {
				fence, fenceErr := os.ReadFile(sourcePath + ".writer-fence")
				if os.IsNotExist(fenceErr) {
					if err := appendVMWriterActivity(activityPath); err != nil {
						_ = releaseMigrationLock(lock)
						t.Fatal(err)
					}
				} else if fenceErr != nil {
					_ = releaseMigrationLock(lock)
					t.Fatal(fenceErr)
				} else {
					var fenceRecord struct {
						Version int    `json:"version"`
						SHA256  string `json:"sha256"`
					}
					if json.Unmarshal(fence, &fenceRecord) != nil || fenceRecord.Version != 1 || fenceRecord.SHA256 != sourceSHA {
						_ = releaseMigrationLock(lock)
						t.Fatal("cooperative writer rejected mismatched fence")
					}
				}
				_ = releaseMigrationLock(lock)
			}
		} else if role == "noncooperating" {
			if err := appendVMWriterActivity(activityPath); err != nil {
				t.Fatal(err)
			}
		} else {
			t.Fatalf("unknown writer child role %q", role)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func appendVMWriterActivity(path string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString("attempt\n"); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (r *linuxSystemdMigrationRunner) ensureUnitFree(ctx context.Context, unit string) error {
	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cmdCtx, "systemctl", "show", "-p", "LoadState", "--value", unit).CombinedOutput()
	if err != nil {
		return fmt.Errorf("inspect transient unit %s: %w: %s", unit, err, strings.TrimSpace(string(out)))
	}
	state := strings.TrimSpace(string(out))
	if state != "not-found" && state != "" {
		return fmt.Errorf("refusing to reuse pre-existing unit %s (LoadState=%s)", unit, state)
	}
	return nil
}

func (r *linuxSystemdMigrationRunner) start(ctx context.Context, unit, config string) error {
	if err := r.ensureUnitFree(ctx, unit); err != nil {
		return err
	}
	if err := r.command(ctx, "systemd-run", "--quiet", "--collect", "--unit", unit, "--property=Type=simple", "--property=Restart=no", "--property=RuntimeMaxSec=180s", "--", r.xrayPath, "run", "-c", config); err != nil {
		return err
	}
	deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		active, err := r.unitActive(deadline, unit)
		if err != nil {
			return err
		}
		if active {
			return nil
		}
		select {
		case <-deadline.Done():
			return fmt.Errorf("transient unit %s failed to become active: %s", unit, r.journal(unit))
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (r *linuxSystemdMigrationRunner) StartOld(ctx context.Context) error {
	return r.start(ctx, r.oldUnit, r.oldConfig)
}
func (r *linuxSystemdMigrationRunner) StartNew(ctx context.Context) error {
	return r.start(ctx, r.newUnit, r.newConfig)
}
func (r *linuxSystemdMigrationRunner) StopOld(ctx context.Context) error {
	return r.stop(ctx, r.oldUnit)
}
func (r *linuxSystemdMigrationRunner) StopNew(ctx context.Context) error {
	return r.stop(ctx, r.newUnit)
}
func (r *linuxSystemdMigrationRunner) stop(ctx context.Context, unit string) error {
	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	out, err := exec.CommandContext(cmdCtx, "systemctl", "show", "-p", "LoadState", "--value", unit).CombinedOutput()
	cancel()
	if err != nil {
		return fmt.Errorf("inspect unit before stop %s: %w: %s", unit, err, strings.TrimSpace(string(out)))
	}
	state := strings.TrimSpace(string(out))
	if state == "not-found" || state == "" {
		return nil
	}
	return r.command(ctx, "systemctl", "stop", unit)
}
func (r *linuxSystemdMigrationRunner) ValidateCandidate(ctx context.Context, path string) error {
	return r.command(ctx, r.xrayPath, "run", "-test", "-c", path)
}

func (r *linuxSystemdMigrationRunner) WaitOldListener(ctx context.Context) error {
	return r.waitUnitListener(ctx, r.oldUnit)
}
func (r *linuxSystemdMigrationRunner) WaitNewListener(ctx context.Context) error {
	return r.waitUnitListener(ctx, r.newUnit)
}
func (r *linuxSystemdMigrationRunner) waitUnitListener(ctx context.Context, unit string) error {
	deadline, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	for {
		active, err := r.unitActive(deadline, unit)
		if err != nil {
			return err
		}
		if active && migrationVMPortOpen(r.port) {
			return nil
		}
		select {
		case <-deadline.Done():
			return fmt.Errorf("unit %s did not become active with loopback listener on %d: %s", unit, r.port, r.journal(unit))
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (r *linuxSystemdMigrationRunner) unitActive(ctx context.Context, unit string) (bool, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, "systemctl", "is-active", "--quiet", unit)
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return false, nil
	}
	return false, err
}

func (r *linuxSystemdMigrationRunner) InspectServices(ctx context.Context) (migrationServiceSnapshot, error) {
	oldActive, err := r.unitActive(ctx, r.oldUnit)
	if err != nil {
		return migrationServiceSnapshot{}, err
	}
	newActive, err := r.unitActive(ctx, r.newUnit)
	if err != nil {
		return migrationServiceSnapshot{}, err
	}
	listenerOpen := migrationVMPortOpen(r.port)
	if listenerOpen && !oldActive && !newActive {
		return migrationServiceSnapshot{}, fmt.Errorf("unowned process occupies test listener %d", r.port)
	}
	state := migrationServiceSnapshot{OldActive: oldActive, NewActive: newActive}
	if oldActive && listenerOpen {
		state.OldListenerReady, state.OldListenerPort = true, r.port
	}
	if newActive && listenerOpen {
		state.NewListenerReady, state.NewListenerPort = true, r.port
	}
	return state, nil
}

func (r *linuxSystemdMigrationRunner) VerifyWriterControl(ctx context.Context, planID, legacySHA string) error {
	info, statErr := os.Lstat(r.marker)
	if statErr != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return errors.New("disposable VM writer-control witness is not a private regular file")
	}
	data, err := os.ReadFile(r.marker)
	if err != nil || string(data) != "avari-vless-migration-disposable-v1\n"+planID+"\n"+legacySHA+"\n" {
		return errors.New("disposable VM identity witness missing or mismatched")
	}
	if err := r.assertNoPersistentWriterUnits(context.Background()); err != nil {
		return err
	}
	if r.proofPath == "" || r.writerCapabilityPath == "" || r.writerUnit == "" {
		return errors.New("cooperative writer control proof is unavailable")
	}
	return verifyVMWriterControlProof(ctx, r.proofPath, r.writerCapabilityPath, r.writerUnit, r.writerID, planID, legacySHA)
}

func (r *linuxSystemdMigrationRunner) assertNoPersistentWriterUnits(ctx context.Context) error {
	// This list is a denylist for known persistent units in the disposable guest,
	// not a positive inventory proof for arbitrary root-owned processes.
	for _, unit := range []string{"avari-server-gate.service", "avari-slave.service", "avari-vless-slave.service", "avari-keys-slave.service", "slave.service"} {
		cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		out, err := exec.CommandContext(cmdCtx, "systemctl", "show", "-p", "LoadState", "--value", unit).CombinedOutput()
		cancel()
		if err != nil {
			return fmt.Errorf("cannot verify legacy writer unit %s: %w", unit, err)
		}
		state := strings.TrimSpace(string(out))
		if state != "not-found" && state != "" {
			return fmt.Errorf("legacy writer unit %s is present (LoadState=%s); VM test refuses to quiesce it", unit, state)
		}
	}
	return nil
}

func (r *linuxSystemdMigrationRunner) journal(unit string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "journalctl", "-u", unit, "--no-pager", "-n", "30").CombinedOutput()
	return strings.TrimSpace(string(out))
}

func (r *linuxSystemdMigrationRunner) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if r.writerUnit != "" {
		_ = r.command(ctx, "systemctl", "unmask", "--runtime", r.writerUnit)
	}
	for _, unit := range []string{r.writerUnit, r.newUnit, r.oldUnit} {
		_ = r.command(ctx, "systemctl", "stop", unit)
		_ = r.command(ctx, "systemctl", "reset-failed", unit)
	}
}

func migrationVMPortOpen(port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 150*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func reserveMigrationVMPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}
