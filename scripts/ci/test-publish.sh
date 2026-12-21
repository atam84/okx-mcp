#!/usr/bin/env bash
set -euo pipefail
publish=$(cd "$(dirname "$0")" && pwd)/publish.sh
tmp=$(mktemp -d)
trap 'rm -r -- "$tmp"' EXIT
cd "$tmp"
mkdir packages
echo archive > packages/core
sha256sum packages/core > packages/SHA256SUMS
digest=$(sha256sum < packages/core)
export PATH="$tmp:$PATH" GITHUB_REF_NAME=v1.0.0-beta.1 GITHUB_REPOSITORY=test/repo GITHUB_SHA=abc
cat > gh <<'MOCK'
#!/usr/bin/env bash
case "$*" in
  api*commits/*) cat commit ;;
  api*assets*) cat assets ;;
  api*releases*) cat releases ;;
  release*) echo "$*" >> calls ;;
  *) exit 2 ;;
esac
MOCK
chmod +x gh
echo abc > commit
echo '[]' > releases
"$publish"
grep -q 'release create .*--verify-tag --generate-notes --prerelease' calls
echo '[{"id":1,"tag_name":"v1.0.0-beta.1","draft":false}]' > releases
printf '[{"name":"core","state":"uploaded","digest":"sha256:%s"}]\n' "${digest%% *}" > assets
"$publish"
grep -qx 'release upload v1.0.0-beta.1 packages/SHA256SUMS --repo test/repo' calls
hash=$(sha256sum < packages/SHA256SUMS)
printf '[{"name":"SHA256SUMS","state":"uploaded","digest":"sha256:%s"}]\n' "${hash%% *}" >> assets
"$publish"
echo changed > packages/core
if "$publish"; then exit 1; fi
echo def > commit
if "$publish"; then exit 1; fi
[[ $(wc -l < calls) == 2 ]]
