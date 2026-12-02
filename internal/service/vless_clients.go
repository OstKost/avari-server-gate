package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"
)

var ErrVlessClientNotFound = errors.New("VLESS client not found")
var vlessClientName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

type VlessClient struct {
	Name        string `json:"name"`
	UUID        string `json:"uuid"`
	Port        int    `json:"port"`
	PublicKey   string `json:"public_key"`
	ShortID     string `json:"short_id"`
	SNI         string `json:"sni"`
	Flow        string `json:"flow"`
	Fingerprint string `json:"fingerprint"`
}

type vlessClientController interface {
	ListVlessClients() ([]string, error)
	GetVlessClient(string) (*VlessClient, error)
	AddVlessClient(string) (*VlessClient, error)
	DeleteVlessClient(string) error
}

func (c *SystemVlessController) clientConfig() (map[string]any, map[string]any, []any, VlessClient, error) {
	data, err := os.ReadFile(c.ConfigPath)
	if err != nil {
		return nil, nil, nil, VlessClient{}, err
	}
	var root map[string]any
	if json.Unmarshal(data, &root) != nil {
		return nil, nil, nil, VlessClient{}, errors.New("invalid Xray config")
	}
	inbounds, ok := root["inbounds"].([]any)
	if !ok {
		return nil, nil, nil, VlessClient{}, errors.New("missing inbounds")
	}
	var target map[string]any
	for _, v := range inbounds {
		m, ok := v.(map[string]any)
		if !ok || m["protocol"] != "vless" {
			continue
		}
		stream, _ := m["streamSettings"].(map[string]any)
		if stream["security"] != "reality" {
			continue
		}
		if target != nil {
			return nil, nil, nil, VlessClient{}, errors.New("ambiguous VLESS inbound")
		}
		target = m
	}
	if target == nil {
		return nil, nil, nil, VlessClient{}, errors.New("VLESS Reality inbound missing")
	}
	settings, ok := target["settings"].(map[string]any)
	if !ok {
		return nil, nil, nil, VlessClient{}, errors.New("VLESS settings missing")
	}
	clients, ok := settings["clients"].([]any)
	if !ok {
		return nil, nil, nil, VlessClient{}, errors.New("VLESS clients missing")
	}
	seenNames := map[string]bool{}
	for _, raw := range clients {
		client, ok := raw.(map[string]any)
		if !ok {
			return nil, nil, nil, VlessClient{}, errors.New("invalid client")
		}
		name, _ := client["email"].(string)
		if name != "" {
			if seenNames[name] {
				return nil, nil, nil, VlessClient{}, errors.New("ambiguous VLESS client name")
			}
			seenNames[name] = true
		}
	}
	stream, _ := target["streamSettings"].(map[string]any)
	reality, _ := stream["realitySettings"].(map[string]any)
	private, _ := reality["privateKey"].(string)
	pub, err := DerivePublicKeyFromPrivate(private)
	if err != nil {
		return nil, nil, nil, VlessClient{}, errors.New("invalid Reality private key")
	}
	names, _ := reality["serverNames"].([]any)
	shorts, _ := reality["shortIds"].([]any)
	port, _ := target["port"].(float64)
	if len(names) == 0 || len(shorts) == 0 || port <= 0 || port > 65535 {
		return nil, nil, nil, VlessClient{}, errors.New("invalid Reality settings")
	}
	sni, _ := names[0].(string)
	short, _ := shorts[0].(string)
	if sni == "" {
		return nil, nil, nil, VlessClient{}, errors.New("invalid Reality server name")
	}
	return root, settings, clients, VlessClient{Port: int(port), PublicKey: pub, ShortID: short, SNI: sni, Flow: DefaultVlessFlow, Fingerprint: DefaultVlessFingerprint}, nil
}
func (c *SystemVlessController) ListVlessClients() ([]string, error) {
	_, _, clients, _, err := c.clientConfig()
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, v := range clients {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, errors.New("invalid client")
		}
		if name, ok := m["email"].(string); ok && name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}
