#!/bin/sh
set -eu
VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
mkdir -p dist
for ARCH in amd64 arm64; do
  echo "Building linux/${ARCH} (${VERSION})"
  CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -trimpath -ldflags="-s -w -buildid= -X main.version=${VERSION}" -o "dist/portable-ts-linux-${ARCH}" ./cmd/portable-ts
  chmod 0755 "dist/portable-ts-linux-${ARCH}"
done
(cd dist && sha256sum portable-ts-linux-* > SHA256SUMS)
