package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	DefaultAWGInstallTimeout = 30 * time.Minute
	maxAWGInstallStateSize   = 64 << 10
)

var (
	ErrAWGInstallInProgress   = errors.New("AmneziaWG installation is already in progress")
	ErrAWGInstallTimeout      = errors.New("AmneziaWG installation timed out")
	ErrAWGInstallFailed       = errors.New("AmneziaWG installation failed")
	ErrAWGInstallVerification = errors.New("AmneziaWG installation verification failed")

	errAWGInstallerRebootRequired = errors.New("AmneziaWG installer requested a reboot")
)

type awgInstallState struct {
	Phase     string    `json:"phase"`
	Reason    string    `json:"reason,omitempty"`
	Message   string    `json:"message,omitempty"`
	Port      int       `json:"port,omitempty"`
	Protocol  string    `json:"protocol,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

func validAWGInstallPhase(phase string) bool {
	switch phase {
	case AWGInstallPhaseIdle, AWGInstallPhaseInstalling, AWGInstallPhasePausedRebootRequired,
		AWGInstallPhaseVerifying, AWGInstallPhaseInstalled, AWGInstallPhaseFailed:
		return true
	default:
		return false
	}
}

func (c *SystemAmneziaWGController) installStatePath() string {
	if c.InstallStatePath != "" {
		return c.InstallStatePath
	}
	return DefaultAWGInstallState
}

// ConfiguredAWGInstallTimeout returns the install timeout configured on the
// Gate host, also used to extend the HTTP write deadline for the install call.
func ConfiguredAWGInstallTimeout() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("AVARI_AWG_INSTALL_TIMEOUT")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
		if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
	}
	return DefaultAWGInstallTimeout
}

func (c *SystemAmneziaWGController) installTimeout() time.Duration {
	if c.InstallTimeout > 0 {
		return c.InstallTimeout
	}
	return ConfiguredAWGInstallTimeout()
}

func (c *SystemAmneziaWGController) readInstallStateLocked() (awgInstallState, error) {
	path := c.installStatePath()
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return awgInstallState{Phase: AWGInstallPhaseIdle}, nil
	}
	if err != nil {
		return awgInstallState{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxAWGInstallStateSize+1))
	if err != nil {
		return awgInstallState{}, err
	}
	if len(data) > maxAWGInstallStateSize {
		return awgInstallState{}, errors.New("AmneziaWG install state exceeds size limit")
	}
	var state awgInstallState
	if err := json.Unmarshal(data, &state); err != nil {
		return awgInstallState{}, errors.New("AmneziaWG install state is invalid")
	}
	if state.Phase == "" {
		state.Phase = AWGInstallPhaseIdle
	}
	if !validAWGInstallPhase(state.Phase) {
		return awgInstallState{}, errors.New("AmneziaWG install state has an unknown phase")
	}
	return state, nil
}

func (c *SystemAmneziaWGController) readInstallState() (awgInstallState, error) {
	c.installStateMu.Lock()
	defer c.installStateMu.Unlock()
	return c.readInstallStateLocked()
}

// effectiveInstallState reports a persisted "installing" state as interrupted
// when no live installer holds the flock, for example after a Gate restart.
func (c *SystemAmneziaWGController) effectiveInstallState() (awgInstallState, error) {
	state, err := c.readInstallState()
	if err != nil {
		return awgInstallState{}, err
	}
	if state.Phase == "" {
		state.Phase = AWGInstallPhaseIdle
	}
	if state.Phase == AWGInstallPhaseInstalling && !c.installLockIsHeld() {
		state.Phase = AWGInstallPhaseFailed
		state.Reason = "interrupted"
		state.Message = "AmneziaWG installation was interrupted; retry to resume."
	}
	return state, nil
}

func (c *SystemAmneziaWGController) saveInstallStateLocked(state awgInstallState) error {
	if !validAWGInstallPhase(state.Phase) {
		return errors.New("invalid AmneziaWG install phase")
	}
	if state.UpdatedAt.IsZero() {
		state.UpdatedAt = time.Now().UTC()
	}
	path := c.installStatePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	file, err := os.CreateTemp(dir, ".awg-install-state-*")
	if err != nil {
		return err
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return err
	}
	if _, err := file.Write(data); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func (c *SystemAmneziaWGController) persistInstallState(phase, reason, message string, port int, protocol string) error {
	c.installStateMu.Lock()
	defer c.installStateMu.Unlock()
	return c.saveInstallStateLocked(awgInstallState{
		Phase:     phase,
		Reason:    reason,
		Message:   message,
		Port:      port,
		Protocol:  protocol,
		UpdatedAt: time.Now().UTC(),
	})
}

func (c *SystemAmneziaWGController) acquireInstallLock() (*os.File, error) {
	path := c.installStatePath() + ".lock"
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrAWGInstallInProgress
		}
		return nil, err
	}
	return file, nil
}

func releaseInstallLock(file *os.File) {
	if file == nil {
		return
	}
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	_ = file.Close()
}

func (c *SystemAmneziaWGController) installLockIsHeld() bool {
	path := c.installStatePath() + ".lock"
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return true
	}
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	return false
}

func (c *SystemAmneziaWGController) configuredProtocol() string {
	if c.AwgDir != "" {
		if data, err := readAWGProfileFile(c.AwgDir, "awgsetup_cfg.init"); err == nil {
			for _, line := range strings.Split(data, "\n") {
				line = strings.TrimSpace(line)
				line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
				key, value, ok := strings.Cut(line, "=")
				if !ok || strings.TrimSpace(key) != "AWG_PROTOCOL" {
					continue
				}
				protocol := strings.Trim(strings.TrimSpace(value), `'"`)
				if protocol == "2.0" || protocol == "3.1" {
					return protocol
				}
			}
		}
	}
	return DefaultAWGProtocol
}

