# Portable Tailscale Runtime

A self-contained Linux launcher embedding the official upstream Tailscale daemon and CLI in one executable. It runs in userspace networking mode, so it does not need a TUN device, does not modify host routes, and can keep its identity and state separate from other Tailscale installations on the same host.

## Architecture decision

The runtime embeds the real upstream tailscaled and tailscale programs built from the pinned Tailscale source. It no longer reimplements Tailscale SSH with a TCP bridge. The public tsnet.Server.ListenSSH API enforces TCP ACLs but does not apply the tailnet SSH policy. The official daemon applies the control-plane SSH policy and is the correct implementation when Admin Console behavior must be authoritative.

## Features

- One portable executable containing official tailscaled and tailscale CLI.
- Official userspace networking: no TUN device and no host-route changes.
- Independent node identity, state directory, and LocalAPI socket.
- Interactive browser login or optional auth-key enrollment.
- Upstream CLI passthrough for supported LocalAPI commands: status, ip, ssh, set, funnel, serve, exit-node, ping, netcheck, and others. Upstream update and experimental appliance-flashing/VM-provisioning commands are deliberately omitted in Portable mode.
- Tailscale SSH and SSH policy enforcement performed by the official daemon on the destination node.
- Node tags are supplied by the control plane and visible through official status APIs. This project does not hardcode or assign tag names.
- Optional localhost SOCKS5 and HTTP proxies, disabled by default to avoid port conflicts.
- Separate service state and socket, so an existing Tailscale installation can remain logged out and untouched.

## Security and policy model

The tailnet control plane remains the source of truth for tags, ACLs/grants, SSH policy, device approval, and Funnel policy. The launcher contains no tag identifiers and no local ACL policy. Assign tags in the Tailscale Admin Console. The official daemon receives the resulting node metadata from the control plane.

On a source node in userspace mode, use portable-ts ssh user@host; the official CLI creates the required userspace proxy connection. This command delegates the SSH protocol session to the host OpenSSH client, so the openssh-client package must be installed. Enabling the SSH server on this node is optional and is controlled through portable-ts set --ssh=true. It is not enabled by default. Assigning a node tag such as tag:co-admin does not by itself grant inbound Tailscale SSH access: the tailnet policy must also contain a matching SSH rule for the source, destination, and local login user. After enabling the server, inspect portable-ts status for control-plane health warnings; the message that no access controls allow anyone to access the device means the SSH policy still needs an administrator change.

State and extracted executables are stored under the configured state directory, which should remain private (0700). The systemd service runs as the dedicated unprivileged portable-ts user. If SSH server mode is enabled under the peercred profile, inbound Tailscale SSH can run sessions only as the same UID as the daemon; it cannot switch to root or another account. The tailnet SSH policy must explicitly permit that service account as the destination login user. A policy that permits only root will not provide inbound SSH access to an unprivileged peercred node. The wrapper sets a Linux parent-death signal on spawned child processes (the embedded daemon and CLI commands): if the supervisor is killed unexpectedly, its children receive SIGTERM instead of surviving as orphan processes.

Ghost Profile physical validation, exact test artifact hashes, resource samples, and compatibility boundaries are recorded in [docs/ghost-profile-validation.md](docs/ghost-profile-validation.md).

Portable updates are delivered as complete, verified Portable release artifacts—not through portable-ts update or Tailscale's background updater. See [docs/portable-updates.md](docs/portable-updates.md).

## Build

Requires Go 1.27.4 or newer and network access to download the pinned upstream dependencies.

Run the validation suite and build both Linux architectures:

```bash
go test ./...
go test -race ./...
go test -tags ts_omit_unixsocketidentity ./...
go test -tags ts_omit_clientupdate,ts_omit_flashappliance ./...
go test -tags ts_omit_unixsocketidentity,ts_omit_clientupdate,ts_omit_flashappliance ./...
go vet ./...
go vet -tags ts_omit_unixsocketidentity ./...
go vet -tags ts_omit_clientupdate,ts_omit_flashappliance ./...
go vet -tags ts_omit_unixsocketidentity,ts_omit_clientupdate,ts_omit_flashappliance ./...
VERSION=v0.3.0-ts1.106.6 TAILSCALE_VERSION=v1.106.6 scripts/build-linux.sh
```

