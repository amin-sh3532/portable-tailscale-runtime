# Engineering Status

## Release status

- Last published Portable release: `v0.2.0`, embedding upstream Tailscale `v1.106.5`.
- Next Stable release: `v0.3.0-ts1.106.6` (Portable Runtime `0.3.0`, upstream Tailscale `1.106.6`). The tag and GitHub Release have not yet been created or published.

The next Stable release packages the official Tailscale `v1.106.6` daemon and CLI in a portable Linux launcher under the independent Portable Runtime version `0.3.0`.

### Architecture

- Official upstream `tailscaled` and `tailscale` are embedded for Linux AMD64 and ARM64.
- The daemon runs in userspace networking mode; no TUN device, `NET_ADMIN`, or host-route changes are required.
- Node identity is persisted in `<state-dir>/tailscaled.state`.
- Extracted upstream binaries are versioned separately under `<state-dir>/bin/<upstream-version>/<architecture>`.
- The LocalAPI socket is isolated and private.
- Tags, ACLs/grants, SSH policy, device approval, and Funnel policy remain controlled by the tailnet control plane.

### Lifecycle and identity contract

- A normal stop sends SIGTERM to the embedded daemon and does not log out or delete node state.
- Restarting with the same state directory reuses the same Tailscale state database.
- Upgrading or rolling back the wrapper/upstream binaries must keep the configured state directory unchanged. The state-file path is deliberately not versioned with the extracted binaries.
- Do not copy a live node state directory and run both copies concurrently; that can create competing sessions for the same node identity.
- A live restart/identity check was previously completed on Altare using the RC3 versioned build: hostname, DNS name, tags, SSH-server preference, and Exit Node advertisement persisted across repeated restarts. The release qualification adds unit coverage for the version-independent state path and startup/shutdown primitives.
- SSH bidirectional command execution and Exit Node application-level egress were validated in prior field tests. They are not pending release gates.

### Automated release gates

The stable release workflow performs:

1. Unit tests, race tests, restricted-runtime build-tag tests, and static analysis.
2. Linux AMD64 and ARM64 builds from the pinned upstream Tailscale source.
3. Embedded CLI version, doctor, and license smoke tests.
4. SHA256 verification for all release assets.
5. Publication of architecture-specific binaries, checksum manifest, upstream license, and third-party notices.

### Field validation record

- Altare restricted-proot startup succeeded in userspace mode without TUN or host-route changes.
- Tailscale SSH was exercised bidirectionally between portable nodes; Botkeep-to-Altare root login also succeeded under the configured SSH policy.
- Altare advertised and Android selected it as an Exit Node; the user confirmed working traffic and performance.
- Funnel services for OFM, LangBot, and AstrBot were verified active on Altare. Their post-host-reboot autostart was not re-tested in this release run; no production restart or reboot was performed.
- Direct UDP is environment-dependent. DERP-only paths were observed in some fresh-node tests despite UDP availability; DERP fallback remains supported.
- MagicDNS does not automatically alter the ordinary OS resolver in no-TUN mode. SOCKS5 local DNS and remote DNS must be validated independently.
- Restricted proot may deny privileged UDP socket-buffer tuning; upstream falls back to kernel limits.

### Explicit boundaries

- Userspace Exit Node selection does not create host-wide VPN routing. Use the optional SOCKS5/HTTP proxy for applications that support it.
- A successful ping, status response, or build does not prove SSH policy, Exit Node egress, OS DNS integration, or direct UDP.
- Never reuse a production state directory for a concurrent test daemon.
- Never change production node state, Funnel configuration, or startup services as part of CI/release publication.
