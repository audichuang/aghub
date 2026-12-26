#!/usr/bin/env bash
# smoke.sh <assets> <version>: the files of a release that this system runs, started
# from the release's own archives. For a throwaway runner: on Linux it installs
# the packages. What updates an installed app is in go-desktop-upgrade.yml.
set -euo pipefail
[ -n "${GITHUB_ACTIONS:-}" ] || { echo "for a throwaway runner only" >&2; exit 2; }
assets=$(cd "$1" && pwd) version=${2#v}
apt=$(cd "$(dirname "$0")/../../.." && pwd)/scripts/ci-apt-install.sh # for a slow mirror
work=$(mktemp -d)
cd "$work"
export AGHUB_DATA_DIR=$work/data

ext='' pack=tar.gz
case "$RUNNER_OS-$RUNNER_ARCH" in
macOS-ARM64) triple=aarch64-apple-darwin ;;
Linux-X64) triple=x86_64-unknown-linux-gnu ;;
Linux-ARM64) triple=aarch64-unknown-linux-gnu ;;
Windows-X64) triple=x86_64-pc-windows-msvc ext=.exe pack=zip ;;
Windows-ARM64) triple=aarch64-pc-windows-msvc ext=.exe pack=zip ;;
*) echo "nothing is released for $RUNNER_OS-$RUNNER_ARCH" >&2; exit 2 ;;
esac

says() { # <version it is> <command...>
	local want=$1 got
	shift
	got=$("$@" | tr -d '\r')
	[ "$got" = "$want" ] || { echo "$1 says $got, not $want" >&2; exit 1; }
	echo "ok   $got"
}
until_ok() { # <seconds> <command...>
	local end=$((SECONDS + $1))
	shift
	until "$@" >/dev/null 2>&1; do
		[ $SECONDS -lt $end ] || return 1
		sleep 0.5
	done
}

for name in aghub-cli aghub-api; do
	if [ $pack = zip ]; then
		"$SYSTEMROOT/System32/tar.exe" -xf "$assets/$name-$triple.zip"
	else
		tar -xzf "$assets/$name-$triple.tar.gz"
	fi
	says "$name $version" "./$name$ext" --version
done
"./aghub-cli$ext" --help >/dev/null

"./aghub-api$ext" --port 0 >api.log 2>&1 &
api=$!
until_ok 20 grep -q '^AGHUB_API_PORT=' api.log || { cat api.log; exit 1; }
port=$(tr -d '\r' <api.log | sed -n 's/^AGHUB_API_PORT=//p')
curl -fsS --max-time 20 -o agents.json "http://127.0.0.1:$port/api/v1/agents"
kill $api
grep -q '"claude"' agents.json
echo "ok   aghub-api answers"

if [ "$RUNNER_OS" = macOS ]; then
	mkdir disk
	hdiutil attach -quiet -nobrowse -readonly -mountpoint disk "$assets/aghub_mac_arm.dmg"
	codesign --verify --deep --strict disk/aghub.app
	says "$version" /usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' disk/aghub.app/Contents/Info.plist
	hdiutil detach -quiet -force "$work/disk"
fi

[ "$RUNNER_OS-$RUNNER_ARCH" = Linux-X64 ] || exit 0

# starts <what> <command...>: its window comes up, on a screen of its own.
window() { xwininfo -root -tree | grep -E '"aghub".* [0-9]{3,}x[0-9]{3,}\+'; }
starts() {
	local what=$1
	shift
	HOME=$work XDG_CONFIG_HOME=$work/config XDG_DATA_HOME=$work/share XDG_CACHE_HOME=$work/cache \
		GDK_BACKEND=x11 GSK_RENDERER=cairo dbus-run-session -- xvfb-run -a -s "-screen 0 1400x900x24" bash -c "$(declare -f until_ok window)"'
		"$@" -no-keyring >app.log 2>&1 &
		app=$!
		until_ok 90 window && kill -0 $app
		code=$?
		kill $app
		exit $code' _ "$@" || { cat app.log; echo "$what did not start" >&2; exit 1; }
	echo "ok   $what starts"
}
# The way of a 2.44.3: its updater runs dpkg -i on what it fetched.
curl -fsSL -o old.deb https://github.com/audichuang/aghub/releases/download/v2.44.3/aghub_2.44.3_amd64.deb
"$apt" ./old.deb xvfb x11-utils dbus-x11 >apt.log 2>&1 || { tail -20 apt.log; exit 1; }
says 2.44.3 dpkg-query -W -f '${Version}' aghub
if sudo dpkg -i "$assets/aghub_${version}_amd64.deb" >dpkg.log 2>&1; then
	echo "ok   dpkg takes it over the old one"
else
	# Where GTK 4 is missing it refuses and leaves the old one as it was.
	grep -q 'pre-depend' dpkg.log || { cat dpkg.log; exit 1; }
	says 2.44.3 dpkg-query -W -f '${Version}' aghub
	"$apt" "$assets/aghub_${version}_amd64.deb" >apt.log 2>&1 || { tail -20 apt.log; exit 1; }
fi
says "$version" dpkg-query -W -f '${Version}' aghub
starts "the .deb" /usr/bin/aghub
install -m 755 "$assets/aghub-linux.AppImage" aghub.AppImage
starts "the AppImage" ./aghub.AppImage