For production releases, use `v<portable-version>-ts<tailscale-version>` (for example `v0.3.0-ts1.106.6`). The product version is independent; the workflow extracts the embedded Tailscale version from the tag and verifies it against `go.mod` before building. A tag in this project format is published as a Stable GitHub Release (`prerelease: false`) even though the hyphenated tag is syntactically a SemVer prerelease identifier. The workflow rebuilds, verifies, and attaches both profiles for both architectures, checksums, and license notices.

The build script compiles upstream tailscaled and tailscale for each target, embeds them into portable-ts, and emits two profiles for each architecture:
- dist/portable-ts-linux-amd64 and dist/portable-ts-linux-arm64 — single-user compatibility profile.
- dist/portable-ts-linux-amd64-peercred and dist/portable-ts-linux-arm64-peercred — upstream Unix socket peer-credential profile.
- dist/TAILSCALE-LICENSE, dist/THIRD_PARTY_NOTICES.md, and dist/SHA256SUMS.

The version and doctor commands report the embedded build profile. The unsuffixed artifact names are retained for compatibility with v0.2.0.

The embedded binaries are generated build artifacts and are not committed to the repository.

## Usage

First run: portable-ts run --hostname portable-altare

The daemon starts in userspace mode. If the node is not enrolled, the official CLI prints a login URL. Approve the device in the browser and, if enabled for the tailnet, approve the new device in the Admin Console. The runtime persists its identity and does not log out when stopped.

Useful commands:
- portable-ts status
- portable-ts status --json
- portable-ts tags (read self tags from the live control-plane status)
- portable-ts ip
- portable-ts ssh boxd@true-vale
- portable-ts ping true-vale
- portable-ts netcheck
- portable-ts set --ssh=true
- portable-ts funnel --help
- portable-ts serve --help
- portable-ts exit-node list

To use a separate state directory or socket, set PORTABLE_TS_STATE_DIR and PORTABLE_TS_SOCKET in the environment.

## Runtime environment and credential handling

`portable-ts run` re-executes itself once with a filtered environment before starting the daemon. The long-running supervisor and `tailscaled` receive only documented runtime settings (such as PATH/HOME, locale, proxy configuration, `TS_LOGS_DIR`, and non-secret `TS_DEBUG_*` knobs); unrelated project variables and ambient API tokens from Sigillo or the calling shell are not inherited. The daemon does not receive `SSH_AUTH_SOCK`; that variable is retained only for short-lived CLI subprocesses that may need the user's SSH agent.

`TS_AUTHKEY`, when supplied for first enrollment or machine-auth recovery, is moved across the re-exec boundary through a mode-0600 temporary file. The wrapper reads and removes that file before starting `tailscaled`, then passes the key only to the one-shot `tailscale up` CLI through its own mode-0600 temporary file. The key is not kept in the wrapper or daemon environment. `PORTABLE_TS_OPERATOR` is read by the wrapper as non-secret configuration and is not passed to `tailscaled`.

Proxy environment variables are deliberately preserved because they may be required to reach the control plane. Treat any credentials embedded in proxy URLs as runtime credentials; do not put unrelated API tokens or project secrets in proxy variables.

## Linux build profiles

### Peer-credential profile (recommended for ordinary Linux)

Use the `-peercred` artifact on ordinary Linux hosts. It keeps upstream Unix socket peer-UID/PID identity enabled. A non-root daemon owner can operate its own node; an explicitly configured operator can write preferences with `portable-ts set --operator=USERNAME`; other local UIDs are read-only. The operator role is not local-admin. Root-only LocalAPI operations, including serving filesystem paths or Unix sockets, remain restricted to root. The default systemd service runs as the dedicated `portable-ts` user, which can manage its own daemon without granting other UIDs write access.

Configure a persistent operator in `/etc/portable-ts/runtime.env` before starting the systemd service:

```sh
PORTABLE_TS_OPERATOR=USERNAME
```

