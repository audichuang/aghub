#!/usr/bin/env bash
# pack.sh <out>: what build.sh left in go/dist, as the archives of a release. Homebrew,
# go/internal/remote and the users' scripts know these names, which the Rust
# releases gave them.
set -euo pipefail
mkdir -p "$1"
out=$(cd "$1" && pwd)
cd "$(dirname "$0")/../dist"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export TZ=UTC COPYFILE_DISABLE=1
owner=(--owner=0 --group=0 --numeric-owner)
if [ "$(uname)" = Darwin ]; then owner=(--uid 0 --gid 0 --numeric-owner); fi

for file in aghub-*-*; do
    case "$file" in
    *-darwin-arm64) triple=aarch64-apple-darwin ;;
    *-linux-amd64) triple=x86_64-unknown-linux-gnu ;;
    *-linux-arm64) triple=aarch64-unknown-linux-gnu ;;
    *-windows-amd64.exe) triple=x86_64-pc-windows-msvc ;;
    *-windows-arm64.exe) triple=aarch64-pc-windows-msvc ;;
    *) echo "pack.sh: $file is of no shipped target" >&2; exit 1 ;;
    esac
    name=${file:0:9} # aghub-cli or aghub-api
    ext=
    case "$file" in *.exe) ext=.exe ;; esac
    install -m 755 "$file" "$work/$name$ext"
    touch -t 198001010000 "$work/$name$ext" # the same commit makes the same archive
    if [ -n "$ext" ]; then
        rm -f "$out/$name-$triple.zip"
        (cd "$work" && zip -qX9 "$out/$name-$triple.zip" "$name$ext")
    else
        tar -C "$work" "${owner[@]}" -cf - "$name" | gzip -n9 >"$out/$name-$triple.tar.gz"
    fi
done
