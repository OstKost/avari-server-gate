package service

import (
	"context"
	"errors"

	"avari-server-gate/internal/protocol/vless"
)

type vlessClientController interface {
	ListVlessClients() ([]string, error)
	GetVlessClient(string) (*VlessClient, error)
	AddVlessClient(string) (*VlessClient, error)
	DeleteVlessClient(string) error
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

func (s *AdminService) PrepareVlessMigration(ctx context.Context, source string) (*MigrationPlan, error) {
	if source != vless.MigrationSource {
		return nil, ErrMigrationSource
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctrl, ok := s.vlessCtrl.(*SystemVlessController)
	if !ok {
		return nil, errors.New("migration preparation unavailable")
	}
	return vless.PrepareLegacyMigration(ctx, source, ctrl.ConfigPath, ctrl.BinaryPath)
}
