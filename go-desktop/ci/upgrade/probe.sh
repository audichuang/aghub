#!/usr/bin/env bash
# Temporary: what takes the accessibility tree away once the bundle is replaced?
set -u
here=$(cd "$(dirname "$0")" && pwd)
root=$RUNNER_TEMP/Probe
cat >"$RUNNER_TEMP/ax.swift" <<'EOF'
import ApplicationServices
let app = AXUIElementCreateApplication(pid_t(CommandLine.arguments[1])!)
var v: CFTypeRef?
let e = AXUIElementCopyAttributeValue(app, "AXWindows" as CFString, &v)
print("AXWindows error", e.rawValue, "count", (v as? [AXUIElement])?.count ?? -1)
var names: CFArray?
print("names error", AXUIElementCopyAttributeNames(app, &names).rawValue, (names as? [String])?.count ?? -1)
EOF
swiftc "$RUNNER_TEMP/ax.swift" -o "$RUNNER_TEMP/ax"
pkill -x aghub; sleep 2
for way in keep delete; do
	rm -rf "$root"; mkdir -p "$root"
	cp -R "$here/../../releases/2.45.0/aghub.app" "$root/aghub.app"
	cp -R "$here/../../releases/2.45.1/aghub.app" "$root/new.app"
	open "$root/aghub.app"; sleep 6
	p=$(pgrep -f "^$root/aghub.app" | head -1)
	echo "== $way: pid $p"; "$RUNNER_TEMP/ax" "$p"
	mv "$root/aghub.app" "$root/old.app"; sleep 1; echo "moved away"; "$RUNNER_TEMP/ax" "$p"
	mv "$root/new.app" "$root/aghub.app"; sleep 1; echo "new one there"; "$RUNNER_TEMP/ax" "$p"
	if [ $way = delete ]; then rm -rf "$root/old.app"; sleep 1; echo "old one deleted"; "$RUNNER_TEMP/ax" "$p"; fi
	/usr/bin/log show --last 20s --predicate 'eventMessage CONTAINS[c] "accessib" OR process == "tccd"' --style compact 2>/dev/null | grep -i "aghub\|$p" | tail -15 | cut -c1-400
	kill "$p"; sleep 2
done
