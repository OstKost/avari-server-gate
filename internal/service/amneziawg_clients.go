package service

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	filelock "avari-server-gate/internal/platform/lock"
)

const awgConfigLockTimeout = 30 * time.Second

var (
	ErrInvalidAWGClient  = errors.New("invalid AmneziaWG client name")
	ErrAWGClientNotFound = errors.New("AmneziaWG client not found")
	awgClientName        = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,62}$`)
)

func validAWGClientName(name string) bool {
	return awgClientName.MatchString(name) && name != "awg0" && name != "server"
}

func validAWGKey(key string) bool {
	raw, err := base64.StdEncoding.Strict().DecodeString(key)
	return err == nil && len(raw) == 32 && base64.StdEncoding.EncodeToString(raw) == key
}

type awgPeerConfig struct {
	names map[string]string
	keys  map[string]bool
}

// configuredPeers reads the manager's #_Name metadata. A name and public key
// must identify one peer before Gate can export or remove it.
func (c *SystemAmneziaWGController) configuredPeers() (*awgPeerConfig, error) {
	data, err := readAWGProfileFile(filepath.Dir(c.ServerConfigPath), filepath.Base(c.ServerConfigPath))
	if err != nil {
		return nil, fmt.Errorf("read AmneziaWG server configuration: %w", err)
	}

	peers := &awgPeerConfig{names: make(map[string]string), keys: make(map[string]bool)}
	sections := awgConfigSections(data)
	if len(sections) < 2 || sections[1].header != "[Interface]" {
		return nil, errAWGUnknown
	}
	for _, section := range sections[2:] {
		if section.header != "[Peer]" {
			return nil, errAWGUnknown
		}
		key, keyCount := awgConfigValue(section.lines, "PublicKey")
		if keyCount != 1 || !validAWGKey(key) || peers.keys[key] {
			return nil, errors.New("invalid or duplicate public key in AmneziaWG server configuration")
		}
		peers.keys[key] = true
		name, nameCount := awgConfigValue(section.lines, "#_Name")
		if nameCount == 0 {
			continue
		}
		if _, exists := peers.names[name]; nameCount != 1 || name == "" || exists {
			return nil, errors.New("ambiguous AmneziaWG peer name in server configuration")
		}
		peers.names[name] = key
	}
	return peers, nil
}

type awgConfigSection struct {
	header string
	lines  []string
}

func awgConfigSections(content string) []awgConfigSection {
	sections := []awgConfigSection{{}}
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			sections = append(sections, awgConfigSection{header: strings.TrimSpace(strings.SplitN(line, "#", 2)[0])})
			continue
		}
		last := &sections[len(sections)-1]
		last.lines = append(last.lines, line)
	}
	return sections
}

func awgConfigValue(lines []string, name string) (string, int) {
	var value string
	count := 0
	for _, line := range lines {
		left, right, ok := strings.Cut(line, "=")
		if ok && strings.EqualFold(strings.TrimSpace(left), name) {
			value = strings.TrimSpace(strings.SplitN(right, "#", 2)[0])
			count++
		}
	}
	return value, count
}

func (c *SystemAmneziaWGController) livePeers(ctx context.Context) (map[string]bool, error) {
	out, err := c.runCmd(ctx, "awg", "show", "awg0", "peers")
	if err != nil {
		return nil, errors.New("could not observe AmneziaWG peers on awg0")
	}
	peers := make(map[string]bool)
	for _, key := range strings.Fields(out) {
		if !validAWGKey(key) || peers[key] {
			return nil, errors.New("invalid AmneziaWG peer listing")
		}
		peers[key] = true
	}
	return peers, nil
}

func (c *SystemAmneziaWGController) ListClients() ([]string, error) {
	c.clientsMu.Lock()
	defer c.clientsMu.Unlock()

	clients := []string{}
	if !c.IsInstalled() {
		return nil, errAWGUnknown
	}
	configured, err := c.configuredPeers()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	live, err := c.livePeers(ctx)
	if err != nil {
		return nil, err
	}
	for name, key := range configured.names {
		if validAWGClientName(name) && live[key] {
			clients = append(clients, name)
		}
	}
	slices.Sort(clients)
	return clients, nil
}

func (c *SystemAmneziaWGController) AddClient(name string) (*AmneziaWGClient, error) {
	if !validAWGClientName(name) {
		return nil, ErrInvalidAWGClient
	}
	lockCtx, cancel := context.WithTimeout(context.Background(), awgConfigLockTimeout)
	defer cancel()
	held, err := filelock.Acquire(lockCtx, c.ServerConfigPath)
	if err != nil {
		return nil, fmt.Errorf("acquire AmneziaWG config lock: %w", err)
	}
	defer held.Release()
	c.clientsMu.Lock()
	defer c.clientsMu.Unlock()

	return c.resolveClient(name, true)
}

func (c *SystemAmneziaWGController) GetClient(name string) (*AmneziaWGClient, error) {
	if !validAWGClientName(name) {
		return nil, ErrInvalidAWGClient
	}
	c.clientsMu.Lock()
	defer c.clientsMu.Unlock()
	return c.resolveClient(name, false)
}

func (c *SystemAmneziaWGController) resolveClient(name string, create bool) (*AmneziaWGClient, error) {
	state, err := c.profileState(name)
	if err != nil {
		return nil, err
	}
	if state.phase == "revoked" {
		return nil, ErrAWGClientNotFound
	}
	if state.phase == "revoking" {
		return nil, errAWGUnknown
	}
	configured, err := c.configuredPeers()
	if err != nil {
		return nil, err
	}
	key := configured.names[name]
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if key == "" {
		if state.phase != "" {
			return nil, errAWGUnknown
		}
		if !create {
			return nil, ErrAWGClientNotFound
		}
		if _, err = c.livePeers(ctx); err != nil {
			return nil, err
		}
		for _, loc := range c.profileLocations(name) {
			if _, err := readAWGProfileFile(loc.root, loc.relative+".conf"); !errors.Is(err, os.ErrNotExist) {
				return nil, errAWGUnknown
			}
		}
		if err = c.saveProfileState(name, "creating"); err != nil {
			return nil, err
		}
		if _, err = c.runCmd(ctx, "bash", c.ManageScriptPath, "add", name); err != nil {
			return nil, errAWGUnknown
		}
		configured, err = c.configuredPeers()
		if err != nil {
			return nil, err
		}
		key = configured.names[name]
	}
	if key == "" || (state.key != "" && state.key != key) {
		return nil, errAWGUnknown
	}
	live, err := c.livePeers(ctx)
	if err != nil || !live[key] {
		return nil, errAWGUnknown
	}
	client, err := c.exportClient(name, key)
	if err != nil {
		return nil, errAWGUnknown
	}
	if state.phase != "active" && (create || state.phase == "creating") {
		if err = c.saveProfileState(name, "active "+key); err != nil {
			return nil, err
		}
	}
	return client, nil
}

type awgLocation struct{ root, relative string }

func (c *SystemAmneziaWGController) profileLocations(name string) []awgLocation {
	return []awgLocation{
		{c.AwgDir, name},
		{c.AwgDir, filepath.Join("clients", name)},
		{filepath.Dir(c.ServerConfigPath), filepath.Join("clients", name)},
	}
}

func (c *SystemAmneziaWGController) exportClient(name, key string) (*AmneziaWGClient, error) {
	for _, location := range c.profileLocations(name) {
		content, err := readAWGProfileFile(location.root, location.relative+".conf")
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, errors.New("could not safely read AmneziaWG client configuration")
		}
		if !awgClientMatchesKey(content, key) {
			return nil, errors.New("AmneziaWG client configuration does not match the configured peer")
		}
		client := &AmneziaWGClient{
			Name:          name,
			ConfigPath:    filepath.Join(location.root, location.relative+".conf"),
			ConfigContent: content,
		}
		return client, nil
	}
	return nil, ErrAWGClientNotFound
}

func awgClientMatchesKey(content, key string) bool {
	sections := awgConfigSections(content)
	if len(sections) != 3 || sections[1].header != "[Interface]" {
		return false
	}
	remote, n := awgConfigValue(sections[2].lines, "PublicKey")
	if sections[2].header != "[Peer]" || n != 1 || !validAWGKey(remote) {
		return false
	}
	for _, part := range []awgConfigSection{sections[0], sections[2]} {
		if _, count := awgConfigValue(part.lines, "PrivateKey"); count != 0 {
			return false
		}
	}
	section := sections[1]
	private, count := awgConfigValue(section.lines, "PrivateKey")
	if count != 1 || !validAWGKey(private) {
		return false
	}
	raw, _ := base64.StdEncoding.DecodeString(private)
	parsed, err := ecdh.X25519().NewPrivateKey(raw)
	return err == nil && base64.StdEncoding.EncodeToString(parsed.PublicKey().Bytes()) == key
}

func readAWGProfileFile(directory, name string) (string, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", err
	}
	defer root.Close()

	if parent := filepath.Dir(name); parent != "." {
		info, err := root.Lstat(parent)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", errAWGUnknown
		}
	}
	info, err := root.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("AmneziaWG profile is not a regular file")
	}
	file, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return "", errors.New("AmneziaWG profile changed during open")
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if len(data) > limit {
		return "", errors.New("AmneziaWG profile exceeds the size limit")
	}
	return string(data), err
}

func (c *SystemAmneziaWGController) DeleteClient(name string) error {
	if !validAWGClientName(name) {
		return ErrInvalidAWGClient
	}
	lockCtx, cancel := context.WithTimeout(context.Background(), awgConfigLockTimeout)
	defer cancel()
	held, err := filelock.Acquire(lockCtx, c.ServerConfigPath)
	if err != nil {
		return fmt.Errorf("acquire AmneziaWG config lock: %w", err)
	}
	defer held.Release()
	c.clientsMu.Lock()
	defer c.clientsMu.Unlock()

	configured, err := c.configuredPeers()
	if err != nil {
		return err
	}
	state, err := c.profileState(name)
	if err != nil {
		return err
	}
	key := configured.names[name]
	persistent := key != ""
	if persistent {
		if state.phase == "revoked" || (state.key != "" && state.key != key) {
			return errAWGUnknown
		}
		if state.phase != "revoking" {
			if state.key == "" {
				if _, err = c.exportClient(name, key); err != nil {
					return errAWGUnknown
				}
			}
			if err = c.saveProfileState(name, "revoking "+key); err != nil {
				return err
			}
		}
	} else {
		if state.phase == "" {
			return ErrAWGClientNotFound
		}
		if state.phase != "revoking" && state.phase != "revoked" || configured.keys[state.key] {
			return errAWGUnknown
		}
		key = state.key
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	live, err := c.livePeers(ctx)
	if err != nil {
		return err
	}
	// Remove and verify the live peer before the manager erases the persistent
	// name-to-key mapping. A retry can still identify it if this step fails.
	if live[key] {
		if state.phase == "revoked" {
			return errAWGUnknown
		}
		if _, err := c.runCmd(ctx, "awg", "set", "awg0", "peer", key, "remove"); err != nil {
			return errors.New("could not remove AmneziaWG peer from awg0")
		}
		live, err = c.livePeers(ctx)
		if err != nil {
			return err
		}
		if live[key] {
			return errors.New("AmneziaWG peer is still present on awg0")
		}
	}

	// Persistence is handled by the same manager that created the profile.
	// Skip its interface-wide apply so unrelated peers keep their sessions.
	if persistent {
		if _, err := c.runCmd(ctx, "env", "AWG_SKIP_APPLY=1", "bash", c.ManageScriptPath, "--yes", "remove", name); err != nil {
			return errors.New("AmneziaWG manager failed to persist client removal")
		}
	}
	configured, err = c.configuredPeers()
	if err != nil {
		return err
	}
	live, err = c.livePeers(ctx)
	if err != nil {
		return err
	}
	if configured.names[name] != "" || configured.keys[key] || live[key] {
		return errors.New("AmneziaWG client removal could not be verified")
	}
	if state.phase == "revoked" {
		return nil
	}
	return c.saveProfileState(name, "revoked "+key)
}
