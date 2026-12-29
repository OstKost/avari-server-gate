package gate

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"avari-control-plane/internal/fakegate"
)

func TestBreakerLifecycle(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time { return now }
	b := NewBreaker(3, 2, 30*time.Second, clock)
	for i := 0; i < 3; i++ {
		if !b.Allow() {
			t.Fatalf("closed breaker rejected request %d", i)
		}
		b.Record(false)
	}
	if b.State() != BreakerOpen {
		t.Fatalf("expected open, got %s", b.State())
	}
	if b.Allow() {
		t.Fatal("open breaker allowed request before cooldown")
	}
	now = now.Add(29 * time.Second)
	if b.Allow() {
		t.Fatal("open breaker allowed request at 29s")
	}
	now = now.Add(2 * time.Second) // 31s
	if !b.Allow() {
		t.Fatal("half-open probe was not allowed")
	}
	if b.Allow() {
		t.Fatal("second concurrent half-open probe allowed")
	}
	b.Record(true)
	if b.State() != BreakerHalfOpen {
		t.Fatalf("expected half_open after 1 success, got %s", b.State())
	}
	if !b.Allow() {
		t.Fatal("second probe not allowed")
	}
	b.Record(true)
	if b.State() != BreakerClosed {
		t.Fatalf("expected closed after 2 successes, got %s", b.State())
	}
	// ошибка в half-open снова открывает
	now = now.Add(time.Second)
	for i := 0; i < 3; i++ {
		b.Allow()
		b.Record(false)
	}
	now = now.Add(31 * time.Second)
	if !b.Allow() {
		t.Fatal("expected half-open probe")
	}
	b.Record(false)
	if b.State() != BreakerOpen {
		t.Fatalf("expected open after half-open failure, got %s", b.State())
	}
}

type sleepTransport struct{ d time.Duration }

func (s *sleepTransport) Do(ctx context.Context, node NodeEndpoint, method, path string, body []byte) (*http.Response, []byte, error) {
	select {
	case <-ctx.Done():
		return nil, nil, &TransportError{Class: "timeout", Err: errors.New("timeout")}
	case <-time.After(s.d):
	}
	return &http.Response{StatusCode: 200}, []byte(`{}`), nil
}
func (s *sleepTransport) Close(string) {}

func TestClientTimeoutAndCircuitBreaker(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time { return now }
	c := NewClient(&sleepTransport{d: 200 * time.Millisecond}, Options{
		RequestTimeout: 20 * time.Millisecond, SecretTimeout: 20 * time.Millisecond,
		MaxConcurrency: 2, BreakerFailureThresh: 3, BreakerSuccessThresh: 2, BreakerCooldown: 30 * time.Second,
	}, clock)
	ep := NodeEndpoint{NodeID: "node-1"}
	for i := 0; i < 3; i++ {
		start := time.Now()
		_, err := c.Capabilities(context.Background(), ep)
		if err == nil {
			t.Fatal("expected timeout")
		}
		var te *TransportError
		if !errors.As(err, &te) || te.Class != "timeout" {
			t.Fatalf("expected timeout class, got %v", err)
		}
		if time.Since(start) > 150*time.Millisecond {
			t.Fatal("timeout not enforced")
		}
	}
	_, err := c.Capabilities(context.Background(), ep)
	if !IsCircuitOpen(err) {
		t.Fatalf("expected circuit_open, got %v", err)
	}
	if c.Breaker("node-1").State() != BreakerOpen {
		t.Fatal("breaker should be open")
	}
}

func TestHTTPTransportResponseSizeLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"credential_api":1,"padding":"` + string(make([]byte, 1000)) + `"}`))
	}))
	defer srv.Close()
	tr := &HTTPTransport{MaxBytes: 64}
	_, _, err := tr.Do(context.Background(), NodeEndpoint{GateURL: srv.URL}, "GET", "/v1/capabilities", nil)
	var te *TransportError
	if !errors.As(err, &te) || te.Class != "response_too_large" {
		t.Fatalf("expected response_too_large, got %v", err)
	}
}

func TestHTTPTransportFakeGate(t *testing.T) {
	fg := fakegate.New()
	srv := httptest.NewServer(fg.Handler())
	defer srv.Close()
	c := NewClient(&HTTPTransport{MaxBytes: 1 << 20}, Options{RequestTimeout: 2 * time.Second, SecretTimeout: 2 * time.Second}, nil)
	ep := NodeEndpoint{NodeID: "n1", GateURL: srv.URL, Token: "EXAMPLE_FAKE_TOKEN"}
	caps, err := c.Capabilities(context.Background(), ep)
	if err != nil || caps.CredentialAPI != 1 {
		t.Fatalf("capabilities failed: %v %+v", err, caps)
	}
}

// --- fake SSH server ---

type fakeSSH struct {
	addr     string
	hostKey  ssh.Signer
	hostKeys []ssh.Signer
	listener net.Listener
	target   string
	rewrite  func(string) string
}

func newEd25519Signer(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func newRSASigner(t *testing.T) ssh.Signer {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func newECDSASigner(t *testing.T) ssh.Signer {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func newFakeSSH(t *testing.T, target string) *fakeSSH {
	t.Helper()
	return newFakeSSHWithHostKeys(t, target, newEd25519Signer(t))
}

func newFakeSSHWithHostKeys(t *testing.T, target string, hostKeys ...ssh.Signer) *fakeSSH {
	t.Helper()
	return newFakeSSHWithRewrite(t, target, nil, hostKeys...)
}

func newFakeSSHWithRewrite(t *testing.T, target string, rewrite func(string) string, hostKeys ...ssh.Signer) *fakeSSH {
	t.Helper()
	if len(hostKeys) == 0 {
		hostKeys = []ssh.Signer{newEd25519Signer(t)}
	}
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			return &ssh.Permissions{}, nil
		},
	}
	for _, signer := range hostKeys {
		cfg.AddHostKey(signer)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSSH{addr: ln.Addr().String(), hostKey: hostKeys[0], hostKeys: hostKeys, listener: ln, target: target, rewrite: rewrite}
	go s.serve(cfg)
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *fakeSSH) serve(cfg *ssh.ServerConfig) {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go func(c net.Conn) {
			sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
			if err != nil {
				_ = c.Close()
				return
			}
			defer sc.Close()
			go ssh.DiscardRequests(reqs)
			for newCh := range chans {
				if newCh.ChannelType() != "direct-tcpip" {
					_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
					continue
				}
				var target struct {
					Host       string
					Port       uint32
					OriginHost string
					OriginPort uint32
				}
				if err := ssh.Unmarshal(newCh.ExtraData(), &target); err != nil {
					_ = newCh.Reject(ssh.ConnectionFailed, "bad payload")
					continue
				}
				dest := net.JoinHostPort(target.Host, itoa(int(target.Port)))
				if target.Host == "127.0.0.1" && target.Port == 9081 {
					dest = s.target
				}
				if s.rewrite != nil {
					dest = s.rewrite(dest)
				}
				up, err := net.Dial("tcp", dest)
				if err != nil {
					_ = newCh.Reject(ssh.ConnectionFailed, "dial failed")
					continue
				}
				ch, chReqs, err := newCh.Accept()
				if err != nil {
					up.Close()
					continue
				}
				go ssh.DiscardRequests(chReqs)
				go func() {
					_, _ = io.Copy(ch, up)
					_ = ch.CloseWrite()
					_ = up.Close()
				}()
				go func() {
					_, _ = io.Copy(up, ch)
					_ = up.Close()
					_ = ch.Close()
				}()
			}
		}(conn)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func writeClientKey(t *testing.T) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "node.key")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSSHTransportHostKeyPinAndDirectTCPIP(t *testing.T) {
	fg := fakegate.New()
	gateSrv := httptest.NewServer(fg.Handler())
	defer gateSrv.Close()
	gateAddr := gateSrv.Listener.Addr().String()
	sshSrv := newFakeSSH(t, gateAddr)
	host, portStr, _ := net.SplitHostPort(sshSrv.addr)
	var port uint16
	for _, ch := range portStr {
		port = port*10 + uint16(ch-'0')
	}
	pin := string(ssh.MarshalAuthorizedKey(sshSrv.hostKey.PublicKey()))
	keyPath := writeClientKey(t)
	tr := NewSSHTransport(gateAddr, 2*time.Second, 1<<20)
	ep := NodeEndpoint{NodeID: "node-1", SSHHost: host, SSHPort: int(port), SSHUser: "avari-cp", SSHKeyRef: keyPath, HostKeyPin: pin, Token: "EXAMPLE_FAKE_TOKEN"}
	c := NewClient(tr, Options{RequestTimeout: 2 * time.Second, SecretTimeout: 2 * time.Second}, nil)
	caps, err := c.Capabilities(context.Background(), ep)
	if err != nil {
		t.Fatalf("SSH capabilities failed: %v", err)
	}
	if caps.CredentialAPI != 1 {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
	// Смена/несовпадение host key: pin от другого ключа
	otherSrv := newFakeSSH(t, gateAddr)
	otherPin := string(ssh.MarshalAuthorizedKey(otherSrv.hostKey.PublicKey()))
	epBad := ep
	epBad.NodeID = "node-2"
	epBad.HostKeyPin = otherPin
	c2 := NewClient(NewSSHTransport(gateAddr, 2*time.Second, 1<<20), Options{RequestTimeout: 2 * time.Second, SecretTimeout: 2 * time.Second}, nil)
	_, err = c2.Capabilities(context.Background(), epBad)
	if !IsHostKeyMismatch(err) {
		t.Fatalf("expected host key mismatch, got %v", err)
	}
	// auto-accept запрещён: пустой pin
	epEmpty := ep
	epEmpty.NodeID = "node-3"
	epEmpty.HostKeyPin = ""
	c3 := NewClient(NewSSHTransport(gateAddr, 2*time.Second, 1<<20), Options{RequestTimeout: 2 * time.Second, SecretTimeout: 2 * time.Second}, nil)
	_, err = c3.Capabilities(context.Background(), epEmpty)
	if !IsHostKeyMismatch(err) {
		t.Fatalf("expected mismatch for empty pin, got %v", err)
	}
	// смена ключа на сервере (фактически другой ключ) с прежним pin
	epChanged := ep
	epChanged.NodeID = "node-4"
	epChanged.SSHPort = int(portFromAddr(t, otherSrv.addr))
	c4 := NewClient(NewSSHTransport(gateAddr, 2*time.Second, 1<<20), Options{RequestTimeout: 2 * time.Second, SecretTimeout: 2 * time.Second}, nil)
	_, err = c4.Capabilities(context.Background(), epChanged)
	if !IsHostKeyMismatch(err) {
		t.Fatalf("expected host key mismatch on changed server key, got %v", err)
	}
}

func TestHostKeyPinAlgorithmsByType(t *testing.T) {
	cases := []struct {
		name  string
		key   ssh.Signer
		algos []string
	}{
		{"ed25519", newEd25519Signer(t), []string{ssh.KeyAlgoED25519}},
		{"rsa", newRSASigner(t), []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}},
		{"ecdsa", newECDSASigner(t), []string{ssh.KeyAlgoECDSA256}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pin := string(ssh.MarshalAuthorizedKey(tc.key.PublicKey()))
			cb, algos, err := hostKeyCallback(pin)
			if err != nil || cb == nil {
				t.Fatalf("hostKeyCallback: cb=%v err=%v", cb, err)
			}
			if !reflect.DeepEqual(algos, tc.algos) {
				t.Fatalf("algorithms = %v, want %v", algos, tc.algos)
			}
		})
	}
}

func TestSSHTransportMultipleHostKeysPinEd25519AndRSA(t *testing.T) {
	fg := fakegate.New()
	gateSrv := httptest.NewServer(fg.Handler())
	defer gateSrv.Close()
	gateAddr := gateSrv.Listener.Addr().String()

	// Сервер предлагает несколько host key; первым добавлен RSA — без ограничения
	// алгоритмов клиент мог согласовать его вместо запиненного ed25519.
	edSigner := newEd25519Signer(t)
	rsaSigner := newRSASigner(t)
	sshSrv := newFakeSSHWithHostKeys(t, gateAddr, rsaSigner, edSigner)
	host, _, _ := net.SplitHostPort(sshSrv.addr)
	port := portFromAddr(t, sshSrv.addr)
	keyPath := writeClientKey(t)
	newEp := func(id, pin string, p int) NodeEndpoint {
		return NodeEndpoint{
			NodeID: id, SSHHost: host, SSHPort: p, SSHUser: "avari-cp",
			SSHKeyRef: keyPath, HostKeyPin: pin, Token: "EXAMPLE_FAKE_TOKEN",
		}
	}
	newGateClient := func() *Client {
		return NewClient(NewSSHTransport(gateAddr, 3*time.Second, 1<<20), Options{RequestTimeout: 3 * time.Second, SecretTimeout: 3 * time.Second}, nil)
	}

	// pin только ed25519, на сервере также есть RSA → должен подключиться по ed25519
	pinEd := string(ssh.MarshalAuthorizedKey(edSigner.PublicKey()))
	caps, err := newGateClient().Capabilities(context.Background(), newEp("multi-ed", pinEd, port))
	if err != nil {
		t.Fatalf("ed25519 pin against multi-key server failed: %v", err)
	}
	if caps.CredentialAPI != 1 {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}

	// RSA-пин поддерживает rsa-sha2-512/rsa-sha2-256/ssh-rsa и подключается к RSA host key
	pinRSA := string(ssh.MarshalAuthorizedKey(rsaSigner.PublicKey()))
	caps, err = newGateClient().Capabilities(context.Background(), newEp("multi-rsa", pinRSA, port))
	if err != nil {
		t.Fatalf("rsa pin against multi-key server failed: %v", err)
	}
	if caps.CredentialAPI != 1 {
		t.Fatalf("unexpected capabilities (rsa): %+v", caps)
	}

	// подмена pin на другой ed25519 → host_key_mismatch
	wrongEd := newEd25519Signer(t)
	pinWrongEd := string(ssh.MarshalAuthorizedKey(wrongEd.PublicKey()))
	_, err = newGateClient().Capabilities(context.Background(), newEp("multi-wrong-ed", pinWrongEd, port))
	if !IsHostKeyMismatch(err) {
		t.Fatalf("expected host_key_mismatch for wrong ed25519 pin, got %v", err)
	}

	// несовпадение типа: на сервере только ed25519, pin — RSA → host_key_mismatch
	edOnlySrv := newFakeSSH(t, gateAddr)
	edOnlyPort := portFromAddr(t, edOnlySrv.addr)
	_, err = newGateClient().Capabilities(context.Background(), newEp("ed-only-rsa-pin", pinRSA, edOnlyPort))
	if !IsHostKeyMismatch(err) {
		t.Fatalf("expected host_key_mismatch for pin type mismatch, got %v", err)
	}
}

func portFromAddr(t *testing.T, addr string) int {
	t.Helper()
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ch := range p {
		n = n*10 + int(ch-'0')
	}
	return n
}
