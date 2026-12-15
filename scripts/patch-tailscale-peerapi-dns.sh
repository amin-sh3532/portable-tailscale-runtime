#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
MODULE_VERSION="$(go list -m -f '{{.Version}}' tailscale.com)"
go mod download tailscale.com
SRC="$(go env GOMODCACHE)/tailscale.com@${MODULE_VERSION}/net/dns/resolver/tsdns.go"
[[ -f "$SRC" ]] || { echo "Tailscale source not found: $SRC" >&2; exit 1; }
SRC_DIR="$(dirname "$SRC")"
SRC_MODE="$(stat -c '%a' "$SRC")"
DIR_MODE="$(stat -c '%a' "$SRC_DIR")"
restore_modes() {
  chmod "$SRC_MODE" "$SRC" 2>/dev/null || true
  chmod "$DIR_MODE" "$SRC_DIR" 2>/dev/null || true
}
trap restore_modes EXIT
# Go's module cache is read-only, and gofmt atomically replaces files via a
# temporary sibling. Temporarily grant owner write access, then restore modes.
chmod u+w "$SRC_DIR" "$SRC"
if grep -q 'portable-ts: peerapi resolver fallback' "$SRC"; then
  gofmt -w "$SRC"
  echo "Portable PeerAPI DNS patch already applied to tailscale.com ${MODULE_VERSION}"
  exit 0
fi
python3 - "$SRC" <<'PY'
from pathlib import Path
import sys
src = Path(sys.argv[1])
s = src.read_text()
old = '''\t\tcase tsaddr.TailscaleServiceIP(), tsaddr.TailscaleServiceIPv6():
\t\t\t// If resolv.conf says 100.100.100.100, it's coming right back to us anyway
\t\t\t// so avoid the loop through the kernel and just do what we
\t\t\t// would've done anyway. By not passing any resolvers, the forwarder
\t\t\t// will use its default ones from our DNS config.
\t\tcase netip.Addr{}:
\t\t\t// Likewise, if the platform has no resolv.conf, just use our defaults.
'''
new = '''\t\tcase tsaddr.TailscaleServiceIP(), tsaddr.TailscaleServiceIPv6():
\t\t\t// If resolv.conf says 100.100.100.100, it's coming right back to us anyway
\t\t\t// so avoid the loop through the kernel and just do what we
\t\t\t// would've done anyway. By not passing any resolvers, the forwarder
\t\t\t// will use its default ones from our DNS config.
\t\t\t// portable-ts: peerapi resolver fallback. Use this only when no
\t\t\t// configured global or split-DNS route matches the query.
\t\t\tif !r.forwarder.HasConfiguredRouteFor(dnsname.FQDN(resp.Question.Name.String())) {
\t\t\t\tresolvers, err = portablePeerAPIDNSResolversFromEnv()
\t\t\t\tif err != nil {
\t\t\t\t\tr.logf("portable-ts PeerAPI DNS resolver list: %v", err)
\t\t\t\t\tresolvers = nil
\t\t\t\t}
\t\t\t}
\t\tcase netip.Addr{}:
\t\t\t// Likewise, if the platform has no resolv.conf, just use our defaults.
\t\t\t// portable-ts: peerapi resolver fallback.
\t\t\tif !r.forwarder.HasConfiguredRouteFor(dnsname.FQDN(resp.Question.Name.String())) {
\t\t\t\tresolvers, err = portablePeerAPIDNSResolversFromEnv()
\t\t\t\tif err != nil {
\t\t\t\t\tr.logf("portable-ts PeerAPI DNS resolver list: %v", err)
\t\t\t\t\tresolvers = nil
\t\t\t\t}
\t\t\t}
'''
if old not in s:
    raise SystemExit('Expected upstream PeerAPI resolver block not found; source version/layout mismatch')
s = s.replace(old, new, 1)
helper = '''
// portablePeerAPIDNSResolversFromEnv returns the optional per-runtime public
// DNS fallback configured by portable-ts. It is consulted only when the system
// resolver points back to Tailscale and no configured global or
// split-DNS route matches the query.
func portablePeerAPIDNSResolversFromEnv() ([]resolverAndDelay, error) {
\traw := strings.TrimSpace(os.Getenv("TS_PEERAPI_DNS_RESOLVERS"))
\tif raw == "" {
\t\treturn nil, nil
\t}
\tparts := strings.Split(raw, ",")
\tif len(parts) > 4 {
\t\treturn nil, errors.New("at most four resolver IPs are allowed")
\t}
\tseen := make(map[netip.Addr]bool, len(parts))
\tresolvers := make([]resolverAndDelay, 0, len(parts))
\tfor _, part := range parts {
\t\tip, err := netip.ParseAddr(strings.TrimSpace(part))
\t\tif err != nil || !ip.IsValid() || ip.IsUnspecified() || ip.IsMulticast() || ip.Zone() != "" || ip == tsaddr.TailscaleServiceIP() || ip == tsaddr.TailscaleServiceIPv6() {
\t\t\treturn nil, fmt.Errorf("invalid resolver IP %q", part)
\t\t}
\t\tif seen[ip] {
\t\t\treturn nil, fmt.Errorf("duplicate resolver IP %q", part)
\t\t}
\t\tseen[ip] = true
\t\tresolvers = append(resolvers, resolverAndDelay{name: &dnstype.Resolver{Addr: net.JoinHostPort(ip.String(), "53")}})
\t}
\treturn resolvers, nil
}

'''
anchor = '// HandlePeerDNSQuery handles a DNS query that arrived from a peer\n'
if anchor not in s:
    raise SystemExit('PeerAPI handler anchor not found')
s = s.replace(anchor, helper + anchor, 1)
src.write_text(s)

PY
