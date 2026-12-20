#!/usr/bin/env bash
# Build one Claude Desktop extension (.mcpb) per platform from dist/.
# Claude Desktop runs on Windows and macOS only; Linux users use Claude Code.
# Usage: scripts/build.sh <version> && scripts/package-mcpb.sh <version>
set -euo pipefail

cd "$(dirname "$0")/.."
version="${1:-$(<cmd/okx-mcp/VERSION)}"
mcpb=(npx --yes @anthropic-ai/mcpb@2.1.2)

# dist target -> Claude Desktop platform name
declare -A platforms=([windows-amd64]=win32 [windows-arm64]=win32 [darwin-arm64]=darwin [darwin-amd64]=darwin)

if [[ -e build/mcpb ]]; then
  previous=$(mktemp -d build/previous-XXXXXXXX)
  mv build/mcpb "$previous/mcpb"
fi
for target in "${!platforms[@]}"; do
  binary=okx-mcp
  [[ "$target" == windows-* ]] && binary+=".exe"
  [[ -f "dist/$target/$binary" ]] || { echo "missing dist/$target/$binary; run scripts/build.sh first" >&2; exit 1; }

  dir="build/mcpb/$target"
  mkdir -p "$dir/server"
  cp LICENSE "$dir/LICENSE"
  cp "dist/$target/$binary" "$dir/server/"
  sed -e "s/__VERSION__/${version}/g" -e "s/__BINARY__/${binary}/g" -e "s/__PLATFORM__/${platforms[$target]}/g" \
    packaging/mcpb/manifest.template.json > "$dir/manifest.json"
  "${mcpb[@]}" validate "$dir/manifest.json"
  "${mcpb[@]}" pack "$dir" "dist/okx-mcp-${version}-${target}.mcpb"
done
(cd dist && find . -type f -name 'okx-mcp*' | sort | xargs sha256sum > SHA256SUMS)
ls -l dist/*.mcpb
