#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
scripts/patch-tailscale-peerapi-dns.sh
VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
TAILSCALE_VERSION="${TAILSCALE_VERSION:-v1.106.5}"
TAILSCALE_MOD_VERSION="${TAILSCALE_VERSION#v}"
MODULE_VERSION="$(go list -m -f '{{.Version}}' tailscale.com)"
if [[ "v${TAILSCALE_MOD_VERSION}" != "${MODULE_VERSION}" ]]; then
  echo "Requested Tailscale ${TAILSCALE_VERSION} does not match go.mod (${MODULE_VERSION})." >&2
  exit 1
fi
# Guard against experimental appliance commands pulling clientupdate back
# into the CLI after the ordinary updater has been omitted.
for PACKAGE in tailscale.com/cmd/tailscaled tailscale.com/cmd/tailscale; do
  if go list -deps -tags ts_omit_clientupdate,ts_omit_flashappliance "$PACKAGE" |
    grep -Eq '^tailscale.com/clientupdate(/|$)'; then
    echo "clientupdate unexpectedly remains in the Portable dependency graph: $PACKAGE" >&2
    exit 1
  fi
done
ASSET_DIR="internal/embedded/assets"
mkdir -p "$ASSET_DIR" dist
rm -f dist/portable-ts-linux-* dist/SHA256SUMS
trap 'rm -f "$ASSET_DIR/tailscaled" "$ASSET_DIR/tailscale"' EXIT
for ARCH in amd64 arm64; do
  for PROFILE in single-user peercred; do
    # Portable has no updater. Omit the upstream client-update feature from
    # both embedded programs and the wrapper build for every profile.
    UPSTREAM_TAGS=(-tags ts_omit_clientupdate,ts_omit_flashappliance)
    EMBED_TAGS="portable_embed,ts_omit_clientupdate,ts_omit_flashappliance"
    if [[ "$PROFILE" == "single-user" ]]; then
      UPSTREAM_TAGS=(-tags ts_omit_clientupdate,ts_omit_flashappliance,ts_omit_unixsocketidentity)
      EMBED_TAGS+=",ts_omit_unixsocketidentity"
    fi

    echo "Building upstream Tailscale ${TAILSCALE_VERSION} for linux/${ARCH} profile=${PROFILE}"
    rm -f "$ASSET_DIR/tailscaled" "$ASSET_DIR/tailscale"
    UPSTREAM_LDFLAGS="-s -w -buildid= -X tailscale.com/version.longStamp=${TAILSCALE_MOD_VERSION} -X tailscale.com/version.shortStamp=${TAILSCALE_MOD_VERSION}"
    CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -mod=mod "${UPSTREAM_TAGS[@]}" -trimpath \
      -ldflags="$UPSTREAM_LDFLAGS" \
      -o "$ASSET_DIR/tailscaled" tailscale.com/cmd/tailscaled
    CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -mod=mod "${UPSTREAM_TAGS[@]}" -trimpath \
      -ldflags="$UPSTREAM_LDFLAGS" \
      -o "$ASSET_DIR/tailscale" tailscale.com/cmd/tailscale

    OUTPUT="dist/portable-ts-linux-${ARCH}"
    if [[ "$PROFILE" == "peercred" ]]; then
      OUTPUT+="-peercred"
    fi
    echo "Embedding upstream daemon and CLI into ${OUTPUT}"
    CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -tags "$EMBED_TAGS" -trimpath \
      -ldflags="-s -w -buildid= -X main.version=${VERSION} -X main.upstreamVersion=${TAILSCALE_MOD_VERSION} -X main.buildProfile=${PROFILE}" \
      -o "$OUTPUT" ./cmd/portable-ts
    chmod 0755 "$OUTPUT"
  done
done
cp "$(go env GOMODCACHE)/tailscale.com@v${TAILSCALE_MOD_VERSION}/LICENSE" dist/TAILSCALE-LICENSE
cat > dist/THIRD_PARTY_NOTICES.md <<EOF2
The embedded Tailscale daemon and CLI are built from tailscale.com ${TAILSCALE_VERSION}.
Artifacts without a suffix use the single-user compatibility profile (ts_omit_unixsocketidentity).
Artifacts ending in -peercred use upstream Unix socket peer-credential authorization.
Tailscale source license: TAILSCALE-LICENSE (BSD 3-Clause).
Tailscale third-party dependency notices and license texts: https://tailscale.com/licenses/tailscale
EOF2
(cd dist && sha256sum portable-ts-linux-* TAILSCALE-LICENSE THIRD_PARTY_NOTICES.md > SHA256SUMS)
echo "Build complete:"
ls -lh dist/portable-ts-linux-* dist/TAILSCALE-LICENSE dist/THIRD_PARTY_NOTICES.md dist/SHA256SUMS
