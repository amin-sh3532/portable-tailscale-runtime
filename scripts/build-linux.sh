#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
TAILSCALE_VERSION="${TAILSCALE_VERSION:-v1.106.5}"
TAILSCALE_MOD_VERSION="${TAILSCALE_VERSION#v}"
MODULE_VERSION="$(go list -m -f '{{.Version}}' tailscale.com)"
if [[ "v${TAILSCALE_MOD_VERSION}" != "${MODULE_VERSION}" ]]; then
  echo "Requested Tailscale ${TAILSCALE_VERSION} does not match go.mod (${MODULE_VERSION})." >&2
  exit 1
fi
ASSET_DIR="internal/embedded/assets"
mkdir -p "$ASSET_DIR" dist
trap 'rm -f "$ASSET_DIR/tailscaled" "$ASSET_DIR/tailscale"' EXIT
for ARCH in amd64 arm64; do
  echo "Building upstream Tailscale ${TAILSCALE_VERSION} for linux/${ARCH}"
  rm -f "$ASSET_DIR/tailscaled" "$ASSET_DIR/tailscale"
  UPSTREAM_LDFLAGS="-s -w -buildid= -X tailscale.com/version.longStamp=${TAILSCALE_MOD_VERSION} -X tailscale.com/version.shortStamp=${TAILSCALE_MOD_VERSION}"
  CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -mod=mod -tags ts_omit_unixsocketidentity -trimpath \
    -ldflags="$UPSTREAM_LDFLAGS" \
    -o "$ASSET_DIR/tailscaled" tailscale.com/cmd/tailscaled
  CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -mod=mod -tags ts_omit_unixsocketidentity -trimpath \
    -ldflags="$UPSTREAM_LDFLAGS" \
    -o "$ASSET_DIR/tailscale" tailscale.com/cmd/tailscale
  echo "Embedding upstream daemon and CLI into portable-ts"
  CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -tags "portable_embed,ts_omit_unixsocketidentity" -trimpath \
    -ldflags="-s -w -buildid= -X main.version=${VERSION} -X main.upstreamVersion=${TAILSCALE_MOD_VERSION}" \
    -o "dist/portable-ts-linux-${ARCH}" ./cmd/portable-ts
  chmod 0755 "dist/portable-ts-linux-${ARCH}"
done
cp "$(go env GOMODCACHE)/tailscale.com@v${TAILSCALE_MOD_VERSION}/LICENSE" dist/TAILSCALE-LICENSE
cat > dist/THIRD_PARTY_NOTICES.md <<EOF
The embedded Tailscale daemon and CLI are built from tailscale.com ${TAILSCALE_VERSION}.
Tailscale source license: TAILSCALE-LICENSE (BSD 3-Clause).
Tailscale third-party dependency notices and license texts: https://tailscale.com/licenses/tailscale
EOF
(cd dist && sha256sum portable-ts-linux-* TAILSCALE-LICENSE THIRD_PARTY_NOTICES.md > SHA256SUMS)
echo "Build complete:"
ls -lh dist/portable-ts-linux-* dist/TAILSCALE-LICENSE dist/THIRD_PARTY_NOTICES.md dist/SHA256SUMS