func (c *SystemAmneziaWGController) applyInstallState(status *AmneziaWGStatus) {
	state, err := c.effectiveInstallState()
	if err != nil {
		status.InstallPhase = AWGInstallPhaseFailed
		status.InstallMessage = "AmneziaWG install state could not be read"
		status.ResumeAvailable = true
		status.NextAction = "Inspect the Gate host state and retry AmneziaWG installation."
		return
	}
	phase := state.Phase
	message := state.Message
	status.InstallPhase = phase
	status.InstallMessage = message
	switch phase {
	case AWGInstallPhasePausedRebootRequired:
		status.RebootRequired = true
		status.ResumeAvailable = true
		status.NextAction = "Reboot the server, then retry AmneziaWG installation."
	case AWGInstallPhaseFailed:
		status.ResumeAvailable = true
		status.NextAction = "Check the failure and retry AmneziaWG installation."
	case AWGInstallPhaseInstalling, AWGInstallPhaseVerifying:
		status.NextAction = "Wait for the current AmneziaWG operation to finish."
	case AWGInstallPhaseInstalled:
		status.NextAction = ""
	default:
		status.NextAction = ""
	}
}

func (c *SystemAmneziaWGController) currentInstallResult() *AmneziaWGInstallResult {
	state, err := c.effectiveInstallState()
	if err != nil {
		return &AmneziaWGInstallResult{
			Success:         false,
			Message:         "AmneziaWG install state could not be read",
			Phase:           AWGInstallPhaseFailed,
			ResumeAvailable: true,
		}
	}
	result := &AmneziaWGInstallResult{
		Success:         state.Phase == AWGInstallPhaseInstalled,
		Message:         state.Message,
		Phase:           state.Phase,
		RebootRequired:  state.Phase == AWGInstallPhasePausedRebootRequired,
		ResumeAvailable: state.Phase == AWGInstallPhasePausedRebootRequired || state.Phase == AWGInstallPhaseFailed,
	}
	switch state.Phase {
	case AWGInstallPhasePausedRebootRequired:
		result.NextAction = "Reboot the server, then retry AmneziaWG installation."
	case AWGInstallPhaseFailed:
		result.NextAction = "Check the failure and retry AmneziaWG installation."
	case AWGInstallPhaseInstalling, AWGInstallPhaseVerifying:
		result.NextAction = "Wait for the current AmneziaWG operation to finish."
	}
	return result
}

func amneziaWGInstallerArgs(script string, port int, protocol string) []string {
	return []string{
		script,
		"--yes",
		"--no-tweaks",
		"--skip-system-upgrade",
		fmt.Sprintf("--port=%d", port),
		fmt.Sprintf("--protocol=%s", protocol),
		"--route-all",
	}
}

