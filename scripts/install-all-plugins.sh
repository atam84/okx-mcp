#!/usr/bin/env bash
# Use the checkout's installer, even if the installed CLI predates plugins.
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ ${1:-} == --help || ${1:-} == -h ]]; then
  echo "Usage: scripts/install-all-plugins.sh [--dry-run] [--from DIR] [--plugins-dir DIR] [--config-dir DIR] [--json]"
  echo "Source: build/all-plugins under the repository root. Override with an absolute path."
  echo "Destination: plugins_dir from config paths. No overwrite, approval or execution."
  echo "Only missing plugins are installed. Matching and differing installations are reported separately and kept."
  exit 0
fi
exec go run ./cmd/okx-mcp plugins install -from "$PWD/build/all-plugins" "$@"
