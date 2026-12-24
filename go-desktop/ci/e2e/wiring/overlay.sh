#!/usr/bin/env bash
# Writes a go build -overlay file to $2 that fills the skills page's panel seam
# with wiring.go.txt. Prints nothing and exits 3 once the app fills it itself.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
app=$(cd "$here/../../.." && pwd)/internal/app
work=$1
out=$2
grep -q 'page.NotPorted' "$app/list_actions.go" || exit 3
mkdir -p "$work"
# The seam keeps its body under another name, so its imports stay used.
sed 's/^func (m \*Model) skillImportPanel(/func (m *Model) skillImportSeam(/' "$app/list_actions.go" >"$work/list_actions.go"
cp "$here/wiring.go.txt" "$work/zz_wired.go"
# Windows go wants drive paths, not the shell's /d/... form.
native() { if command -v cygpath >/dev/null; then cygpath -m "$1"; else printf '%s' "$1"; fi; }
printf '{"Replace":{"%s":"%s","%s":"%s"}}' \
	"$(native "$app/list_actions.go")" "$(native "$work/list_actions.go")" \
	"$(native "$app/zz_wired.go")" "$(native "$work/zz_wired.go")" >"$out"
