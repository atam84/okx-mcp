#!/usr/bin/env bash
# Deploy the native core from this checkout without starting a server.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: scripts/deploy.sh [--bin-dir ABSOLUTE_DIR] [--dry-run] [--rollback]
  Default     Build and install okx-mcp from this checkout on Linux or macOS.
  --bin-dir   Destination directory (default: $HOME/.local/bin).
  --dry-run   Check the build or rollback without changing the destination.
  --rollback  Restore okx-mcp.previous instead of building.
  -h, --help  Show this help.

Only the core executable is deployed. Restart your MCP clients manually.
EOF
}

dir="$HOME/.local/bin"
dry=false
rollback=false
while (( $# )); do
  case "$1" in
    --bin-dir)
      [[ $# -ge 2 && $2 == /* ]] || { usage >&2; exit 2; }
      dir=$2
      shift ;;
    --dry-run) dry=true ;;
    --rollback) rollback=true ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
  shift
done

cd "$(dirname "$0")/.."
bin="$dir/okx-mcp"
printf 'Destination: %s\n' "$bin"
if [[ -e $dir && ! -d $dir ]]; then
  echo "Expected a directory: $dir" >&2
  exit 1
fi
for path in "$bin" "$bin.previous"; do
  if [[ -L $path || ( -e $path && ! -f $path ) ]]; then
    echo "Refusing to replace non-regular file: $path" >&2
    exit 1
  fi
done

if $rollback; then
  [[ -f $bin.previous ]] || { echo "No previous binary" >&2; exit 1; }
  if $dry; then
    echo "Would restore $bin.previous"
    exit 0
  fi
  scripts/install.sh --rollback "$dir"
  echo "Restored $bin"
else
  os=$(go env GOHOSTOS)
  arch=$(go env GOHOSTARCH)
  case "$os/$arch" in
    linux/amd64|linux/arm64|darwin/amd64|darwin/arm64) ;;
    *) echo "Unsupported host: $os/$arch" >&2; exit 1 ;;
  esac
  tmp=$(mktemp -d)
  trap 'rm -r -- "$tmp"' EXIT
  version=$(<cmd/okx-mcp/VERSION)
  echo "Building okx-mcp $version for $os/$arch"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -mod=readonly -trimpath \
    -ldflags="-s -w" -o "$tmp/okx-mcp" ./cmd/okx-mcp
  if [[ $("$tmp/okx-mcp" --version) != "$version" ]]; then
    echo "Unexpected version in the new binary" >&2
    exit 1
  fi
  "$tmp/okx-mcp" help plugins >/dev/null
  # Different revisions can report the same version. Preserve rollback on reruns.
  if [[ -x $bin ]] && cmp -s "$tmp/okx-mcp" "$bin"; then
    echo "Already up to date. Backup unchanged."
    exit 0
  fi
  if [[ -f $bin ]]; then
    echo "Backup: $bin.previous"
  fi
  if $dry; then
    echo "Would install okx-mcp $version"
    exit 0
  fi

  # Use the same target, checksum, backup and replacement logic as a release.
  archive="okx-mcp-local-$os-$arch.tar.gz"
  (
    cd "$tmp"
    tar -czf "$archive" okx-mcp
    if command -v sha256sum >/dev/null; then
      sha256sum "$archive" > SHA256SUMS
    else
      shasum -a 256 "$archive" > SHA256SUMS
    fi
  )
  scripts/install.sh "$tmp/$archive" "$dir"
  echo "Installed okx-mcp $version"
fi
echo "Restart the MCP clients that use $bin to load the change."
