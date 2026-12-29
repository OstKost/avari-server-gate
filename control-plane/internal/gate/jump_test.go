package gate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"avari-control-plane/internal/fakegate"
)

func TestJumpDialerDialPinAndKeyPermissions(t *testing.T) {
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	jumpSrv := newFakeSSH(t, "unused")
	jumpHost, jumpPortText, _ := net.SplitHostPort(jumpSrv.addr)
	jumpPort := 0
	for _, ch := range jumpPortText {
		jumpPort = jumpPort*10 + int(ch-'0')
	}
	pin := string(ssh.MarshalAuthorizedKey(jumpSrv.hostKey.PublicKey()))
	keyPath := writeClientKey(t)
	jd := NewJumpDialer(JumpConfig{
		Host: jumpHost, Port: jumpPort, User: "avari-cp", KeyFile: keyPath,
		HostKeyPin: pin, ConnectTimeout: 2 * time.Second,
	})
	defer jd.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := jd.DialContext(ctx, "tcp", echoLn.Addr().String())
	if err != nil {
		t.Fatalf("jump dial failed: %v", err)
	}
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("echo via jump = %q err=%v", buf, err)
	}
	_ = conn.Close()

	// Неверный host key pin → JumpError host_key_mismatch.
	wrongPin := string(ssh.MarshalAuthorizedKey(newEd25519Signer(t).PublicKey()))
	badPin := NewJumpDialer(JumpConfig{Host: jumpHost, Port: jumpPort, User: "avari-cp", KeyFile: keyPath, HostKeyPin: wrongPin, ConnectTimeout: time.Second})
	_, err = badPin.DialContext(context.Background(), "tcp", echoLn.Addr().String())
	var je *JumpError
	if !errors.As(err, &je) || je.Class != "host_key_mismatch" {
		t.Fatalf("wrong pin error = %v, want JumpError host_key_mismatch", err)
	}

	// Ключ с правами не 0600 отклоняется.
	if err := os.Chmod(keyPath, 0o644); err != nil {
		t.Fatal(err)
	}
	badPerm := NewJumpDialer(JumpConfig{Host: jumpHost, Port: jumpPort, User: "avari-cp", KeyFile: keyPath, HostKeyPin: pin, ConnectTimeout: time.Second})
	_, err = badPerm.DialContext(context.Background(), "tcp", echoLn.Addr().String())
	if !errors.As(err, &je) || je.Class != "key_unavailable" {
		t.Fatalf("bad key perms error = %v, want JumpError key_unavailable", err)
	}
	if err := os.Chmod(keyPath, 0o600); err != nil {
		t.Fatal(err)
	}

	// Закрытый целевой порт — ошибка цели, а не JumpError.
	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := closedLn.Addr().String()
	_ = closedLn.Close()
	_, err = jd.DialContext(context.Background(), "tcp", closedAddr)
	if err == nil {
		t.Fatal("expected target dial error")
	}
	if errors.As(err, &je) {
		t.Fatalf("target failure must not be JumpError: %+v", je)
	}
}

