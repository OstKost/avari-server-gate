# Avari Server Gate (`avari-server-gate`)

API-first management daemon and interactive BubbleTea terminal user interface (TUI) for Mieru proxy server (`mita` v3.38.0). Designed for Ubuntu 24.04 and Debian 13 (x86_64) servers with systemd.

## Server Gate development backlog

[Standalone Server Gate tasks](docs/cluster-release/README.md) include AWG lifecycle checks and integration evidence. The standalone Gate [cascade plan and dependencies](docs/cluster-release/cascade.md) track the three-entry pool model; datapath and API stages wait for the Data Plane ADR and OQ-12. The [Avari Cluster release plan](../avari-cluster/_docs/development/implementation-plan.md) is maintained in the sibling checkout.

## Key Design Principles & Security Model

1. **Independent Module**: Isolated Go module in the repository root with zero dependencies on other subdirectories.
2. **API-First Architecture**: Business logic resides strictly in `domain` and `service` layers. The BubbleTea TUI communicates exclusively via the localhost HTTP API client (`http.Client`).
3. **No Secret Leakage**:
   - Authentication token is generated cryptographically (32 random bytes) and stored at `/etc/avari-server-gate/token` with strict `0600` permissions, root ownership, and rejection of symlinks.
   - Token is never passed via CLI argv or logged. Transmitted solely via HTTP `Authorization: Bearer <token>` header.
   - Passwords are never stored in plaintext and never leaked in request logs, error responses, or screen output.
   - Password hashes use the official mita cryptographic algorithm (`sha256(password + 0x00 + username)`).
4. **Authoritative State & Zero-Loss Rollback**:
   - `ConfigManager` automatically discovers existing configurations from native `/etc/mita/server.conf.pb` if human JSON is absent, preventing accidental loss of pre-existing users or port bindings.
   - Dual-file snapshot (`server_config.json` and `server.conf.pb`) preserves original file ownership, permissions, and runtime proxy state (`RUNNING` vs `STOPPED`).
   - If `mita replace config` or service reload fails, both configuration files and previous runtime service states are atomically rolled back.
   - Optimistic concurrency control (revision SHA256) rejects concurrent edits with `409 Conflict`.
5. **Single Binary & Systemd Service**:
   - Single static Linux binary `avari-server-gate` (`CGO_ENABLED=0`, stripped, reproducible build).
   - Dedicated `avari-server-gate.service` systemd unit under root management. Does not duplicate or compete with native `mita.service`.

---

## Build Instructions

Reproducible compilation for Linux amd64:
```bash
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -buildid=" -o dist/avari-server-gate ./cmd/avari-server-gate
```

To run all unit tests:
```bash
go test -v ./...
```

To run live pseudo-terminal (PTY) 80x24 verification:
```bash
python3 test/live_pty_test.py
```

---

## CLI Usage

### 1. `setup` (Root Only)
Installs binary to `/usr/local/bin/avari-server-gate`, generates token `0600`, installs `avari-server-gate.service`, enables and verifies active systemd service, and enters the interactive TUI:
```bash
sudo ./avari-server-gate setup
```

Non-interactive setup (for automated scripts):
```bash
sudo ./avari-server-gate setup --no-tui
```

Flags:
- `--no-tui`: Do not launch TUI after successful setup.
- `--token-file <path>`: Custom token file path (default `/etc/avari-server-gate/token`).
- `--config-file <path>`: Custom server configuration path (default `/etc/mita/server_config.json`).

### 2. `serve` (Daemon Mode)
Runs the management HTTP API daemon bound strictly to loopback (`127.0.0.1:9081`):
```bash
avari-server-gate serve --listen 127.0.0.1:9081 --token-file /etc/avari-server-gate/token
```

### 3. `tui` (Interactive Terminal Interface)
Launches the BubbleTea terminal UI:
```bash
sudo avari-server-gate tui
```
Reads token automatically from `/etc/avari-server-gate/token` (or `AVARI_SERVER_GATE_TOKEN` environment variable).

