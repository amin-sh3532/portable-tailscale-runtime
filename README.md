# Portable Tailscale Runtime

A self-contained Linux launcher embedding the official upstream Tailscale daemon and CLI in one executable. It runs in userspace networking mode, so it does not need a TUN device, does not modify host routes, and can keep its identity and state separate from other Tailscale installations on the same host.

## Architecture decision

The runtime embeds the real upstream tailscaled and tailscale programs built from the pinned Tailscale source. It no longer reimplements Tailscale SSH with a TCP bridge. The public tsnet.Server.ListenSSH API enforces TCP ACLs but does not apply the tailnet SSH policy. The official daemon applies the control-plane SSH policy and is the correct implementation when Admin Console behavior must be authoritative.

## Features

- One portable executable containing official tailscaled and tailscale CLI.
- Official userspace networking: no TUN device and no host-route changes.
- Independent node identity, state directory, and LocalAPI socket.
- Interactive browser login or optional auth-key enrollment.
- Full upstream CLI passthrough: status, ip, ssh, set, funnel, serve, exit-node, ping, netcheck, and other commands in the pinned release.
- Tailscale SSH and SSH policy enforcement performed by the official daemon on the destination node.
- Node tags are supplied by the control plane and visible through official status APIs. This project does not hardcode or assign tag names.
- Optional localhost SOCKS5 and HTTP proxies, disabled by default to avoid port conflicts.
- Separate service state and socket, so an existing Tailscale installation can remain logged out and untouched.

## Security and policy model

The tailnet control plane remains the source of truth for tags, ACLs/grants, SSH policy, device approval, and Funnel policy. The launcher contains no tag identifiers and no local ACL policy. Assign tags in the Tailscale Admin Console. The official daemon receives the resulting node metadata from the control plane.

On a source node in userspace mode, use portable-ts ssh user@host; the official CLI creates the required userspace proxy connection. This command delegates the SSH protocol session to the host OpenSSH client, so the openssh-client package must be installed. Enabling the SSH server on this node is optional and is controlled through portable-ts set --ssh=true. It is not enabled by default. Assigning a node tag such as tag:co-admin does not by itself grant inbound Tailscale SSH access: the tailnet policy must also contain a matching SSH rule for the source, destination, and local login user. After enabling the server, inspect portable-ts status for control-plane health warnings; the message that no access controls allow anyone to access the device means the SSH policy still needs an administrator change.

State and extracted executables are stored under the configured state directory, which should remain private (0700). The systemd service runs as the dedicated unprivileged portable-ts user. If SSH server mode is enabled on this node, its local user mapping is limited by the daemon's privileges and the SSH policy.

## Build

Requires Go 1.27.4 or newer and network access to download the pinned upstream dependencies.

Run the validation suite and build both Linux architectures:

```bash
go test ./...
go test -race ./...
go test -tags ts_omit_unixsocketidentity ./...
go vet ./...
go vet -tags ts_omit_unixsocketidentity ./...
VERSION=v0.2.0 TAILSCALE_VERSION=v1.106.5 scripts/build-linux.sh
```

For production releases, push a stable `vX.Y.Z` tag. The stable-release workflow rebuilds, verifies, and attaches both architecture binaries, checksums, and license notices to the GitHub Release. Prerelease tags containing a hyphen are not published by that workflow.

The build script compiles upstream tailscaled and tailscale for each target, embeds them into portable-ts, and emits:
- dist/portable-ts-linux-amd64
- dist/portable-ts-linux-arm64
- dist/TAILSCALE-LICENSE
- dist/THIRD_PARTY_NOTICES.md
- dist/SHA256SUMS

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

## Restricted single-user environments (proot/containers)

Linux release binaries are built with upstream Tailscale's `ts_omit_unixsocketidentity` build tag. This disables LocalAPI peer-UID authorization, which otherwise assumes a privileged bootstrap step to configure an operator and can prevent an unprivileged proot process from configuring its own daemon. The runtime compensates by treating the LocalAPI socket as a same-user capability: the state directory is forced to mode `0700`, and upstream creates the LocalAPI socket with mode `0600`. Keep the state directory and socket inside a private per-user filesystem location. Any process running as the same OS user can control this isolated node; do not share that account with untrusted workloads. This does not grant host root, TUN, NET_ADMIN, or host-route access.

## Userspace-mode boundary

