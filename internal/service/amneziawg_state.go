package service

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Standalone v1 has only a name, no operation ID or generation. Reserve
// it before invoking the manager and never reuse it after revocation.
// Keep public keys only, in the trusted server configuration directory.
type awgState struct {
	phase, key string
}

var errAWGUnknown = errors.New("AmneziaWG profile state requires reconciliation")

func (c *SystemAmneziaWGController) profileState(name string) (awgState, error) {
	raw, err := readAWGProfileFile(filepath.Dir(c.ServerConfigPath), ".gate-awg-"+name)
	if errors.Is(err, os.ErrNotExist) {
		return awgState{}, nil
	}
	if err != nil {
		return awgState{}, err
	}
	phase, key, _ := strings.Cut(raw, " ")
	if raw == "creating" || ((phase == "active" || phase == "revoking" || phase == "revoked") && validAWGKey(key)) {
		return awgState{phase, key}, nil
	}
	return awgState{}, errAWGUnknown
}

func (c *SystemAmneziaWGController) saveProfileState(name, state string) error {
	dir := filepath.Dir(c.ServerConfigPath)
	f, err := os.CreateTemp(dir, ".gate-tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(state); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(dir, ".gate-awg-"+name)); err != nil {
		return err
	}
	return syncDirectory(dir)
}
