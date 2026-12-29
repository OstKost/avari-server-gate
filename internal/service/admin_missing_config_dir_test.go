package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"avari-server-gate/internal/domain"
)

func newAdminWithMissingConfigDir(t *testing.T) (*AdminService, string) {
	t.Helper()
	confPath := filepath.Join(t.TempDir(), "missing", "nested", "server_config.json")
	if _, err := os.Stat(filepath.Dir(confPath)); !os.IsNotExist(err) {
		t.Fatalf("test setup expected missing config directory, got %v", err)
	}
	cfgMgr := domain.NewConfigManager(confPath)
	mita := &MockMitaController{}
	logsSvc := &LogsService{}
	admin := NewAdminService(cfgMgr, mita, NewInstallerService(mita), logsSvc, "test", "test")
	return admin, confPath
}

func TestAdminMutationsCreateMissingConfigDirectory(t *testing.T) {
	ctx := context.Background()

	t.Run("AddUser", func(t *testing.T) {
		admin, confPath := newAdminWithMissingConfigDir(t)
		rev, err := admin.AddUser(ctx, "fresh@example.test", "StrongPass123!", nil, nil)
		if err != nil || rev == "" {
			t.Fatalf("AddUser missing dir = rev %q err %v", rev, err)
		}
		if _, err := os.Stat(confPath); err != nil {
			t.Fatalf("config file was not created: %v", err)
		}
		users, err := admin.ListUsers(ctx)
		if err != nil || len(users) != 1 || users[0].Name != "fresh@example.test" {
			t.Fatalf("users after AddUser = %+v, %v", users, err)
		}
	})

	t.Run("ApplyConfig", func(t *testing.T) {
		admin, confPath := newAdminWithMissingConfigDir(t)
		res, err := admin.ApplyConfig(ctx, "", map[string]any{
			"portBindings": []any{map[string]any{"port": float64(55555), "protocol": "TCP"}},
			"users":        []any{},
			"loggingLevel": "INFO",
			"mtu":          float64(1400),
		})
		if err != nil || res == nil || !res.Success {
			t.Fatalf("ApplyConfig missing dir = %+v, %v", res, err)
		}
		if _, err := os.Stat(confPath); err != nil {
			t.Fatalf("config file was not created: %v", err)
		}
		cfg, err := admin.GetConfig(ctx)
		if err != nil || cfg == nil || cfg.Revision == "" {
			t.Fatalf("GetConfig after ApplyConfig = %+v, %v", cfg, err)
		}
	})

	t.Run("ResetUserPassword returns user-not-found", func(t *testing.T) {
		admin, _ := newAdminWithMissingConfigDir(t)
		if _, err := admin.ResetUserPassword(ctx, "absent@example.test", "NewPass123!"); !errors.Is(err, domain.ErrUserNotFound) {
			t.Fatalf("ResetUserPassword missing dir error = %v, want ErrUserNotFound", err)
		}
	})

	t.Run("DeleteUser returns user-not-found", func(t *testing.T) {
		admin, _ := newAdminWithMissingConfigDir(t)
		if _, err := admin.DeleteUser(ctx, "absent@example.test"); !errors.Is(err, domain.ErrUserNotFound) {
			t.Fatalf("DeleteUser missing dir error = %v, want ErrUserNotFound", err)
		}
	})
}
