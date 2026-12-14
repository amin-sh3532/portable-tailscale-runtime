# Engineering Roadmap

## Architecture (0.2.0-rc line)

- Embed official upstream tailscaled and tailscale binaries, built from pinned Tailscale source.
- Run the daemon in userspace networking mode with an independent state directory and LocalAPI socket.
- Keep host TUN devices and host route changes out of the portable profile.
- Delegate ACLs, grants, SSH policy, node tags, Funnel policy, and device approval to the tailnet control plane and official daemon.
- Expose the full upstream CLI through the portable-ts launcher.
- Keep optional SOCKS5 and HTTP proxy listeners disabled by default to avoid conflicts with existing Tailscale processes.
- Build Linux AMD64 and ARM64 artifacts with embedded upstream binaries and SHA256 checksums.

## Validation gates before release

1. Build and test both architectures from the pinned upstream source.
2. Verify embedded daemon and CLI versions match the pinned Tailscale version.
3. Verify isolated LocalAPI socket and state directory; do not touch any pre-existing tailscaled process or state.
4. Verify userspace mode starts without creating a TUN interface or changing host routes.
5. Enroll a disposable or explicitly approved node and confirm Admin Console-assigned tags appear in official status output.
6. From a node carrying the Admin Console-assigned source tag, connect to a destination carrying the Admin Console-assigned SSH tag using portable-ts ssh.
7. Verify both TCP grants and SSH policy are enforced by the destination's official Tailscale daemon. Test permitted and denied source identities.
8. Verify Funnel, Serve, and Exit Node features through the upstream CLI where environment and tailnet policy permit.
9. Record RAM, CPU, binary size, startup time, and DERP/direct connectivity on Altare and botkeep.
10. Publish a GitHub pre-release only after the user explicitly approves publication.

## Deliberate constraints

- Do not hardcode tag names, ACL rules, SSH policy, or identity decisions.
- Do not silently join an existing logged-out Tailscale installation or reuse its state.
- Do not claim kernel-mode VPN routing in userspace mode.
- Do not enable Tailscale SSH server mode unless explicitly configured.
- Do not claim end-to-end ACL or SSH-policy validation from build success alone.

## Altare proot field validation (2026-12-14)

- Used the reusable `TS_TEST_TOKEN` from Sigillo Dev. Two isolated nodes (`altare-2` and `altare-3`) enrolled without a browser login and received `tag:co-admin`, `tag:ssh`, and `tag:exit` from the control plane.
- Both nodes reached `Running` in userspace mode without TUN or host-route changes. The expected no-TUN fake-router and missing-TPM warnings appeared. UDP socket force-buffer options were denied and upstream fell back to the kernel limits (`rmem_max`/`wmem_max` 212992 bytes).
- Tailscale SSH client operation from Altare to `true-vale` succeeded. From the co-admin test node, SSH to `altare-2` succeeded as `root`; `container` and `nobody` were denied by the configured SSH policy. A source node without the matching SSH source identity timed out; do not treat a TCP/22 network grant as proof of SSH-policy permission.
- `altare-2` advertised itself as an exit node. A test client selected `true-vale` as its exit node and used the optional SOCKS5 listener; SOCKS egress returned `67.213.121.191`, while ordinary host egress remained `88.211.218.115`. This confirms application-level proxy routing without installing host routes.
- Both ends reported UDP available and IPv4 endpoints, but the latest Altare-to-true-vale probes remained on DERP; 20 pings in each direction between fresh nodes ended with `direct connection not established` and empty `CurAddr`. The earlier direct route between prior node identities had been confirmed, so GitHub issue #11 was reopened with this fresh-enrollment regression evidence. IPv6 had no externally usable route. Keep DERP fallback as a supported path and treat direct connectivity as environment-dependent.
- Restarting an enrolled daemon preserved its node state, tags, SSH-server preference, and exit-node advertisement. It exposed issue #16: the wrapper did not reapply an explicitly supplied hostname on an existing state, and the node reverted to the container's generated hostname. The hostname reapplication fix and regression tests are in PR #15. A versioned `v0.2.0-rc.3` build passed restart tests on both Altare and true-vale: explicit `--hostname` restored `true-vale-rc3` after the stored name was changed to `true-vale-temp`, and a subsequent restart without `--hostname` preserved the configured name. `altare-2` also retained its hostname, DNS name, tags, SSH-server setting, and exit-node advertisement.
- The existing `ofm-funnel` process and port 42690 remained healthy and untouched throughout testing.

## Cross-runtime interoperability matrix (required release gate)

Every feature must be validated in both directions and across the portable runtime and the official Tailscale client/daemon. A successful build, login, ping, or LocalAPI status alone is not feature validation.

### SSH

- Portable client -> portable SSH server, with an allowed source/destination/user policy.
- Portable client -> official SSH server.
- Official client -> portable SSH server.
- Official client -> official SSH server as a baseline.
- Verify both server advertisement (`RunSSH`, SSH host keys/capability, health) and actual remote command execution; test denied policy separately and confirm it is denied rather than hanging indefinitely.
- Verify userspace client mode uses the upstream `tailscale ssh` proxy path and that the host OpenSSH client dependency is documented.

