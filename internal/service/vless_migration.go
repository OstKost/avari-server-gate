package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const legacyVlessPath = "/etc/avari-vless/config.json"
const migrationSource = "avari-keys-legacy"

var migrationUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
var migrationShortID = regexp.MustCompile(`^(?:[0-9a-fA-F]{2}){0,8}$`)
var ErrMigrationConflict = errors.New("migration preparation conflict")
var ErrMigrationSource = errors.New("unsupported migration source")

type MigrationPlan struct {
	PlanID          string   `json:"plan_id,omitempty"`
	SourceSHA256    string   `json:"source_sha256,omitempty"`
	GateSHA256      string   `json:"gate_sha256,omitempty"`
	ClientsCount    int      `json:"clients_count"`
	Conflicts       []string `json:"conflicts"`
	CommitAvailable bool     `json:"commit_available"`
}
type migrationClient struct {
	Name string `json:"email"`
	ID   string `json:"id"`
	Flow string `json:"flow"`
}
type migrationSourceConfig struct {
	Inbounds []struct {
		Port     int    `json:"port"`
		Protocol string `json:"protocol"`
		Settings struct {
			Decryption string            `json:"decryption"`
			Clients    []migrationClient `json:"clients"`
		} `json:"settings"`
		Stream struct {
			Network  string `json:"network"`
			Security string `json:"security"`
			Reality  struct {
				Dest     string   `json:"dest"`
				Names    []string `json:"serverNames"`
				Private  string   `json:"privateKey"`
				ShortIDs []string `json:"shortIds"`
			} `json:"realitySettings"`
		} `json:"streamSettings"`
	} `json:"inbounds"`
	Outbounds []struct {
		Protocol string `json:"protocol"`
	} `json:"outbounds"`
}

func readMigrationConfig(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("invalid migration file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, errors.New("migration file changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return nil, errors.New("migration file too large or unreadable")
	}
	return data, nil
}

