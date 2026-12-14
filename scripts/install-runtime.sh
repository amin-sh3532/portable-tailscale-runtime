#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo "Usage: sudo $0 <portable-ts-linux-amd64-binary> [tailnet-hostname]" >&2
  echo "Installs /usr/local/bin/portable-ts and a systemd unit; does not start/enable it." >&2
}

if [[ ${EUID} -ne 0 ]]; then echo "Run as root." >&2; exit 1; fi
if [[ $# -lt 1 || $# -gt 2 ]]; then usage; exit 2; fi
BIN=$1
HOSTNAME=${2:-$(hostname -s)}
if [[ ! -f $BIN || ! -x $BIN ]]; then echo "Binary not found or not executable: $BIN" >&2; exit 1; fi
if [[ ! $HOSTNAME =~ ^[a-zA-Z0-9][a-zA-Z0-9-]{0,62}$ ]]; then echo "Invalid Tailscale hostname: $HOSTNAME" >&2; exit 2; fi
if [[ ! -f /etc/systemd/system/portable-ts-sshd.service ]]; then
  echo "Install the isolated OpenSSH backend first: scripts/install-openssh-backend.sh <existing-linux-user>" >&2
  exit 1
fi

if ! getent passwd portable-ts >/dev/null; then
  useradd --system --user-group --home-dir /var/lib/portable-ts --no-create-home --shell /usr/sbin/nologin portable-ts
fi
install -o root -g root -m 0755 "$BIN" /usr/local/bin/portable-ts
install -d -o root -g root -m 0755 /etc/portable-ts
if [[ ! -f /etc/portable-ts/runtime.env ]]; then
  cat > /etc/portable-ts/runtime.env <<ENV
PORTABLE_TS_HOSTNAME=${HOSTNAME}
# Optional: set TS_AUTHKEY=... for non-interactive enrollment.
# Optional: set PORTABLE_TS_EXTRA_ARGS="--funnel 443=http://127.0.0.1:3000"
ENV
fi
chown root:portable-ts /etc/portable-ts/runtime.env
chmod 0640 /etc/portable-ts/runtime.env
install -o root -g root -m 0644 deploy/portable-ts.service /etc/systemd/system/portable-ts.service
systemctl daemon-reload

cat <<EOF2
Portable Tailscale Runtime installed.
  Binary: /usr/local/bin/portable-ts
  PATH: available system-wide
  Service: portable-ts.service (NOT enabled or started)
  Runtime user: portable-ts (unprivileged)
  State: /var/lib/portable-ts/state
  Environment: /etc/portable-ts/runtime.env
  SSH backend dependency: portable-ts-sshd.service

Review /etc/portable-ts/runtime.env, then start with:
  systemctl enable --now portable-ts.service

If TS_AUTHKEY is not set, inspect the service journal for the interactive login URL.
EOF2
