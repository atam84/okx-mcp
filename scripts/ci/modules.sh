#!/usr/bin/env bash
# Run from a clean checkout. Each plugin and the SDK is a separate Go module.
set -euo pipefail
cd "$(dirname "$0")/../.."
for mod in go.mod sdk/go/go.mod plugins/*/go.mod; do
  dir=$(dirname "$mod")
  echo "==> $dir"
  (cd "$dir" && "$@")
done
