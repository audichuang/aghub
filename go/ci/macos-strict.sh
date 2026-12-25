#!/usr/bin/env bash
# The strict macOS run: README.md, "Strict runs", has what it covers.
#   AGHUB_ORACLE=/path/to/aghub-cli go/ci/macos-strict.sh
set -uo pipefail
: "${AGHUB_ORACLE:?point it at the released aghub-cli}"
cd "$(dirname "$0")/.." || exit 1
export CGO_ENABLED=0

work=$(cd "$(mktemp -d /tmp/aghub-strict.XXXXXX)" && pwd -P) || exit 1
mounted=()
cleanup() {
    for m in ${mounted[@]+"${mounted[@]}"}; do hdiutil detach -quiet -force "$m"; done
    rm -rf "$work"
}
trap cleanup EXIT
image() { # name size filesystem
    hdiutil create -quiet -size "$2" -type SPARSE -fs "$3" -volname "st-$1" "$work/$1" || exit 1
    mkdir -p "$work/mnt/$1"
    hdiutil attach -quiet -nobrowse -noautoopen -mountpoint "$work/mnt/$1" "$work/$1.sparseimage" || exit 1
    mounted+=("$work/mnt/$1")
}
image case 3g "Case-sensitive APFS"
image exfat 1g ExFAT
image full 40m HFS+

go test -c -tags strict -o "$work/parity.test" ./internal/parity || exit 1
cd internal/parity || exit 1
failed=()
run() { # label command...
    echo "== $1"
    "${@:2}" || failed+=("$1")
}
run "stopped writes" env "AGHUB_STRICT_SMALL=$work/mnt/full" "$work/parity.test" -test.timeout 60m -test.run '^TestStrict'
# The whole suite cannot run on exFAT, which has no modes or links.
mkdir "$work/mnt/exfat/t"
run "configs on exFAT" env "TMPDIR=$work/mnt/exfat/t" "$work/parity.test" -test.run '^TestWriteScenarios$/^(mcp|agents)'
for dir in "$work/mnt/case/t" "$work/中文 空白 😀 é"; do
    mkdir -p "$dir"
    run "the suite in $dir" env "TMPDIR=$dir" "$work/parity.test" -test.timeout 40m -test.skip '^(TestStrict|TestAPI)'
done
if ((${#failed[@]})); then
    printf 'FAILED: %s\n' "${failed[@]}"
    exit 1
fi
echo "all passed"
