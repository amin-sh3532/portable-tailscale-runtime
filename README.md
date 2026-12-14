# Portable Tailscale Runtime

A single Go binary that embeds an official Tailscale userspace node for restricted Linux environments. The design avoids installing `tailscaled`, creating a system TUN device, changing host routes, or requiring root for the node itself.

> **Status: early prototype.** The current build is a functional integration prototype, not yet a full replacement for the official Tailscale client. Network enrollment and end-to-end SSH/Funnel/Exit Node behavior still require testing in a disposable tailnet.

## Current implementation

- Embedded `tailscale.com/tsnet` node (pinned by `go.mod` to the current upstream module version).
- Persistent node state in a user-selected directory.
- Auth-key enrollment or interactive login URL.
- Userspace TCP/IP networking; no TUN device is created.
- Tailscale-identity SSH listener using `tsnet.Server.ListenSSH`.
- Interactive shell, remote command execution, PTY resizing, and SFTP subsystem, running with the same OS identity as this process.
- Multiple Funnel listeners on one node/hostname: ports `443`, `8443`, and `10000`, each reverse-proxied to a configured HTTP(S) upstream.
- Exit Node selection for this runtime's `tsnet.Server.Dial` traffic.
- Built-in localhost SOCKS5 proxy and optional localhost HTTP forward proxy.
- `doctor` and `version` commands.

## Important security and parity notes

1. `tsnet.ListenSSH` authenticates the remote Tailscale peer identity, but the upstream API explicitly says it enforces Tailnet TCP ACLs, **not the Tailnet SSHPolicy**. This prototype can add a `--ssh-allow` login-name allowlist; it is not yet full `tailscale ssh` policy parity.
2. The SSH shell and SFTP run as the same local OS user as the runtime. No privilege escalation or user switching is implemented. Running the binary as root therefore grants root filesystem access to accepted SSH/SFTP users; avoid doing so unless intended.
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

# Restrict SSH sessions by Tailscale login name.
./portable-ts run --ssh-allow alice@example.com --ssh-allow bob@example.com
```

The default SSH listener is `:22` on the Tailscale userspace network. Set `--ssh-addr ''` to disable it. The SOCKS5 proxy is enabled by default and prints a generated local credential at startup; use `--socks5=false` to disable it.

## Development

```sh
go test ./...
go vet ./...
```

The first build is intentionally large because Tailscale's userspace networking stack includes gVisor. Subsequent builds use the Go build cache.
