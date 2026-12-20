#!/usr/bin/env bash
# Exercise the local demonstration package with temporary approvals only.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -r -- "$tmp"' EXIT
export OKX_CONFIG_DIR="$tmp/config" OKX_PLUGINS_DIR="$tmp/plugins"
go build -o "$tmp/okx-mcp" ./cmd/okx-mcp
scripts/build-plugin.sh count-samples "$OKX_PLUGINS_DIR"
cli=("$tmp/okx-mcp" plugins)
"${cli[@]}" doctor
"${cli[@]}" validate count-samples
if "${cli[@]}" test count-samples 2>/dev/null; then exit 1; fi
"${cli[@]}" enable count-samples
[[ $("${cli[@]}" test count-samples) == '{"count":3}' ]]
[[ $(echo '{"samples":[]}' | "${cli[@]}" run count-samples -input -) == '{"count":0}' ]]
if echo '{"samples":null}' | "${cli[@]}" run count-samples -input - 2>/dev/null; then exit 1; fi
"${cli[@]}" disable count-samples
if "${cli[@]}" test count-samples 2>/dev/null; then exit 1; fi
echo "Offline plugin lifecycle passed"
