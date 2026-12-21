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
# The new installer runs inside the extracted bundle with a private prefix.
export HOME="$tmp/home" OKX_CONFIG_DIR="$tmp/config" OKX_PLUGINS_DIR="$tmp/plugins"
mkdir "$HOME"
tar -xzf "${archive[0]}" -C "$tmp"
cd "$tmp/okx-mcp"
prefix="$tmp/portable installation"
./install.sh --all --prefix "$prefix" --dry-run
[[ ! -e $prefix ]]
./install.sh --all --prefix "$prefix"
cmp bin/okx-mcp "$prefix/current/bin/okx-mcp"
diff -r plugins "$prefix/current/plugins"
if ./install.sh --core-only --prefix "$prefix"; then exit 1; fi
./install.sh --prefix "$prefix" --upgrade --plugins count-samples
[[ -x $prefix/current/plugins/count-samples/plugin && ! -e $prefix/current/bin ]]
[[ ! -d $prefix/current/plugins/technical-analyst ]]
./install.sh --prefix "$prefix" --rollback
cmp bin/okx-mcp "$prefix/current/bin/okx-mcp"
echo changed >> plugins/count-samples/README.md
if ./install.sh --upgrade --prefix "$prefix"; then exit 1; fi
touch "$prefix/unrelated"
./uninstall.sh --prefix "$prefix"
[[ ! -L $prefix/current && ! -L $prefix/previous && -f $prefix/unrelated ]]
echo 'Bundle installation, selection, rollback and removal passed'