For a manually launched runtime, pass `--operator=USERNAME` to `portable-ts run`. The runtime also supports `portable-ts set --operator=USERNAME` for an immediate preference change; use the environment variable or run flag as the durable source of truth so the operator is reapplied if the service has to recover through `tailscale up` while logged out or awaiting machine approval.

For the systemd service installed by this repository, add the operator to the service's dedicated group so it can traverse the `0750` runtime directory, then start a fresh login session to pick up the supplementary group:

```sh
sudo usermod -aG portable-ts USERNAME
```

The operator then uses the same `portable-ts` binary and the service socket. Its own private default state/cache directory is used only to extract the embedded CLI; do not point `PORTABLE_TS_STATE_DIR` at the daemon's private state directory:

```sh
PORTABLE_TS_SOCKET=/run/portable-ts/tailscaled.sock portable-ts set --accept-dns=false
```

If the daemon uses a custom socket path, substitute that path. Keep the socket parent restricted to the daemon owner and an explicitly shared group (the service uses mode `0750` and group `portable-ts`); do not make it world-traversable merely to enable operator access. The socket itself uses upstream peer-credential permissions. Keep the daemon's state directory private (0700). Members of the shared group can connect/read status, but only the configured operator UID and daemon owner can perform ordinary writes. Operators cannot serve filesystem paths or Unix sockets; those operations remain root-only.

### Single-user compatibility profile (PRoot/restricted containers)

The unsuffixed artifacts retain upstream's `ts_omit_unixsocketidentity` build tag. Use them only when the environment's kernel UID mapping prevents the daemon from recognizing its own LocalAPI peer identity, as in the tested Altare PRoot environment (namespace UID 0, kernel peer UID 988). This profile disables per-UID LocalAPI authorization and treats the socket as a same-user capability: the state directory is forced to mode 0700 and the LocalAPI socket is created with mode 0600. Any process running as the same OS user can control this isolated node; do not share that account with untrusted workloads. This does not grant host root, TUN, NET_ADMIN, or host-route access.

Do not use the single-user profile as a substitute for multi-user authorization on a normal Linux host. Conversely, do not assume the peer-credential profile will bootstrap correctly inside PRoot when namespace and kernel UIDs differ.

## Userspace-mode boundary

This profile does not create a host Tailscale network interface or install Tailscale IP routes into the host network namespace. Ordinary host applications do not automatically route through the tailnet; use the bundled CLI, or explicitly enable the optional SOCKS5/HTTP proxy for applications that support it. The upstream userspace engine does not install MagicDNS into the container's ordinary resolver, so applications using getaddrinfo/getent may resolve public ts.net edge addresses or fail to resolve tailnet names. The bundled Tailscale CLI can resolve peer names from its LocalAPI network map (use the short MagicDNS hostname or the exact FQDN with its trailing dot); this does not mean the ordinary OS resolver can resolve the same name.

SOCKS5 DNS modes must be distinguished: `socks5` resolves names on the client before sending traffic through the proxy, while `socks5h`/`--socks5-hostname` asks the proxy-side resolver to resolve them. In restricted userspace deployments, remote DNS can fail when the exit node has no upstream resolvers (for example, when another Tailscale daemon owns the host resolver). Verify the selected exit node's DNS path separately; do not treat successful SOCKS5 IP traffic as proof that remote DNS works.

### Optional PeerAPI public-DNS fallback

On Linux, an Exit Node runtime can be started with `--peerapi-dns-resolvers=1.1.1.1,1.0.0.1` to provide an explicit per-runtime upstream for public DNS queries received through PeerAPI. Accepts one to four comma-separated IPv4 or IPv6 address literals; DNS port 53 is used. The option is disabled by default.

The fallback is used only when the daemon's system stub resolver points back to Tailscale (`100.100.100.100` / its IPv6 service address), and the queried name has no matching configured tailnet DNS route. A configured global resolver or matching split-DNS route always takes precedence, including intentionally resolver-less routes. If the system resolver points to another address, upstream behavior is unchanged. The option does not edit `/etc/resolv.conf`, host DNS, tailnet-wide DNS settings, or routes. Do not configure Tailscale's own service IP as an upstream.

