#!/usr/bin/env bash
# Local portable install. Authenticate SHA256SUMS before running this script.
set -euo pipefail
if [[ $# != 2 || $2 != /* ]]; then
  echo "Usage: $0 ARCHIVE.tar.gz|--rollback ABSOLUTE_BIN_DIR" >&2
  exit 2
fi
dir=$2
bin="$dir/okx-mcp"
previous="$bin.previous"
for path in "$bin" "$previous"; do
  if [[ -L $path || ( -e $path && ! -f $path ) ]]; then
    echo "Refusing to replace non-regular file: $path" >&2
    exit 1
  fi
done
if [[ $1 == --rollback ]]; then
  [[ -f $previous ]] || { echo "No previous binary" >&2; exit 1; }
  mv -f "$previous" "$bin"
  exit 0
fi
archive=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
name=${archive##*/}
case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "Expected Linux or macOS" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "Unsupported architecture" >&2; exit 1 ;;
esac
[[ $name == okx-mcp-*-"$os-$arch".tar.gz ]] || { echo "Wrong target" >&2; exit 1; }
expected=$(awk -v name="$name" '$2 == name {print $1}' "${archive%/*}/SHA256SUMS")
if command -v sha256sum >/dev/null; then
  actual=$(sha256sum < "$archive")
else
  actual=$(shasum -a 256 < "$archive")
fi
[[ $expected == "${actual%% *}" ]] || { echo "Archive checksum mismatch" >&2; exit 1; }
mkdir -p "$dir"
tmp=$(mktemp -d "$dir/.okx-install.XXXXXXXX")
trap 'rm -r -- "$tmp"' EXIT
tar -tzf "$archive" > "$tmp/entries"
member=okx-mcp
if grep -Fxq 'okx-mcp/bin/okx-mcp' "$tmp/entries"; then member=okx-mcp/bin/okx-mcp; fi
[[ $(grep -Fxc "$member" "$tmp/entries") == 1 ]] || { echo "Invalid core archive" >&2; exit 1; }
tar -xOzf "$archive" "$member" > "$tmp/new"
test -s "$tmp/new"
chmod 755 "$tmp/new"
if [[ -f $bin ]]; then
  cp -p "$bin" "$tmp/previous"
  mv -f "$tmp/previous" "$previous"
fi
mv -f "$tmp/new" "$bin"
