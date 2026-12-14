# Portable Tailscale Runtime

A single Go binary that embeds an official Tailscale userspace node for restricted Linux environments. The design avoids installing `tailscaled`, creating a system TUN device, changing host routes, or requiring root for the node itself.

> **Status: early prototype.** The current build is a functional integration prototype, not yet a full replacement for the official Tailscale client. Network enrollment and end-to-end SSH/Funnel/Exit Node behavior still require testing in a disposable tailnet.

## Current implementation

- Embedded `tailscale.com/tsnet` node (pinned by `go.mod` to the current upstream module version).
- Persistent node state in a user-selected directory.
- Auth-key enrollment or interactive login URL.
- Userspace TCP/IP networking; no TUN device is created.
- Tailnet TCP listener for SSH using `tsnet.Server.Listen`, bridged to a loopback-only OpenSSH backend.
- Standard OpenSSH provides public-key authentication, Linux account mapping, interactive shell, remote commands, PTY, SFTP/SCP, and TCP forwarding.
- System-wide installation under `/usr/local/bin` and a hardened, unprivileged systemd runtime unit.
- Multiple Funnel listeners on one node/hostname: ports `443`, `8443`, and `10000`, each reverse-proxied to a configured HTTP(S) upstream.
- Exit Node selection for this runtime's `tsnet.Server.Dial` traffic.
- Built-in localhost SOCKS5 proxy and optional localhost HTTP forward proxy.
- `doctor` and `version` commands.

## Important security and parity notes

1. SSH uses the Tailnet TCP ACL as the network access gate and OpenSSH public-key authentication as the OS account gate. It does not claim `tailscale ssh` identity-authentication or SSHPolicy parity.
2. The OpenSSH backend is designed to bind only to `127.0.0.1:2222`; the TSNet listener is the only intended remote entry point. The installer disables password and root SSH login by default and allows one explicitly selected existing Linux user. That user may still have sudo privileges according to the host's own sudoers policy.
3. Exit Node selection applies to this runtime's `tsnet` dials and its proxies, not arbitrary traffic from other host processes. A full-system Exit Node gateway needs host routing/TUN privileges and is intentionally outside the unprivileged mode.
4. Funnel uses the official supported TCP ports `443`, `8443`, and `10000`. All configured listeners share the same node hostname and certificate domain. HTTPS must be enabled for the node in the tailnet admin console, and Funnel must be permitted by tailnet policy.
5. The HTTP proxy binds only to loopback to avoid accidentally creating an unauthenticated public forward proxy. The built-in SOCKS5 listener also uses loopback and a generated credential.
6. System-level TCP dials honor `HTTP_PROXY`/`HTTPS_PROXY` (HTTP CONNECT) and SOCKS5 proxy environment variables. UDP remains direct; in proxy-only networks the node depends on Tailscale falling back to DERP over proxied TCP. This path still needs end-to-end testing in restrictive sandboxes.
7. Some restricted sandboxes prohibit process creation, PTYs, `/dev/ptmx`, or filesystem state writes. The node can still run there, but SSH shell/SFTP may not.

## Build

Requires Go `1.27.4` or newer (Go toolchain auto-download is supported by Go 1.21+):

```sh
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w -buildid=' -o portable-ts ./cmd/portable-ts
```

Cross-compile Linux targets:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w -buildid=' -o dist/portable-ts-linux-amd64 ./cmd/portable-ts
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w -buildid=' -o dist/portable-ts-linux-arm64 ./cmd/portable-ts
```

## Usage

```sh
# First run: supply a Tailscale auth key or follow the interactive login URL.
./portable-ts run --hostname portable-node --auth-key "$TS_AUTHKEY"

# One hostname, multiple public ports.
./portable-ts run \
  --hostname portable-node \
  --funnel 443=http://127.0.0.1:3000 \
  --funnel 8443=http://127.0.0.1:8080 \
  --funnel 10000=http://127.0.0.1:9000

# Optional Exit Node and HTTP proxy.
./portable-ts run --exit-node NODE_STABLE_ID --http-proxy 127.0.0.1:8080

# Expose the local OpenSSH backend through the Tailnet listener.
./portable-ts run --ssh-addr :22 --ssh-backend 127.0.0.1:2222

# Install the isolated OpenSSH backend (requires root; does not start it).
sudo ./scripts/install-openssh-backend.sh boxd

# Install the runtime binary into PATH and its systemd unit (does not start it).
sudo ./scripts/install-runtime.sh dist/portable-ts-linux-amd64 portable-true-vale

```

The runtime installer places `portable-ts` in `/usr/local/bin` and creates an unprivileged `portable-ts.service`; neither installer starts or enables services. Review `/etc/portable-ts/runtime.env`, then explicitly enable the services when ready. The default SSH listener is `:22` on the Tailscale userspace network and uses the OpenSSH backend at `127.0.0.1:2222`. Install and configure that backend separately with the supplied script; the script does not start or enable its systemd service and does not modify the host's existing `ssh.service` or masked `ssh.socket`. The Tailnet policy must permit TCP port 22 to the TSNet node. Once the node is enrolled and both services are active, use ordinary clients: `ssh boxd@<runtime-magicdns-name>`, `sftp boxd@<runtime-magicdns-name>`, or `scp file boxd@<runtime-magicdns-name>:/path/`. Set `--ssh-addr ''` to disable SSH. The OpenSSH backend is reachable only through the TSNet TCP listener, not from the host's public interfaces. The SOCKS5 proxy is enabled by default and prints a generated local credential at startup; use `--socks5=false` to disable it.

## Development

```sh
go test ./...
go vet ./...
```

The first build is intentionally large because Tailscale's userspace networking stack includes gVisor. Subsequent builds use the Go build cache.
