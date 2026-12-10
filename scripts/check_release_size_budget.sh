#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 2 ]]; then
  printf 'usage: %s <asset directory> <size limits.tsv>\n' "$0" >&2
  exit 2
fi

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=release_assets.sh
. "$script_dir/release_assets.sh"
dist_dir=$1
limits=$2

fail() { printf '::error::%s\n' "$1" >&2; exit 1; }

[[ -f "$limits" && $(wc -l < "$limits") -eq ${#release_targets[@]} ]] ||
  fail 'The raw binary size budget must contain one row per release target.'

for target in "${release_targets[@]}"; do
  name=$(release_target_asset "$target")
  ceiling=$(awk -F '\t' -v name="$name" '$1 == name && NF == 2 { print $2 }' "$limits")
  [[ "$ceiling" =~ ^[1-9][0-9]{0,8}$ ]] || fail "Missing, invalid, or duplicate size limit for $name."
  [[ -s "$dist_dir/$name" && -f "$dist_dir/$name" && ! -L "$dist_dir/$name" ]] || fail "Missing or invalid raw release binary $name."
  bytes=$(wc -c < "$dist_dir/$name")
  if ((bytes > ceiling)); then
    fail "$name is $bytes bytes, above the $ceiling-byte release budget."
  fi
  printf '%s %d/%d bytes\n' "$name" "$bytes" "$ceiling"
done