func TestSSHTransportFallbackViaJumpAndHostKeyPin(t *testing.T) {
	fg := fakegate.New()
	gateSrv := httptest.NewServer(fg.Handler())
	defer gateSrv.Close()
	gateAddr := gateSrv.Listener.Addr().String()
	nodeSSH := newFakeSSH(t, gateAddr)
	nodePort := portFromAddr(t, nodeSSH.addr)

	// Прямой адрес с Moria недоступен (закрытый localhost-порт); jump-хост
	// перенаправляет этот адрес на реальный SSH узла (эмуляция M1nas).
	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := 0
	_, cpText, _ := net.SplitHostPort(closedLn.Addr().String())
	for _, ch := range cpText {
		closedPort = closedPort*10 + int(ch-'0')
	}
	_ = closedLn.Close()
	closedTarget := fmt.Sprintf("127.0.0.1:%d", closedPort)
	jumpSSH := newFakeSSHWithRewrite(t, "unused", func(dest string) string {
		if dest == closedTarget {
			return nodeSSH.addr
		}
		return dest
	}, newEd25519Signer(t))
	jumpPort := portFromAddr(t, jumpSSH.addr)
	jumpPin := string(ssh.MarshalAuthorizedKey(jumpSSH.hostKey.PublicKey()))
	nodePin := string(ssh.MarshalAuthorizedKey(nodeSSH.hostKey.PublicKey()))
	keyPath := writeClientKey(t)

	jd := NewJumpDialer(JumpConfig{Host: "127.0.0.1", Port: jumpPort, User: "avari-cp", KeyFile: keyPath, HostKeyPin: jumpPin, ConnectTimeout: 2 * time.Second})
	defer jd.Close()
	tr := NewSSHTransportWithFallback(gateAddr, 2*time.Second, 1<<20, jd)
	c := NewClient(tr, Options{RequestTimeout: 2 * time.Second, SecretTimeout: 2 * time.Second}, nil)
	ep := NodeEndpoint{
		NodeID: "node-direct-down", SSHHost: "127.0.0.1", SSHPort: closedPort, SSHUser: "avari-cp",
		SSHKeyRef: keyPath, HostKeyPin: nodePin, Token: "EXAMPLE_FAKE_TOKEN",
	}
	caps, err := c.Capabilities(context.Background(), ep)
	if err != nil || caps.CredentialAPI != 1 {
		t.Fatalf("capabilities via jump fallback failed: %v %+v", err, caps)
	}
	_ = nodePort

	// Host key pin узла проверяется даже через jump.
	wrongNodePin := string(ssh.MarshalAuthorizedKey(newEd25519Signer(t).PublicKey()))
	epBadNode := ep
	epBadNode.NodeID = "node-bad-pin"
	epBadNode.HostKeyPin = wrongNodePin
	_, err = c.Capabilities(context.Background(), epBadNode)
	if !IsHostKeyMismatch(err) {
		t.Fatalf("expected node host key mismatch via jump, got %v", err)
	}

	// Host key pin самого jump-хоста также обязателен.
	jdBad := NewJumpDialer(JumpConfig{Host: "127.0.0.1", Port: jumpPort, User: "avari-cp", KeyFile: keyPath, HostKeyPin: wrongNodePin, ConnectTimeout: time.Second})
	defer jdBad.Close()
	trBad := NewSSHTransportWithFallback(gateAddr, time.Second, 1<<20, jdBad)
	cBad := NewClient(trBad, Options{RequestTimeout: time.Second, SecretTimeout: time.Second}, nil)
	epBadJump := ep
	epBadJump.NodeID = "node-bad-jump-pin"
	_, err = cBad.Capabilities(context.Background(), epBadJump)
	if !IsHostKeyMismatch(err) {
		t.Fatalf("expected jump host key mismatch, got %v", err)
	}
}

func TestSSHTransportDoesNotRetryOrFallbackAfterRequestSent(t *testing.T) {
	var requests atomic.Int32
	gateSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		select {
		case <-time.After(300 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"credential":{},"operation":{}}`))
	}))
	defer gateSrv.Close()
	gateAddr := gateSrv.Listener.Addr().String()
	nodeSSH := newFakeSSH(t, gateAddr)
	nodeHost, nodePortText, _ := net.SplitHostPort(nodeSSH.addr)
	nodePort := 0
	for _, ch := range nodePortText {
		nodePort = nodePort*10 + int(ch-'0')
	}
	jumpSSH := newFakeSSH(t, gateAddr)
	jumpPort := portFromAddr(t, jumpSSH.addr)
	jumpPin := string(ssh.MarshalAuthorizedKey(jumpSSH.hostKey.PublicKey()))
	nodePin := string(ssh.MarshalAuthorizedKey(nodeSSH.hostKey.PublicKey()))
	keyPath := writeClientKey(t)
	jd := NewJumpDialer(JumpConfig{Host: "127.0.0.1", Port: jumpPort, User: "avari-cp", KeyFile: keyPath, HostKeyPin: jumpPin, ConnectTimeout: time.Second})
	defer jd.Close()
	tr := NewSSHTransportWithFallback(gateAddr, time.Second, 1<<20, jd)
	c := NewClient(tr, Options{RequestTimeout: 50 * time.Millisecond, SecretTimeout: 50 * time.Millisecond}, nil)
	ep := NodeEndpoint{
		NodeID: "node-mutation", SSHHost: nodeHost, SSHPort: nodePort, SSHUser: "avari-cp",
		SSHKeyRef: keyPath, HostKeyPin: nodePin, Token: "EXAMPLE_FAKE_TOKEN",
	}
	_, err := c.CreateCredential(context.Background(), ep, CreateCredentialRequest{
		CredentialID: "cred-1", OperationID: "op-1", Protocol: "awg", Route: "direct",
	})
	if err == nil {
		t.Fatal("expected timeout")
	}
	var te *TransportError
	if !errors.As(err, &te) || !strings.Contains(te.Class, "timeout") {
		t.Fatalf("expected timeout TransportError, got %v", err)
	}
	// Небольшая пауза, чтобы возможный ошибочный retry успел дойти до сервера.
	time.Sleep(80 * time.Millisecond)
	if got := requests.Load(); got != 1 {
		t.Fatalf("mutation requests = %d, want exactly 1 (no retry/fallback after send)", got)
	}
}