This profile does not create a host Tailscale network interface or install Tailscale IP routes into the host network namespace. Ordinary host applications do not automatically route through the tailnet; use the bundled CLI, or explicitly enable the optional SOCKS5/HTTP proxy for applications that support it. The upstream userspace engine does not install MagicDNS into the container's ordinary resolver, so applications using getaddrinfo/getent may resolve public ts.net edge addresses or fail to resolve tailnet names. The bundled Tailscale CLI resolves peer names from its network map.

SOCKS5 DNS modes must be distinguished: `socks5` resolves names on the client before sending traffic through the proxy, while `socks5h`/`--socks5-hostname` asks the proxy-side resolver to resolve them. In restricted userspace deployments, remote DNS can fail when the exit node has no upstream resolvers (for example, when another Tailscale daemon owns the host resolver). Verify the selected exit node's DNS path separately; do not treat successful SOCKS5 IP traffic as proof that remote DNS works.

The no-TUN boundary also applies to inbound packets for the node's Tailscale IP: they are not automatically delivered to the container's ordinary host network stack. In Altare proot, peer-to-node ICMP ping timed out while Tailscale TSMP and PeerAPI probes succeeded. Direct UDP is network-dependent: an earlier test established a direct WireGuard path, while a later retest remained on DERP even though both peers reported UDP=true. Treat CLI-level connectivity, PeerAPI/TSMP, host DNS, host-stack ICMP, and direct-vs-DERP path as separate capabilities. Some kernel-mode features and host DNS integration are not available in this portable profile.

Exit-node advertisement and selection are handled by the official Tailscale daemon. Because this profile has no TUN and does not install host routes, selecting an exit node does not redirect ordinary host traffic. Applications can use the optional SOCKS5/HTTP proxy instead. In the Altare test, SOCKS5 traffic selected `true-vale` as its exit node and exited with `true-vale`'s public IP (`67.213.121.191`), while ordinary host traffic continued to exit directly through Altare (`88.211.218.115`).

Tailscale SSH server mode is also supported by the upstream daemon. Network ACLs/grants and the separate SSH policy are both relevant: a TCP/22 grant does not imply that every Unix login name is permitted. In the Altare test, the `root` login was permitted while `container` and `nobody` were denied by the tailnet SSH policy.

Restricted proot environments may deny the privileged SO_RCVBUFFORCE/SO_SNDBUFFORCE socket options. Upstream Tailscale then falls back to ordinary SO_RCVBUF/SO_SNDBUF, which the kernel caps at net.core.rmem_max/net.core.wmem_max and can reduce throughput. On the tested Altare environment, both max values are 212992 bytes and ss reports 425984-byte receive/send socket buffers after Linux buffer accounting. The doctor command reports the available rmem/wmem sysctl values and warns when the kernel buffer ceilings are below Tailscale's 7 MiB request; it does not try to change host sysctls. If the environment has no externally usable IPv6 route, the node remains IPv4-capable and can use DERP. Missing TUN/TPM devices and fake-router warnings are expected in this no-TUN userspace profile and do not alone indicate that the node failed to start.

The doctor command queries live LocalAPI status when the daemon is running. It reports node identity, assigned tags, Tailscale IPs, TUN mode, SSH server mode, and control-plane health warnings. It does not expose authentication URLs or keys. For a daemon using a non-default state directory or socket, pass the same paths with portable-ts doctor --state-dir PATH [--socket PATH]; if only --state-dir is supplied, the socket defaults to PATH/tailscaled.sock. PORTABLE_TS_STATE_DIR and PORTABLE_TS_SOCKET are also honored.

## Install as a service

Run sudo scripts/install-runtime.sh dist/portable-ts-linux-amd64 portable-altare. The installer creates the service but does not start or enable it. Review /etc/portable-ts/runtime.env first, then enable portable-ts.service.

The service uses a separate LocalAPI socket and state file; it does not connect to or alter another tailscaled instance.

## Development

Run go test ./... and go vet ./....

The portable wrapper is intentionally small. Networking, SSH protocol, ACL enforcement, Funnel, Serve, and the other supported Tailscale features remain upstream implementations rather than reimplementations in this repository. See [CHANGELOG.md](CHANGELOG.md) for release history and validation notes.

Altare application-DNS verification: an application using SOCKS5 remote-DNS mode (socks5h / --socks5-hostname) successfully resolved a tailnet MagicDNS hostname and reached the peer's Tailscale SSH endpoint. Applications that need MagicDNS can use SOCKS5h. The container's ordinary OS resolver remains separate and may still return public ts.net edge addresses because no-TUN mode does not install MagicDNS into the host/container resolver.
