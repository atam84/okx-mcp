#!/usr/bin/env bash
# Exercise the source deployment with an isolated home and no live MCP server.
set -euo pipefail
cd "$(dirname "$0")/../.."
tmp=$(mktemp -d)
trap 'rm -r -- "$tmp"' EXIT

# Reuse the toolchain and module cache after changing HOME.
gopath=$(go env GOPATH)
gocache=$(go env GOCACHE)
export GOPATH="$gopath" GOCACHE="$gocache"
export HOME="$tmp/home" OKX_CONFIG_DIR="$tmp/config" OKX_PLUGINS_DIR="$tmp/plugins"
mkdir "$HOME"
default="$HOME/.local/bin/okx-mcp"
dir="$tmp/custom bin"
bin="$dir/okx-mcp"
deploy=(scripts/deploy.sh --bin-dir "$dir")

expect_failure() {
  if "$@" >"$tmp/unexpected" 2>&1; then
    cat "$tmp/unexpected" >&2
    echo "Unexpected success: $*" >&2
    exit 1
  fi
}

scripts/deploy.sh --help
expect_failure scripts/deploy.sh --bin-dir relative
expect_failure scripts/deploy.sh --unknown
expect_failure scripts/deploy.sh --rollback
scripts/deploy.sh --dry-run
[[ ! -e $HOME/.local ]]
scripts/deploy.sh
[[ $("$default" --version) == "$(<cmd/okx-mcp/VERSION)" ]]
"$default" help plugins >/dev/null
[[ ! -e $default.previous ]]

mkdir "$dir"
printf 'previous binary\n' > "$tmp/before"
chmod 755 "$tmp/before"
ln -s "$tmp/before" "$bin.previous"
expect_failure "${deploy[@]}"
unlink "$bin.previous"
ln -s "$tmp/before" "$bin"
expect_failure "${deploy[@]}"
[[ -L $bin ]]
unlink "$bin"
cp -p "$tmp/before" "$bin"

expect_failure env GOFLAGS=-invalid-build-flag "${deploy[@]}"
"${deploy[@]}" --dry-run
cmp "$tmp/before" "$bin"
[[ ! -e $bin.previous ]]
"${deploy[@]}"
cmp "$default" "$bin"
cmp "$tmp/before" "$bin.previous"
"${deploy[@]}"
cmp "$tmp/before" "$bin.previous"
"${deploy[@]}" --rollback --dry-run
cmp "$default" "$bin"
"${deploy[@]}" --rollback
cmp "$tmp/before" "$bin"
[[ -x $bin && ! -e $bin.previous ]]
expect_failure "${deploy[@]}" --rollback
[[ ! -e $OKX_CONFIG_DIR && ! -e $OKX_PLUGINS_DIR ]]
echo 'Source deployment and rollback passed'
