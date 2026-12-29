package gate

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// JumpConfig описывает SSH jump-хост для direct-tcpip к узлам/портам.
// HostKeyPin обязателен (auto-accept запрещён), KeyFile — приватный ключ 0600.
type JumpConfig struct {
	Host           string
	Port           int
	User           string
	KeyFile        string
	HostKeyPin     string
	ConnectTimeout time.Duration
}

// JumpError — ошибка самого jump-хоста/канала (а не целевого узла): недоступен
// jump SSH, неверный pin/ключ, запрещён direct-tcpip. Секретов не содержит.
type JumpError struct {
	Class string // timeout|connect_failed|host_key_mismatch|key_unavailable|forward_denied
	Err   error
}

func (e *JumpError) Error() string {
	if e.Err == nil {
		return "jump host error: " + e.Class
	}
	return fmt.Sprintf("jump host error: %s: %v", e.Class, e.Err)
}

func (e *JumpError) Unwrap() error { return e.Err }

// JumpDialer держит переиспользуемое SSH-соединение к jump-хосту и открывает
// direct-tcpip каналы через него. Может использоваться и Gate-транспортом, и
// активными диагностическими пробами.
type JumpDialer struct {
	cfg JumpConfig

	mu     sync.Mutex
	client *ssh.Client
}

func NewJumpDialer(cfg JumpConfig) *JumpDialer {
	if cfg.Port <= 0 {
		cfg.Port = 22
	}
	if cfg.User == "" {
		cfg.User = "avari-cp"
	}
	if cfg.ConnectTimeout <= 0 {
		cfg.ConnectTimeout = 3000 * time.Millisecond
	}
	return &JumpDialer{cfg: cfg}
}

// Configured сообщает, что в конфиге заданы все обязательные поля jump-хоста.
func (j *JumpDialer) Configured() bool {
	if j == nil {
		return false
	}
	return strings.TrimSpace(j.cfg.Host) != "" &&
		strings.TrimSpace(j.cfg.KeyFile) != "" &&
		strings.TrimSpace(j.cfg.HostKeyPin) != ""
}

// readPrivateKeyFile читает приватный ключ только из обычного файла 0600
// (symlink/group/other permissions отклоняются).
func readPrivateKeyFile(path string) (ssh.Signer, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, errors.New("ssh key unreadable")
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("ssh key must not be a symlink")
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("ssh key must be a regular file")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("ssh key permissions must be 0600, got %04o", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("ssh key unreadable")
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return nil, errors.New("ssh key invalid")
	}
	return signer, nil
}

func jumpErrorFromNet(ctx context.Context, err error) *JumpError {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || isTimeout(err) {
		return &JumpError{Class: "timeout", Err: errors.New("jump connect timeout")}
	}
	return &JumpError{Class: "connect_failed", Err: errors.New("jump connect failed")}
}

func dialJumpSSH(ctx context.Context, cfg JumpConfig) (*ssh.Client, error) {
	if strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.KeyFile) == "" || strings.TrimSpace(cfg.HostKeyPin) == "" {
		return nil, &JumpError{Class: "connect_failed", Err: errors.New("jump host is not configured")}
	}
	signer, err := readPrivateKeyFile(cfg.KeyFile)
	if err != nil {
		return nil, &JumpError{Class: "key_unavailable", Err: err}
	}
	cb, algorithms, err := hostKeyCallback(cfg.HostKeyPin)
	if err != nil {
		return nil, &JumpError{Class: "host_key_mismatch", Err: errors.New("invalid jump host key pin")}
	}
	port := cfg.Port
	if port <= 0 {
		port = 22
	}
	user := cfg.User
	if user == "" {
		user = "avari-cp"
	}
	timeout := cfg.ConnectTimeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	sshCfg := &ssh.ClientConfig{
		User:              user,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback:   cb,
		HostKeyAlgorithms: algorithms,
		Timeout:           timeout,
	}
	addr := net.JoinHostPort(cfg.Host, fmt.Sprint(port))
	d := &net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, jumpErrorFromNet(ctx, err)
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	cc, chans, reqs, err := ssh.NewClientConn(conn, addr, sshCfg)
	if err != nil {
		_ = conn.Close()
		if errors.Is(err, ErrHostKeyMismatch) || isHostKeyAlgorithmError(err) {
			return nil, &JumpError{Class: "host_key_mismatch", Err: ErrHostKeyMismatch}
		}
		return nil, jumpErrorFromNet(ctx, err)
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(cc, chans, reqs), nil
}

func (j *JumpDialer) invalidate(client *ssh.Client) {
	j.mu.Lock()
	if j.client == client {
		j.client = nil
	}
	j.mu.Unlock()
	if client != nil {
		_ = client.Close()
	}
}

func (j *JumpDialer) getClient(ctx context.Context) (*ssh.Client, error) {
	j.mu.Lock()
	c := j.client
	j.mu.Unlock()
	if c != nil {
		return c, nil
	}
	client, err := dialJumpSSH(ctx, j.cfg)
	if err != nil {
		return nil, err
	}
	j.mu.Lock()
	if j.client != nil {
		// Другой goroutine успел подключиться раньше — используем его.
		existing := j.client
		j.mu.Unlock()
		_ = client.Close()
		return existing, nil
	}
	j.client = client
	j.mu.Unlock()
	return client, nil
}

type jumpDialResult struct {
	conn net.Conn
	err  error
}

// DialContext открывает direct-tcpip канал через jump-хост к addr.
// Ошибки jump-хоста (подключение/ключ/pin/запрет forward) возвращаются как
// *JumpError; ошибки/таймаут целевого узла — обычной сетевой ошибкой.
func (j *JumpDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if j == nil || !j.Configured() {
		return nil, &JumpError{Class: "connect_failed", Err: errors.New("jump host is not configured")}
	}
	if network == "" {
		network = "tcp"
	}
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, &JumpError{Class: "connect_failed", Err: errors.New("unsupported network")}
	}
	for attempt := 0; attempt < 2; attempt++ {
		client, err := j.getClient(ctx)
		if err != nil {
			return nil, err
		}
		ch := make(chan jumpDialResult, 1)
		go func() {
			conn, derr := client.Dial("tcp", addr)
			ch <- jumpDialResult{conn: conn, err: derr}
		}()
		select {
		case <-ctx.Done():
			// channel open мог зависнуть на стороне jump-хоста; закрываем
			// соединение, чтобы разблокировать goroutine, и переподключимся позже.
			j.invalidate(client)
			return nil, ctx.Err()
		case res := <-ch:
			if res.err == nil {
				return res.conn, nil
			}
			var oe *ssh.OpenChannelError
			if errors.As(res.err, &oe) {
				switch oe.Reason {
				case ssh.ConnectionFailed:
					// jump-хост не смог подключиться к целевому адресу.
					return nil, errors.New("target connect failed")
				case ssh.Prohibited, ssh.UnknownChannelType:
					return nil, &JumpError{Class: "forward_denied", Err: errors.New("direct-tcpip forwarding denied")}
				}
			}
			// Вероятно, соединение с jump-хостом умерло — переподключимся один раз.
			j.invalidate(client)
			if attempt == 1 || ctx.Err() != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, &JumpError{Class: "connect_failed", Err: errors.New("jump channel failed")}
			}
		}
	}
	return nil, &JumpError{Class: "connect_failed", Err: errors.New("jump channel failed")}
}

func (j *JumpDialer) Close() {
	if j == nil {
		return
	}
	j.mu.Lock()
	c := j.client
	j.client = nil
	j.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}
