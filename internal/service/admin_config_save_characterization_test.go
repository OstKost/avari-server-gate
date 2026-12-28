package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdminConfigSavePermissionsAndRollback(t *testing.T) {
	ctx := context.Background()
	candidate := map[string]any{
		"portBindings": []any{map[string]any{"port": float64(55555), "protocol": "TCP"}},
		"users":        []any{},
		"loggingLevel": "INFO",
		"mtu":          float64(1400),
	}

	t.Run("successful save writes 0600 json and native pb", func(t *testing.T) {
		svc, _, confPath := setupTestAdmin(t)
		if err := os.Chmod(confPath, 0640); err != nil {
			t.Fatal(err)
		}
		current, err := svc.GetConfig(ctx)
		if err != nil {
			t.Fatalf("GetConfig: %v", err)
		}
		res, err := svc.ApplyConfig(ctx, current.Revision, candidate)
		if err != nil || !res.Success {
			t.Fatalf("ApplyConfig = %+v, %v", res, err)
		}
		jsonInfo, err := os.Lstat(confPath)
		if err != nil || !jsonInfo.Mode().IsRegular() || jsonInfo.Mode().Perm() != 0600 {
			t.Fatalf("saved json info = %v, %v; want regular 0600", jsonInfo, err)
		}
		pbPath := filepath.Join(filepath.Dir(confPath), "server.conf.pb")
		pbInfo, err := os.Lstat(pbPath)
		if err != nil || !pbInfo.Mode().IsRegular() || pbInfo.Mode().Perm() != 0600 {
			t.Fatalf("saved native pb info = %v, %v; want regular 0600", pbInfo, err)
		}
		raw, err := os.ReadFile(confPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "55555") {
			t.Fatalf("saved json does not contain new port: %s", raw)
		}
	})

	t.Run("replace failure restores content and preserves existing mode", func(t *testing.T) {
		svc, mockCtrl, confPath := setupTestAdmin(t)
		if err := os.Chmod(confPath, 0640); err != nil {
			t.Fatal(err)
		}
		original, err := os.ReadFile(confPath)
		if err != nil {
			t.Fatal(err)
		}
		current, err := svc.GetConfig(ctx)
		if err != nil {
			t.Fatalf("GetConfig: %v", err)
		}
		mockCtrl.failReplace = true
		if _, err := svc.ApplyConfig(ctx, current.Revision, candidate); err == nil {
			t.Fatal("ApplyConfig unexpectedly succeeded with failing replace")
		}
		restored, err := os.ReadFile(confPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(restored) != string(original) {
			t.Fatalf("rollback content mismatch:\ngot  %s\nwant %s", restored, original)
		}
		info, err := os.Lstat(confPath)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0640 {
			t.Fatalf("rollback json info = %v, %v; want regular 0640", info, err)
		}
		pbPath := filepath.Join(filepath.Dir(confPath), "server.conf.pb")
		if _, err := os.Lstat(pbPath); !os.IsNotExist(err) {
			t.Fatalf("rollback left unexpected native pb: %v", err)
		}
		after, err := svc.GetConfig(ctx)
		if err != nil {
			t.Fatalf("GetConfig after rollback: %v", err)
		}
		if after.Revision != current.Revision {
			t.Fatalf("rollback changed revision: got %s want %s", after.Revision, current.Revision)
		}
	})
}
