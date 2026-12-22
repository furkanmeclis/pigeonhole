#!/usr/bin/env bash
# Builds the pigeonholed sidecar for macOS (arm64 + amd64), merges them into a universal binary
# with lipo and copies the results to app/src-tauri/binaries/ under the target-triple names
# Tauri's externalBin expects.
#
#   VERSION=1.2.3 bash scripts/build-sidecar.sh
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SIDECAR="$ROOT/sidecar"
OUT="$ROOT/app/src-tauri/binaries"
VERSION="${VERSION:-$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)}"

BUILD="$(mktemp -d)"
trap 'rm -rf "$BUILD"' EXIT
mkdir -p "$OUT"

for arch in arm64 amd64; do
  echo "building pigeonholed darwin/$arch ($VERSION)"
  (cd "$SIDECAR" && GOOS=darwin GOARCH="$arch" CGO_ENABLED=0 \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" \
    -o "$BUILD/pigeonholed-$arch" ./cmd/pigeonholed)
done

lipo -create -output "$BUILD/pigeonholed-universal" "$BUILD/pigeonholed-arm64" "$BUILD/pigeonholed-amd64"

install -m 0755 "$BUILD/pigeonholed-arm64" "$OUT/pigeonholed-aarch64-apple-darwin"
install -m 0755 "$BUILD/pigeonholed-amd64" "$OUT/pigeonholed-x86_64-apple-darwin"
install -m 0755 "$BUILD/pigeonholed-universal" "$OUT/pigeonholed-universal-apple-darwin"

lipo -info "$OUT/pigeonholed-universal-apple-darwin"
echo "sidecar binaries written to $OUT"
