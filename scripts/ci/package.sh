#!/usr/bin/env bash
# Package a fresh checkout on Linux amd64. Publication belongs to a separate job.
set -euo pipefail
cd "$(dirname "$0")/../.."
goroot=$(go env GOROOT)
export PATH="$goroot/bin:$PATH"
mode=()
if [[ $# == 1 && $1 == --snapshot ]]; then
  mode=(--snapshot)
  version=$(<cmd/okx-mcp/VERSION)
elif [[ $# == 1 && $1 =~ ^v([0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9]+(\.[a-zA-Z0-9]+)*)?)$ ]]; then
  version=${BASH_REMATCH[1]}
  [[ $(git rev-parse "refs/tags/$1^{commit}") == "$(git rev-parse HEAD)" ]] || exit 1
else
  echo "Usage: $0 --snapshot | vMAJOR.MINOR.PATCH[-pre.N]" >&2
  exit 2
fi
for dir in dist build/mcpb build/goreleaser build/packages; do
  if [[ -e $dir || -L $dir ]]; then echo "Use a fresh checkout ($dir exists)" >&2; exit 1; fi
done
export OKX_RELEASE_VERSION="$version"
goreleaser check
goreleaser release --skip=publish "${mode[@]}"
out="$PWD/build/packages"
mkdir "$out"
work=$(mktemp -d)
trap 'rm -r -- "$work"' EXIT
inventory="$work/binaries"
mkdir "$inventory"

# Use the same binaries for the portable archives, native packages and MCPB.
for os in linux darwin windows; do
  for arch in amd64 arm64; do
    target="$os-$arch"
    exe=okx-mcp
    format=tar.gz
    if [[ $os == windows ]]; then exe+=.exe; format=zip; fi
    archive="okx-mcp-$version-$target.$format"
    source_archive="build/goreleaser/$archive"
    mkdir -p "dist/$target"
    if [[ $format == zip ]]; then
      unzip -p "$source_archive" "$exe" > "dist/$target/$exe"
    else
      tar -xOzf "$source_archive" "$exe" > "dist/$target/$exe"
    fi
    test -s "dist/$target/$exe"
    chmod 755 "dist/$target/$exe"
    cp "dist/$target/$exe" "$inventory/core-$target-${exe}"
    if [[ $os == linux ]]; then
      cp "build/goreleaser/okx-mcp-$version-$target."{deb,rpm} "$out/"
      dpkg-deb --fsys-tarfile "$out/okx-mcp-$version-$target.deb" | tar -xOf - ./usr/bin/okx-mcp | cmp - "dist/$target/$exe"
    fi
  done
done
[[ $(dist/linux-amd64/okx-mcp --version) == "$version" ]]
scripts/package-mcpb.sh "$version"
for target in darwin-amd64 darwin-arm64 windows-amd64 windows-arm64; do
  bundle="dist/okx-mcp-$version-$target.mcpb"
  exe=okx-mcp
  if [[ $target == windows-* ]]; then exe+=.exe; fi
  unzip -p "$bundle" "server/$exe" | cmp - "dist/$target/$exe"
  cp "$bundle" "$out/"
done

for dir in plugins/*; do
  id=${dir#plugins/}
  scripts/package-plugin.sh "$id" "$work/$id"
  for zip in "$work/$id"/*.zip; do
    filename=${zip##*/}
    exe=plugin
    if [[ $filename == *-windows-* ]]; then exe+=.exe; fi
    unzip -p "$zip" "$id/$exe" > "$inventory/${filename%.zip}-$exe"
    unzip -p "$zip" "$id/LICENSE" | cmp - LICENSE
    if [[ $id != count-samples && $id != count-candles && $id != tier-ladder-detector && $id != sr-swing-detector && $id != range-scanner && $id != news-impact-analyzer && $id != news-event-backtester && $id != news-market-strategy && $id != plan-builder ]]; then
      unzip -p "$zip" "$id/THIRD_PARTY_NOTICES.md" | cmp - THIRD_PARTY_NOTICES.md
    fi
  done
  [[ $(find "$work/$id" -name "$id-*.zip" | wc -l) == 6 ]]
done

for target in linux-{amd64,arm64} darwin-{amd64,arm64} windows-{amd64,arm64}; do
  scripts/ci/bundle.sh "$version" "$target" "$work" "$out"
  scripts/ci/verify-bundle.sh "$version" "$target" "$inventory"
done

# Inspect unpacked Go executables so nested archives cannot hide dependencies.
export SYFT_CHECK_FOR_APP_UPDATE=false
syft scan "dir:$inventory" --source-name okx-mcp --source-version "$version" -o "cyclonedx-json=$out/sbom.cdx.json"
jq -e '.bomFormat == "CycloneDX" and (.components | length > 0)' "$out/sbom.cdx.json"
chmod 755 "$inventory"/*
trivy rootfs --scanners vuln --pkg-types library --list-all-pkgs --no-progress \
  --format json --output "$work/scan.json" "$inventory"
# An empty Trivy report is not a successful scan. Check every expected executable.
find "$inventory" -type f -printf '%f\n' | LC_ALL=C sort > "$work/expected"
jq -r '.Results[] | select(.Type == "gobinary" and (.Packages | length > 0)) | .Target' \
  "$work/scan.json" | LC_ALL=C sort > "$work/scanned"
diff -u "$work/expected" "$work/scanned"
jq -r '.Results[].Vulnerabilities[]? | [.Severity,.VulnerabilityID,.PkgName,.InstalledVersion] | @tsv' "$work/scan.json" | sort -u
jq -e 'all(.Results[].Vulnerabilities[]?; .Severity != "CRITICAL")' "$work/scan.json"
(cd "$out" && sha256sum -- * > SHA256SUMS && sha256sum --check SHA256SUMS)
scripts/ci/release-files.sh "$version" | LC_ALL=C sort > "$work/release-files"
find "$out" -maxdepth 1 -type f -printf '%f\n' | LC_ALL=C sort | diff -u "$work/release-files" -