func amneziaWGInstallerEnv(base []string) []string {
	env := make([]string, 0, len(base)+2)
	for _, item := range base {
		if strings.HasPrefix(item, "AVARI_NO_AUTO_REBOOT=") || strings.HasPrefix(item, "AVARI_SKIP_SYSTEM_UPGRADE=") {
			continue
		}
		env = append(env, item)
	}
	return append(env, "AVARI_NO_AUTO_REBOOT=1", "AVARI_SKIP_SYSTEM_UPGRADE=1")
}

func runInstallerProcess(ctx context.Context, name string, args []string, env []string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	// Run the installer in its own process group so a timeout closes any
	// apt/dpkg children instead of leaving them competing with the next retry.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if exitErr.ExitCode() == 75 {
			return errAWGInstallerRebootRequired
		}
		return fmt.Errorf("%w (exit code %d)", ErrAWGInstallFailed, exitErr.ExitCode())
	}
	return ErrAWGInstallFailed
}

func (c *SystemAmneziaWGController) runInstallerScript(ctx context.Context, port int, protocol string) error {
	// Verify the vendored installer before writing or executing it.
	if fmt.Sprintf("%x", sha256.Sum256(amneziaWGInstaller)) != amneziaWGInstallerSHA256 {
		return errors.New("vendored AmneziaWG installer SHA-256 mismatch")
	}
	dir, err := os.MkdirTemp("", "gate-awg-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	tempScript := filepath.Join(dir, "install_amneziawg.sh")
	if err := os.WriteFile(tempScript, amneziaWGInstaller, 0700); err != nil {
		return fmt.Errorf("write verified installer script failed: %w", err)
	}
	args := amneziaWGInstallerArgs(tempScript, port, protocol)
	env := amneziaWGInstallerEnv(os.Environ())
	return runInstallerProcess(ctx, "bash", args, env)
}

func (c *SystemAmneziaWGController) verifyInstalledAWG(ctx context.Context, port int, protocol string) error {
	out, err := c.runCmd(ctx, "systemctl", "is-active", "awg-quick@awg0")
	if err != nil || strings.TrimSpace(out) != "active" {
		return errors.New("awg-quick@awg0 is not active")
	}
	if _, err := c.runCmd(ctx, "ip", "link", "show", "dev", "awg0"); err != nil {
		return errors.New("interface awg0 does not exist")
	}
	portOut, err := c.runCmd(ctx, "awg", "show", "awg0", "listen-port")
	if err != nil {
		return errors.New("could not read live awg0 listen port")
	}
	livePort, err := strconv.Atoi(strings.TrimSpace(portOut))
	if err != nil || livePort != port {
		return fmt.Errorf("AWG live port mismatch: running %d, requested %d", livePort, port)
	}
	status, err := c.GetStatus()
	if err != nil {
		return errors.New("AmneziaWG status is unavailable")
	}
	if !status.Installed {
		return errors.New("AmneziaWG is not detected as installed")
	}
	if status.Interface != "awg0" {
		return errors.New("interface awg0 is not reported")
	}
	if !status.SystemdActive {
		return errors.New("awg-quick@awg0 is not reported active")
	}
	if status.Port != port {
		return fmt.Errorf("AWG port mismatch: configured %d, requested %d", status.Port, port)
	}
	if status.Protocol != protocol {
		return fmt.Errorf("AWG protocol mismatch: configured %s, requested %s", status.Protocol, protocol)
	}
	return nil
}

func (c *SystemAmneziaWGController) Install(port int, protocol string) (*AmneziaWGInstallResult, error) {
	if port <= 0 || port > 65535 {
		port = DefaultAWGPort
	}
	if protocol == "" {
		protocol = DefaultAWGProtocol
	}

	if fmt.Sprintf("%x", sha256.Sum256(amneziaWGInstaller)) != amneziaWGInstallerSHA256 {
		return nil, errors.New("vendored AmneziaWG installer SHA-256 mismatch")
	}

	if !c.installGuard.TryLock() {
		return c.currentInstallResult(), ErrAWGInstallInProgress
	}
	defer c.installGuard.Unlock()

	lockFile, err := c.acquireInstallLock()
	if err != nil {
		if errors.Is(err, ErrAWGInstallInProgress) {
			return c.currentInstallResult(), ErrAWGInstallInProgress
		}
		return nil, fmt.Errorf("acquire AmneziaWG install lock: %w", err)
	}
	defer releaseInstallLock(lockFile)

	if _, err := c.readInstallState(); err != nil {
		return nil, errors.New("AmneziaWG install state is unreadable")
	}
	if err := c.persistInstallState(AWGInstallPhaseInstalling, "", "AmneziaWG installation is running.", port, protocol); err != nil {
		return nil, fmt.Errorf("save AmneziaWG install state: %w", err)
	}

	timeout := c.installTimeout()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	run := c.installRunner
	if run == nil {
		run = c.runInstallerScript
	}
	if err := run(ctx, port, protocol); err != nil {
		if errors.Is(err, errAWGInstallerRebootRequired) {
			message := "AmneziaWG installation paused: server reboot is required. Reboot the server, then retry AmneziaWG installation."
			if saveErr := c.persistInstallState(AWGInstallPhasePausedRebootRequired, "reboot_required", message, port, protocol); saveErr != nil {
				return nil, fmt.Errorf("save AmneziaWG install state: %w", saveErr)
			}
			result := &AmneziaWGInstallResult{
				Success:         false,
				Message:         message,
				Phase:           AWGInstallPhasePausedRebootRequired,
				RebootRequired:  true,
				ResumeAvailable: true,
				NextAction:      "Reboot the server, then retry AmneziaWG installation.",
			}
			return result, nil
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			message := fmt.Sprintf("AmneziaWG installation timed out after %s. Check server state and retry.", timeout)
			if saveErr := c.persistInstallState(AWGInstallPhaseFailed, "timeout", message, port, protocol); saveErr != nil {
				return nil, fmt.Errorf("save AmneziaWG install state: %w", saveErr)
			}
			result := &AmneziaWGInstallResult{
				Success:         false,
				Message:         message,
				Phase:           AWGInstallPhaseFailed,
				ResumeAvailable: true,
				NextAction:      "Check the failure and retry AmneziaWG installation.",
			}
			return result, fmt.Errorf("%w: %s", ErrAWGInstallTimeout, message)
		}
		message := "AmneziaWG installer failed. Check server logs and retry installation."
		if saveErr := c.persistInstallState(AWGInstallPhaseFailed, "installer_failed", message, port, protocol); saveErr != nil {
			return nil, fmt.Errorf("save AmneziaWG install state: %w", saveErr)
		}
		result := &AmneziaWGInstallResult{
			Success:         false,
			Message:         message,
			Phase:           AWGInstallPhaseFailed,
			ResumeAvailable: true,
			NextAction:      "Check the failure and retry AmneziaWG installation.",
		}
		return result, fmt.Errorf("%w: %s", ErrAWGInstallFailed, message)
	}

	if err := c.persistInstallState(AWGInstallPhaseVerifying, "", "Verifying installed AmneziaWG state.", port, protocol); err != nil {
		return nil, fmt.Errorf("save AmneziaWG install state: %w", err)
	}
	verifyCtx, verifyCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer verifyCancel()
	verify := c.verifyInstall
	if verify == nil {
		verify = c.verifyInstalledAWG
	}
	if err := verify(verifyCtx, port, protocol); err != nil {
		message := "AmneziaWG installation verification failed: " + err.Error()
		if saveErr := c.persistInstallState(AWGInstallPhaseFailed, "verification_failed", message, port, protocol); saveErr != nil {
			return nil, fmt.Errorf("save AmneziaWG install state: %w", saveErr)
		}
		result := &AmneziaWGInstallResult{
			Success:         false,
			Message:         message,
			Phase:           AWGInstallPhaseFailed,
			ResumeAvailable: true,
			NextAction:      "Check the failure and retry AmneziaWG installation.",
		}
		return result, fmt.Errorf("%w: %s", ErrAWGInstallVerification, message)
	}

	message := fmt.Sprintf("AmneziaWG installed successfully on port %d with protocol %s", port, protocol)
	if err := c.persistInstallState(AWGInstallPhaseInstalled, "", message, port, protocol); err != nil {
		return nil, fmt.Errorf("save AmneziaWG install state: %w", err)
	}
	return &AmneziaWGInstallResult{
		Success:         true,
		Message:         message,
		Phase:           AWGInstallPhaseInstalled,
		RebootRequired:  false,
		ResumeAvailable: false,
	}, nil
}
