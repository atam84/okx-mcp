#!/usr/bin/env bash
# Assemble a single portable release from previously validated ZIPs.
set -euo pipefail
cd "$(dirname "$0")/../.."
version=${1:?version}
target=${2:?os-arch}
work=${3:?absolute directory with plugin ZIPs}
out=${4:?absolute output directory}
[[ $target =~ ^(linux|darwin|windows)-(amd64|arm64)$ && $work == /* && $out == /* ]]
format=tar.gz
exe=okx-mcp
if [[ $target == windows-* ]]; then
  format=zip
  exe+=.exe
fi
archive="$out/okx-mcp-$version-$target.$format"
[[ ! -e $archive && ! -L $archive ]]
stage=$(mktemp -d)
trap 'rm -r -- "$stage"' EXIT
root="$stage/okx-mcp"
mkdir -p "$root/bin" "$root/plugins" "$root/docs"
cp "dist/$target/$exe" "$root/bin/"
cp LICENSE THIRD_PARTY_NOTICES.md "$root/"
cp README.md README.fr.md "$root/docs/"
for mod in plugins/*/go.mod; do
  id=$(basename "$(dirname "$mod")")
  pv=$(<"plugins/$id/VERSION")
  unzip -q "$work/$id/$id-$pv-$target.zip" -d "$root/plugins"
  jq -e --arg id "$id" --arg pv "$pv" --arg platform "${target/-//}" \
    '.id==$id and .version==$pv and .platform==$platform' "$root/plugins/$id/manifest.json" >/dev/null
done
if [[ $format == tar.gz ]]; then
  cp scripts/portable-install.sh "$root/install.sh"
  cp scripts/portable-uninstall.sh "$root/uninstall.sh"
fi
cp examples/config/okx.json "$root/docs/"
printf '%s\n' "$version" > "$root/VERSION"
(
  cd "$root"
  jq -s --arg core "$version" --arg platform "${target/-//}" --arg exe "bin/$exe" \
    '{format:1, core:$core, executable:$exe, platform:$platform,
      plugins: (map({id,version,executable,sha256,protocol}) | sort_by(.id))}' \
    plugins/*/manifest.json > manifest.json
  find . -type f ! -path ./SHA256SUMS -print0 | LC_ALL=C sort -z | xargs -0 sha256sum > SHA256SUMS
  sha256sum --strict --quiet --check SHA256SUMS
)
cd "$stage"
if [[ $format == zip ]]; then
  zip -qr "$archive" okx-mcp
else
  tar -czf "$archive" okx-mcp
fi
