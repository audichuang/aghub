#!/usr/bin/env bash
# Opt-in check against the real github.com with a git program that always fails
# (#120): install, check and source diff must work through REST and the ZIP
# download. Uses a throwaway home. Run from anywhere: bash go/ci/real-github.sh
set -euo pipefail
cd "$(dirname "$0")/.."

# On Windows the home comes from the OS, so only a disposable runner may run it.
windows=
case "$(uname -s)" in MINGW* | MSYS* | CYGWIN*) windows=1 ;; esac
if [ -n "$windows" ] && [ "${CI:-}" != true ]; then
    echo "on Windows this writes to the real profile: CI only" >&2
    exit 1
fi

work=$(mktemp -d)
proxy_pid=
trap '[ -z "$proxy_pid" ] || kill "$proxy_pid" 2>/dev/null || true; rm -rf "$work"' EXIT
CGO_ENABLED=0 go build -o "$work/aghub-cli${windows:+.exe}" ./cmd/aghub-cli
CGO_ENABLED=0 go build -o "$work/blockproxy${windows:+.exe}" ./ci/blockproxy
mkdir -p "$work/bin" "$work/home/.claude" "$work/data" "$work/state"
printf '#!/bin/sh\necho "git: blocked by policy" >&2\nexit 1\n' >"$work/bin/git"
printf '@echo git: blocked by policy 1>&2\r\n@exit /b 1\r\n' >"$work/bin/git.bat"
chmod +x "$work/bin/git"

if [ -n "$windows" ]; then
    home=$(cygpath -u "$USERPROFILE")
    for dir in .aghub .agents .claude/skills; do
        [ ! -e "$home/$dir" ] || { echo "refusing: $home/$dir exists" >&2; exit 1; }
    done
    # Only the stub: Git for Windows must not be findable.
    path="$work/bin:/c/Windows/System32"
else
    export HOME="$work/home"
    path="$work/bin:/usr/bin:/bin"
fi
export AGHUB_DATA_DIR="$work/data" XDG_STATE_HOME="$work/state" XDG_DATA_HOME="$work/data" XDG_CONFIG_HOME="$work/config"
unset CLAUDE_CONFIG_DIR CODEX_HOME GIT_PASSWORD

cli() {
    echo "\$ aghub-cli $*"
    PATH="$path" "$work/aghub-cli${windows:+.exe}" "$@"
    echo "exit $?"
}

PATH="$path" git --version && { echo "the stub git did not take effect" >&2; exit 1; }
cd "$work/home"
cli doctor --network
# Anonymous first, as reported: REST runs out of quota or hands over to git.
(unset GITHUB_TOKEN && cli -g -v source sync mattpocock/skills --skill grilling --install-missing --yes)
(unset GITHUB_TOKEN && cli check skills --online -g)
(unset GITHUB_TOKEN && cli source diff mattpocock/skills -g) | grep -E 'grilling|exit'

echo "== now with api.github.com blocked as well"
"$work/blockproxy${windows:+.exe}" >"$work/proxy.url" &
proxy_pid=$!
for _ in $(seq 50); do [ -s "$work/proxy.url" ] && break || sleep 0.2; done
HTTPS_PROXY=$(head -1 "$work/proxy.url")
export HTTPS_PROXY
cli doctor --network
cli -g -v source sync mattpocock/skills --skill tdd --install-missing --yes
cli -g -v check skills --online
cli -g apply-update skills --outdated --yes
cli source diff mattpocock/skills -g | grep -E 'grilling|tdd|exit'
