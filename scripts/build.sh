#!/usr/bin/env bash
# Cross-compile release binaries into dist/<os>-<arch>/ and write SHA256SUMS.
# Usage: scripts/build.sh [version]    (default: git describe, or "dev")
set -euo pipefail

cd "$(dirname "$0")/.."
version="${1:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
targets=(linux/amd64 linux/arm64 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64)

rm -rf dist
for target in "${targets[@]}"; do
  os="${target%/*}" arch="${target#*/}"
  out="dist/${os}-${arch}/ro-binance-mcp"
  [[ "$os" == windows ]] && out+=".exe"
  echo "building $out"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags "-s -w -X main.version=${version}" -o "$out" ./cmd/ro-binance-mcp
done

(cd dist && find . -type f -name 'ro-binance-mcp*' | sort | xargs sha256sum > SHA256SUMS)
echo "version ${version}; checksums in dist/SHA256SUMS"
