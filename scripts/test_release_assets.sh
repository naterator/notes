#!/usr/bin/env bash
set -euo pipefail

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
. "$script_dir/release_assets.sh"
checker="$script_dir/check_release_assets.sh"
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT HUP INT TERM
write_checksum() {
  local directory=${1%/*} name=${1##*/}
  (
    cd "$directory"
    if command -v sha256sum >/dev/null 2>&1; then
      sha256sum "$name"
    else
      shasum -a 256 "$name"
    fi > "$name.sha256"
  )
}
make_fixture() {
  rm -rf "$fixture"
  mkdir -p "$fixture"
  while IFS= read -r target; do
    local goos=${target%%/*} goarch=${target##*/} raw
    raw=$(release_target_asset "$target")
    printf 'notes fixture %s\n' "$target" > "$fixture/$raw"
    write_checksum "$fixture/$raw"
    if [[ "$goos" != windows ]]; then
      gzip -9 -n -c "$fixture/$raw" > "$fixture/$raw.gz"
      write_checksum "$fixture/$raw.gz"
      if release_target_has_xz "$goos"; then xz -9 -T1 -c "$fixture/$raw" > "$fixture/$raw.xz"; write_checksum "$fixture/$raw.xz"; fi
    else
      local stage archive
      stage=$(mktemp -d)
      archive="$fixture/notes-$goos-$goarch.zip"
      cp "$fixture/$raw" "$stage/notes.exe"
      (cd "$stage" && zip -q -X "$archive" notes.exe)
      rm -rf "$stage"
      write_checksum "$archive"
    fi
  done < <(bash "$script_dir/build.sh" --list-targets)
}
expect_failure() {
  local expected=$1 output
  if output=$(bash "$checker" "$fixture" 2>&1); then echo "expected failure for $expected" >&2; exit 1; fi
  case "$output" in *"$expected"*) ;; *) echo "$output" >&2; exit 1 ;; esac
}
make_fixture
asset_output=$(bash "$checker" "$fixture")
grep -Fq 'release asset contract passed (88 files)' <<< "$asset_output"
size_checker="$script_dir/check_release_size_budget.sh"
size_budget="$script_dir/release_size_1_3_0.tsv"
bash "$size_checker" "$fixture" "$size_budget" > /dev/null
awk -F '\t' 'BEGIN { OFS="\t" } $1 == "notes-linux-amd64" { $2=1 } { print }' "$size_budget" > "$fixture/limits.tsv"
if size_output=$(bash "$size_checker" "$fixture" "$fixture/limits.tsv" 2>&1); then
  echo 'size checker accepted an oversized binary' >&2; exit 1
fi
grep -Fq 'above the 1-byte release budget' <<< "$size_output"
sed 's/^notes-windows-arm64\.exe/notes-windows-amd64.exe/' "$size_budget" > "$fixture/limits.tsv"
if size_output=$(bash "$size_checker" "$fixture" "$fixture/limits.tsv" 2>&1); then
  echo 'size checker accepted a duplicate limit' >&2; exit 1
fi
grep -Fq 'duplicate size limit for notes-windows-amd64.exe' <<< "$size_output"
make_fixture; rm "$fixture/notes-linux-amd64.xz" "$fixture/notes-linux-amd64.xz.sha256"; expect_failure notes-linux-amd64.xz
make_fixture; printf unexpected > "$fixture/stray.txt"; expect_failure stray.txt
make_fixture; printf '%064d  notes-linux-amd64\n' 0 > "$fixture/notes-linux-amd64.sha256"; expect_failure notes-linux-amd64.sha256
make_fixture; printf corrupt > "$fixture/notes-linux-amd64.gz"; write_checksum "$fixture/notes-linux-amd64.gz"; expect_failure notes-linux-amd64.gz
make_fixture
stage=$(mktemp -d)
cp "$fixture/notes-windows-amd64.exe" "$stage/notes.exe"
printf extra > "$stage/extra.txt"
(cd "$stage" && zip -q -X "$fixture/notes-windows-amd64.zip" notes.exe extra.txt)
rm -rf "$stage"
write_checksum "$fixture/notes-windows-amd64.zip"
expect_failure notes-windows-amd64.zip
echo 'release asset checker regression tests passed'
