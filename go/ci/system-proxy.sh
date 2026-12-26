#!/usr/bin/env bash
# The proxy set in macOS' network configuration (#120), which Go does not read.
# Changes the machine's settings, so it runs on a disposable CI runner only.
# Windows has windows-network.ps1.
set -euo pipefail
cd "$(dirname "$0")/.."
[ "${CI:-}" = true ] || { echo "changes the system proxy: CI only" >&2; exit 1; }

work=$(mktemp -d)
CGO_ENABLED=0 go build -o "$work/" ./cmd/aghub-cli ./ci/blockproxy
"$work/blockproxy" >"$work/proxy.url" &
proxy_pid=$!
services() { networksetup -listallnetworkservices | tail -n +2 | grep -v '^\*'; }
# The runner's own log upload follows the system settings too: put them back.
restore() {
    services | while IFS= read -r service; do
        sudo networksetup -setsecurewebproxystate "$service" off || true
    done
    kill "$proxy_pid" 2>/dev/null || true
}
trap restore EXIT
for _ in $(seq 50); do [ -s "$work/proxy.url" ] && break || sleep 0.2; done
address=$(head -1 "$work/proxy.url")
address=${address#http://}
services | while IFS= read -r service; do
    sudo networksetup -setsecurewebproxy "$service" 127.0.0.1 "${address##*:}"
done
sleep 2
scutil --proxy

unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy NO_PROXY no_proxy
report=$("$work/aghub-cli" doctor --network --json)
echo "$report"
# The proxy refuses api.github.com only: its failure shows the requests went
# through it, the ZIP route that they got out.
grep -q '"source": "system"' <<<"$report"
grep -q "\"url\": \"http://$address\"" <<<"$report"
jq -e '[.routes[] | {(.route): .ok}] | add | (."github-api" | not) and ."zip-download" and ."git-https"' <<<"$report"
