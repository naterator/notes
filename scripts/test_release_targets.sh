#!/bin/sh
set -eu

script_dir=$(cd "$(dirname -- "$0")" && pwd)
actual=$(bash -c 'source "$1/release_assets.sh"; printf "%s\n" "${release_targets[@]}"' bash "$script_dir")
expected=$(printf '%s\n' \
  darwin/amd64 darwin/arm64 dragonfly/amd64 freebsd/amd64 freebsd/arm64 \
  illumos/amd64 linux/amd64 linux/arm linux/arm64 netbsd/amd64 netbsd/arm64 \
  openbsd/amd64 openbsd/arm64 plan9/amd64 solaris/amd64 windows/amd64 windows/arm64)

if [ "$actual" != "$expected" ]; then
  echo 'release target matrix changed unexpectedly' >&2
  printf 'expected:\n%s\nactual:\n%s\n' "$expected" "$actual" >&2
  exit 1
fi

target_count=$(printf '%s\n' "$actual" | wc -l | tr -d ' ')
unique_count=$(printf '%s\n' "$actual" | sort -u | wc -l | tr -d ' ')
[ "$target_count" -eq "$unique_count" ] || { echo 'release target matrix contains duplicates' >&2; exit 1; }

supported=$(go tool dist list)
for target in $actual; do
  case "$target" in
    */amd64|*/arm64|linux/arm) ;;
    *) echo "release target has unsupported architecture: $target" >&2; exit 1 ;;
  esac
  printf '%s\n' "$supported" | grep -Fqx "$target" || {
    echo "release target is not supported by this Go toolchain: $target" >&2
    exit 1
  }
done

echo "release target matrix validated ($target_count targets)"
