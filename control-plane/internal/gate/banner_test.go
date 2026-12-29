package gate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"avari-control-plane/internal/fakegate"
)

type fakeBannerConn struct {
	mu       sync.Mutex
	chunks   [][]byte
	readErr  error
	written  bytes.Buffer
	closed   bool
	deadline []time.Time
	blockCh  chan struct{}
}

func (c *fakeBannerConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	if len(p) == 0 {
		c.mu.Unlock()
		return 0, nil
	}
	if len(c.chunks) > 0 {
		chunk := c.chunks[0]
		n := copy(p, chunk)
		if n < len(chunk) {
			c.chunks[0] = chunk[n:]
		} else {
			c.chunks = c.chunks[1:]
		}
		c.mu.Unlock()
		return n, nil
	}
	blockCh := c.blockCh
	readErr := c.readErr
	c.mu.Unlock()
	if blockCh != nil {
		select {
		case <-blockCh:
			return 0, net.ErrClosed
		case <-time.After(2 * time.Second):
			return 0, errors.New("fake read timeout")
		}
	}
	if readErr != nil {
		return 0, readErr
	}
	return 0, io.EOF
}

func (c *fakeBannerConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.written.Write(p)
}

func (c *fakeBannerConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		if c.blockCh != nil {
			close(c.blockCh)
		}
	}
	return nil
}

func (c *fakeBannerConn) LocalAddr() net.Addr  { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }
func (c *fakeBannerConn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }
func (c *fakeBannerConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadline = append(c.deadline, t)
	c.mu.Unlock()
	return nil
}
func (c *fakeBannerConn) SetReadDeadline(t time.Time) error  { return c.SetDeadline(t) }
func (c *fakeBannerConn) SetWriteDeadline(t time.Time) error { return c.SetDeadline(t) }

func TestPrefixedConnReturnsPrefixThenUnderlying(t *testing.T) {
	under := &fakeBannerConn{chunks: [][]byte{[]byte("TAIL")}}
	prefix := []byte("SSH-2.0-OpenSSH_9.6\r\n")
	conn := &prefixedConn{Conn: under, prefix: append([]byte(nil), prefix...)}

	got, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(prefix)+"TAIL" {
		t.Fatalf("read = %q, want prefix+TAIL", got)
	}
	if len(under.deadline) != 0 {
		t.Fatalf("unexpected deadline calls: %v", under.deadline)
	}
	if _, err := conn.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if under.written.String() != "hello" {
		t.Fatalf("write = %q", under.written.String())
	}
	if err := conn.SetDeadline(time.Unix(123, 0)); err != nil {
		t.Fatal(err)
	}
	if len(under.deadline) != 1 {
		t.Fatalf("deadline not delegated: %v", under.deadline)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if !under.closed {
		t.Fatal("close not delegated")
	}
}

func TestPrefixedConnSmallBufferAndEmptyPrefix(t *testing.T) {
	under := &fakeBannerConn{chunks: [][]byte{[]byte("world")}}
	conn := &prefixedConn{Conn: under, prefix: []byte("hello")}

	buf := make([]byte, 2)
	if n, err := conn.Read(buf); err != nil || n != 2 || string(buf) != "he" {
		t.Fatalf("first read = %d %q %v", n, buf, err)
	}
	if n, err := conn.Read(buf); err != nil || n != 2 || string(buf) != "ll" {
		t.Fatalf("second read = %d %q %v", n, buf, err)
	}
	if n, err := conn.Read(buf); err != nil || n != 1 || string(buf[:n]) != "o" {
		t.Fatalf("third read = %d %q %v", n, buf[:n], err)
	}
	if n, err := conn.Read(buf); err != nil || n != 2 || string(buf[:n]) != "wo" {
		t.Fatalf("underlying read = %d %q %v", n, buf[:n], err)
	}

	empty := &prefixedConn{Conn: &fakeBannerConn{chunks: [][]byte{[]byte("abc")}}}
	got, err := io.ReadAll(empty)
	if err != nil || string(got) != "abc" {
		t.Fatalf("empty prefix read = %q %v", got, err)
	}
}

func TestReadSSHBannerPartialAndLargerBanner(t *testing.T) {
	banner := "SSH-2.0-" + strings.Repeat("X", 300) + " test\r\n"
	chunks := [][]byte{}
	for i := 0; i < len(banner); {
		step := 1 + i%7
		if i+step > len(banner) {
			step = len(banner) - i
		}
		chunks = append(chunks, []byte(banner[i:i+step]))
		i += step
	}
	chunks = append(chunks, []byte("KEX-AFTER-BANNER"))
	conn := &fakeBannerConn{chunks: chunks}
	got, err := readSSHBanner(context.Background(), conn, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != banner {
		t.Fatalf("banner = %q, want %q", got, banner)
	}
	if len(conn.deadline) < 2 || !conn.deadline[len(conn.deadline)-1].IsZero() {
		t.Fatalf("deadline not set and cleared: %v", conn.deadline)
	}
	rest := make([]byte, len("KEX-AFTER-BANNER"))
	if n, err := io.ReadFull(conn, rest); err != nil || n != len(rest) || string(rest) != "KEX-AFTER-BANNER" {
		t.Fatalf("banner pre-read consumed extra bytes: %q %v", rest, err)
	}
}

func TestReadSSHBannerErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("timeout", func(t *testing.T) {
		conn := &fakeBannerConn{blockCh: make(chan struct{})}
		start := time.Now()
		_, err := readSSHBanner(ctx, conn, 30*time.Millisecond)
		defer conn.Close()
		var te *TransportError
		if !errors.As(err, &te) || te.Class != "timeout" {
			t.Fatalf("error = %v, want timeout TransportError", err)
		}
		if time.Since(start) > time.Second {
			t.Fatalf("timeout not enforced: %v", time.Since(start))
		}
	})

	t.Run("eof", func(t *testing.T) {
		conn := &fakeBannerConn{readErr: io.EOF}
		_, err := readSSHBanner(ctx, conn, time.Second)
		var te *TransportError
		if !errors.As(err, &te) || te.Class != "connect_failed" {
			t.Fatalf("error = %v, want connect_failed TransportError", err)
		}
	})

	t.Run("invalid", func(t *testing.T) {
		conn := &fakeBannerConn{chunks: [][]byte{[]byte("SSH-\r\n")}}
		_, err := readSSHBanner(ctx, conn, time.Second)
		var te *TransportError
		if !errors.As(err, &te) || te.Class != "connect_failed" {
			t.Fatalf("error = %v, want connect_failed TransportError", err)
		}
	})

	t.Run("too long", func(t *testing.T) {
		conn := &fakeBannerConn{chunks: [][]byte{bytes.Repeat([]byte("A"), maxSSHBannerBytes+1)}}
		_, err := readSSHBanner(ctx, conn, time.Second)
		var te *TransportError
		if !errors.As(err, &te) || te.Class != "connect_failed" {
			t.Fatalf("error = %v, want connect_failed TransportError", err)
		}
	})
}

func closedPortAddr(t *testing.T) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	port := portFromAddr(t, addr)
	_ = ln.Close()
	return addr, port
}

