#!/usr/bin/env bash
# The desktop run of the macOS app (scripts/macos-e2e): packages it with the
# server inside under its own bundle id, without a URL scheme, and drives that
# window. Arguments go to the runner, as -run <regexp>.
# Needs a logged-in desktop, Accessibility and Screen Recording for the caller,
# swiftc, and the Zhuyin input source enabled. It takes the focus and sends keys:
# leave the Mac alone while it runs; it stops if another app comes to the front.
set -euo pipefail
cd "$(dirname "$0")/.."

if pgrep -x aghub-go-e2e >/dev/null; then
	echo "an aghub-go-e2e is already running: quit it first" >&2
	exit 2
fi
# cfprefsd ignores the throwaway home: the panels write their last folder into
# the real one. Removed afterwards, unless it was there before.
prefs="$HOME/Library/Preferences/com.akrc.aghub.go-e2e.plist"
had_prefs=
[ -e "$prefs" ] && had_prefs=1

out=${OUT:-$(mktemp -d /tmp/aghub-macos-e2e.XXXXXX)}
mkdir -p "$out"
out=$(cd "$out" && pwd -P)
swiftc -O scripts/axdrive.swift -o "$out/axdrive"
"$out/axdrive" trusted
clang -fobjc-arc -dynamiclib -framework AppKit scripts/macos-sysevents.m -o "$out/sysevents.dylib"
go build -o "$out/e2e" ./scripts/macos-e2e
version=$(go list -m -f '{{.Version}}' github.com/egoist/mygo)
CGO_ENABLED=0 go run "github.com/egoist/mygo/cmd/mygo@$version" build -skip-dmg -o "$out/bundle" scripts/macos-e2e
app=$(find "$out/bundle" -name '*.app' -maxdepth 2)

lsregister=/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister
cleanup() {
	pkill -f "^$out/bundle/" 2>/dev/null || true
	"$lsregister" -u "$app" || true
	rm -rf "$out/bundle" "$out/homes"
	if [ -z "$had_prefs" ] && [ -e "$prefs" ]; then
		defaults delete com.akrc.aghub.go-e2e 2>/dev/null || true
		rm -f "$prefs"
	fi
	left=$("$lsregister" -dump | grep -c "$out/bundle" || true)
	echo "after cleanup: $left LaunchServices records of this bundle; output in $out"
}
trap cleanup EXIT

"$out/e2e" -app "$app" -axdrive "$out/axdrive" -sysevents "$out/sysevents.dylib" \
	-work "$out/homes" -shots "${SHOTS:-$out/shots}" "$@"
