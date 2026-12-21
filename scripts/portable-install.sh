#!/usr/bin/env bash
# Inside an authenticated portable Linux/macOS archive. No system-wide changes.
set -euo pipefail
cd "$(dirname "$0")"
src=$PWD
prefix="$HOME/.local/share/okx-mcp/portable"
operation=install
mode=
ids=
preview=false
upgrade=false
usage() {
  cat <<'EOF'
Usage: ./install.sh [--all | --core-only | --plugins-only | --plugins ID,ID]
                    [--prefix ABSOLUTE_DIR] [--dry-run] [--upgrade]
       ./install.sh --rollback|--uninstall [--prefix ABSOLUTE_DIR] [--dry-run]
Each installation creates a separate version directory. An upgrade selects a
new set of components. Without a selection, the entire bundle is installed.
EOF
}
while (( $# )); do
  case $1 in
    --prefix) [[ $# -ge 2 && $2 == /* ]] || { usage >&2; exit 2; }; prefix=$2; shift ;;
    --dry-run) preview=true ;;
    --upgrade) upgrade=true ;;
    --rollback|--uninstall)
      [[ $operation == install ]] || { usage >&2; exit 2; }
      operation=$1 ;;
    --core-only|--all|--plugins-only|--plugins)
      [[ -z $mode ]] || { usage >&2; exit 2; }
      mode=$1
      if [[ $mode == --plugins ]]; then
        [[ $# -ge 2 && $2 =~ ^[a-z][a-z0-9-]*(,[a-z][a-z0-9-]*)*$ ]] || { usage >&2; exit 2; }
        ids=$2
        shift
      fi ;;
    --help|-h) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
  shift
done
fail() { echo "$*" >&2; exit 1; }
[[ $prefix != / && ! -L $prefix ]] || fail "Unsafe prefix"
case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) fail "Expected Linux or macOS" ;;
esac
point_to() {
  local target=$1 link=$2
  ln -s "$target" "$prefix/.lock/$link"
  if [[ $os == linux ]]; then
    mv -Tf "$prefix/.lock/$link" "$prefix/$link"
  else
    mv -fh "$prefix/.lock/$link" "$prefix/$link"
  fi
}
lock_prefix() {
  mkdir "$prefix/.lock" || fail "Portable installation busy"
  trap cleanup EXIT
  stage=
}
stage=
cleanup() {
  if [[ -n $stage ]]; then rm -r -- "$stage"; fi
  rm -f "$prefix/.lock/current" "$prefix/.lock/previous"
  rmdir "$prefix/.lock"
}


managed_release() {
  local name
  name=$(readlink "$prefix/$1") || fail "Missing managed $1"
  [[ $name =~ ^release\.[a-zA-Z0-9]{8}$ && -d $prefix/$name && ! -L $prefix/$name && -f $prefix/$name/VERSION ]] || fail "Invalid managed $1"
  echo "$name"
}
if [[ -e $prefix ]]; then
  [[ -d $prefix && -f $prefix/.okx-portable && ! -L $prefix/.okx-portable && $(<"$prefix/.okx-portable") == 1 ]] || fail "Choose a new or managed prefix"
  if [[ $operation == install ]]; then
    $upgrade || fail "Already installed. Use --upgrade with the desired selection."
  fi
fi
if [[ $operation != install ]]; then
  [[ -z $mode && $upgrade == false ]] || { usage >&2; exit 2; }
  if ! $preview; then lock_prefix; fi
  current=$(managed_release current)
  if [[ $operation == --rollback ]]; then
    backup=$(managed_release previous)
    echo "Restore $prefix/$backup"
    if ! $preview; then
      point_to "$backup" current
      point_to "$current" previous
    fi
  else
    if [[ -e $prefix/previous || -L $prefix/previous ]]; then managed_release previous >/dev/null; fi
    echo "Detach $prefix/current and previous. Version directories are retained for recovery."
    if ! $preview; then
      unlink "$prefix/current"
      if [[ -L $prefix/previous ]]; then unlink "$prefix/previous"; fi
    fi
  fi
  exit 0
fi
mode=${mode:---all}
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) fail "Unsupported architecture" ;;
esac
grep -Fq "\"platform\": \"$os/$arch\"" manifest.json || fail "Wrong platform"
if command -v sha256sum >/dev/null; then
  sha256sum --quiet -c SHA256SUMS
else
  shasum -a 256 -c SHA256SUMS >/dev/null
fi
[[ -z $(find bin plugins -type l -print -quit) ]] || fail "Unexpected symbolic link"
[[ $(bin/okx-mcp --version) == "$(<VERSION)" ]] || fail "Wrong version"
unset OKX_CONFIG_FILE
selected=()
if [[ $mode == --plugins ]]; then
  IFS=, read -r -a selected <<< "$ids"
elif [[ $mode != --core-only ]]; then
  for dir in plugins/*/; do selected+=("$(basename "$dir")"); done
fi
echo "Portable $(<VERSION) -> $prefix/current ($mode)"
for id in "${selected[@]}"; do
  [[ -d plugins/$id ]] || fail "Unknown plugin: $id"
  echo "Plugin: $id"
done
if [[ $mode != --core-only ]]; then
  bin/okx-mcp plugins doctor -plugins-dir "$src/plugins" >/dev/null
fi
if $preview; then exit 0; fi
umask 077
if [[ ! -e $prefix ]]; then
  mkdir -p "$(dirname "$prefix")"
  mkdir "$prefix"
  printf '1\n' > "$prefix/.okx-portable"
fi
lock_prefix
stage=$(mktemp -d "$prefix/release.XXXXXXXX")
cp VERSION LICENSE THIRD_PARTY_NOTICES.md "$stage/"
cp -R docs "$stage/"
if [[ $mode == --core-only || $mode == --all ]]; then
  mkdir "$stage/bin"
  cp bin/okx-mcp "$stage/bin/"
fi
if [[ $mode != --core-only ]]; then
  mkdir "$stage/plugins"
  for id in "${selected[@]}"; do
    cp -R "plugins/$id" "$stage/plugins/"
  done
  bin/okx-mcp plugins doctor -plugins-dir "$stage/plugins" >/dev/null
fi
if [[ -L $prefix/current ]]; then
  old=$(managed_release current)
  if [[ -e $prefix/previous || -L $prefix/previous ]]; then managed_release previous >/dev/null; fi
  point_to "$old" previous
elif [[ -e $prefix/current ]]; then
  fail "Refusing to replace unmanaged files"
fi
release=${stage##*/}
stage=
point_to "$release" current
echo "Installed in $prefix/$release. Use this physical path for plugin approvals."
