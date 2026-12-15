# Changelog

All notable changes to Portable Tailscale Runtime are documented here.

## [Unreleased]

## [0.3.0-ts1.106.6] - 2026-12-15

### Upstream

- Pin the embedded daemon and CLI to upstream Tailscale `v1.106.6`. This release removes a false-positive `magicsock-receive-func-error` health warning on IPv4-only networks when IPv6 UDP reads return `EHOSTUNREACH`; read errors remain logged and paced.

### Added

- Peer-credential Linux artifacts alongside the existing single-user compatibility profile, for per-UID LocalAPI authorization and optional operator users.
- Build profile reporting in the version and doctor commands.
- Linux parent-death signaling for spawned daemon and CLI subprocesses, preventing orphan processes if the portable-ts supervisor is killed unexpectedly.
- Retain github.com/pkg/sftp v1.13.13 for the embedded SSH/SFTP server to include the fix for GO-2026-7077; this intentionally overrides upstream Tailscale 1.106.6's vulnerable v1.13.11 pin.
- Add an opt-in `--peerapi-dns-resolvers` fallback for public PeerAPI DNS queries when the system stub resolver points back to Tailscale and no configured tailnet global or matching split-DNS route exists.

### Changed

- The build workflow now verifies and publishes both profiles for Linux AMD64 and ARM64. Unsuffixed artifact names remain the single-user/PRoot compatibility profile; `-peercred` artifacts use upstream Unix socket identity.
- Documented that operator users can write preferences but do not receive root-only local-admin capabilities.
- Preserve configured global and split-DNS routing ahead of the optional PeerAPI resolver fallback; leave host and tailnet DNS configuration unchanged.

## [0.2.0] - 2026-12-14

### Highlights

- First stable release of the portable Linux runtime, embedding the official Tailscale daemon and CLI rather than reimplementing networking or SSH policy.
- Linux AMD64 and ARM64 release binaries, built from pinned Tailscale `v1.106.5`.
- Userspace networking profile that does not require TUN, `NET_ADMIN`, or host-route modification.
- Persistent, isolated node state and a private LocalAPI socket, allowing the portable runtime to coexist with another Tailscale installation on the same host.
- Full upstream CLI passthrough for SSH, Funnel, Serve, Exit Node, status, diagnostics, and other upstream commands.

### Added

- Reproducible tagged-release workflow that runs tests and static analysis, builds both architectures, verifies checksums and embedded CLI metadata, and publishes versioned GitHub release assets.
- Lifecycle regression coverage for daemon socket readiness, early daemon exit, startup timeout, embedded binary installation, digest repair, and temporary auth-key handling.
- Explicit persistent-state path contract: the node state file remains independent of the embedded upstream binary version so upgrades and rollbacks reuse the same identity database when the configured state directory is preserved.
- SHA256 manifest, bundled upstream license, and third-party notices for release artifacts.
- Runtime diagnostics for live node identity, Tailscale IPs, control-plane tags, SSH server preference, relay, health warnings, and constrained UDP socket-buffer limits.
- Support for custom state and LocalAPI socket paths in diagnostics.

### Changed

- Tailscale SSH client and server behavior is delegated to the official upstream CLI and daemon, including control-plane SSH policy enforcement.
- Explicitly configured hostnames are reapplied to an already-enrolled node without discarding its existing preferences.
- Embedded binaries are installed under an upstream-version and architecture-specific subdirectory; the persistent node state remains in the configured state directory.
- Linux release builds use the upstream `ts_omit_unixsocketidentity` build profile for restricted single-user proot/container environments. The private state directory and LocalAPI socket remain same-user capabilities and must not be shared with untrusted processes.

### Security

- Auth keys are accepted through `TS_AUTHKEY`, removed from the wrapper process environment before the daemon starts, written to a mode-`0600` temporary file for upstream enrollment, and removed after the enrollment command completes.
- State directories and extracted executable directories are private (`0700`); the LocalAPI socket is created by upstream with restrictive permissions.
- No credentials, tag names, ACL rules, or SSH policy are embedded in the binary.

### Validation

- `go test ./...`, `go test -race ./...`, shuffled repeated tests, restricted-runtime build-tag tests, and `go vet` checks.
- Linux AMD64 and ARM64 cross-builds, embedded CLI version/license smoke checks, and SHA256 verification.
- Field validation on restricted proot and ordinary Linux environments, including userspace startup, independent LocalAPI sockets, SSH policy enforcement, Exit Node discovery and application-level SOCKS egress, Funnel, and restart identity persistence.
- SSH and identity persistence had prior live field validation, including repeated Altare daemon restarts with the same node identity. A full host reboot and post-reboot Funnel/service autostart were not re-tested in this release run to avoid disrupting the production node. The release does not claim that every network path is direct UDP; DERP remains a supported fallback.

### Known limitations

- Userspace mode does not create a host TUN interface, install host routes, or transparently route ordinary host traffic through an Exit Node.
- MagicDNS is not installed into the container/host OS resolver. Applications must use the bundled CLI or a configured proxy path.
- SOCKS5 local-DNS and SOCKS5 remote-DNS are separate paths; remote DNS depends on the selected exit node having usable upstream resolvers.
- Direct UDP connectivity depends on the host network and NAT/firewall environment; DERP fallback is expected and supported.
- Restricted proot environments may deny privileged UDP socket-buffer tuning, reducing throughput to kernel-configured limits.
- Host-stack ICMP and inbound traffic to the Tailscale IP are not guaranteed in no-TUN mode.
