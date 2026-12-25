#!/usr/bin/env bash
# Writes a go build -overlay file to $2 that connects what the app does not
# connect yet: the skills page's panel seam (wiring.go.txt) and the deep link
# import dialog (wiring_main.go.txt). Prints nothing and exits 3 once the app
# does both itself.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../.." && pwd)
work=$1
out=$2
mkdir -p "$work"
# Windows go wants drive paths, not the shell's /d/... form.
native() { if command -v cygpath >/dev/null; then cygpath -m "$1"; else printf '%s' "$1"; fi; }
entries=()
replace() { entries+=("\"$(native "$1")\":\"$(native "$2")\""); }

app=$root/internal/app
if grep -q 'page.NotPorted' "$app/list_actions.go"; then
	# The seam keeps its body under another name, so its imports stay used.
	sed 's/^func (m \*Model) skillImportPanel(/func (m *Model) skillImportSeam(/' "$app/list_actions.go" >"$work/list_actions.go"
	sed 's/^func (m \*Model) panel() {/func (m *Model) panelSeam() {/' "$app/panel.go" >"$work/panel.go"
	cp "$here/wiring.go.txt" "$work/zz_wired.go"
	replace "$app/panel.go" "$work/panel.go"
	replace "$app/list_actions.go" "$work/list_actions.go"
	replace "$app/zz_wired.go" "$work/zz_wired.go"
fi
if grep -q 'platform.Prepare(logs, links.Receive)' "$root/main.go"; then
	sed 's/platform.Prepare(logs, links.Receive)/platform.Prepare(logs, wiredLink(\&links))/' "$root/main.go" >"$work/main.go"
	cp "$here/wiring_main.go.txt" "$work/zz_wired_main.go"
	replace "$root/main.go" "$work/main.go"
	replace "$root/zz_wired_main.go" "$work/zz_wired_main.go"
fi
[ ${#entries[@]} -gt 0 ] || exit 3
(
	IFS=,
	printf '{"Replace":{%s}}' "${entries[*]}"
) >"$out"
