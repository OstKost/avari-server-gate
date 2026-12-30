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
	"net/http/httptrace"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

var ErrHostKeyMismatch = errors.New("ssh host key mismatch")

// maxSSHBannerBytes ограничивает размер читаемого server banner (включая
// возможные строки-комментарии до строки SSH-...); защита от бесконечного
// потока данных от повреждённого/чужого сервиса на пути jump-канала.
const maxSSHBannerBytes = 4096

var errSSHBannerTooLong = errors.New("ssh banner too long")
var errSSHBannerInvalid = errors.New("invalid ssh banner")

// prefixedConn отдаёт уже прочитанный при pre-read префикс (server banner),
// а затем читает/пишет через underlying net.Conn. Нужен, чтобы
// ssh.NewClientConn получил banner первым Read и только после этого отправил
// клиентский version string.
type prefixedConn struct {
	net.Conn
	prefix []byte
}

func (c *prefixedConn) Read(p []byte) (int, error) {
	if len(c.prefix) > 0 {
		n := copy(p, c.prefix)
		c.prefix = c.prefix[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}

type sshBannerRead struct {
	b   byte
	n   int
	err error
}

// readSSHBannerByte читает один байт с учётом общего дедлайна. ssh.Channel
// (direct-tcpip через jump-хост) не поддерживает SetDeadline, поэтому таймаут
// дополнительно обеспечивается таймером/select; при ошибке/таймауте caller
// закрывает conn, разблокируя read-горутину.
func readSSHBannerByte(ctx context.Context, conn net.Conn, deadline time.Time) (byte, error) {
	ch := make(chan sshBannerRead, 1)
	go func() {
		var buf [1]byte
		n, err := conn.Read(buf[:])
		ch <- sshBannerRead{b: buf[0], n: n, err: err}
	}()
	d := time.Until(deadline)
	if d < 0 {
		d = 0
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case res := <-ch:
		if res.n > 0 {
			return res.b, nil
		}
		if res.err != nil {
			return 0, res.err
		}
		return 0, errors.New("ssh banner read made no progress")
	case <-timer.C:
		return 0, &TransportError{Class: "timeout", Err: errors.New("ssh banner timeout")}
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return 0, &TransportError{Class: "timeout", Err: errors.New("ssh banner timeout")}
		}
		return 0, classifyNetErr(ctx, ctx.Err())
	}
}

// readSSHBanner читает server SSH banner до конца строки (SSH-...\r\n) с
// дедлайном. Чтение по одному байту не заглядывает за пределы banner, чтобы
// не потерять следующие байты KEXINIT для ssh.NewClientConn. При успехе
// deadline сбрасывается; ошибки классифицируются как timeout/connect_failed.
func readSSHBanner(ctx context.Context, conn net.Conn, timeout time.Duration) ([]byte, error) {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	// Best-effort: реальные TCP conn поддерживают deadline, ssh.Channel — нет.
	_ = conn.SetDeadline(deadline)
	buf := make([]byte, 0, 64)
	for len(buf) < maxSSHBannerBytes {
		b, err := readSSHBannerByte(ctx, conn, deadline)
		if err != nil {
			var te *TransportError
			if errors.As(err, &te) {
				return nil, te
			}
			return nil, classifyNetErr(ctx, err)
		}
		buf = append(buf, b)
		if b != '\n' {
			continue
		}
		line := strings.TrimSuffix(string(buf), "\n")
		line = strings.TrimSuffix(line, "\r")
		if idx := strings.LastIndexByte(line, '\n'); idx >= 0 {
			line = line[idx+1:]
		}
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "SSH-") {
			if len(line) < 5 || strings.ContainsAny(line, "\r\n") {
				return nil, &TransportError{Class: "connect_failed", Err: errSSHBannerInvalid}
			}
			_ = conn.SetDeadline(time.Time{})
			return buf, nil
		}
	}
	return nil, &TransportError{Class: "connect_failed", Err: errSSHBannerTooLong}
}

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
	recordProbePath(ctx, "direct")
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
// 127.0.0.1:9081 без локальных TCP-портов. Опционально Fallback позволяет
// открыть SSH-соединение к узлу через jump-хост (например M1nas), если прямой
// путь недоступен до отправки запроса.
type SSHTransport struct {
	RemoteAddr     string
	ConnectTimeout time.Duration
	MaxBytes       int64
	Fallback       *JumpDialer

	mu              sync.Mutex
	clients         map[string]*ssh.Client
	fallbackClients map[string]*ssh.Client
	locks           map[string]*sync.Mutex
}

