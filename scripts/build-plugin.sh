#!/usr/bin/env bash
# Build an independent Go plugin package in a new directory, without installing it.
set -euo pipefail
if [[ $# != 2 || ! $1 =~ ^[a-z][a-z0-9-]{0,62}$ || $2 != /* ]]; then
  echo "Usage: scripts/build-plugin.sh ID ABSOLUTE_PARENT_DIRECTORY" >&2
  exit 2
fi
id=$1
out=$2/$id
cd "$(dirname "$0")/../plugins/$id"
version=$(<VERSION)
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+([-+][a-zA-Z0-9.+-]+)?$ ]] || { echo "Invalid VERSION" >&2; exit 1; }
target="$(go env GOOS)/$(go env GOARCH)"
exe=plugin
[[ $target != windows/* ]] || exe=plugin.exe
mkdir -p "$2"
mkdir "$out"
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$out/$exe" .
hash=$(sha256sum < "$out/$exe")
sed -e "s|__VERSION__|$version|g" -e "s|__PLATFORM__|$target|g" \
    -e "s|__EXECUTABLE__|$exe|g" -e "s|__SHA256__|${hash%% *}|g" \
    manifest.template.json > "$out/manifest.json"
cp VERSION README.md SKILL.md "$out/"
if [[ -f README.fr.md ]]; then cp README.fr.md "$out/"; fi
if [[ -f LICENSE ]]; then cp LICENSE "$out/"; fi
# Include the original terms even in builds without the documentation tree.
case "$id" in
  crypto-regime-analyzer|drawdown-circuit-breaker|position-sizer|\
  pre-trade-discipline-gate|signal-postmortem|technical-analyst|\
  trade-performance-coach|trader-memory-core|weekly-performance-digest|\
  backtest-expert|residual-edge-analyzer|strategy-pivot-designer|\
  trade-hypothesis-ideator)
    cp ../../THIRD_PARTY_NOTICES.md "$out/"
    ;;
  *)
    if [[ -f THIRD_PARTY_NOTICES.md ]]; then cp THIRD_PARTY_NOTICES.md "$out/"; fi
    ;;
esac
printf '%s %s %s -> %s\n' "$id" "$version" "$target" "$out"
