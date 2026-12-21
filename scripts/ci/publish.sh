#!/usr/bin/env bash
# Run after manifest verification and attestation. Never replace a public asset.
set -euo pipefail
repo=${GITHUB_REPOSITORY:?}
tag=${GITHUB_REF_NAME:?}
current=$(gh api "repos/$repo/commits/$tag" --jq .sha)
[[ $current == "${GITHUB_SHA:?}" ]] || { echo "Tag changed since validation" >&2; exit 1; }

# An API failure must not be interpreted as an absent release.
release=$(gh api --paginate "repos/$repo/releases?per_page=100" |
  jq -cs --arg tag "$tag" '[.[][] | select(.tag_name == $tag)] | if length > 1 then error("Ambiguous release") else .[0] end')
if [[ $release == null ]]; then
  flags=()
  if [[ $tag == *-* ]]; then flags+=(--prerelease); fi
  gh release create "$tag" packages/* --repo "$repo" --verify-tag --generate-notes "${flags[@]}"
  exit 0
fi
id=$(jq -er 'select(.draft == false) | .id' <<<"$release") ||
  { echo "Refusing to modify a draft release" >&2; exit 1; }
assets=$(gh api --paginate "repos/$repo/releases/$id/assets?per_page=100" |
  jq -cs 'add | map({key: .name, value: (if .state == "uploaded" then .digest else "incomplete" end)}) | from_entries')
missing=()
for file in packages/*; do
  name=${file##*/}
  remote=$(jq -r --arg name "$name" 'if has($name) then (.[$name] // "unknown") else "missing" end' <<<"$assets")
  if [[ $remote == missing ]]; then
    missing+=("$file")
    continue
  fi
  hash=$(sha256sum < "$file")
  [[ $remote == "sha256:${hash%% *}" ]] || { echo "Conflicting asset: $name" >&2; exit 1; }
done
if (( ${#missing[@]} )); then
  gh release upload "$tag" "${missing[@]}" --repo "$repo"
else
  echo "All verified files already published for $tag"
fi