The no-TUN boundary also applies to inbound packets for the node's Tailscale IP: they are not automatically delivered to the container's ordinary host network stack. In Altare proot, peer-to-node ICMP ping timed out while Tailscale TSMP and PeerAPI probes succeeded. Direct UDP is network-dependent: an earlier test established a direct WireGuard path, while a later retest remained on DERP even though both peers reported UDP=true. Treat CLI-level connectivity, PeerAPI/TSMP, host DNS, host-stack ICMP, and direct-vs-DERP path as separate capabilities. Some kernel-mode features and host DNS integration are not available in this portable profile.

Exit-node advertisement and selection are handled by the official Tailscale daemon. Because this profile has no TUN and does not install host routes, selecting an exit node does not redirect ordinary host traffic. Applications can use the optional SOCKS5/HTTP proxy instead. In the Altare test, SOCKS5 traffic selected `true-vale` as its exit node and exited with `true-vale`'s public IP (`67.213.121.191`), while ordinary host traffic continued to exit directly through Altare (`88.211.218.115`).

Tailscale SSH server mode is also supported by the upstream daemon. Network ACLs/grants and the separate SSH policy are both relevant: a TCP/22 grant does not imply that every Unix login name is permitted. In the Altare test, the `root` login was permitted while `container` and `nobody` were denied by the tailnet SSH policy.

Restricted proot environments may deny the privileged SO_RCVBUFFORCE/SO_SNDBUFFORCE socket options. Upstream Tailscale then falls back to ordinary SO_RCVBUF/SO_SNDBUF, which the kernel caps at net.core.rmem_max/net.core.wmem_max and can reduce throughput. On the tested Altare environment, both max values are 212992 bytes and ss reports 425984-byte receive/send socket buffers after Linux buffer accounting. The doctor command reports the available rmem/wmem sysctl values and warns when the kernel buffer ceilings are below Tailscale's 7 MiB request; it does not try to change host sysctls. If the environment has no externally usable IPv6 route, the node remains IPv4-capable and can use DERP. Missing TUN/TPM devices and fake-router warnings are expected in this no-TUN userspace profile and do not alone indicate that the node failed to start.

The doctor command queries live LocalAPI status when the daemon is running. It reports node identity, assigned tags, Tailscale IPs, TUN mode, SSH server mode, and control-plane health warnings. It does not expose authentication URLs or keys. For a daemon using a non-default state directory or socket, pass the same paths with portable-ts doctor --state-dir PATH [--socket PATH]; if only --state-dir is supplied, the socket defaults to PATH/tailscaled.sock. PORTABLE_TS_STATE_DIR and PORTABLE_TS_SOCKET are also honored.

## Install as a service

For ordinary Linux, run sudo scripts/install-runtime.sh dist/portable-ts-linux-amd64-peercred portable-node. For PRoot environments with kernel UID translation, use the unsuffixed single-user artifact instead. The installer creates the service but does not start or enable it. Review /etc/portable-ts/runtime.env first, then enable portable-ts.service.

The service uses a separate LocalAPI socket and state file; it does not connect to or alter another tailscaled instance.

## Development

Run go test ./... and go vet ./....

The portable wrapper is intentionally small. Networking, SSH protocol, ACL enforcement, Funnel, Serve, and the other supported Tailscale features remain upstream implementations rather than reimplementations in this repository. See [CHANGELOG.md](CHANGELOG.md) for release history and validation notes.

The pinned Tailscale 1.106.6 PeerAPI DNS fallback is applied reproducibly to the Go module cache by `scripts/patch-tailscale-peerapi-dns.sh`; `scripts/build-linux.sh` runs this patch before building the embedded daemon. CI runs the same patch step before tests and builds. The patch fails closed if the expected upstream source block changes.

Altare application-DNS verification: an application using SOCKS5 remote-DNS mode (socks5h / --socks5-hostname) successfully resolved a tailnet MagicDNS hostname and reached the peer's Tailscale SSH endpoint. Applications that need MagicDNS can use SOCKS5h. The container's ordinary OS resolver remains separate and may still return public ts.net edge addresses because no-TUN mode does not install MagicDNS into the host/container resolver.
