#!/usr/bin/env bash
# Expected GitHub release assets, independent of the number of plugins.
set -euo pipefail
version=${1:?expected version without v}
for arch in amd64 arm64; do
  for os in linux darwin windows; do
    prefix="okx-mcp-$version-$os-$arch"
    case $os in
      linux) printf '%s\n' "$prefix".{tar.gz,deb,rpm} ;;
      darwin) printf '%s\n' "$prefix".{tar.gz,mcpb} ;;
      windows) printf '%s\n' "$prefix".{zip,mcpb} ;;
    esac
  done
done
printf '%s\n' SHA256SUMS sbom.cdx.json