### Exit Node

- Verify an advertising node reports `Self.ExitNodeOption=true` and appears as an available peer to both portable and official clients.
- Verify an advertising node cannot simultaneously select another exit node; test both transitions (advertise -> consume and consume -> advertise) after clearing the conflicting preference.
- Verify consumer `ExitNodeStatus` identifies the selected node and is online.
- Verify actual egress through SOCKS5 by comparing direct and proxied public IPs, not just preference state.
- Test remote DNS (`socks5h` / `--socks5-hostname`) separately from client-side DNS (`socks5` / `--socks5`); record resolver source and failures.
- In userspace mode, assert that host routes remain unchanged. Never describe a userspace SOCKS proxy as a host-wide kernel VPN.

### Official-client/daemon interoperability

- Test official Tailscale CLI against a portable node and portable CLI against an official node.
- Test older and current upstream versions where available; compare status fields, peer capabilities, SSH, exit-node discovery/selection, PeerAPI, and DNS behavior.
- Keep each daemon on an independent state directory and LocalAPI socket; do not attach a test CLI to or mutate a production socket unintentionally.
- Validate tags and ACLs as control-plane results; never infer permission from a tag alone.

### Other upstream features and network behavior

- Exercise `serve`, `funnel`, `status`, `ip`, `tags`, `ping`, `netcheck`, `exit-node`, and optional SOCKS5/HTTP proxy commands through the embedded official CLI.
- Validate PeerAPI/TSMP separately from host-stack ICMP, MagicDNS OS resolver integration, and application traffic.
- Test IPv4, IPv6 availability, direct UDP and DERP fallback, and restart persistence independently.
- Keep no-TUN boundaries explicit: no TUN creation, no host-route/DNS mutation by the isolated runtime, and no claim of host-wide routing.

### Current live-test observations (2026-12-14)

- SSH command execution succeeded portable -> portable in both directions between `altare-2` and `true-vale-rc3`.
- `true-vale-rc3` advertised itself as an exit node and `altare-3` discovered it. Exit-node consumption showed an online `ExitNodeStatus`.
- Actual egress through `true-vale-rc3` succeeded. An initial SOCKS5 remote-DNS request failed with `SERVFAIL`/no-upstream-resolver diagnostics, but a controlled retest with `CorpDNS=true` returned HTTP 200 for `api.ipify.org`, `www.iana.org`, `one.one.one.one`, and `www.cloudflare.com`, all through the exit node. Issue #17 was closed as not reproducible; retain separate remote-DNS validation because resolver propagation can be transient.
- The reverse exit-node path (`true-vale-rc3` consuming `altare-2`) succeeded with SOCKS5 remote DNS and returned Altare's public IP.
- The versioned `v0.2.0-rc.3` build was produced for Linux/amd64 and Linux/arm64; SHA256 checks passed for all artifacts. The amd64 binary ran on true-vale; the arm64 binary was verified as AArch64 but was not executed on this amd64 host.
- Uncached `go test ./...`, `go vet ./...`, and both commands with `-tags ts_omit_unixsocketidentity` passed. The versioned binary reported `portable-ts v0.2.0-rc.3 (Tailscale 1.106.5)`; embedded CLI reported `1.106.5`, and live Hostinfo contained `IPNVersion: 1.106.5` without `ERR-BuildInfo`.
- The versioned runtime restarted with both SOCKS5 (`127.0.0.1:1080`) and HTTP proxy (`127.0.0.1:8080`) listeners. SOCKS5 and HTTP proxy requests succeeded; direct and proxied egress were checked, and host routes remained unchanged.
- Portable client -> official `true-vale` Tailscale SSH server succeeded. The official Tailscale CLI v1.104.7, pointed at the portable v1.106.5 LocalAPI socket, successfully read status, listed exit nodes, and opened SSH sessions to both official and portable SSH servers; it emitted the expected client/server version mismatch warning. The same older CLI disabled exit-node advertisement, selected `altare-2`, verified `ExitNodeStatus.Online=true`, and routed SOCKS5 egress through Altare (`88.211.218.115`), then restored exit-node advertisement. The existing official daemon's own client identity has only `tag:exit` and `tag:ssh`, not `tag:co-admin`; its attempt to SSH to `altare-2` timed out under the current ACL. A separate official Tailscale daemon v1.104.7 was then launched with its own state directory and LocalAPI socket, enrolled as `true-vale-official-rc3` with `tag:co-admin`, `tag:exit`, and `tag:ssh`, and used as an independent client to connect to the portable `true-vale-rc3` SSH server. The remote `root` command returned the expected hostname and Linux kernel information, completing the official-daemon -> portable-server SSH direction. The isolated official daemon was logged out, stopped, and its temporary state directory removed after the test.
- Tailscale Serve configured successfully on `true-vale-rc3`, and its HTTPS certificate was issued. Peer access to TCP/443 was denied by the current tailnet filter (`no rules matched`) from both tested source nodes, so the Serve configuration was reset after confirming the policy boundary. No Funnel was enabled; public exposure requires separate explicit authorization. Existing OFM Funnel remained untouched.
- These live tests used the versioned `v0.2.0-rc.3` build with embedded Tailscale `1.106.5`.
