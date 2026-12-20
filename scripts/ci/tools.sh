#!/usr/bin/env bash
# Install checksum-pinned Linux amd64 tools into an isolated runner directory.
set -euo pipefail
cd "$(dirname "$0")"
: "${RUNNER_TEMP:?set RUNNER_TEMP to a temporary directory}"
bin="$RUNNER_TEMP/okx-tools"
mkdir -p "$bin"
tmp=$(mktemp -d)
trap 'rm -r -- "$tmp"' EXIT
for tool in "$@"; do
  read -r name sha url member < <(awk -v tool="$tool" '$1 == tool { print }' tools.lock)
  curl --fail --silent --show-error --location --proto '=https' --retry 4 "$url" -o "$tmp/tool.tar.gz"
  echo "$sha  $tmp/tool.tar.gz" | sha256sum --check
  tar -xOzf "$tmp/tool.tar.gz" "$member" > "$tmp/tool"
  install -m 755 "$tmp/tool" "$bin/$name"
done
if [[ -n "${GITHUB_PATH:-}" ]]; then echo "$bin" >> "$GITHUB_PATH"; fi
