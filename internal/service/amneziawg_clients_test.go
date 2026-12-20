package service

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestAWGClientLifecycleUsesLivePeers(t *testing.T) {
	ctrl, write, alice, bob := awgClientFixture(t)

	clients, err := ctrl.ListClients()
	if err != nil || !reflect.DeepEqual(clients, []string{"alice"}) {
		t.Fatalf("list = %v, %v", clients, err)
	}
	write("live", alice+"\n"+bob+"\n")
	if _, err := ctrl.AddClient("alice"); err != nil {
		t.Fatalf("repeat create for active profile: %v", err)
	}
	if _, err := ctrl.AddClient("charlie"); err == nil {
		t.Fatal("failed manager command was treated as successful")
	}

	write("manager-fail", "")
	if err := ctrl.DeleteClient("alice"); err == nil {
		t.Fatal("removal was confirmed after persistence failed")
	}
	if _, err := ctrl.GetClient("alice"); err == nil {
		t.Fatal("pending revoke allowed export")
	}
	if err := os.Remove(filepath.Join(ctrl.AwgDir, "manager-fail")); err != nil {
		t.Fatal(err)
	}

	// Simulate a Gate restart before retrying the persistent operation.
	ctrl = &SystemAmneziaWGController{
		AwgDir: ctrl.AwgDir, ServerConfigPath: ctrl.ServerConfigPath, ManageScriptPath: ctrl.ManageScriptPath,
	}
	if err := ctrl.DeleteClient("alice"); err != nil {
		t.Fatalf("retry revoke: %v", err)
	}
	clients, err = ctrl.ListClients()
	if err != nil || !reflect.DeepEqual(clients, []string{"bob"}) {
		t.Fatalf("peers after removal = %v, %v", clients, err)
	}
	if _, err := ctrl.GetClient("alice"); !errors.Is(err, ErrAWGClientNotFound) {
		t.Fatalf("an unassigned file remained exportable: %v", err)
	}
	if err := ctrl.DeleteClient("alice"); err != nil {
		t.Fatalf("repeat removal of absent profile: %v", err)
	}
}

func TestAWGAddConfirmsCreatedPeer(t *testing.T) {
	ctrl, write, alice, bob := awgClientFixture(t)
	write("server.conf", "[Interface]\nListenPort = 51820\n\n[Peer]\n#_Name = alice\nPublicKey = "+alice+"\n")
	if err := os.Rename(filepath.Join(ctrl.AwgDir, "bob.conf"), filepath.Join(ctrl.AwgDir, "prepared")); err != nil {
		t.Fatal(err)
	}
	write("created-peer", "\n[Peer]\n#_Name = bob\nPublicKey = "+bob+"\n")
	write("created-key", bob+"\n")
	write("manage", `#!/bin/bash
set -eu
cd "$AWG_TEST_DIR"
test "$*" = 'add bob'
test ! -f invoked
touch invoked
mv prepared bob.conf
cat created-peer >> server.conf
cat created-key >> live
`)
	first, err := ctrl.AddClient("bob")
	if err != nil {
		t.Fatalf("add client: %v", err)
	}
	ctrl = restartAWG(ctrl)
	second, err := ctrl.AddClient("bob")
	if err != nil || *first != *second {
		t.Fatalf("retry did not return the same profile: %v", err)
	}
}

