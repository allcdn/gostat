#!/usr/bin/env sh
set -eu

target="${1:-data/qqwry.ipdb}"
url="https://cdn.1008.site/gh/nmgliangwei/qqwry.ipdb@main/qqwry.ipdb"
mkdir -p "$(dirname "$target")"
tmp="${target}.tmp"
trap 'rm -f "$tmp"' EXIT INT TERM
wget -q -O "$tmp" "$url"
test -s "$tmp"
mv "$tmp" "$target"
printf 'downloaded %s\n' "$target"