func NewSSHTransport(remoteAddr string, connectTimeout time.Duration, maxBytes int64) *SSHTransport {
	if remoteAddr == "" {
		remoteAddr = "127.0.0.1:9081"
	}
	if connectTimeout <= 0 {
		connectTimeout = 3 * time.Second
	}
	return &SSHTransport{
		RemoteAddr: remoteAddr, ConnectTimeout: connectTimeout, MaxBytes: maxBytes,
		clients: map[string]*ssh.Client{}, fallbackClients: map[string]*ssh.Client{}, locks: map[string]*sync.Mutex{},
	}
}

// NewSSHTransportWithFallback создаёт транспорт с альтернативным путём через
// jump-хост (direct-tcpip). Fallback используется только при ошибке прямого
// подключения до отправки HTTP-запроса.
func NewSSHTransportWithFallback(remoteAddr string, connectTimeout time.Duration, maxBytes int64, fallback *JumpDialer) *SSHTransport {
	t := NewSSHTransport(remoteAddr, connectTimeout, maxBytes)
	t.Fallback = fallback
	return t
}

func (t *SSHTransport) clientMapKey(nodeID string, viaJump bool) string {
	if viaJump {
		return nodeID + "\x00jump"
	}
	return nodeID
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

func (t *SSHTransport) dropClient(nodeID string, viaJump bool) {
	key := t.clientMapKey(nodeID, viaJump)
	t.mu.Lock()
	var c *ssh.Client
	if viaJump {
		c = t.fallbackClients[key]
		delete(t.fallbackClients, key)
	} else {
		c = t.clients[key]
		delete(t.clients, key)
	}
	t.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

func (t *SSHTransport) drop(nodeID string) {
	t.dropClient(nodeID, false)
	t.dropClient(nodeID, true)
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

func (t *SSHTransport) connect(ctx context.Context, node NodeEndpoint, viaJump bool) (*ssh.Client, error) {
	if node.SSHHost == "" {
		return nil, &TransportError{Class: "connect_failed", Err: errors.New("ssh_host is empty")}
	}
	if node.SSHKeyRef == "" {
		return nil, &TransportError{Class: "connect_failed", Err: errors.New("ssh key is not configured")}
	}
	signer, err := readPrivateKeyFile(node.SSHKeyRef)
	if err != nil {
		return nil, &TransportError{Class: "connect_failed", Err: err}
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
	var conn net.Conn
	if viaJump {
		if t.Fallback == nil || !t.Fallback.Configured() {
			return nil, &TransportError{Class: "connect_failed", Err: errors.New("jump host is not configured")}
		}
		conn, err = t.Fallback.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, classifyJumpDialError(ctx, err)
		}
		// Детерминированно ждём server banner до отправки клиентского version
		// string: sshd на пути M1nas→узел может дропать handshake, если клиент
		// пишет version первым. Никакого фиксированного sleep.
		banner, berr := readSSHBanner(ctx, conn, t.ConnectTimeout)
		if berr != nil {
			_ = conn.Close()
			return nil, berr
		}
		conn = &prefixedConn{Conn: conn, prefix: banner}
	} else {
		d := &net.Dialer{Timeout: t.ConnectTimeout}
		conn, err = d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, classifyNetErr(ctx, err)
		}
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

func classifyJumpDialError(ctx context.Context, err error) error {
	var je *JumpError
	if errors.As(err, &je) {
		switch je.Class {
		case "host_key_mismatch":
			return &TransportError{Class: "host_key_mismatch", Err: ErrHostKeyMismatch}
		case "timeout":
			return &TransportError{Class: "timeout", Err: errors.New("jump connect timeout")}
		default:
			return &TransportError{Class: "connect_failed", Err: errors.New("jump connect failed")}
		}
	}
	return classifyNetErr(ctx, err)
}

func (t *SSHTransport) getClient(ctx context.Context, node NodeEndpoint, viaJump bool) (*ssh.Client, error) {
	key := t.clientMapKey(node.NodeID, viaJump)
	t.mu.Lock()
	var c *ssh.Client
	if viaJump {
		c = t.fallbackClients[key]
	} else {
		c = t.clients[key]
	}
	t.mu.Unlock()
	if c != nil {
		return c, nil
	}
	l := t.nodeLock(key)
	l.Lock()
	defer l.Unlock()
	t.mu.Lock()
	if viaJump {
		c = t.fallbackClients[key]
	} else {
		c = t.clients[key]
	}
	t.mu.Unlock()
	if c != nil {
		return c, nil
	}
	c, err := t.connect(ctx, node, viaJump)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	if viaJump {
		t.fallbackClients[key] = c
	} else {
		t.clients[key] = c
	}
	t.mu.Unlock()
	return c, nil
}

func (t *SSHTransport) request(ctx context.Context, client *ssh.Client, node NodeEndpoint, method, path string, body []byte) (*http.Response, []byte, bool, error) {
	var wrote bool
	trace := &httptrace.ClientTrace{
		WroteHeaders: func() { wrote = true },
		WroteRequest: func(httptrace.WroteRequestInfo) { wrote = true },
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
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), method, "http://127.0.0.1:9081"+path, bytes.NewReader(body))
	if err != nil {
		tr.CloseIdleConnections()
		return nil, nil, false, &TransportError{Class: "bad_response", Err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if node.Token != "" {
		req.Header.Set("Authorization", "Bearer "+node.Token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		tr.CloseIdleConnections()
		return nil, nil, wrote, err
	}
	data, rerr := readLimited(resp.Body, t.MaxBytes)
	resp.Body.Close()
	tr.CloseIdleConnections()
	if rerr != nil {
		return nil, nil, true, rerr
	}
	return resp, data, true, nil
}

// doOnPath выполняет запрос по одному пути (direct или через jump). При
// ошибке до отправки запроса (WroteHeaders/WroteRequest не сработали) один раз
// пересоздаёт соединение и повторяет запрос. После отправки повтор запрещён,
// чтобы не создавать дублей мутаций при потерянном ответе.
func (t *SSHTransport) doOnPath(ctx context.Context, node NodeEndpoint, viaJump bool, method, path string, body []byte) (*http.Response, []byte, bool, error) {
	client, err := t.getClient(ctx, node, viaJump)
	if err != nil {
		return nil, nil, false, err
	}
	resp, data, wrote, err := t.request(ctx, client, node, method, path, body)
	if err == nil {
		return resp, data, false, nil
	}
	if wrote {
		return nil, nil, true, classifyNetErr(ctx, err)
	}
	t.dropClient(node.NodeID, viaJump)
	client, err = t.getClient(ctx, node, viaJump)
	if err != nil {
		return nil, nil, false, err
	}
	resp, data, wrote, err = t.request(ctx, client, node, method, path, body)
	if err == nil {
		return resp, data, false, nil
	}
	if wrote {
		return nil, nil, true, classifyNetErr(ctx, err)
	}
	return nil, nil, false, classifyNetErr(ctx, err)
}

func fallbackEligible(err error) bool {
	var te *TransportError
	if !errors.As(err, &te) {
		return true
	}
	switch te.Class {
	case "host_key_mismatch", "circuit_open", "response_too_large", "bad_response":
		return false
	default:
		return true
	}
}

func (t *SSHTransport) Do(ctx context.Context, node NodeEndpoint, method, path string, body []byte) (*http.Response, []byte, error) {
	recordProbePath(ctx, "ssh_direct")
	resp, data, wrote, err := t.doOnPath(ctx, node, false, method, path, body)
	if err == nil {
		return resp, data, nil
	}
	if wrote || ctx.Err() != nil || !fallbackEligible(err) {
		return nil, nil, err
	}
	if t.Fallback != nil && t.Fallback.Configured() {
		recordProbePath(ctx, "ssh_jump")
		resp2, data2, _, ferr := t.doOnPath(ctx, node, true, method, path, body)
		if ferr == nil {
			return resp2, data2, nil
		}
		return nil, nil, ferr
	}
	return nil, nil, err
}