func prepareLegacyMigration(ctx context.Context, sourcePath, gatePath, binaryPath string) (*MigrationPlan, error) {
	plan := &MigrationPlan{Conflicts: []string{}, CommitAvailable: false}
	lock, err := acquireMigrationLock(ctx, sourcePath)
	if err != nil {
		plan.Conflicts = append(plan.Conflicts, "legacy_writer_busy")
		return plan, ErrMigrationConflict
	}
	defer releaseMigrationLock(lock)
	if _, err := os.Lstat(sourcePath + ".migration-journal"); err == nil || !os.IsNotExist(err) {
		plan.Conflicts = append(plan.Conflicts, "migration_journal_present")
		return plan, ErrMigrationConflict
	}
	source, err := readMigrationConfig(sourcePath)
	if err != nil {
		return nil, errors.New("legacy configuration unavailable")
	}
	digest := sha256.Sum256(source)
	plan.SourceSHA256 = hex.EncodeToString(digest[:])
	fencePath := sourcePath + ".writer-fence"
	fenceInfo, fenceErr := os.Lstat(fencePath)
	if fenceErr != nil || !fenceInfo.Mode().IsRegular() || fenceInfo.Mode().Perm()&0077 != 0 {
		plan.Conflicts = append(plan.Conflicts, "legacy_writer_not_fenced")
		return plan, ErrMigrationConflict
	}
	fenceBytes, fenceErr := os.ReadFile(fencePath)
	if fenceErr != nil {
		plan.Conflicts = append(plan.Conflicts, "legacy_writer_not_fenced")
		return plan, ErrMigrationConflict
	}
	var fence struct {
		Version int    `json:"version"`
		SHA256  string `json:"sha256"`
	}
	if json.Unmarshal(fenceBytes, &fence) != nil || fence.Version != 1 || fence.SHA256 != plan.SourceSHA256 {
		plan.Conflicts = append(plan.Conflicts, "legacy_writer_not_fenced")
		return plan, ErrMigrationConflict
	}
	existing, err := readMigrationConfig(gatePath)
	if err == nil {
		hash := sha256.Sum256(existing)
		plan.GateSHA256 = hex.EncodeToString(hash[:])
		plan.Conflicts = append(plan.Conflicts, "gate_configuration_present")
	} else if !os.IsNotExist(err) {
		return nil, errors.New("Gate configuration unavailable")
	}
	var cfg migrationSourceConfig
	dec := json.NewDecoder(bytes.NewReader(source))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		plan.Conflicts = append(plan.Conflicts, "unsupported_configuration")
		return plan, ErrMigrationConflict
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		plan.Conflicts = append(plan.Conflicts, "unsupported_configuration")
		return plan, ErrMigrationConflict
	}
	if len(cfg.Inbounds) != 1 || len(cfg.Outbounds) != 1 || cfg.Outbounds[0].Protocol != "freedom" {
		plan.Conflicts = append(plan.Conflicts, "unsupported_configuration")
		return plan, ErrMigrationConflict
	}
	ib := cfg.Inbounds[0]
	r := ib.Stream.Reality
	if ib.Port < 1 || ib.Port > 65535 || ib.Protocol != "vless" || ib.Settings.Decryption != "none" || ib.Stream.Network != "tcp" || ib.Stream.Security != "reality" || r.Dest == "" || len(r.Names) == 0 || len(r.ShortIDs) == 0 || ib.Settings.Clients == nil || len(ib.Settings.Clients) > 10000 {
		plan.Conflicts = append(plan.Conflicts, "unsupported_configuration")
		return plan, ErrMigrationConflict
	}
	if _, err := DerivePublicKeyFromPrivate(r.Private); err != nil {
		plan.Conflicts = append(plan.Conflicts, "invalid_reality")
		return plan, ErrMigrationConflict
	}
	for _, name := range r.Names {
		if name == "" {
			plan.Conflicts = append(plan.Conflicts, "invalid_reality")
			return plan, ErrMigrationConflict
		}
	}
	for _, id := range r.ShortIDs {
		if !migrationShortID.MatchString(id) {
			plan.Conflicts = append(plan.Conflicts, "invalid_reality")
			return plan, ErrMigrationConflict
		}
	}
	names, ids := map[string]bool{}, map[string]bool{}
	for _, client := range ib.Settings.Clients {
		id := strings.ToLower(client.ID)
		if !migrationUUID.MatchString(id) || ids[id] {
			plan.Conflicts = append(plan.Conflicts, "invalid_or_duplicate_uuid")
			return plan, ErrMigrationConflict
		}
		ids[id] = true
		if client.Name != "" {
			name := strings.ToLower(client.Name)
			if !vlessClientName.MatchString(client.Name) || names[name] {
				plan.Conflicts = append(plan.Conflicts, "invalid_or_duplicate_name")
				return plan, ErrMigrationConflict
			}
			names[name] = true
		}
		if client.Flow != "" && client.Flow != DefaultVlessFlow {
			plan.Conflicts = append(plan.Conflicts, "unsupported_flow")
			return plan, ErrMigrationConflict
		}
	}
	plan.ClientsCount = len(ib.Settings.Clients)
	if len(plan.Conflicts) > 0 {
		return plan, ErrMigrationConflict
	}
	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := exec.CommandContext(checkCtx, binaryPath, "run", "-test", "-config", sourcePath).Run(); err != nil {
		plan.Conflicts = append(plan.Conflicts, "xray_validation_failed")
		return plan, ErrMigrationConflict
	}
	again, err := readMigrationConfig(sourcePath)
	if err != nil || sha256.Sum256(again) != digest {
		plan.Conflicts = append(plan.Conflicts, "configuration_changed")
		return plan, ErrMigrationConflict
	}
	if _, err := os.Lstat(gatePath); err == nil || !os.IsNotExist(err) {
		plan.Conflicts = append(plan.Conflicts, "configuration_changed")
		return plan, ErrMigrationConflict
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, errors.New("cannot create plan identifier")
	}
	plan.PlanID = hex.EncodeToString(nonce[:])
	return plan, nil
}

func acquireMigrationLock(ctx context.Context, sourcePath string) (*os.File, error) {
	lockDir := filepath.Dir(sourcePath)
	dirInfo, err := os.Lstat(lockDir)
	if os.IsNotExist(err) {
		if err := os.Mkdir(lockDir, 0755); err != nil && !os.IsExist(err) {
			return nil, err
		}
		if err := syncDirectory(filepath.Dir(lockDir)); err != nil {
			return nil, err
		}
		dirInfo, err = os.Lstat(lockDir)
	}
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("unsafe legacy VLESS lock directory")
	}
	file, err := os.OpenFile(sourcePath+".writer-lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		_ = file.Close()
		return nil, errors.New("unsafe legacy VLESS writer lock")
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return file, nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EAGAIN {
			_ = file.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			_ = file.Close()
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func releaseMigrationLock(file *os.File) error {
	if file == nil {
		return nil
	}
	return errors.Join(syscall.Flock(int(file.Fd()), syscall.LOCK_UN), file.Close())
}

func (s *AdminService) PrepareVlessMigration(ctx context.Context, source string) (*MigrationPlan, error) {
	if source != migrationSource {
		return nil, ErrMigrationSource
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctrl, ok := s.vlessCtrl.(*SystemVlessController)
	if !ok {
		return nil, errors.New("migration preparation unavailable")
	}
	return prepareLegacyMigration(ctx, legacyVlessPath, ctrl.ConfigPath, ctrl.BinaryPath)
}
