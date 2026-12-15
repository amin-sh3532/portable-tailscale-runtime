#!/usr/bin/env bash
# Read-only diagnostic for Linux containers/PRoot where inotify quota may be
# shared with host processes that are outside the container's PID namespace.
set -euo pipefail

: "${TS_SOCKET:?set TS_SOCKET to the isolated tailscaled LocalAPI socket}"
TS_CLI="${TS_CLI:-tailscale}"
SOCKS5_PROXY="${SOCKS5_PROXY:-}"
TS_HTTP_PROXY="${TS_HTTP_PROXY:-}"
MAGICDNS_FQDN="${MAGICDNS_FQDN:-}"

printf '%s\n' '=== identity and inotify quota ==='
python3 - <<'PY'
import ctypes, glob, json, os, resource
libc = ctypes.CDLL(None, use_errno=True)
init1 = libc.inotify_init1
init1.argtypes = [ctypes.c_int]
init1.restype = ctypes.c_int

def open_one():
    ctypes.set_errno(0)
    fd = init1(0)
    return fd, (ctypes.get_errno() if fd < 0 else 0)

serial_failures = []
for attempt in range(1, 21):
    fd, err = open_one()
    if fd < 0:
        serial_failures.append({"attempt": attempt, "errno": err})
    else:
        os.close(fd)

opened, parallel_failures = [], []
for attempt in range(1, 3):
    fd, err = open_one()
    if fd < 0:
        parallel_failures.append({"attempt": attempt, "errno": err})
        break
    opened.append(fd)
for fd in opened:
    os.close(fd)

status = {}
for line in open('/proc/self/status'):
    if line.startswith(('Uid:', 'Gid:', 'NSpid:')):
        status[line.split(':', 1)[0]] = line.split(':', 1)[1].strip()
visible = []
for fdpath in glob.glob('/proc/[0-9]*/fd/*'):
    try:
        if os.readlink(fdpath) == 'anon_inode:inotify':
            parts = fdpath.split('/')
            visible.append({"pid": int(parts[2]), "fd": int(parts[4])})
    except (FileNotFoundError, PermissionError, ProcessLookupError):
        pass

def read_int(path):
    try:
        return int(open(path).read().strip())
    except (OSError, ValueError):
        return None

try:
    uid_map = open('/proc/self/uid_map').read().strip()
except OSError:
    uid_map = None
print(json.dumps({
    "id_uid": os.getuid(),
    "kernel_proc_status": status,
    "uid_map": uid_map,
    "rlimit_nofile": resource.getrlimit(resource.RLIMIT_NOFILE),
    "max_user_instances": read_int('/proc/sys/fs/inotify/max_user_instances'),
    "max_user_watches": read_int('/proc/sys/fs/inotify/max_user_watches'),
    "max_queued_events": read_int('/proc/sys/fs/inotify/max_queued_events'),
    "serial_init1_attempts": 20,
    "serial_failures": serial_failures,
    "parallel_init1_opened": len(opened),
    "parallel_failures": parallel_failures,
    "visible_inotify_fds": visible,
}, indent=2))
PY

printf '\n%s\n' '=== Tailscale DNS manager view ==='
"$TS_CLI" --socket="$TS_SOCKET" dns status || true

printf '\n%s\n' '=== direct OS resolver ==='
getent ahostsv4 example.com | head -2 || true
if [[ -n "$MAGICDNS_FQDN" ]]; then
  printf '\n%s\n' "=== OS MagicDNS lookup: $MAGICDNS_FQDN ==="
  getent hosts "$MAGICDNS_FQDN" || true
fi

if [[ -n "$SOCKS5_PROXY" ]]; then
  for host in api.ipify.org example.com; do
    printf '\n%s\n' "=== SOCKS5 remote-DNS: $host ==="
    curl --max-time 20 --socks5-hostname "$SOCKS5_PROXY" -sS -o /dev/null \
      -w 'http=%{http_code} remote_ip=%{remote_ip}\n' "https://$host/" || true
  done
fi
if [[ -n "$TS_HTTP_PROXY" ]]; then
  for host in api.ipify.org example.com; do
    printf '\n%s\n' "=== HTTP proxy remote-DNS: $host ==="
    curl --max-time 20 -x "$TS_HTTP_PROXY" -sS -o /dev/null \
      -w 'http=%{http_code} proxy_peer=%{remote_ip}\n' "https://$host/" || true
  done
fi
