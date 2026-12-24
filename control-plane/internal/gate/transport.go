package gate

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

var ErrHostKeyMismatch = errors.New("ssh host key mismatch")

// Transport — абстракция канала до Gate (SSH direct-tcpip в проде, HTTP для
// fake Gate/тестов). Возвращает ответ с уже прочитанным (ограниченным) телом.
type Transport interface {
	Do(ctx context.Context, node NodeEndpoint, method, path string, body []byte) (*http.Response, []byte, error)
	Close(nodeID string)
}

// HTTPTransport используется для fake Gate в тестах и dev-стендов (gate_url).
type HTTPTransport struct {
	MaxBytes int64
}

func normalizeBase(u string) string {
	u = strings.TrimRight(u, "/")
	u = strings.TrimSuffix(u, "/v1")
	return u
}

func readLimited(r io.Reader, max int64) ([]byte, error) {
	if max <= 0 {
		max = 1 << 20
	}
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, &TransportError{Class: "response_too_large"}
	}
	return b, nil
}

func (t *HTTPTransport) Do(ctx context.Context, node NodeEndpoint, method, path string, body []byte) (*http.Response, []byte, error) {
	base := normalizeBase(node.GateURL)
	if base == "" {
		return nil, nil, &TransportError{Class: "connect_failed", Err: errors.New("gate_url is empty")}
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
	if err != nil {
		return nil, nil, &TransportError{Class: "bad_response", Err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if node.Token != "" {
		req.Header.Set("Authorization", "Bearer "+node.Token)
	}
	hc := &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, nil, classifyNetErr(ctx, err)
	}
	defer resp.Body.Close()
	data, err := readLimited(resp.Body, t.MaxBytes)
	if err != nil {
		return nil, nil, err
	}
	return resp, data, nil
}

func classifyNetErr(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || isTimeout(err) {
		return &TransportError{Class: "timeout", Err: errors.New("request timeout")}
	}
	return &TransportError{Class: "connect_failed", Err: sanitizeNetErr(err)}
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// sanitizeNetErr убирает возможные детали URL/адресов из текста ошибки.
func sanitizeNetErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return errors.New("canceled")
	}
	return errors.New("connection failed")
}

func (t *HTTPTransport) Close(string) {}

// SSHTransport — production-транспорт: SSH-клиент внутри процесса CP, отдельный
// ключ на узел, pin host key (auto-accept запрещён), direct-tcpip канал к
// 127.0.0.1:9081 без локальных TCP-портов.
type SSHTransport struct {
	RemoteAddr     string
	ConnectTimeout time.Duration
	MaxBytes       int64

	mu      sync.Mutex
	clients map[string]*ssh.Client
	locks   map[string]*sync.Mutex
}

func NewSSHTransport(remoteAddr string, connectTimeout time.Duration, maxBytes int64) *SSHTransport {
	if remoteAddr == "" {
		remoteAddr = "127.0.0.1:9081"
	}
	if connectTimeout <= 0 {
		connectTimeout = 3 * time.Second
	}
	return &SSHTransport{RemoteAddr: remoteAddr, ConnectTimeout: connectTimeout, MaxBytes: maxBytes, clients: map[string]*ssh.Client{}, locks: map[string]*sync.Mutex{}}
}

func (t *SSHTransport) nodeLock(id string) *sync.Mutex {
	t.mu.Lock()
	defer t.mu.Unlock()
	l, ok := t.locks[id]
	if !ok {
		l = &sync.Mutex{}
		t.locks[id] = l
	}
	return l
}

func (t *SSHTransport) drop(nodeID string) {
	t.mu.Lock()
	c := t.clients[nodeID]
	delete(t.clients, nodeID)
	t.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

func (t *SSHTransport) Close(nodeID string) { t.drop(nodeID) }

// hostKeyAlgorithms ограничивает KEXINIT host key алгоритмы типом запиненного
// ключа, чтобы клиент не согласовал другой тип ключа (RSA/ECDSA вместо ed25519)
// и callback не получил заведомо чужой ключ.
func hostKeyAlgorithms(pub ssh.PublicKey) ([]string, error) {
	switch pub.Type() {
	case ssh.KeyAlgoED25519:
		return []string{ssh.KeyAlgoED25519}, nil
	case ssh.KeyAlgoRSA:
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}, nil
	case ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521:
		return []string{pub.Type()}, nil
	default:
		return nil, &TransportError{Class: "host_key_mismatch", Err: fmt.Errorf("unsupported host key pin type %s", pub.Type())}
	}
}

func hostKeyCallback(pin string) (ssh.HostKeyCallback, []string, error) {
	pin = strings.TrimSpace(pin)
	if pin == "" {
		return nil, nil, &TransportError{Class: "host_key_mismatch", Err: errors.New("host key pin is empty")}
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pin))
	if err != nil {
		return nil, nil, &TransportError{Class: "host_key_mismatch", Err: errors.New("invalid host key pin")}
	}
	algorithms, err := hostKeyAlgorithms(pub)
	if err != nil {
		return nil, nil, err
	}
	pinType := pub.Type()
	want := pub.Marshal()
	cb := func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		if key.Type() != pinType {
			return ErrHostKeyMismatch
		}
		got := key.Marshal()
		if len(got) != len(want) || subtle.ConstantTimeCompare(got, want) != 1 {
			return ErrHostKeyMismatch
		}
		return nil
	}
	return cb, algorithms, nil
}

