#!/usr/bin/env bash
# Runs a command beside two real aghub-api, one over seeded sample skills and
# one over none, both in a temp home: $API and $EMPTY_API are their addresses.
# Needs aghub-api and aghub-cli on PATH, and github.com to install the samples.
#
#   scripts/real-api.sh bash -c 'go run ./cmd/uishots -api "$API" -empty-api "$EMPTY_API" -outdated pdf -out /tmp/shots'
set -euo pipefail

api_bin=${AGHUB_API:-$(command -v aghub-api)}
cli_bin=${AGHUB_CLI:-$(command -v aghub-cli)}
tmp=$(mktemp -d)
pids=()
cleanup() {
	for pid in ${pids[@]+"${pids[@]}"}; do kill "$pid" 2>/dev/null || true; done
	rm -rf "$tmp"
}
trap cleanup EXIT

# env -i: per-agent overrides such as CODEX_HOME would escape the temp home.
# Without the user's keychain the update check can only answer "uncheckable".
# It execs, so call it in a subshell or in the background: $! is then the
# program itself, which cleanup can kill.
isolated() {
	local home=$1
	shift
	exec env -i HOME="$home" XDG_STATE_HOME="$home/state" XDG_CONFIG_HOME="$home/config" \
		XDG_DATA_HOME="$home/data" XDG_CACHE_HOME="$home/cache" \
		AGHUB_DATA_DIR="$home/aghub" TMPDIR="$tmp" PATH=/usr/bin:/bin "$@"
}

full=$tmp/full
none=$tmp/none
mkdir -p "$full"/.claude/skills "$full"/.codex "$none"/.claude "$none"/.codex
cd "$tmp"
(isolated "$full" "$cli_bin" -g -a claude,codex source sync anthropics/skills \
	--skill pdf,docx,skill-creator --install-missing --yes) >&2
(isolated "$full" "$cli_bin" -g -a claude,codex source sync vercel-labs/skills \
	--skill find-skills --install-missing --yes) >&2
for name in my-notes release-checklist; do
	mkdir "$full/.claude/skills/$name"
	printf -- '---\nname: %s\ndescription: A local skill with no recorded source.\n---\n\n# %s\n' \
		"$name" "$name" >"$full/.claude/skills/$name/SKILL.md"
done
echo '{"skillUsage":{"pdf":{"usageCount":12,"lastUsedAt":1798041600000},"docx":{"usageCount":3,"lastUsedAt":1797000000000}}}' >"$full/.claude.json"

# start <home> sets url to the address of an aghub-api over that home.
start() {
	isolated "$1" "$api_bin" --port 0 >"$1.log" 2>&1 &
	pids+=($!)
	local port=
	for _ in $(seq 50); do
		port=$(sed -n 's/^AGHUB_API_PORT=//p' "$1.log" | head -1)
		[ -n "$port" ] && break
		sleep 0.2
	done
	[ -n "$port" ] || { cat "$1.log" >&2; return 1; }
	url=http://127.0.0.1:$port
}
start "$full"
export API=$url
start "$none"
export EMPTY_API=$url
cd "$OLDPWD"
"$@"
