#!/usr/bin/env bash
# Release one Go plugin. Never touch the core distribution or install packages.
set -euo pipefail
if [[ $# != 2 || ! $1 =~ ^[a-z][a-z0-9-]{0,62}$ || $2 != /* ]]; then
  echo "Usage: scripts/package-plugin.sh ID NEW_ABSOLUTE_OUTPUT_DIRECTORY" >&2
  exit 2
fi
cd "$(dirname "$0")/.."
id=$1
out=$2
core=$(<cmd/okx-mcp/VERSION)
core=${OKX_RELEASE_VERSION:-$core}
version=$(<"plugins/$id/VERSION")
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+([-+][a-zA-Z0-9.+-]+)?$ ]] || exit 1
(cd "plugins/$id" && go test -count=1 ./... && go vet ./...)
tmp=$(mktemp -d)
trap 'rm -r -- "$tmp"' EXIT
go build -o "$tmp/pack" ./cmd/pluginpack
mkdir -p "$(dirname "$out")"
mkdir "$out"
for os in linux darwin windows; do
  for arch in amd64 arm64; do
    target="$os-$arch"
    file="$id-$version-$target.zip"
    GOOS="$os" GOARCH="$arch" scripts/build-plugin.sh "$id" "$tmp/$target"
    "$tmp/pack" "$tmp/$target" "$id" "$version" "$core" "$os/$arch" "$out/$file"
    unzip -tq "$out/$file"
  done
done
(cd "$out" && sha256sum ./*.zip > SHA256SUMS && sha256sum -c SHA256SUMS)
