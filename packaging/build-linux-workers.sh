#!/bin/bash
# Invoked from the repository root. Keep build-time signing keys out of assets.
set -euo pipefail
out=${1:?output directory}
built=${2:?unix build time}
version=$(tr -d '\r\n' < VERSION)
: "${SHIOJI_UPDATE_PUBLIC_KEY:?Linux worker verification key required}"
: "${SHIOJI_UPDATE_PRIVATE_KEY:?Linux worker signing key required}"
mkdir -p "$out"
for arch in amd64 arm64; do
  file="$out/shioji-worker-linux-$arch"
  env -u GOROOT -u SHIOJI_UPDATE_PRIVATE_KEY CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w -X shioji/internal/runtimebuild.BuiltAt=$built -X shioji/internal/linuxworker.PublicKey=$SHIOJI_UPDATE_PUBLIC_KEY" \
    -o "$file.tmp" ./cmd/shioji-worker
  env -u GOROOT go run ./cmd/shioji-update sign-linux --public-key "$SHIOJI_UPDATE_PUBLIC_KEY" --version "$version" "$file.tmp" "$arch" "$built"
  chmod 0644 "$file.tmp"
  mv "$file.tmp" "$file"
done