### 4. `user` and `add-user` (Fast User Management & QR Export)
Quick CLI commands for creating users and generating client profiles with QR code:
```bash
# Add user with auto-generated secure password and terminal QR code:
sudo avari-server-gate add-user ivan

# Add user with explicit password and save profile to specific file:
sudo avari-server-gate user add maria -p "MySecretPass2026!" -o ./maria.json

# Export existing user profile with QR code to stdout and file:
sudo avari-server-gate user export ivan -p "password"

# List registered users:
sudo avari-server-gate user list
```

### 5. `version`
Displays version, git commit, build timestamp, and runtime architecture:
```bash
avari-server-gate version
```

---

## HTTP API Specification

The typed OpenAPI 3.0 specification is available at `api/openapi.yaml`.

Endpoints overview (`http://127.0.0.1:9081/v1`):
- `GET /v1/status` — OS, systemd, and multi-protocol status (Mieru, Hysteria 2, AmneziaWG).
- `POST /v1/installation` — Installs official pinned mita deb (`3.38.0`, SHA256 verified).
- `GET /v1/config` — Returns active sanitized configuration (passwords and hashes stripped) with revision hash.
- `POST /v1/config/preview` — Returns unified diff and upstream schema validation without applying changes.
- `PUT /v1/config` — Applies full configuration with optimistic revision locking and rollback.
- `GET /v1/users` — Lists registered users (sanitized).
- `POST /v1/users` — Adds user with upstream password hashing.
- `PATCH /v1/users/{name}` — Resets user password.
- `DELETE /v1/users/{name}` — Deletes user with explicit confirmation.
- `POST /v1/service` — Controls service (`start`, `stop`, `restart`).
- `GET /v1/logs` — Retrieves sanitized journalctl logs (credentials and tokens redacted).
- `POST /v1/profiles/export` — Validates password against server hash and exports `ClientProfile` matching `configs/profile.schema.json`.

### Hysteria 2 Endpoints
- `POST /v1/hysteria/install` — Downloads and installs official Hysteria 2 binary and systemd service.
- `GET /v1/hysteria/config` — Retrieves current Hysteria 2 configuration (`/etc/hysteria/config.yaml`).
- `PUT /v1/hysteria/config` — Updates port, password, masquerade SNI, auto-generates ECDSA TLS certificates, and restarts service.
- `POST /v1/hysteria/service` — Controls Hysteria 2 systemd service (`start`, `stop`, `restart`).
- `GET /v1/hysteria/export` — Exports `hysteria2://` URI and client YAML configuration.

### AmneziaWG Endpoints
- `POST /v1/amneziawg/install` — Installs or resumes AmneziaWG via the embedded verified installer (`bivlked/amneziawg-installer`) without kernel/system upgrades or automatic reboot. Returns the persistent phase, `reboot_required`, `resume_available`, and `next_action`; returns `202` when paused for a reboot, `409` when another install is running, and `504` on timeout. Repeating the call resumes an interrupted install.
- `GET /v1/amneziawg/status` — Returns interface status (`awg0`), listen port, protocol version, clients count, and persistent install state (`install_phase`, `install_message`, `reboot_required`, `resume_available`, `next_action`).
- Installation does not upgrade the kernel and never reboots the server. State is stored at `/var/lib/avari-server-gate/awg-install-state.json` (`0600`, no secrets) and survives Gate restarts. See [AmneziaWG installer resilience and VM validation](docs/awg-installer-resilience.md) for operator actions, resume-after-reboot flow, timeout configuration (`AVARI_AWG_INSTALL_TIMEOUT`), and disposable-VM commands.
- `GET /v1/amneziawg/clients` — Lists named configured peers currently present on awg0. Observation errors fail the request.
- `POST /v1/amneziawg/clients` — Creates or returns the same verified active profile.
- `GET /v1/amneziawg/clients/{name}` — Returns the verified active local `.conf` with `Cache-Control: no-store`. Unverified URI sidecars are omitted.
- `DELETE /v1/amneziawg/clients/{name}` — Verifies removal from both awg0 and the server configuration. See [retry and recovery limits](docs/cluster-release/awg-direct.md).
- `POST /v1/amneziawg/service` — Controls `awg-quick@awg0` service (`start`, `stop`, `restart`).

