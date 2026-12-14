# Engineering Roadmap

## Current prototype (0.1.0)

- Official TSNet v1.106.5 embedded in one Go executable.
- Rootless userspace node with persistent state.
- Tailscale identity SSH listener; shell, PTY, command and SFTP handler.
- Multi-port Funnel listeners sharing one node hostname.
- Per-runtime Exit Node selection.
- Loopback SOCKS5 and HTTP forward proxy.
- Direct UDP plus proxy-aware TCP system dials (HTTP CONNECT / SOCKS5).
- Static Linux AMD64 and ARM64 artifacts.

## Known gaps before calling this production-ready

1. TSNet `ListenSSH` explicitly enforces Tailnet TCP ACLs, not the Tailnet SSHPolicy. Investigate a safe policy adapter or clearly retain an application allowlist.
2. Test the complete enrollment, peer SSH, Funnel, and Exit Node flows on a disposable tailnet. Build success is not network validation.
3. Test DERP fallback through HTTP CONNECT and SOCKS5 in UDP-blocked and proxy-only environments.
4. Add robust signal forwarding, shell process lifecycle handling, SSH audit logs, configurable OS-user mapping, and SFTP confinement.
5. Add a local management socket/API for status and live changes without restarting the node.
6. Evaluate memory, CPU, binary size, startup latency, and connection reliability on Alpine, iSH, and representative sandbox runtimes.
7. Investigate Tailscale feature parity beyond SSH/Funnel/Exit Node: Taildrop, Serve, subnet routes, device posture, app connectors, and diagnostics. Include only features that can work without host privileges.
8. Define a reproducible update strategy for upstream Tailscale releases and security fixes.

## Design constraints

- Never require a host TUN interface for the restricted-mode profile.
- Never claim system-wide routing when only `tsnet.Server.Dial` is routed.
- Never expose local proxy listeners on non-loopback interfaces by default.
- Do not silently run SSH commands as a different OS user than the process identity.
