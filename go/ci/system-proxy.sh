#!/usr/bin/env bash
# The proxy set in the operating system's own settings (#120), which Go does not
# read: Windows' Internet Settings, macOS' network configuration. Changes the
# machine's settings, so it runs on a disposable CI runner only.
set -euo pipefail
cd "$(dirname "$0")/.."
[ "${CI:-}" = true ] || { echo "changes the system proxy: CI only" >&2; exit 1; }

windows=
case "$(uname -s)" in
MINGW* | MSYS* | CYGWIN*) windows=1 ;;
Darwin) ;;
*) echo "no system proxy settings on this OS" && exit 0 ;;
esac

work=$(mktemp -d)
cli="$work/aghub-cli${windows:+.exe}"
CGO_ENABLED=0 go build -o "$cli" ./cmd/aghub-cli
CGO_ENABLED=0 go build -o "$work/blockproxy${windows:+.exe}" ./ci/blockproxy
"$work/blockproxy${windows:+.exe}" >"$work/proxy.url" &
proxy_pid=$!
key='HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings'
services() { networksetup -listallnetworkservices | tail -n +2 | grep -v '^\*'; }
# The runner's own log upload follows the system settings too: put them back.
restore() {
    if [ -n "$windows" ]; then
        MSYS_NO_PATHCONV=1 reg add "$key" /v ProxyEnable /t REG_DWORD /d 0 /f || true
    else
        services | while IFS= read -r service; do
            sudo networksetup -setsecurewebproxystate "$service" off || true
        done
    fi
    kill "$proxy_pid" 2>/dev/null || true
}
trap restore EXIT
for _ in $(seq 50); do [ -s "$work/proxy.url" ] && break || sleep 0.2; done
address=$(head -1 "$work/proxy.url")
address=${address#http://}

if [ -n "$windows" ]; then
    MSYS_NO_PATHCONV=1 reg add "$key" /v ProxyServer /t REG_SZ /d "$address" /f
    MSYS_NO_PATHCONV=1 reg add "$key" /v ProxyEnable /t REG_DWORD /d 1 /f
else
    services | while IFS= read -r service; do
        sudo networksetup -setsecurewebproxy "$service" 127.0.0.1 "${address##*:}"
    done
    sleep 2
    scutil --proxy
fi

unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy NO_PROXY no_proxy
report=$("$cli" doctor --network --json)
echo "$report"
# The proxy refuses api.github.com only: its failure shows the requests went
# through it, the ZIP route that they got out.
grep -q '"source": "system"' <<<"$report"
grep -q "\"url\": \"http://$address\"" <<<"$report"
jq -e '[.routes[] | {(.route): .ok}] | add | (."github-api" | not) and ."zip-download" and ."git-https"' <<<"$report"
