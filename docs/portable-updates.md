# Updating Portable Tailscale Runtime

Portable mode intentionally does not use the upstream Tailscale updater. The
upstream updater targets host package managers, extracted upstream binaries,
and/or the host's tailscaled service; those are not the Portable release
artifact or its service.

- The portable-ts update command is rejected with an explicit Portable-mode message.
- The embedded daemon and CLI are built with Tailscale's
  ts_omit_clientupdate build tag. Automatic-update capability is therefore
  unsupported and is not advertised by the daemon.
- The CLI is also built with ts_omit_flashappliance. This removes the
  experimental flash-appliance and pve-appliance commands, which can write
  raw disks or create VMs on a host and are outside the ordinary-user product.
  The build verifies that tailscale.com/clientupdate is absent from the final
  CLI dependency graph.
- No privileged updater, package-manager integration, or background Portable
  updater is provided.

## Supported release update procedure

1. Select the Portable release artifact matching Linux architecture and build
   profile. Use the unsuffixed artifact for single-user/PRoot compatibility
   or the -peercred artifact for upstream Unix-socket peer-credential
   authorization.
2. Download the artifact and the release's SHA256SUMS file from the same
   GitHub Release. Verify the checksum before installation with
   sha256sum --check SHA256SUMS (from the directory containing the checksum
   file and all listed assets, or verify the selected artifact's exact entry).
3. Review the release notes for state-format or compatibility requirements.
   Back up the current Portable executable, service definition, and the
   Portable state directory before changing versions. Do not reuse or migrate
   state across an architecture/profile/runtime transition unless the release
   notes explicitly say it is supported.
4. Stop only the Portable service using the service manager and installation
   procedure for that host. Do not stop or replace a separate system Tailscale
   installation.
5. Install the verified Portable wrapper artifact at the configured wrapper
   path, preserving its executable permissions and the existing service
   configuration. Do not replace the extracted tailscale/tailscaled payloads
   manually; they are integrity-checked and re-extracted from the wrapper as
   needed.
6. Start the Portable service and verify its version, profile, LocalAPI
   readiness, and node status using the host's documented service procedure.
7. Retain the previous wrapper and matching state backup until the new release
   is accepted. If rollback is required, restore the previous wrapper and its
   corresponding state backup together.

This procedure does not authorize a production cutover. Service-specific
migration, state conversion, or production rollback must be planned and
approved separately.