---

## Remote Access via SSH Tunnel (Future Desktop Integration)

Public binding and CORS are deliberately disabled for security. Future desktop applications connect securely via SSH port forwarding:

```bash
ssh -L 9081:127.0.0.1:9081 root@<server-ip>
```

The desktop app reads the token via SFTP/SSH from `/etc/avari-server-gate/token` and communicates with `http://127.0.0.1:9081/v1` using standard Bearer authorization.

## Migration from mieru-admin

On an existing installation, save the current service configuration and token before switching. Stop the old daemon with `sudo systemctl stop mieru-admin`. Copy the existing token to `/etc/avari-server-gate/token` using `sudo install -d -m 700 /etc/avari-server-gate` and `sudo install -m 600 -o root -g root /etc/mieru-admin/token /etc/avari-server-gate/token`. Then run `sudo ./avari-server-gate setup --no-tui` with the same `--config-file` as the old service. Verify `sudo systemctl is-active avari-server-gate` and the API before disabling the old unit with `sudo systemctl disable mieru-admin`. To roll back, stop and disable `avari-server-gate`, then enable and start `mieru-admin`. Keep the old binary and token until the new service has been verified.

After setup, run `sudo asg` to open the terminal interface. The full command is `sudo avari-server-gate`.

To install VLESS + Reality, run `sudo asg`, open the protocol installation menu and press `4`. Gate pins the official Xray installer to `v26.11.9` (`curl … install-release.sh | bash -s -- install --version v26.11.9`) and checks the installed/current version against the verified matrix: `v26.11.9` for classic and X25519MLKEM768 targets, and legacy `v25.10.15` for non-PQ targets such as `www.github.com`/`dl.google.com`. Unknown versions fail with a clear error and the pinned install command. Compatibility matrix and cross-project smoke: `avari-gate-core/docs/REALITY_COMPAT.md`.

### Per-client interoperability

Hysteria `PUT /v1/hysteria/config` supports `auth_type: http` and the fixed loopback `auth_url: http://127.0.0.1:8081/api/v1/hysteria/auth`; existing HTTP hooks are preserved on reapply and cannot be replaced with a static password. Certificate and key files must already exist, and config GET redacts the password.

VLESS clients use bearer-authenticated `GET/POST /v1/vless/clients` and `GET/DELETE /v1/vless/clients/{name}`. The Gate retains other clients and unknown Xray settings, validates each candidate using Xray before activation and restores the previous file if restart fails; repeated creation of a name returns the same UUID. Legacy unnamed clients remain in the configuration, but cannot be identified or revoked by this API until explicitly migrated. Existing VLESS configuration cannot be overwritten by `PUT /v1/vless/config`; new configuration is still created through that route.

These changes require a compatible Slave integration; merely installing Gate does not migrate a separate Slave-managed Xray config or Hysteria credentials.

`GET /v1/capabilities` advertises `hysteria_http_auth`, `vless_clients`, `awg_direct_clients` and `cascade` contract versions. Consumers must verify these authenticated capability values before relying on the corresponding APIs; release v1.0.0 does not provide this endpoint. Cascade endpoints (`/v1/cascades*`) store versioned desired state and expose health/failover policy, but the standalone binary has no system actuator/probe yet, so switch/block/refresh return 503 until the datapath slice is implemented.

`POST /v1/vless/migrations/prepare` is a read-only assessment of the fixed Avari Keys legacy configuration. It rejects ambiguous, unsupported, duplicated or changed data and existing Gate configurations, and returns only hashes, a count and sanitized conflict categories. Every assessment reports `commit_available: false`; `POST /v1/vless/migrations/commit` always returns 503 without changes until durable recovery and exclusion of the legacy writer are implemented. The assessment identifier cannot be committed, including after a restart.
