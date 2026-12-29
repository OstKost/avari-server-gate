package credential

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"

	filelock "avari-server-gate/internal/platform/lock"
	"avari-server-gate/internal/platform/sys"
)

// CredentialStore persists Gate-local credential metadata, generated secrets
// and the idempotent operation journal in one checksummed 0600 file. It mirrors
// the existing cascade state store: strict path/permission validation, flock,
// atomic temp+fsync+rename persistence and optimistic generation concurrency.
type CredentialStore struct {
	path  string
	mu    sync.Mutex
	fault func(stage string) error
}

func NewCredentialStore(path string) *CredentialStore {
	return &CredentialStore{path: path}
}

func (s *CredentialStore) Path() string {
	return s.path
}

func validateCredentialStatePath(path string) error {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ErrCredentialStateUnsafe
	}
	return nil
}

func ensureCredentialStateDir(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("prepare credential state directory: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return ErrCredentialStateUnsafe
	}
	return nil
}

func (s *CredentialStore) Load() (*credentialState, error) {
	if err := validateCredentialStatePath(s.path); err != nil {
		return nil, err
	}
	state, err := readCredentialState(s.path)
	if err != nil {
		return nil, err
	}
	return &state, nil
}

func readCredentialState(path string) (credentialState, error) {
	dirInfo, err := os.Lstat(filepath.Dir(path))
	if err == nil {
		if !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
			return credentialState{}, ErrCredentialStateUnsafe
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return credentialState{}, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return credentialState{Credentials: []credentialRecord{}, Operations: []credentialOperationRecord{}}, nil
	}
	if err != nil {
		return credentialState{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return credentialState{}, ErrCredentialStateUnsafe
	}
	if os.Geteuid() == 0 {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Uid != 0 {
			return credentialState{}, ErrCredentialStateUnsafe
		}
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return credentialState{}, ErrCredentialStateUnsafe
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return credentialState{}, ErrCredentialStateUnsafe
	}
	data, err := io.ReadAll(io.LimitReader(file, maxCredentialFileSize+1))
	if err != nil || len(data) > maxCredentialFileSize {
		return credentialState{}, fmt.Errorf("%w: state size is out of bounds", ErrCredentialStateCorrupt)
	}
	var envelope credentialStateEnvelope
	if err := decodeStrictCascadeJSON(data, &envelope); err != nil {
		return credentialState{}, fmt.Errorf("%w: %v", ErrCredentialStateCorrupt, err)
	}
	if envelope.Version != credentialStateVersion {
		return credentialState{}, fmt.Errorf("%w: unsupported version", ErrCredentialStateCorrupt)
	}
	if err := validateAndNormalizeCredentialState(&envelope.State); err != nil {
		return credentialState{}, err
	}
	checksum, err := credentialChecksum(envelope.State)
	if err != nil || len(envelope.Checksum) != sha256.Size*2 ||
		subtle.ConstantTimeCompare([]byte(checksum), []byte(envelope.Checksum)) != 1 {
		return credentialState{}, fmt.Errorf("%w: integrity check failed", ErrCredentialStateCorrupt)
	}
	return envelope.State, nil
}

func writeCredentialState(path string, state credentialState) error {
	if err := validateAndNormalizeCredentialState(&state); err != nil {
		return err
	}
	checksum, err := credentialChecksum(state)
	if err != nil {
		return err
	}
	data, err := json.Marshal(credentialStateEnvelope{Version: credentialStateVersion, Checksum: checksum, State: state})
	if err != nil {
		return err
	}
	if len(data) > maxCredentialFileSize {
		return fmt.Errorf("%w: state size is out of bounds", ErrCredentialStateCorrupt)
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return ErrCredentialStateUnsafe
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := ensureCredentialStateDir(path); err != nil {
		return err
	}
	if err := sys.WriteFileAtomicWithMeta(path, data, sys.FileDefaults{Mode: 0600}, &sys.FileMetadata{Mode: 0600}, nil); err != nil {
		if errors.Is(err, sys.ErrUnsafeFile) {
			return ErrCredentialStateUnsafe
		}
		return err
	}
	return nil
}

func acquireCredentialStateLock(path string) (*filelock.Lock, error) {
	if err := ensureCredentialStateDir(path); err != nil {
		return nil, err
	}
	held, err := filelock.TryAcquire(path)
	if err != nil {
		if errors.Is(err, filelock.ErrBusy) {
			return nil, ErrCredentialStateBusy
		}
		if errors.Is(err, filelock.ErrUnsafe) {
			return nil, ErrCredentialStateUnsafe
		}
		return nil, err
	}
	return held, nil
}

// Update runs one optimistic-concurrency mutation under the exclusive state
// lock. When the mutation fails nothing is written. A fault configured at
// after_write simulates a persisted mutation with a lost reply.
func (s *CredentialStore) Update(expectedGeneration uint64, mutate func(*credentialState) error) (*credentialState, error) {
	if mutate == nil {
		return nil, fmt.Errorf("%w: missing mutation", ErrCredentialInvalid)
	}
	if err := validateCredentialStatePath(s.path); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	held, err := acquireCredentialStateLock(s.path)
	if err != nil {
		return nil, err
	}
	defer held.Release()

	current, err := readCredentialState(s.path)
	if err != nil {
		return nil, err
	}
	if current.Generation != expectedGeneration {
		return nil, ErrCredentialStateConflict
	}
	next := cloneCredentialState(current)
	if err := mutate(&next); err != nil {
		return nil, err
	}
	if err := validateAndNormalizeCredentialState(&next); err != nil {
		return nil, err
	}
	if equalCredentialState(next, current) {
		cp := cloneCredentialState(current)
		return &cp, nil
	}
	next.Generation = current.Generation + 1
	if err := s.write(next); err != nil {
		if errors.Is(err, ErrCredentialStateAfterCommit) {
			cp := cloneCredentialState(next)
			return &cp, err
		}
		return nil, err
	}
	cp := cloneCredentialState(next)
	return &cp, nil
}

func (s *CredentialStore) write(state credentialState) error {
	if s.fault != nil {
		if err := s.fault("before_write"); err != nil {
			return err
		}
	}
	if err := writeCredentialState(s.path, state); err != nil {
		return err
	}
	if s.fault != nil {
		if err := s.fault("after_write"); err != nil {
			return fmt.Errorf("%w: %v", ErrCredentialStateAfterCommit, err)
		}
	}
	return nil
}

func equalCredentialState(a, b credentialState) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && slices.Equal(ja, jb)
}

func findCredential(state *credentialState, id string) (*credentialRecord, bool) {
	for i := range state.Credentials {
		if state.Credentials[i].CredentialID == id {
			return &state.Credentials[i], true
		}
	}
	return nil, false
}

func findCredentialOperation(state *credentialState, operationID string) (*credentialOperationRecord, bool) {
	for i := range state.Operations {
		if state.Operations[i].OperationID == operationID {
			return &state.Operations[i], true
		}
	}
	return nil, false
}

func appendCredentialOperation(state *credentialState, op credentialOperationRecord) {
	state.Operations = append(state.Operations, op)
	if len(state.Operations) > maxCredentialOps {
		state.Operations = slices.Clone(state.Operations[len(state.Operations)-maxCredentialOps:])
	}
}

func decodeStrictCascadeJSON(data []byte, out any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("unexpected trailing JSON")
		}
		return err
	}
	return nil
}
