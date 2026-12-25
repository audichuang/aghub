#!/usr/bin/env bash
# mac.sh <old> <releases> <out>: the old app in a folder of the user takes the Go
# build through its own updater, the Go build then the next one, and the old app
# is put back over it. <old> is build-old.sh's, <releases> has 2.45.0 and 2.45.1
# of ci/release. For a throwaway runner: it writes into the home folder.
set -euo pipefail
[ -n "${GITHUB_ACTIONS:-}" ] || { echo "for a throwaway runner only" >&2; exit 2; }
old=$(cd "$1" && pwd) releases=$(cd "$2" && pwd)
mkdir -p "$3"
out=$(cd "$3" && pwd)
here=$(cd "$(dirname "$0")" && pwd)
apps=$RUNNER_TEMP/Apps
app=$apps/aghub.app
exe=$app/Contents/MacOS/aghub
prefs="$HOME/Library/Application Support/com.akrc.aghub/store.json"
log=$HOME/Library/Logs/com.akrc.aghub/aghub.log
failed=0

say() { echo "$*" | tee -a "$out/mac.txt"; }
check() { # <what> <command...>
	local what=$1
	shift
	if "$@" >/dev/null 2>&1; then say "ok   $what"; else say "FAIL $what"; failed=1; fi
}
same() { # <what> <got> <want>
	if [ "$2" = "$3" ]; then say "ok   $1: $2"; else say "FAIL $1: $2, want $3"; failed=1; fi
}
until_ok() { # <seconds> <command...>
	local end=$((SECONDS + $1))
	shift
	until "$@" >/dev/null 2>&1; do
		[ $SECONDS -lt $end ] || return 1
		sleep 0.5
	done
}
pid() { pgrep -f "^$exe" | head -1; }
running() { [ -n "$(pid)" ]; }
version() { /usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$app/Contents/Info.plist"; }
is_version() { [ "$(version)" = "$1" ] && running; }
shot() { screencapture -x "$out/$1.png" || true; }
page() { node "$here/old-app.mjs" "$1"; }
pref() { python3 -c 'import json,sys; print(json.dumps(json.load(open(sys.argv[1])).get(sys.argv[2]), sort_keys=True))' "$prefs" "$1"; }
word() { python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$here/../../internal/assets/locales/zh-Hant.json" "$1"; }
serve() { cp "$releases/$1/latest-darwin.json" "$served/latest.json"; }
# press <role> <name>: in the window of the Go app, once it is there.
press() { until_ok 20 "$out/axdrive" press "$(pid)" "$1" "$2" || { say "no $1 $2"; "$out/axdrive" dump "$(pid)" >"$out/tree.txt" || true; return 1; }; }
shows() { "$out/axdrive" dump "$(pid)" | grep -qF "$1"; }
quit_app() { kill "$(pid)" && until_ok 15 bash -c "! pgrep -f '^$exe' >/dev/null"; }

mkdir -p "$HOME/.claude/skills/pdf" "$apps"
printf -- '---\nname: pdf\ndescription: Reads PDF files.\n---\n\n# pdf\n' >"$HOME/.claude/skills/pdf/SKILL.md"
swiftc -O "$here/../../scripts/axdrive.swift" -o "$out/axdrive"
"$out/axdrive" trusted || say "     this runner does not allow Accessibility"
served=$RUNNER_TEMP/served
mkdir -p "$served"
cp -R "$releases"/* "$served"
serve 2.45.0
node "$here/server.mjs" "$served" >"$out/server.log" 2>&1 &
server=$!
until_ok 15 curl -fs http://127.0.0.1:8421/latest.json
finish() {
	shot end
	cp "$log" "$out/app.log" || true
	cp "$prefs" "$out/store.json" || true
	kill "$server" 2>/dev/null || true
	pkill -f "^$exe" 2>/dev/null || true
}
trap finish EXIT

say "== the old app, used"
tar -xzf "$old/old.app.tar.gz" -C "$apps"
codesign -dv "$app" 2>&1 | sed 's/^/     /' | tee -a "$out/mac.txt"
(cd "$app" && find . -type f | sort) >"$out/old-files.txt"
open "$app"
page seed | tee -a "$out/mac.txt"
page read | tee "$out/old.json"
sleep 3
shot old

say "== it updates itself to the Go app"
before=$(pid)
page update
until_ok 90 is_version 2.45.0 || { say "FAIL the update did not finish"; exit 1; }
until_ok 30 test "$(pid)" != "$before"
sleep 5
shot updated
same "the version in the same place" "$(version)" 2.45.0
check "it runs from there" running
check "it is the Go build" bash -c "go version -m '$exe' | grep -q egoist/mygo"
same "the identifier" "$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$app/Contents/Info.plist")" com.akrc.aghub
same "nothing beside it" "$(ls -A "$apps")" aghub.app
check "the server of the old build is gone" test ! -e "$app/Contents/Resources/binaries"
check "the signature holds" codesign --verify --deep --strict "$app"
same "copies on this Mac" "$(find /Applications "$HOME/Applications" "$RUNNER_TEMP" "${TMPDIR:-/tmp}" -name 'aghub.app' -maxdepth 4 2>/dev/null | grep -v "$releases\|/served/" | wc -l | tr -d ' ')" 1

say "== with the data of the old one"
same theme "$(pref theme)" '"dark"'
same language "$(pref language)" '"zh-Hant"'
same favourites "$(pref starredSkills | tr -d ' ')" "$(python3 -c 'import json,sys; print(json.dumps(json.load(open(sys.argv[1]))["starredSkills"]))' "$out/old.json" | tr -d ' ')"
check "one favourite" bash -c "grep -q pdf <<<'$(pref starredSkills)'"
check "the tag" bash -c "grep -q work <<<'$(pref skillTags)'"
check "the project" bash -c "grep -q /tmp/demo <<<'$(pref projects)'"
check "the project is in the window" until_ok 20 shows demo
check "the window is in Traditional Chinese" until_ok 20 shows "$(word settings)"
check "the log goes on in the same file" bash -c "grep -q rocket '$log' && grep -q 'embedded API server port' '$log'"
open "aghub://import?type=skill&source=owner/repo&name=probe"
check "a deep link reaches it" until_ok 20 shows probe
shot link
"$out/axdrive" key "$(pid)" esc || true

say "== it updates itself"
press Button "$(word settings)"
press '*' "$(word application)"
node "$here/spoil.mjs" "$releases/2.45.1/latest-darwin.json" "$served/latest.json"
press Button "$(word checkForUpdates)"
if until_ok 20 shows 2.45.1; then press Button "$(word downloadAndInstall)"; fi
check "a changed signature is refused" until_ok 40 shows "$(word updateError)"
shot refused
same "and changes nothing" "$(version)" 2.45.0
serve 2.45.1
press Button "$(word checkAgain)"
check "the next version is offered" until_ok 20 shows 2.45.1
shot offered
before=$(pid)
place=$("$out/axdrive" dump "$before" | grep "Button.*$(word downloadAndInstall)" | sed 's/.*@//; s/[x,]/ /g' | head -1)
press Button "$(word downloadAndInstall)"
until_ok 60 is_version 2.45.1
sleep 2
sample "$before" 1 -file "$out/sample.txt" >/dev/null 2>&1 || true
check "it asks for the restart" shows "$(word restartNow)"
shot installed
same "installed" "$(version)" 2.45.1
press Button "$(word restartNow)" || { read -r x y w h <<<"$place"; "$out/axdrive" click "$before" $((x + w / 2)) $((y + h / 2)); }
check "it starts again" until_ok 40 bash -c "p=\$(pgrep -f '^$exe' | head -1); [ -n \"\$p\" ] && [ \"\$p\" != '$before' ]"
sleep 4
shot restarted
press Button "$(word settings)"
press '*' "$(word application)"
check "as the new version" until_ok 20 shows 2.45.1
press Button "$(word checkForUpdates)"
check "which is up to date" until_ok 20 shows "$(word noUpdatesAvailable)"
serve 2.45.0
press Button "$(word checkAgain)"
sleep 3
check "an older version is not offered" shows "$(word noUpdatesAvailable)"
same "nothing beside it" "$(ls -A "$apps")" aghub.app

say "== the way back"
quit_app
rm -rf "$app"
tar -xzf "$old/old.app.tar.gz" -C "$apps"
open "$app"
page read | tee "$out/back.json"
shot back
same "the old app has its data" "$(cat "$out/back.json")" "$(cat "$out/old.json")"
exit $failed