func isHostKeyAlgorithmError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no common algorithm for host key")
}

func (t *SSHTransport) connect(ctx context.Context, node NodeEndpoint) (*ssh.Client, error) {
	if node.SSHHost == "" {
		return nil, &TransportError{Class: "connect_failed", Err: errors.New("ssh_host is empty")}
	}
	if node.SSHKeyRef == "" {
		return nil, &TransportError{Class: "connect_failed", Err: errors.New("ssh key is not configured")}
	}
	keyData, err := os.ReadFile(node.SSHKeyRef)
	if err != nil {
		return nil, &TransportError{Class: "connect_failed", Err: errors.New("ssh key unreadable")}
	}
	signer, err := ssh.ParsePrivateKey(keyData)
	if err != nil {
		return nil, &TransportError{Class: "connect_failed", Err: errors.New("ssh key invalid")}
	}
	cb, algorithms, err := hostKeyCallback(node.HostKeyPin)
	if err != nil {
		return nil, err
	}
	port := node.SSHPort
	if port <= 0 {
		port = 22
	}
	user := node.SSHUser
	if user == "" {
		user = "avari-cp"
	}
	cfg := &ssh.ClientConfig{
		User:              user,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback:   cb,
		HostKeyAlgorithms: algorithms,
		Timeout:           t.ConnectTimeout,
	}
	addr := net.JoinHostPort(node.SSHHost, fmt.Sprint(port))
	d := &net.Dialer{Timeout: t.ConnectTimeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, classifyNetErr(ctx, err)
	}
	_ = conn.SetDeadline(time.Now().Add(t.ConnectTimeout))
	cc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		_ = conn.Close()
		if errors.Is(err, ErrHostKeyMismatch) || isHostKeyAlgorithmError(err) {
			return nil, &TransportError{Class: "host_key_mismatch", Err: ErrHostKeyMismatch}
		}
		return nil, classifyNetErr(ctx, err)
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(cc, chans, reqs), nil
}

func (t *SSHTransport) getClient(ctx context.Context, node NodeEndpoint) (*ssh.Client, error) {
	t.mu.Lock()
	c := t.clients[node.NodeID]
	t.mu.Unlock()
	if c != nil {
		return c, nil
	}
	l := t.nodeLock(node.NodeID)
	l.Lock()
	defer l.Unlock()
	t.mu.Lock()
	c = t.clients[node.NodeID]
	t.mu.Unlock()
	if c != nil {
		return c, nil
	}
	c, err := t.connect(ctx, node)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	t.clients[node.NodeID] = c
	t.mu.Unlock()
	return c, nil
}

func (t *SSHTransport) Do(ctx context.Context, node NodeEndpoint, method, path string, body []byte) (*http.Response, []byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		client, err := t.getClient(ctx, node)
		if err != nil {
			return nil, nil, err
		}
		tr := &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(c context.Context, network, addr string) (net.Conn, error) {
				return client.Dial("tcp", t.RemoteAddr)
			},
		}
		hc := &http.Client{
			Transport: tr,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:9081"+path, bytes.NewReader(body))
		if err != nil {
			return nil, nil, &TransportError{Class: "bad_response", Err: err}
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		if node.Token != "" {
			req.Header.Set("Authorization", "Bearer "+node.Token)
		}
		resp, err := hc.Do(req)
		if err != nil {
			tr.CloseIdleConnections()
			// Соединение могло устареть: переподключаемся один раз (до отправки
			// запроса; повторная отправка safety-net только для установления канала).
			if attempt == 0 && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.drop(node.NodeID)
				continue
			}
			return nil, nil, classifyNetErr(ctx, err)
		}
		data, rerr := readLimited(resp.Body, t.MaxBytes)
		resp.Body.Close()
		tr.CloseIdleConnections()
		if rerr != nil {
			return nil, nil, rerr
		}
		return resp, data, nil
	}
	return nil, nil, &TransportError{Class: "connect_failed"}
}