func TestJumpHandshakeReadsServerBannerBeforeClientVersion(t *testing.T) {
	fg := fakegate.New()
	gateSrv := httptest.NewServer(fg.Handler())
	defer gateSrv.Close()
	gateAddr := gateSrv.Listener.Addr().String()
	nodeSSH := newFakeSSH(t, gateAddr)

	// Прокси-цель для jump: первые 60 мс не отдаёт server banner и следит,
	// чтобы клиент не отправил свой version string раньше banner.
	strictLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer strictLn.Close()
	earlyClientData := make(chan string, 1)
	go func() {
		for {
			clientConn, err := strictLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				_ = c.SetReadDeadline(time.Now().Add(60 * time.Millisecond))
				var probe [1]byte
				n, rerr := c.Read(probe[:])
				if n > 0 {
					select {
					case earlyClientData <- fmt.Sprintf("client sent %q before server banner", probe[0]):
					default:
					}
					_ = c.Close()
					return
				}
				if rerr != nil && !isTimeout(rerr) {
					_ = c.Close()
					return
				}
				_ = c.SetReadDeadline(time.Time{})
				up, err := net.Dial("tcp", nodeSSH.addr)
				if err != nil {
					_ = c.Close()
					return
				}
				go func() {
					_, _ = io.Copy(c, up)
					_ = c.Close()
				}()
				go func() {
					_, _ = io.Copy(up, c)
					_ = up.Close()
				}()
			}(clientConn)
		}
	}()

	closedTarget, closedPort := closedPortAddr(t)
	jumpSSH := newFakeSSHWithRewrite(t, "unused", func(dest string) string {
		if dest == closedTarget {
			return strictLn.Addr().String()
		}
		return dest
	}, newEd25519Signer(t))
	jumpPin := string(ssh.MarshalAuthorizedKey(jumpSSH.hostKey.PublicKey()))
	nodePin := string(ssh.MarshalAuthorizedKey(nodeSSH.hostKey.PublicKey()))
	keyPath := writeClientKey(t)
	jd := NewJumpDialer(JumpConfig{Host: "127.0.0.1", Port: portFromAddr(t, jumpSSH.addr), User: "avari-cp", KeyFile: keyPath, HostKeyPin: jumpPin, ConnectTimeout: 2 * time.Second})
	defer jd.Close()
	tr := NewSSHTransportWithFallback(gateAddr, 2*time.Second, 1<<20, jd)
	c := NewClient(tr, Options{RequestTimeout: 2 * time.Second, SecretTimeout: 2 * time.Second}, nil)
	ep := NodeEndpoint{
		NodeID: "node-banner-wait", SSHHost: "127.0.0.1", SSHPort: closedPort, SSHUser: "avari-cp",
		SSHKeyRef: keyPath, HostKeyPin: nodePin, Token: "EXAMPLE_FAKE_TOKEN",
	}
	start := time.Now()
	caps, err := c.Capabilities(context.Background(), ep)
	if err != nil || caps.CredentialAPI != 1 {
		t.Fatalf("capabilities via jump failed: %v %+v", err, caps)
	}
	select {
	case msg := <-earlyClientData:
		t.Fatal(msg)
	default:
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("jump handshake took too long: %v", elapsed)
	}
	_ = nodeSSH
}