func (c *SystemVlessController) GetVlessClient(name string) (*VlessClient, error) {
	if !vlessClientName.MatchString(name) {
		return nil, errors.New("invalid name")
	}
	_, _, clients, profile, err := c.clientConfig()
	if err != nil {
		return nil, err
	}
	for _, v := range clients {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, errors.New("invalid client")
		}
		if m["email"] == name {
			id, _ := m["id"].(string)
			if id == "" {
				return nil, errors.New("invalid client ID")
			}
			profile.Name = name
			profile.UUID = id
			if flow, ok := m["flow"].(string); ok {
				profile.Flow = flow
			}
			return &profile, nil
		}
	}
	return nil, ErrVlessClientNotFound
}
func (c *SystemVlessController) AddVlessClient(name string) (*VlessClient, error) {
	var result *VlessClient
	err := c.withVlessMutationLock(func() error {
		var err error
		result, err = c.addVlessClientLocked(name)
		return err
	})
	return result, err
}

func (c *SystemVlessController) addVlessClientLocked(name string) (*VlessClient, error) {
	if !vlessClientName.MatchString(name) {
		return nil, errors.New("invalid name")
	}
	existing, err := c.GetVlessClient(name)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, ErrVlessClientNotFound) {
		return nil, err
	}
	root, settings, clients, _, err := c.clientConfig()
	if err != nil {
		return nil, err
	}
	id, err := GenerateUUID()
	if err != nil {
		return nil, err
	}
	settings["clients"] = append(clients, map[string]any{"id": id, "email": name, "flow": DefaultVlessFlow})
	if err = c.applyClients(root); err != nil {
		return nil, err
	}
	return c.GetVlessClient(name)
}
func (c *SystemVlessController) DeleteVlessClient(name string) error {
	return c.withVlessMutationLock(func() error { return c.deleteVlessClientLocked(name) })
}

func (c *SystemVlessController) deleteVlessClientLocked(name string) error {
	if !vlessClientName.MatchString(name) {
		return errors.New("invalid name")
	}
	root, settings, clients, _, err := c.clientConfig()
	if err != nil {
		return err
	}
	kept := make([]any, 0, len(clients))
	found := false
	for _, v := range clients {
		m, ok := v.(map[string]any)
		if !ok {
			return errors.New("invalid client")
		}
		if m["email"] == name {
			found = true
			continue
		}
		kept = append(kept, v)
	}
	if !found {
		return ErrVlessClientNotFound
	}
	settings["clients"] = kept
	return c.applyClients(root)
}
func (c *SystemVlessController) applyClients(root map[string]any) error {
	old, err := os.ReadFile(c.ConfigPath)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(c.ConfigPath), ".vless-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err = exec.CommandContext(ctx, c.BinaryPath, "run", "-test", "-config", f.Name()).Run(); err != nil {
		return errors.New("Xray configuration validation failed")
	}
	if err = os.Rename(f.Name(), c.ConfigPath); err != nil {
		return err
	}
	if err = c.restartService(); err != nil {
		if rollbackErr := atomicRestore(c.ConfigPath, old); rollbackErr != nil {
			return fmt.Errorf("restart failed and rollback failed")
		}
		_ = c.restartService()
		return errors.New("Xray restart failed; configuration restored")
	}
	return nil
}

func (s *AdminService) ListVlessClients(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.vlessCtrl.(vlessClientController)
	if !ok {
		return nil, errors.New("VLESS client management unavailable")
	}
	return c.ListVlessClients()
}
func (s *AdminService) GetVlessClient(ctx context.Context, name string) (*VlessClient, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.vlessCtrl.(vlessClientController)
	if !ok {
		return nil, errors.New("VLESS client management unavailable")
	}
	return c.GetVlessClient(name)
}
func (s *AdminService) AddVlessClient(ctx context.Context, name string) (*VlessClient, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.vlessCtrl.(vlessClientController)
	if !ok {
		return nil, errors.New("VLESS client management unavailable")
	}
	return c.AddVlessClient(name)
}
func (s *AdminService) DeleteVlessClient(ctx context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.vlessCtrl.(vlessClientController)
	if !ok {
		return errors.New("VLESS client management unavailable")
	}
	return c.DeleteVlessClient(name)
}

func atomicRestore(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".vless-rollback-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
