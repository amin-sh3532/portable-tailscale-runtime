#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo "Usage: sudo $0 <existing-linux-user>" >&2
  echo "Installs an isolated OpenSSH backend bound only to 127.0.0.1:2222." >&2
  echo "It does not start/enable the service or change the host ssh.service/ssh.socket." >&2
}

if [[ ${EUID} -ne 0 ]]; then
  echo "Run as root." >&2
  exit 1
fi
if [[ $# -ne 1 ]]; then usage; exit 2; fi
SSH_USER=$1
if [[ ! $SSH_USER =~ ^[a-z_][a-z0-9_.-]*\$?$ ]]; then
  echo "Invalid Linux username: $SSH_USER" >&2
  exit 2
fi
if ! getent passwd "$SSH_USER" >/dev/null; then
  echo "Linux user does not exist: $SSH_USER" >&2
  exit 1
fi
if [[ $SSH_USER == root ]]; then
  echo "Root login is intentionally disabled; use a regular account with controlled sudo." >&2
  exit 1
fi
if ! command -v /usr/sbin/sshd >/dev/null || ! command -v ssh-keygen >/dev/null; then
  echo "openssh-server and openssh-client must already be installed." >&2
  exit 1
fi

install -d -o root -g root -m 0755 /etc/portable-ts
install -d -o root -g root -m 0700 /var/lib/portable-ts/ssh
if [[ ! -s /var/lib/portable-ts/ssh/ssh_host_ed25519_key ]]; then
  ssh-keygen -q -t ed25519 -N '' -f /var/lib/portable-ts/ssh/ssh_host_ed25519_key
  chmod 0600 /var/lib/portable-ts/ssh/ssh_host_ed25519_key
  chmod 0644 /var/lib/portable-ts/ssh/ssh_host_ed25519_key.pub
fi

cat > /etc/portable-ts/sshd_config <<CONFIG
Port 2222
AddressFamily inet
ListenAddress 127.0.0.1
HostKey /var/lib/portable-ts/ssh/ssh_host_ed25519_key
PidFile /run/portable-ts-sshd.pid

UsePAM yes
PermitRootLogin no
PubkeyAuthentication yes
AuthenticationMethods publickey
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitEmptyPasswords no
AuthorizedKeysFile .ssh/authorized_keys
StrictModes yes
AllowUsers ${SSH_USER}

PermitTTY yes
AllowTcpForwarding yes
AllowStreamLocalForwarding yes
AllowAgentForwarding no
GatewayPorts no
PermitTunnel no
X11Forwarding no
PermitUserEnvironment no

Subsystem sftp internal-sftp
LoginGraceTime 30
MaxAuthTries 4
MaxSessions 10
ClientAliveInterval 60
ClientAliveCountMax 10
UseDNS no
LogLevel VERBOSE
CONFIG
chmod 0644 /etc/portable-ts/sshd_config

install -o root -g root -m 0644 deploy/portable-ts-sshd.service /etc/systemd/system/portable-ts-sshd.service
systemctl daemon-reload
install -d -o root -g root -m 0755 /run/sshd
/usr/sbin/sshd -t -f /etc/portable-ts/sshd_config

cat <<EOF2
OpenSSH backend installed and validated.
  Backend: 127.0.0.1:2222
  Allowed OS user: ${SSH_USER}
  Authentication: public key only
  Root SSH login: disabled
  SFTP: enabled (internal-sftp)
  Port forwarding: enabled
  Host ssh.service / ssh.socket: unchanged
  Service: portable-ts-sshd.service (NOT started or enabled)

After the TSNet runtime is enrolled and its TCP listener is configured:
  systemctl enable --now portable-ts-sshd.service
EOF2
