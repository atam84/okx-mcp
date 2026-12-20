#!/usr/bin/env bash
# Build the Go modules in plugins/ for one target without approving or running them.
set -euo pipefail
usage() {
  echo "Usage: scripts/build-all-plugins.sh [ABSOLUTE_PARENT_DIRECTORY]"
  echo "Default: build/all-plugins under the repository root. Existing packages are never replaced."
  echo "Set GOOS and GOARCH to cross-compile for a different target."
}
if [[ $# == 1 && ( $1 == --help || $1 == -h ) ]]; then
  usage
  exit 0
fi
if [[ $# -gt 1 || ( $# == 1 && $1 != /* ) ]]; then
  usage >&2
  exit 2
fi

cd "$(dirname "$0")/.."
out=${1:-"$PWD/build/all-plugins"}
ids=()
for mod in plugins/*/go.mod; do
  [[ -f $mod ]] || continue
  id=${mod%/go.mod}
  id=${id#plugins/}
  if [[ -e $out/$id || -L $out/$id ]]; then
    echo "Package already exists: $out/$id. Choose a fresh parent directory." >&2
    exit 1
  fi
  ids+=("$id")
done
if [[ ${#ids[@]} == 0 ]]; then
  echo "No Go plugins found under plugins/" >&2
  exit 1
fi

# Finish all builds before placing packages in the discovery directory.
mkdir -p "$out"
stage=$(mktemp -d)
trap 'rm -r -- "$stage"' EXIT
for id in "${ids[@]}"; do
  printf 'Building %s\n' "$id"
  scripts/build-plugin.sh "$id" "$stage" >/dev/null
done
for id in "${ids[@]}"; do
  # Reserve the name again in case another build finished during compilation.
  mkdir "$out/$id"
  mv "$stage/$id/"* "$out/$id/"
done
printf 'Built %d plugins for %s/%s in %s\n' "${#ids[@]}" "$(go env GOOS)" "$(go env GOARCH)" "$out"
