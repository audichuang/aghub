#!/usr/bin/env bash
# Download the released Rust aghub-cli for this runner into $1, verifying the
# digest pinned in the workflow.
set -euo pipefail

dest=$1
case "$RUNNER_OS" in
Linux) asset=aghub-cli-x86_64-unknown-linux-gnu.tar.gz sha=$ORACLE_SHA256_LINUX ;;
macOS) asset=aghub-cli-aarch64-apple-darwin.tar.gz sha=$ORACLE_SHA256_MACOS ;;
Windows) asset=aghub-cli-x86_64-pc-windows-msvc.zip sha=$ORACLE_SHA256_WINDOWS ;;
*)
    echo "no oracle for $RUNNER_OS" >&2
    exit 1
    ;;
esac

download=$(mktemp -d)
curl -fsSL --retry 3 -o "$download/$asset" \
    "https://github.com/audichuang/aghub/releases/download/$ORACLE_VERSION/$asset"
if command -v sha256sum >/dev/null; then
    actual=$(sha256sum <"$download/$asset")
else
    actual=$(shasum -a 256 <"$download/$asset")
fi
if [ "${actual%% *}" != "$sha" ]; then
    echo "$asset: sha256 ${actual%% *}, pinned $sha" >&2
    exit 1
fi

mkdir -p "$dest"
case "$asset" in
# Git Bash on the Windows runners has no unzip, and its tar cannot read zip.
*.zip) 7z x -y -bso0 -bsp0 -o"$dest" "$download/$asset" ;;
*) tar -xzf "$download/$asset" -C "$dest" ;;
esac
