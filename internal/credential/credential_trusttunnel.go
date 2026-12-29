package credential

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"avari-server-gate/internal/platform/sys"
)

type trustTunnelClient struct {
	Username string
	Password string
}

// TrustTunnelCredentialAdapter owns credentials.toml of a Gate-managed
// TrustTunnel endpoint. The endpoint has no management API and does not reload
// credentials on SIGHUP, so every account change is followed by a restart.
type TrustTunnelCredentialAdapter struct {
	cfg     CredentialNodeConfig
	runner  CredentialCommandRunner
	fileOps *credentialFileOps
}

func (a *TrustTunnelCredentialAdapter) nodeConfig() CredentialNodeConfig {
	return a.cfg.withDefaults()
}

func (a *TrustTunnelCredentialAdapter) commandRunner() CredentialCommandRunner {
	return sys.DefaultRunner(a.runner)
}

func (a *TrustTunnelCredentialAdapter) fileDefaults() credentialFileDefaults {
	return credentialFileDefaults{mode: 0600, user: "root", group: "root"}
}

func (a *TrustTunnelCredentialAdapter) credentialsPath() string {
	cfg := a.nodeConfig()
	return filepath.Join(cfg.TrustTunnelDir, cfg.TrustTunnelCredentialsFile)
}

func (a *TrustTunnelCredentialAdapter) vpnPath() string {
	cfg := a.nodeConfig()
	return filepath.Join(cfg.TrustTunnelDir, cfg.TrustTunnelVpnFile)
}

func (a *TrustTunnelCredentialAdapter) hostsPath() string {
	cfg := a.nodeConfig()
	return filepath.Join(cfg.TrustTunnelDir, cfg.TrustTunnelHostsFile)
}

