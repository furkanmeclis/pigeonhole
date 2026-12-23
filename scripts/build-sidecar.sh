#!/usr/bin/env bash
# Builds the pigeonholed sidecar and copies it to app/src-tauri/binaries/ under the
# target-triple names Tauri's externalBin expects.
#
# macOS (default on a Mac): arm64 + amd64, merged into a universal binary with lipo. cgo is on:
# the stdio bridge stores its refresh token with the macOS Security framework
# (internal/keychain). Xcode's clang builds both architectures on one Mac; the deployment
# target matches tauri.conf.json (minimumSystemVersion).
#
# Windows (default under Git Bash/MSYS on Windows, or `windows` as the argument on any OS):
# amd64 + arm64 .exe files, cgo off (the Windows code calls the Win32 API without cgo).
#
#   VERSION=1.2.3 bash scripts/build-sidecar.sh [macos|windows]
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SIDECAR="$ROOT/sidecar"
OUT="$ROOT/app/src-tauri/binaries"
VERSION="${VERSION:-$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)}"

PLATFORM="${1:-}"
if [ -z "$PLATFORM" ]; then
  case "$(uname -s)" in
    MINGW* | MSYS* | CYGWIN* | Windows_NT) PLATFORM=windows ;;
    *) PLATFORM=macos ;;
  esac
fi

BUILD="$(mktemp -d)"
trap 'rm -rf "$BUILD"' EXIT
mkdir -p "$OUT"

if [ "$PLATFORM" = windows ]; then
  for arch in amd64 arm64; do
    case "$arch" in
      amd64) triple=x86_64-pc-windows-msvc ;;
      arm64) triple=aarch64-pc-windows-msvc ;;
    esac
    echo "building pigeonholed windows/$arch ($VERSION, no cgo)"
    (cd "$SIDECAR" && GOOS=windows GOARCH="$arch" CGO_ENABLED=0 \
      go build -trimpath -ldflags "-s -w -X main.version=$VERSION" \
      -o "$BUILD/pigeonholed-$arch.exe" ./cmd/pigeonholed)
    install -m 0755 "$BUILD/pigeonholed-$arch.exe" "$OUT/pigeonholed-$triple.exe"
  done
  echo "sidecar binaries written to $OUT"
  exit 0
elif [ "$PLATFORM" != macos ]; then
  echo "unknown platform: $PLATFORM (macos or windows)" >&2
  exit 2
fi

export MACOSX_DEPLOYMENT_TARGET="${MACOSX_DEPLOYMENT_TARGET:-13.0}"

for arch in arm64 amd64; do
  case "$arch" in
    arm64) carch=arm64 ;;
    amd64) carch=x86_64 ;;
  esac
  echo "building pigeonholed darwin/$arch ($VERSION, cgo, macOS >= $MACOSX_DEPLOYMENT_TARGET)"
  (cd "$SIDECAR" && GOOS=darwin GOARCH="$arch" CGO_ENABLED=1 CC="clang -arch $carch" \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" \
    -o "$BUILD/pigeonholed-$arch" ./cmd/pigeonholed)
done

lipo -create -output "$BUILD/pigeonholed-universal" "$BUILD/pigeonholed-arm64" "$BUILD/pigeonholed-amd64"

install -m 0755 "$BUILD/pigeonholed-arm64" "$OUT/pigeonholed-aarch64-apple-darwin"
install -m 0755 "$BUILD/pigeonholed-amd64" "$OUT/pigeonholed-x86_64-apple-darwin"
install -m 0755 "$BUILD/pigeonholed-universal" "$OUT/pigeonholed-universal-apple-darwin"

lipo -info "$OUT/pigeonholed-universal-apple-darwin"
# The Keychain code must be linked in (a CGO_ENABLED=0 build would silently lack it).
otool -L "$OUT/pigeonholed-universal-apple-darwin" | grep -q Security.framework \
  || { echo "pigeonholed is not linked against Security.framework" >&2; exit 1; }
echo "sidecar binaries written to $OUT"
