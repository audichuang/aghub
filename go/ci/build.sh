#!/usr/bin/env bash
# build.sh [os/arch...]: cross-compile aghub-cli and aghub-api into go/dist, for
# every shipped target unless some are named. $VERSION is what both say they are,
# "dev" without it. pack.sh makes the archives of a release from that.
set -euo pipefail
cd "$(dirname "$0")/.."

[ $# -gt 0 ] || set -- windows/amd64 windows/arm64 darwin/arm64 linux/amd64 linux/arm64
ldflags='-s -w'
if [ -n "${VERSION:-}" ]; then
    # Each program has one of the two; the linker passes over the other.
    ldflags+=" -X main.version=${VERSION#v} -X github.com/audichuang/aghub/go/internal/cli.Version=${VERSION#v}"
fi
overlay=$(go run ./ci/overlay)
for target; do
    os=${target%/*}
    arch=${target#*/}
    ext=
    if [ "$os" = windows ]; then ext=.exe; fi
    for name in aghub-cli aghub-api; do
        echo "build $name $target"
        CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -overlay "$overlay" -ldflags "$ldflags" \
            -o "dist/$name-$os-$arch$ext" "./cmd/$name"
    done
done
