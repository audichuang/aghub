#!/usr/bin/env bash
# Builds gallery.tsx against a throwaway copy of crates/desktop (its sources,
# theme and pinned packages), so the worktree gets no node_modules, then runs
# the given script of this directory in the copy.
#
#   cmd/kitgallery/react/build.sh <outdir> [script.mjs]
#
# PLAYWRIGHT names a playwright-core directory.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
desktop="$here/../../../../crates/desktop"
out="$(mkdir -p "$1" && cd "$1" && pwd)"
script="${2:-shoot.mjs}"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

cp -R "$desktop/src" "$desktop/package.json" "$desktop/bun.lock" "$work/"
mkdir "$work/kitgallery"
cp "$here"/*.tsx "$here"/*.css "$here"/*.html "$here"/*.mjs "$work/kitgallery/"
cd "$work"
bun install --frozen-lockfile --ignore-scripts >/dev/null
node_modules/.bin/vite build kitgallery --config kitgallery/vite.config.mjs --logLevel warn
node "kitgallery/$script" "$out"
