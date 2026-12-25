#!/usr/bin/env bash
# Cross-compile every shipped target into go/dist.
set -euo pipefail
cd "$(dirname "$0")/.."

mkdir -p dist
overlay=$(go run ./ci/overlay dist/overlay.json)

for target in windows/amd64 windows/arm64 darwin/arm64 linux/amd64 linux/arm64; do
    os=${target%/*}
    arch=${target#*/}
    ext=
    if [ "$os" = windows ]; then ext=.exe; fi
    echo "build $target"
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -overlay "$overlay" -ldflags '-s -w' \
        -o "dist/aghub-cli-$os-$arch$ext" ./cmd/aghub-cli
done
