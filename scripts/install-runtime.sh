#!/usr/bin/env bash
set -euo pipefail
usage() {
  echo "Usage: sudo $0 <portable-ts-linux-amd64-binary> [tailnet-hostname]" >&2
  echo "Installs the portable launcher and isolated userspace Tailscale service." >&2
}
if [[ ${EUID} -ne 0 ]]; then echo "Run as root." >&2; exit 1; fi
if [[ $# -lt 1 || $# -gt 2 ]]; then usage; exit 2; fi
BIN=$1
HOSTNAME=${2:-portable-$(hostname -s | tr '[:upper:]' '[:lower:]')}
if [[ ! -f $BIN || ! -x $BIN ]]; then echo "Binary not found or not executable: $BIN" >&2; exit 1; fi
if [[ ! $HOSTNAME =~ ^[a-zA-Z0-9][a-zA-Z0-9-]{0,62}$ ]]; then echo "Invalid Tailscale hostname: $HOSTNAME" >&2; exit 2; fi
if ! getent passwd portable-ts >/dev/null; then
  useradd --system --user-group --home-dir /var/lib/portable-ts --no-create-home --shell /usr/sbin/nologin portable-ts
fi
install -o root -g root -m 0755 "$BIN" /usr/local/bin/portable-ts
DOC_DIR=/usr/share/doc/portable-ts
install -d -o root -g root -m 0755 "$DOC_DIR"
BIN_DIR="$(cd "$(dirname "$BIN")" && pwd)"
for NOTICE in TAILSCALE-LICENSE THIRD_PARTY_NOTICES.md; do
  if [[ -f "$BIN_DIR/$NOTICE" ]]; then install -o root -g root -m 0644 "$BIN_DIR/$NOTICE" "$DOC_DIR/$NOTICE"; fi
done
install -d -o portable-ts -g portable-ts -m 0700 /var/lib/portable-ts
install -d -o root -g root -m 0755 /etc/portable-ts
if [[ ! -f /etc/portable-ts/runtime.env ]]; then
  cat > /etc/portable-ts/runtime.env <<ENV
PORTABLE_TS_HOSTNAME=${HOSTNAME}
# Optional: TS_AUTHKEY=... (stored only in this root-readable environment file).
# Optional: PORTABLE_TS_STATE_DIR=/var/lib/portable-ts
# Optional: PORTABLE_TS_SOCKET=/run/portable-ts/tailscaled.sock
# Peer-credential profile: set PORTABLE_TS_OPERATOR=USERNAME to persist the
# non-root LocalAPI operator across service restarts and login recovery.
ENV
fi
chown root:portable-ts /etc/portable-ts/runtime.env
chmod 0640 /etc/portable-ts/runtime.env
install -o root -g root -m 0644 deploy/portable-ts.service /etc/systemd/system/portable-ts.service
systemctl daemon-reload
cat <<EOF2
Portable Tailscale Runtime installed.
  Binary: /usr/local/bin/portable-ts
  Embedded: upstream tailscaled + tailscale CLI
  Networking: userspace (no TUN, no host route changes)
  Service: portable-ts.service (NOT enabled or started)
  Runtime user: portable-ts
  State: /var/lib/portable-ts
  LocalAPI socket: /run/portable-ts/tailscaled.sock
  Environment: /etc/portable-ts/runtime.env
  Notices: /usr/share/doc/portable-ts (when included beside the binary)

Review the hostname and optional auth key, then:
  systemctl enable --now portable-ts.service

Commands:
  portable-ts status
  portable-ts status --json
  portable-ts tags
  portable-ts ssh <user>@<host>
  portable-ts set --ssh=true
  portable-ts funnel --help

Tags, ACLs, SSH policy, and device approval remain controlled by the
Tailscale admin console. This installer does not assign any tags.
EOF2
