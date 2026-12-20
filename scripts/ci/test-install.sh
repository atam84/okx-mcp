#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
tmp=$(mktemp -d)
trap 'rm -r -- "$tmp"' EXIT
archive=(build/packages/okx-mcp-*-linux-amd64.tar.gz)
cp "${archive[0]}" build/packages/SHA256SUMS "$tmp/"
file="$tmp/${archive[0]##*/}"
bin="$tmp/local bin"
mkdir "$bin"
printf 'previous\n' > "$bin/okx-mcp"
cp "$bin/okx-mcp" "$tmp/before"
scripts/install.sh "$file" "$bin"
cmp "$tmp/before" "$bin/okx-mcp.previous"
cmp dist/linux-amd64/okx-mcp "$bin/okx-mcp"
"$bin/okx-mcp" --version
printf 'corrupted\n' >> "$file"
if scripts/install.sh "$file" "$bin"; then exit 1; fi
cmp dist/linux-amd64/okx-mcp "$bin/okx-mcp"
scripts/install.sh --rollback "$bin"
cmp "$tmp/before" "$bin/okx-mcp"
if scripts/install.sh --rollback "$bin"; then exit 1; fi
echo 'Portable installation and rollback passed'