func trustTunnelTOMLString(value string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range value {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func parseTrustTunnelValue(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		value, err := strconv.Unquote(raw)
		if err != nil {
			return "", errors.New("invalid quoted value")
		}
		return value, nil
	}
	if len(raw) >= 2 && raw[0] == '\'' && raw[len(raw)-1] == '\'' {
		return raw[1 : len(raw)-1], nil
	}
	return "", errors.New("value must be a quoted string")
}

func parseTrustTunnelCredentials(data []byte) ([]trustTunnelClient, error) {
	var clients []trustTunnelClient
	var current *trustTunnelClient
	seen := map[string]bool{}
	flush := func() error {
		if current == nil {
			return nil
		}
		if current.Username == "" {
			return errors.New("trusttunnel client has no username")
		}
		if seen[current.Username] {
			return errors.New("trusttunnel credentials contain a duplicate username")
		}
		seen[current.Username] = true
		if current.Password == "" {
			return errors.New("trusttunnel client has no password")
		}
		clients = append(clients, *current)
		current = nil
		return nil
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if line == "[[client]]" {
			if err := flush(); err != nil {
				return nil, err
			}
			current = &trustTunnelClient{}
			continue
		}
		if current == nil {
			return nil, errors.New("unexpected content in trusttunnel credentials")
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, errors.New("invalid trusttunnel credentials line")
		}
		parsed, err := parseTrustTunnelValue(value)
		if err != nil {
			return nil, err
		}
		switch strings.TrimSpace(key) {
		case "username":
			current.Username = parsed
		case "password":
			current.Password = parsed
		default:
			return nil, errors.New("unsupported trusttunnel credentials field")
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return clients, nil
}

func renderTrustTunnelCredentials(clients []trustTunnelClient) []byte {
	var b strings.Builder
	for _, client := range clients {
		b.WriteString("[[client]]\n")
		b.WriteString("username = " + trustTunnelTOMLString(client.Username) + "\n")
		b.WriteString("password = " + trustTunnelTOMLString(client.Password) + "\n\n")
	}
	return []byte(b.String())
}

func (a *TrustTunnelCredentialAdapter) mutate(ctx context.Context, rec credentialRecord, previous *credentialRecord, remove bool) error {
	path := a.credentialsPath()
	snap, err := readCredentialFileSnapshot(path)
	if err != nil {
		return fmt.Errorf("%w: trusttunnel credentials read failed", ErrCredentialApplyFailed)
	}
	var clients []trustTunnelClient
	if snap.existed {
		clients, err = parseTrustTunnelCredentials(snap.data)
		if err != nil {
			return fmt.Errorf("%w: trusttunnel credentials parse failed", ErrCredentialApplyFailed)
		}
	}
	username := credentialUsername(rec)
	oldUsername := ""
	if previous != nil {
		oldUsername = credentialUsername(*previous)
	}
	filtered := make([]trustTunnelClient, 0, len(clients)+1)
	changed := false
	for _, client := range clients {
		if remove && client.Username == username {
			changed = true
			continue
		}
		if !remove && oldUsername != "" && oldUsername != username && client.Username == oldUsername {
			changed = true
			continue
		}
		filtered = append(filtered, client)
	}
	if !remove {
		if rec.Secret.Password == "" {
			return fmt.Errorf("%w: trusttunnel password is missing", ErrCredentialApplyFailed)
		}
		found := false
		for i := range filtered {
			if filtered[i].Username == username {
				found = true
				if filtered[i].Password != rec.Secret.Password {
					filtered[i].Password = rec.Secret.Password
					changed = true
				}
				break
			}
		}
		if !found {
			filtered = append(filtered, trustTunnelClient{Username: username, Password: rec.Secret.Password})
			changed = true
		}
	}
	if !changed {
		return nil
	}
	data := renderTrustTunnelCredentials(filtered)
	if err := writeCredentialFileAtomic(path, data, a.fileDefaults(), a.fileOps); err != nil {
		return fmt.Errorf("%w: trusttunnel credentials write failed", ErrCredentialApplyFailed)
	}
	cfg := a.nodeConfig()
	// TrustTunnel refuses to start with an empty credentials file. Keep the
	// service stopped after the last managed user is revoked; the next Apply
	// writes a client and starts it again.
	action := "restart"
	if len(filtered) == 0 {
		action = "stop"
	}
	if _, err := a.commandRunner().Run(ctx, "", "systemctl", action, cfg.TrustTunnelUnit); err != nil {
		_ = restoreCredentialFile(path, snap, a.fileDefaults(), a.fileOps)
		_, _ = a.commandRunner().Run(ctx, "", "systemctl", "restart", cfg.TrustTunnelUnit)
		return fmt.Errorf("%w: trusttunnel service %s failed", ErrCredentialApplyFailed, action)
	}
	return nil
}

func (a *TrustTunnelCredentialAdapter) Apply(ctx context.Context, rec credentialRecord, previous *credentialRecord) error {
	username := credentialUsername(rec)
	if !qeliCredentialNamePattern.MatchString(username) {
		return fmt.Errorf("%w: invalid trusttunnel username", ErrCredentialInvalidSpec)
	}
	return a.mutate(ctx, rec, previous, false)
}

func (a *TrustTunnelCredentialAdapter) Remove(ctx context.Context, rec credentialRecord) error {
	return a.mutate(ctx, rec, nil, true)
}

func (a *TrustTunnelCredentialAdapter) RenderSecret(rec credentialRecord, format ProfileFormat) (*SecretResponse, error) {
	if format == "" {
		format = ProfileFormatTrustTunnelURI
	}
	var commandFormat string
	switch format {
	case ProfileFormatTrustTunnelURI:
		commandFormat = "deeplink"
	case ProfileFormatTrustTunnelTOML:
		commandFormat = "toml"
	default:
		return nil, fmt.Errorf("%w: format is not compatible with trusttunnel", ErrCredentialInvalid)
	}
	cfg := a.nodeConfig()
	domain, err := normalizeCredentialNodeDomain(cfg.Domain)
	if err != nil {
		return nil, err
	}
	address := net.JoinHostPort(domain, strconv.Itoa(cfg.TrustTunnelPort))
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	output, err := a.commandRunner().Run(ctx, "", cfg.TrustTunnelEndpointBin,
		a.vpnPath(), a.hostsPath(),
		"-c", credentialUsername(rec),
		"-a", address,
		"--format", commandFormat,
	)
	if err != nil || strings.TrimSpace(output) == "" || len(output) > 1<<20 {
		return nil, fmt.Errorf("%w: trusttunnel profile export failed", ErrCredentialApplyFailed)
	}
	payload := strings.TrimRight(output, "\r\n") + "\n"
	return &SecretResponse{Format: format, ContentType: "text/plain; charset=utf-8", Payload: payload}, nil
}

var _ CredentialAdapter = (*TrustTunnelCredentialAdapter)(nil)
