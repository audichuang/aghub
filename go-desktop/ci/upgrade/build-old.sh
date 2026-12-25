#!/usr/bin/env bash
# build-old.sh <out>: the app of today's releases, as version 2.44.3, with an
# updater that trusts a key made here and asks server.mjs. <out> then holds the
# installers a user would have downloaded, the key pair and config.json, the
# settings the Go build has to share. Nothing in crates/ changes.
set -euo pipefail
out=$1
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../.." && pwd)
mkdir -p "$out"
out=$(cd "$out" && pwd)
case "$(uname -s)" in
Darwin) target=aarch64-apple-darwin bundles=app exe= ;;
*) target=x86_64-pc-windows-msvc bundles=nsis,msi exe=.exe ;;
esac

cd "$root/crates/desktop"
bun install --frozen-lockfile
bun run tauri signer generate --ci -p "" -w "$out/test.key" >/dev/null
node - "$out" <<'EOF'
const { readFileSync, writeFileSync } = require("node:fs");
const out = process.argv[2];
writeFileSync(`${out}/config.json`, JSON.stringify({
	version: "2.44.3",
	build: { beforeBuildCommand: "bun run build && node ../../go-desktop/ci/upgrade/inject.mjs" },
	bundle: { createUpdaterArtifacts: false },
	plugins: { updater: {
		pubkey: readFileSync(`${out}/test.key.pub`, "utf8").trim(),
		endpoints: ["http://127.0.0.1:8421/latest.json"],
		dangerousInsecureTransportProtocol: true,
	} },
}, null, 2));
EOF

# As release.yml stages the server beside the app.
export AGHUB_RELEASE_VERSION=2.44.3
(cd "$root" && cargo build --release --target "$target" -p aghub -p aghub-api --bin aghub-api --features tauri/custom-protocol)
mkdir -p src-tauri/binaries
cp "$root/target/$target/release/aghub-api$exe" src-tauri/binaries/
bun run tauri build --target "$target" --bundles "$bundles" --config src-tauri/tauri.bundle.conf.json --config "$out/config.json"

built=$root/target/$target/release/bundle
if [ "$bundles" = app ]; then
	tar -czf "$out/old.app.tar.gz" -C "$built/macos" aghub.app
else
	cp "$built"/nsis/*-setup.exe "$out/old-setup.exe"
	cp "$built"/msi/*.msi "$out/old.msi"
fi
ls -l "$out"
