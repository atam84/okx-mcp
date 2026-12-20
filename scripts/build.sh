#!/usr/bin/env bash
# Cross-compile release binaries into dist/<os>-<arch>/ and write SHA256SUMS.
# Usage: scripts/build.sh [version]    (default: cmd/okx-mcp/VERSION)
set -euo pipefail

cd "$(dirname "$0")/.."
version="${1:-$(<cmd/okx-mcp/VERSION)}"
targets=(linux/amd64 linux/arm64 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64)

# Keep earlier releases and unrelated output files intact.
if [[ -e dist ]]; then
  mkdir -p build
  previous=$(mktemp -d build/previous-XXXXXXXX)
  mv dist "$previous/dist"
  echo "previous distribution saved to $previous/dist"
fi
for target in "${targets[@]}"; do
  os="${target%/*}" arch="${target#*/}"
  out="dist/${os}-${arch}/okx-mcp"
  [[ "$os" == windows ]] && out+=".exe"
  echo "building $out"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags "-s -w -X main.version=${version}" -o "$out" ./cmd/okx-mcp
  cp LICENSE "dist/${os}-${arch}/LICENSE"
done

(cd dist && find . -type f -name 'okx-mcp*' | sort | xargs sha256sum > SHA256SUMS)
echo "version ${version}; checksums in dist/SHA256SUMS"
