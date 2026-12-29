package service

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type signalingAWGRunner struct {
	mu       sync.Mutex
	applied  chan struct{}
	once     sync.Once
	live     map[string]bool
	commands []string
}

func newSignalingAWGRunner() *signalingAWGRunner {
	return &signalingAWGRunner{applied: make(chan struct{}), live: map[string]bool{}}
}

func (r *signalingAWGRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cmd := name + " " + strings.Join(args, " ")
	r.commands = append(r.commands, cmd)
	if name == "awg" && len(args) >= 4 && args[0] == "set" && args[2] == "peer" {
		pub := args[3]
		removed := false
		for _, a := range args[4:] {
			if a == "remove" {
				removed = true
			}
		}
		if removed {
			delete(r.live, pub)
		} else {
			r.live[pub] = true
			if r.applied != nil {
				r.once.Do(func() { close(r.applied) })
			}
		}
	}
	return "", nil
}

func TestConcurrentLegacyAWGAndCredentialMutationPreservesBoth(t *testing.T) {
	ctrl, write, _, bob := awgClientFixture(t)
	if err := os.Rename(filepath.Join(ctrl.AwgDir, "bob.conf"), filepath.Join(ctrl.AwgDir, "prepared")); err != nil {
		t.Fatal(err)
	}
	serverPriv := base64.StdEncoding.EncodeToString(bytesRepeat(7, 32))
	initial := "[Interface]\nPrivateKey = " + serverPriv + "\nAddress = 10.66.66.1/24\nListenPort = 51820\nJc = 4\n\n"
	write("server.conf", initial)
	write("live", "")
	write("created-peer", "\n[Peer]\n#_Name = bob\nPublicKey = "+bob+"\n")
	write("manage", `#!/bin/bash
set -eu
cd "$AWG_TEST_DIR"
cp prepared bob.conf
cp server.conf before
touch started
while [ ! -f release ]; do sleep 0.01; done
cp before server.conf
cat created-peer >> server.conf
printf '%s\n' "`+bob+`" >> live
`)

	legacyDone := make(chan error, 1)
	go func() {
		_, err := ctrl.AddClient("bob")
		legacyDone <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(ctrl.AwgDir, "started")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("legacy AWG mutation did not reach manager script")
		}
		time.Sleep(5 * time.Millisecond)
	}

	runner := newSignalingAWGRunner()
	cfg := DefaultCredentialNodeConfig()
	cfg.Domain = "node.example.test"
	cfg.AWGConfigPath = ctrl.ServerConfigPath
	adapter, ok := NewSystemCredentialAdapters(cfg, runner).Lookup(CredentialProtocolAWG, CredentialRouteDirect)
	if !ok {
		t.Fatal("AWG direct adapter missing")
	}
	secret, err := generateCredentialSecret(CredentialProtocolAWG, "10.66.66.32")
	if err != nil {
		t.Fatal(err)
	}
	rec := credentialRecord{Credential: Credential{
		CredentialID:  testCredUUID(902),
		Protocol:      CredentialProtocolAWG,
		Route:         CredentialRouteDirect,
		Kind:          CredentialKindManaged,
		State:         CredentialStateActive,
		Revision:      1,
		SecretVersion: 1,
		Spec:          CredentialSpec{Username: "cred-awg", ClientIP: "10.66.66.32"},
	}, Secret: secret}
	attempted := make(chan struct{})
	credDone := make(chan error, 1)
	go func() {
		close(attempted)
		credDone <- adapter.Apply(context.Background(), rec, nil)
	}()
	<-attempted
	credentialProgressedBeforeRelease := false
	select {
	case <-runner.applied:
		credentialProgressedBeforeRelease = true
	case <-time.After(2 * time.Second):
	}
	write("release", "")
	if err := <-legacyDone; err != nil {
		t.Fatalf("legacy AddClient: %v", err)
	}
	if err := <-credDone; err != nil {
		t.Fatalf("credential Apply: %v", err)
	}
	if credentialProgressedBeforeRelease {
		t.Fatal("credential AWG mutation was not blocked while legacy mutation held the config lock")
	}
	raw, err := os.ReadFile(ctrl.ServerConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "#_Name = bob") || !strings.Contains(text, "#_Name = cred-awg") {
		t.Fatalf("concurrent AWG writers lost an update:\n%s", text)
	}
}
