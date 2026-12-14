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
