#!/usr/bin/env bash
# Validate the final archives, including every executable sent for scanning.
set -euo pipefail
cd "$(dirname "$0")/../.."
version=${1:?version}
target=${2:?target}
inventory=${3:?absolute inventory directory}
archive="build/packages/okx-mcp-$version-$target"
tmp=$(mktemp -d)
trap 'rm -r -- "$tmp"' EXIT
suffix=
if [[ $target == windows-* ]]; then
  suffix=.exe
  unzip -q "$archive.zip" -d "$tmp"
else
  tar -xzf "$archive.tar.gz" -C "$tmp"
  cmp scripts/portable-install.sh "$tmp/okx-mcp/install.sh"
  cmp scripts/portable-uninstall.sh "$tmp/okx-mcp/uninstall.sh"
fi
root="$tmp/okx-mcp"
[[ -z $(find "$tmp" -type l -print -quit) ]]
(
  cd "$root"
  sha256sum --quiet --strict --check SHA256SUMS
  find . -type f ! -path ./SHA256SUMS -print | LC_ALL=C sort > "$tmp/all"
  awk '{print $2}' SHA256SUMS | LC_ALL=C sort | diff -u "$tmp/all" -
)
cmp "$inventory/core-$target-okx-mcp$suffix" "$root/bin/okx-mcp$suffix"
mods=(plugins/*/go.mod)
jq -e --arg version "$version" --arg target "${target/-//}" --argjson count "${#mods[@]}" \
  '.format==1 and .core==$version and .platform==$target and (.plugins|length)==$count' \
  "$root/manifest.json" >/dev/null
for mod in "${mods[@]}"; do
  dir=${mod%/go.mod}
  id=${dir#plugins/}
  pv=$(<"$dir/VERSION")
  plugin="$root/$dir/plugin$suffix"
  cmp "$inventory/$id-$pv-$target-plugin$suffix" "$plugin"
  sha=$(sha256sum < "$plugin")
  jq -e --arg id "$id" --arg v "$pv" --arg hash "${sha%% *}" \
    '.plugins | any(.id==$id and .version==$v and .sha256==$hash)' "$root/manifest.json" >/dev/null
done
echo "Verified $target core and ${#mods[@]} plugins"