func TestAWGClientRejectsUnverifiedState(t *testing.T) {
	ctrl, write, _, _ := awgClientFixture(t)
	for _, name := range []string{"../alice", "--yes", " alice", "awg0", "server", "a/b"} {
		if _, err := ctrl.AddClient(name); !errors.Is(err, ErrInvalidAWGClient) {
			t.Errorf("add accepted %q: %v", name, err)
		}
		if _, err := ctrl.GetClient(name); !errors.Is(err, ErrInvalidAWGClient) {
			t.Errorf("get accepted %q: %v", name, err)
		}
		if err := ctrl.DeleteClient(name); !errors.Is(err, ErrInvalidAWGClient) {
			t.Errorf("delete accepted %q: %v", name, err)
		}
	}

	write("set-noop", "")
	if err := ctrl.DeleteClient("alice"); err == nil {
		t.Fatal("removal was confirmed while the peer remained live")
	}

	write("show-fail", "")
	if _, err := ctrl.ListClients(); err == nil {
		t.Fatal("observation failure was treated as an empty peer list")
	}
	status, err := ctrl.GetStatus()
	if err != nil || !status.Installed || status.PeersObserved {
		t.Fatalf("unexpected status on observation failure: %+v, %v", status, err)
	}
	if err := ctrl.DeleteClient("alice"); err == nil {
		t.Fatal("removal was confirmed without observing runtime")
	}

	ctrl, write, _, _ = awgClientFixture(t)
	conf := filepath.Join(ctrl.AwgDir, "alice.conf")
	if err := os.Remove(conf); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(ctrl.AwgDir, "bob.conf"), conf); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.GetClient("alice"); err == nil {
		t.Fatal("export followed a symbolic link")
	}
	if err := os.Remove(conf); err != nil {
		t.Fatal(err)
	}
	otherProfile, err := os.ReadFile(filepath.Join(ctrl.AwgDir, "bob.conf"))
	if err != nil {
		t.Fatal(err)
	}
	write("alice.conf", string(otherProfile))
	if _, err := ctrl.GetClient("alice"); err == nil {
		t.Fatal("export accepted another client's key")
	}
}

func awgClientFixture(t *testing.T) (*SystemAmneziaWGController, func(string, string), string, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AWG_TEST_DIR", dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}

	key := func(seed byte, name string) string {
		t.Helper()
		private, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{seed}, 32))
		if err != nil {
			t.Fatal(err)
		}
		write(name+".conf", "[Interface]\nPrivateKey = "+base64.StdEncoding.EncodeToString(private.Bytes())+"\n[Peer]\nPublicKey = "+base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{33}, 32))+"\n")
		return base64.StdEncoding.EncodeToString(private.PublicKey().Bytes())
	}
	alice, bob := key(11, "alice"), key(22, "bob")
	header := "[Interface]\nListenPort = 51820\n"
	bobPeer := "\n[Peer]\n#_Name = bob\nPublicKey = " + bob + "\n"
	write("server.conf", header+bobPeer+"\n[Peer]\n#_Name = alice\nPublicKey = "+alice+"\n")
	write("after-revoke", header+bobPeer)
	write("live", alice+"\n")
	write("awg", `#!/bin/sh
set -eu
cd "$AWG_TEST_DIR"
case "$*" in
  'show awg0 peers')
    test ! -f show-fail
    cat live
    ;;
  'set awg0 peer '*" remove")
    if test ! -f set-noop; then
      awk -v peer="$4" '$0 != peer' live > updated
      mv updated live
    fi
    ;;
  *) exit 20 ;;
esac
`)
	write("systemctl", "#!/bin/sh\nexit 1\n")
	write("manage", `#!/bin/bash
set -eu
cd "$AWG_TEST_DIR"
test "$*" = '--yes remove alice'
test "$AWG_SKIP_APPLY" = '1'
test ! -f manager-fail
cp after-revoke server.conf
`)
	return &SystemAmneziaWGController{
		AwgDir: dir, ServerConfigPath: filepath.Join(dir, "server.conf"), ManageScriptPath: filepath.Join(dir, "manage"),
	}, write, alice, bob
}

func restartAWG(c *SystemAmneziaWGController) *SystemAmneziaWGController {
	return &SystemAmneziaWGController{AwgDir: c.AwgDir, ServerConfigPath: c.ServerConfigPath, ManageScriptPath: c.ManageScriptPath}
}

func TestAWGRevokeAfterLostManagerResult(t *testing.T) {
	c, write, a, b := awgClientFixture(t)
	write("live", a+"\n"+b+"\n")
	write("manage", `cd "$AWG_TEST_DIR"
cp after-revoke server.conf
exit 1`)
	if err := c.DeleteClient("alice"); err == nil {
		t.Fatal("manager failure acknowledged")
	}
	c = restartAWG(c)
	write("live", a+"\n"+b+"\n")
	if err := c.DeleteClient("alice"); err != nil {
		t.Fatal(err)
	}
	c = restartAWG(c)
	if err := c.DeleteClient("alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddClient("alice"); err == nil {
		t.Fatal("retired name reissued")
	}
	if _, err := c.GetClient("bob"); err != nil {
		t.Fatal(err)
	}
	write("live", a+"\n"+b+"\n")
	if err := c.DeleteClient("alice"); err == nil {
		t.Fatal("stale receipt accepted")
	}
	write("live", b+"\n")
	write("server.conf", "")
	if err := c.DeleteClient("alice"); err == nil {
		t.Fatal("empty config accepted")
	}
}