func TestJumpHandshakeFailureBeforeBannerIsConnectFailed(t *testing.T) {
	// Цель, которая принимает TCP и сразу закрывает соединение до banner.
	closeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer closeLn.Close()
	go func() {
		for {
			c, err := closeLn.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	closedTarget, closedPort := closedPortAddr(t)
	jumpSSH := newFakeSSHWithRewrite(t, "unused", func(dest string) string {
		if dest == closedTarget {
			return closeLn.Addr().String()
		}
		return dest
	}, newEd25519Signer(t))
	jumpPin := string(ssh.MarshalAuthorizedKey(jumpSSH.hostKey.PublicKey()))
	nodePin := string(ssh.MarshalAuthorizedKey(newEd25519Signer(t).PublicKey()))
	keyPath := writeClientKey(t)
	jd := NewJumpDialer(JumpConfig{Host: "127.0.0.1", Port: portFromAddr(t, jumpSSH.addr), User: "avari-cp", KeyFile: keyPath, HostKeyPin: jumpPin, ConnectTimeout: 2 * time.Second})
	defer jd.Close()
	tr := NewSSHTransportWithFallback("127.0.0.1:1", 200*time.Millisecond, 1<<20, jd)
	ep := NodeEndpoint{
		NodeID: "node-banner-eof", SSHHost: "127.0.0.1", SSHPort: closedPort, SSHUser: "avari-cp",
		SSHKeyRef: keyPath, HostKeyPin: nodePin, Token: "EXAMPLE_FAKE_TOKEN",
	}
	_, err = tr.connect(context.Background(), ep, true)
	var te *TransportError
	if !errors.As(err, &te) || te.Class != "connect_failed" {
		t.Fatalf("error = %v, want connect_failed TransportError", err)
	}
}

func TestJumpHandshakeFailureBannerTimeout(t *testing.T) {
	holdLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer holdLn.Close()
	conns := make(chan net.Conn, 1)
	go func() {
		for {
			c, err := holdLn.Accept()
			if err != nil {
				return
			}
			select {
			case conns <- c:
			default:
				_ = c.Close()
			}
		}
	}()
	defer func() {
		select {
		case c := <-conns:
			_ = c.Close()
		default:
		}
	}()
	closedTarget, closedPort := closedPortAddr(t)
	jumpSSH := newFakeSSHWithRewrite(t, "unused", func(dest string) string {
		if dest == closedTarget {
			return holdLn.Addr().String()
		}
		return dest
	}, newEd25519Signer(t))
	jumpPin := string(ssh.MarshalAuthorizedKey(jumpSSH.hostKey.PublicKey()))
	nodePin := string(ssh.MarshalAuthorizedKey(newEd25519Signer(t).PublicKey()))
	keyPath := writeClientKey(t)
	jd := NewJumpDialer(JumpConfig{Host: "127.0.0.1", Port: portFromAddr(t, jumpSSH.addr), User: "avari-cp", KeyFile: keyPath, HostKeyPin: jumpPin, ConnectTimeout: 2 * time.Second})
	defer jd.Close()
	tr := NewSSHTransportWithFallback("127.0.0.1:1", 80*time.Millisecond, 1<<20, jd)
	ep := NodeEndpoint{
		NodeID: "node-banner-timeout", SSHHost: "127.0.0.1", SSHPort: closedPort, SSHUser: "avari-cp",
		SSHKeyRef: keyPath, HostKeyPin: nodePin, Token: "EXAMPLE_FAKE_TOKEN",
	}
	start := time.Now()
	_, err = tr.connect(context.Background(), ep, true)
	var te *TransportError
	if !errors.As(err, &te) || te.Class != "timeout" {
		t.Fatalf("error = %v, want timeout TransportError", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("banner timeout took too long: %v", time.Since(start))
	}
}
