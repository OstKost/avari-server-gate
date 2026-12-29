package awg

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"avari-server-gate/internal/platform/sys"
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
	if raw == "creating" || ((phase == "active" || phase == "revoking" || phase == "revoked") && sys.ValidBase64Key32(key)) {
		return awgState{phase, key}, nil
	}
	return awgState{}, errAWGUnknown
}

func (c *SystemAmneziaWGController) saveProfileState(name, state string) error {
	dir := filepath.Dir(c.ServerConfigPath)
	return sys.WriteFileAtomic(filepath.Join(dir, ".gate-awg-"+name), []byte(state), sys.FileDefaults{Mode: 0600}, nil)
}