func TestAWGCreateUnknownOutcome(t *testing.T) {
	c, write, a, b := awgClientFixture(t)
	write("server.conf", "[Interface]\n[Peer]\n#_Name = alice\nPublicKey = "+a+"\n")
	if err := os.Rename(filepath.Join(c.AwgDir, "bob.conf"), filepath.Join(c.AwgDir, "prepared")); err != nil {
		t.Fatal(err)
	}
	write("manage", `cd "$AWG_TEST_DIR"
echo attempt >> calls
exit 1`)
	for i := 0; i < 2; i++ {
		if _, err := c.AddClient("bob"); err == nil {
			t.Fatal("unknown create confirmed")
		}
		c = restartAWG(c)
	}
	calls, err := os.ReadFile(filepath.Join(c.AwgDir, "calls"))
	if err != nil || string(calls) != "attempt\n" {
		t.Fatal("manager invocation count")
	}
	if err := os.Rename(filepath.Join(c.AwgDir, "prepared"), filepath.Join(c.AwgDir, "bob.conf")); err != nil {
		t.Fatal(err)
	}
	write("server.conf", "[Interface]\n[Peer]\n#_Name = bob\nPublicKey = "+b+"\n")
	if _, err := c.AddClient("bob"); err == nil {
		t.Fatal("offline peer exported")
	}
	write("live", b+"\n")
	write("bob.vpnuri", "vpn://unverified")
	client, err := restartAWG(c).AddClient("bob")
	if err != nil || client.VpnURI != "" {
		t.Fatal("reconciliation or URI validation failed")
	}
}

func TestAWGRejectSwappedPeer(t *testing.T) {
	c, write, a, b := awgClientFixture(t)
	write("live", a+"\n"+b+"\n")
	write("server.conf", "[Interface]\n[Peer]\n#_Name = alice\nPublicKey = "+b+"\n")
	if _, err := c.GetClient("alice"); err == nil {
		t.Fatal("wrong key exported")
	}
	if err := c.DeleteClient("alice"); err == nil {
		t.Fatal("wrong key revoked")
	}
	live, err := os.ReadFile(filepath.Join(c.AwgDir, "live"))
	if err != nil || string(live) != a+"\n"+b+"\n" {
		t.Fatal("runtime changed")
	}
}

func TestAWGDirectCompatibilityFixtures(t *testing.T) {
	serverPath := filepath.Join("testdata", "awg-direct-v1", "server.conf")
	ctrl := &SystemAmneziaWGController{ServerConfigPath: serverPath}
	peers, err := ctrl.configuredPeers()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(peers.names, map[string]string{
		"alice": "c7LYt2qptTZgAyvI9di+46OuTjs6f9Sa3oH3NHo0qmg=",
		"bob":   "f0QvtOzJ3WzeRjWIH74rtDO2ewBJNcQzDSHjb2gaDhI=",
	}) || len(peers.keys) != 2 {
		t.Fatalf("named fixtures = %+v", peers)
	}

	ctrl.ServerConfigPath = filepath.Join("testdata", "awg-direct-v1", "legacy-server.conf")
	legacy, err := ctrl.configuredPeers()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(legacy.names, map[string]string{
		"bob": "f0QvtOzJ3WzeRjWIH74rtDO2ewBJNcQzDSHjb2gaDhI=",
	}) || len(legacy.keys) != 2 {
		t.Fatalf("legacy fixture = %+v", legacy)
	}
	legacyKey := "fTSkgV+muYJTXmCvO9m0lVaBYIDxZB/4HSt8iugmikQ="
	if !legacy.keys[legacyKey] {
		t.Fatal("unlabeled legacy peer key was lost")
	}

	for _, name := range []string{"server.conf", "legacy-server.conf"} {
		raw, err := os.ReadFile(filepath.Join("testdata", "awg-direct-v1", name))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte("PrivateKey")) {
			t.Fatalf("%s contains private key material", name)
		}
	}
}
