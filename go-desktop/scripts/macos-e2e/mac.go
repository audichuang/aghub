package main

// The scenarios: only what a real window on a real desktop shows.

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// scenarios is the whole run. Each row gets a fresh home and a fresh app;
// system.go adds those that need scripts/macos-sysevents.m.
var scenarios = []scenario{
	{name: "finder-minimal-path", run: minimalPath},
	{name: "menu-shortcuts", run: menuShortcuts},
	{name: "edit-clipboard", run: editClipboard},
	{name: "panel-open-folder", run: openPanel},
	{name: "panel-save", run: savePanel},
	{name: "close-reopen-quit", run: closeReopenQuit},
	{name: "window", run: windowStates},
	{name: "second-launch", run: twoStarts},
	{name: "voiceover-names", run: voiceOverNames},
	{name: "ime-zhuyin", run: zhuyin},
	{name: "kill-during-write", run: killDuringWrite},
	{name: "memory", firstRun: true, run: memory},
}

const store = "Library/Application Support/com.akrc.aghub/store.json"

var pages = []string{"Skills", "MCP Servers", "Coverage", "skills.sh", "Sub-agents", "Claude Code Plugins", "Inference Providers", "Settings"}

// The first menu is titled by the bundle's name.
const appMenu = process

// Opened by LaunchServices the app has launchd's PATH; the fake claude is found
// only if the login shell's is read.
func minimalPath(t *T) {
	t.page("Claude Code Plugins")
	t.wait("sample")
	t.shot("plugins-from-login-path")
	if log := t.read("../app.log"); strings.Contains(log, "PATH of the login shell not read") {
		t.failf("%s", log)
	}
}

func menuShortcuts(t *T) {
	bar := t.mustAX("menubar")
	for _, want := range []string{
		"Settings...  cmd=, ", "Quit aghub  cmd=Q ", "Discover Skills  cmd=D ", "Manage MCP Servers  cmd=M ",
		"Undo  cmd=Z ", "Copy  cmd=C ", "Paste  cmd=V ", "Select All  cmd=A ", "Search  cmd=F ", "Close  cmd=W ",
	} {
		if !strings.Contains(bar, want) {
			t.failf("the menu bar lacks %q:\n%s", want, bar)
		}
	}
	const settingsPage = "Choose your preferred color scheme"
	t.act("menu", appMenu, "Settings...")
	t.wait(settingsPage)
	t.act("menu", "Agent", "Discover Skills")
	t.wait("Featured")
	t.act("menu", "Agent", "Manage MCP Servers")
	t.wait("Search servers...")
	t.act("menu", appMenu, "About aghub")
	t.wait("App Name")
	t.page("Skills")
	t.key("cmd+,")
	t.wait(settingsPage)
	t.key("cmd+d")
	t.wait("Featured")
	t.key("cmd+m")
	t.wait("Search servers...")
	// The React app's Search item does nothing either.
	before := t.dump()
	t.key("cmd+f")
	if t.dump() != before {
		t.notef("Cmd+F changed the window")
	}
}

func (t *T) clipboard(verb string) {
	if out, err := output(nil, "", *drive, "clipboard", verb, filepath.Join(t.dir, "clipboard")); err != nil {
		t.failf("clipboard %s: %s", verb, out)
	}
}

func paste() string {
	out, _ := output([]string{"LANG=en_US.UTF-8"}, "", "/usr/bin/pbpaste")
	return out
}

func (t *T) field(want string) {
	t.until("the search field holds "+want, func() bool {
		return strings.Contains(t.dump(), `desc="Search skills..." value="`+want+`"`)
	})
}

func editClipboard(t *T) {
	t.clipboard("save")
	defer t.clipboard("restore")
	t.page("Skills")
	t.act("focus", "TextField", "Search skills...")
	t.typeText("canary")
	t.field("canary")
	t.key("cmd+a")
	t.key("cmd+c")
	t.until("Cmd+C copied the selection", func() bool { return paste() == "canary" })
	t.key("cmd+x")
	t.until("Cmd+X cut it", func() bool { return !strings.Contains(t.dump(), `value="canary"`) })
	t.key("cmd+v")
	t.key("cmd+v")
	t.field("canarycanary")
	t.key("cmd+z")
	t.field("canary")
	t.key("cmd+shift+z")
	t.field("canarycanary")
	t.shot("edit-paste")
}

func (t *T) onScreen() bool {
	out, err := t.ax("window")
	return err == nil && out != ""
}

// dock is the click on the Dock icon: LaunchServices asks the running app to
// reopen.
func (t *T) dock() { t.openApp([]string{"-a", *appPath}, nil) }

func closeReopenQuit(t *T) {
	t.key("cmd+w")
	t.until("the window closes", func() bool { return !t.onScreen() })
	time.Sleep(time.Second)
	if !alive(t.pid) {
		t.notef("Cmd+W quits the app, so there is no Dock click after it")
		t.pid = 0
		t.launch()
	} else {
		t.dock()
		t.raise()
		if !eventually(8*time.Second, t.onScreen) {
			t.failf("Cmd+W leaves the app running without a window, and the Dock icon does not bring one back")
		}
		t.shot("reopened-from-dock")
		t.page("Skills")
		t.wait("ms2-canary")
	}
	t.key("cmd+q")
	t.exited()
}

func (t *T) frame() (x, y, w, h int) {
	out := t.mustAX("window")
	f := strings.Fields(out)
	n := func(i int) int { v, _ := strconv.Atoi(f[i]); return v }
	return n(1), n(2), n(3), n(4)
}

func windowStates(t *T) {
	t.page("Skills")
	x, y, w, h := t.frame()
	if out, err := output(nil, "", "sips", "-g", "pixelWidth", t.screenshotFile()); err == nil {
		t.notef("window %dx%d points, screenshot %s pixels wide", w, h, out[strings.LastIndexByte(out, ' ')+1:])
	}
	t.mustAX("attr", "AXMinimized", "true")
	t.until("minimised", func() bool { return !t.onScreen() })
	t.dock()
	t.raise()
	t.until("back from the Dock", t.onScreen)
	time.Sleep(time.Second)
	t.mustAX("resize", "400", "300")
	time.Sleep(time.Second)
	_, _, sw, sh := t.frame()
	if sw != 1024 || sh != 600 {
		t.failf("asked for 400x300, the window is %dx%d, not its minimum 1024x600", sw, sh)
	}
	t.wait("Settings", "ms2-canary")
	t.shot("mac-smallest-window")
	// The title bar is drawn by the app: dragging it moves the window.
	x, y, _, _ = t.frame()
	t.front()
	t.mustAX("drag", strconv.Itoa(x+400), strconv.Itoa(y+16), strconv.Itoa(x+460), strconv.Itoa(y+56))
	t.until("the title bar drags the window", func() bool { nx, ny, _, _ := t.frame(); return nx != x && ny != y })
	moved, movedY, _, _ := t.frame()
	// The next start opens it where and as it was left.
	t.signal("TERM")
	t.exited()
	t.launch()
	// The frame grows for a moment while the system animates the window open.
	var nx, ny, nw, nh int
	if !eventually(5*time.Second, func() bool {
		nx, ny, nw, nh = t.frame()
		return nx == moved && ny == movedY && nw == 1024 && nh == 600
	}) {
		t.failf("restarted at %d,%d %dx%d, left at %d,%d 1024x600", nx, ny, nw, nh, moved, movedY)
	}
}

// screenShot pictures a part of the screen, with what the system puts over it.
func (t *T) screenShot(name string, x, y, w, h int) {
	if *shots == "" {
		return
	}
	t.front()
	shotNumber++
	file := filepath.Join(*shots, fmt.Sprintf("%02d-%s.png", shotNumber, name))
	if out, err := output(nil, "", "screencapture", "-x", "-R", fmt.Sprintf("%d,%d,%d,%d", x, y, w, h), file); err != nil {
		t.failf("screencapture: %s", out)
	}
}

// screenshotFile is one throwaway picture of the window.
func (t *T) screenshotFile() string {
	file := filepath.Join(t.dir, "window.png")
	id := strings.Fields(t.mustAX("window"))[0]
	if out, err := output(nil, "", "screencapture", "-x", "-o", "-l", id, file); err != nil {
		t.failf("screencapture: %s", out)
	}
	return file
}

// pressable matches what can be pressed but has no role to say what it is.
var pressable = regexp.MustCompile(`^\s*(Group|Unknown)(/\S+)? .*\[[^\]]*Press`)

var control = regexp.MustCompile(`^\s*(Button|CheckBox|TextField|TextArea|PopUpButton|MenuButton|RadioButton|MenuItem|DisclosureTriangle|Link|Slider)\b`)

// unnamed lists the controls VoiceOver would read with no name. The window's
// own three buttons are the system's.
func unnamed(where, dump string) []string {
	var out []string
	for _, line := range strings.Split(dump, "\n") {
		if control.MatchString(line) && !strings.Contains(line, "title=") && !strings.Contains(line, "desc=") &&
			!strings.Contains(line, "Button/CloseButton") && !strings.Contains(line, "Button/FullScreenButton") && !strings.Contains(line, "Button/MinimizeButton") {
			out = append(out, where+": "+strings.TrimSpace(line))
		}
		if pressable.MatchString(line) {
			out = append(out, where+" (no role): "+strings.TrimSpace(line))
		}
	}
	return out
}

// named fails unless every control on show has a name and a role. The parts a
// scenario opens anyway are checked there, the rest in mac-voiceover-names.
func (t *T) named(where string) {
	time.Sleep(time.Second)
	if bad := unnamed(where, t.dump()); len(bad) > 0 {
		t.failf("%d controls have no name or role:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

func voiceOverNames(t *T) {
	var bad []string
	check := func(where string) {
		time.Sleep(time.Second)
		bad = append(bad, unnamed(where, t.dump())...)
	}
	for _, p := range pages {
		t.page(p)
		check(p)
	}
	for _, tab := range []string{"Agent", "Integrations", "Logs", "About"} {
		t.press("RadioButton", tab)
		check("Settings " + tab)
	}
	t.page("MCP Servers")
	t.press("MenuButton", "Add MCP server")
	check("MCP add menu")
	t.press("MenuItem", "Manual Creation")
	check("MCP form")
	t.page("Skills")
	t.press("Button", "my-notes")
	for _, d := range []string{"Delete Skill", "Tags", "Manage Agents", "Copy"} {
		t.press("Button", d)
		t.wait("Dialog desc=")
		check(d + " dialog")
		t.key("esc")
		t.gone("Dialog desc=")
	}
	if len(bad) > 0 {
		t.failf("%d controls have no name or role:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

const (
	zhuyinSource = "com.apple.inputmethod.TCIM.Zhuyin"
	// ㄓㄨˋ in the standard (大千) layout is 5 j 4.
	zhu = "5j4"
)

var fieldFrame = regexp.MustCompile(`@(-?\d+),(-?\d+),\d+x\d+$`)

// Whichever of them the user's own history puts first.
const zhuCharacters = "住注助祝柱著鑄築駐"

var zhuCharacter = regexp.MustCompile(`value="[` + zhuCharacters + `]+"`)

func (t *T) inputSource(id ...string) string {
	out, err := output(nil, "", *drive, append([]string{"inputsource"}, id...)...)
	if err != nil {
		t.failf("input source: %s", out)
	}
	return out
}

// keys types on the physical keys, which the input method reads.
func (t *T) keys(seq string) {
	for _, k := range seq {
		t.key(string(k))
	}
	time.Sleep(500 * time.Millisecond)
}

// layers are the windows on screen, of every process.
func (t *T) layers() map[string]string {
	out, err := output(nil, "", *drive, "layers", "*")
	if err != nil {
		t.failf("layers: %s", out)
	}
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if id, rest, ok := strings.Cut(line, " "); ok {
			m[id] = rest
		}
	}
	return m
}

func zhuyin(t *T) {
	before := t.inputSource()
	// Selected before the app starts: switched under a running app, its text
	// input context at times still types letters.
	t.kill()
	defer t.inputSource(before)
	t.inputSource(zhuyinSource)
	t.launch()
	t.page("Skills")
	t.press("Button", "my-notes")
	t.press("Button", "Tags")
	t.act("focus", "TextField", "Add tag")
	t.front()
	t.notef("input source while typing: %s", t.inputSource())
	t.keys(zhu)
	composing := t.dump()
	t.notef("field while composing: %s", strings.TrimSpace(lineWith(composing, `desc="Add tag"`)))
	t.shot("mac-ime-composing")
	// The marked text is drawn in the field but the accessibility value leaves
	// it out, so composing is read off the screenshot, and off the value only
	// after the commit.
	if strings.Contains(composing, "value=\"5j4\"") {
		t.failf("the keys went in as letters, not through the input method")
	}
	without := t.layers()
	t.key("down")
	var candidates []string
	eventually(5*time.Second, func() bool {
		for id, bounds := range t.layers() {
			if _, ok := without[id]; !ok {
				candidates = append(candidates, bounds)
			}
		}
		return len(candidates) > 0
	})
	x, y, w, h := t.frame()
	t.notef("windows the Down arrow opened (x y w h owner): %q; app window %d,%d %dx%d", candidates, x, y, w, h)
	t.notef("the caret's field: %s", strings.TrimSpace(lineWith(t.positioned(), `desc="Add tag"`)))
	at := fieldFrame.FindStringSubmatch(lineWith(t.positioned(), `desc="Add tag"`))
	if at == nil {
		t.failf("the field has no position")
	}
	fx, _ := strconv.Atoi(at[1])
	fy, _ := strconv.Atoi(at[2])
	// Only the field and what is under it: the rest of the screen is the developer's.
	t.screenShot("mac-ime-candidates", fx-20, fy-20, 420, 320)
	near := func(bounds string) bool {
		var cx, cy, cw, ch int
		_, err := fmt.Sscan(bounds, &cx, &cy, &cw, &ch)
		return err == nil && cx > fx-60 && cx < fx+200 && cy > fy-60 && cy < fy+120
	}
	if !slices.ContainsFunc(candidates, near) {
		t.failf("no candidate window next to the field at %d,%d: %q", fx, fy, candidates)
	}
	// The input method keeps the Esc that closes its candidates. The next one
	// ends the composition and is passed on, so the dialog closes: a native text
	// field and the React app's dialog in WebKit get the same (FINDINGS.md).
	t.key("esc")
	time.Sleep(time.Second)
	t.wait("Group/Dialog")
	for id, bounds := range t.layers() {
		if _, ok := without[id]; !ok && near(bounds) {
			t.failf("Esc left the candidates open: %s", bounds)
		}
	}
	t.shot("mac-ime-esc-once")
	t.key("esc")
	t.gone("Group/Dialog")
	t.shot("mac-ime-esc-twice")
	if s := t.read(store); strings.ContainsAny(s, zhuCharacters) {
		t.failf("Esc saved the composition: %s", s)
	}
	t.press("Button", "Tags")
	t.wait("No tags yet.")
	t.act("focus", "TextField", "Add tag")
	// A second composition, ended with Enter: the text stays, nothing submits.
	t.keys(zhu)
	t.key("return")
	t.wait("Group/Dialog", "No tags yet.")
	// ㄓㄨˋ offers 住 first until the user picks otherwise.
	if !zhuCharacter.MatchString(lineWith(t.dump(), `desc="Add tag"`)) {
		t.failf("Enter did not commit the composition into the field: %s", lineWith(t.dump(), `desc="Add tag"`))
	}
	t.shot("mac-ime-committed")
	t.key("return")
	t.gone("No tags yet.")
	t.until("the tag is saved", func() bool { return strings.ContainsAny(t.read(store), zhuCharacters) })
	t.shot("mac-ime-tag-added")
}

func (t *T) positioned() string {
	out, _ := t.ax("dump")
	return out
}

func lineWith(s, want string) string {
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, want) {
			return l
		}
	}
	return ""
}

func twoStarts(t *T) {
	t.openApp([]string{"-n", *appPath}, appArgs())
	time.Sleep(3 * time.Second)
	if ids := pids(); len(ids) != 1 || ids[0] != t.pid {
		t.failf("after a second start the processes are %v, the first was %d", ids, t.pid)
	}
	if windows := strings.Count(t.mustAX("window"), "\n") + 1; windows != 1 {
		t.failf("%d windows", windows)
	}
}

var footprintLine = regexp.MustCompile(`Footprint: ([0-9.]+) (KB|MB|GB)`)

func (t *T) footprint() float64 {
	out, err := output(nil, "", "/usr/bin/footprint", "-p", strconv.Itoa(t.pid))
	m := footprintLine.FindStringSubmatch(out)
	if err != nil || m == nil {
		t.failf("footprint: %s", out)
	}
	v, _ := strconv.ParseFloat(m[1], 64)
	return v * map[string]float64{"KB": 1.0 / 1024, "MB": 1, "GB": 1024}[m[2]]
}

// The open panel, a service of the system's, picks a folder to import.
func openPanel(t *T) {
	importFolder(t, t.dir+"/import/folder-skill")
	t.onDisk(".claude/skills/folder-skill/SKILL.md")
}

func importFolder(t *T, folder string) {
	t.page("Skills")
	t.press("MenuButton", "Add skill")
	t.press("MenuItem", "Import from File")
	t.press("Button", "Folder")
	nativeChoose(t, folder)
	t.press("Button", "Import")
}

// A folder of its own: the export being there shows the keys reached the panel,
// which the panel's starting folder would not.
func savePanel(t *T) {
	folder := filepath.Join(t.dir, "export")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.failf("%v", err)
	}
	t.page("Settings")
	t.press("RadioButton", "Logs")
	t.press("Button", "Export Logs")
	nativeChoose(t, folder)
	t.until("the export is in the chosen folder", func() bool {
		files, _ := os.ReadDir(folder)
		return len(files) > 0
	})
}

const bigFiles = 6000

func count(dir string) (n int) {
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

// kill -9 while a large skill is being copied in: what is there afterwards is
// all or nothing for the agent, and importing again works.
func killDuringWrite(t *T) {
	big := filepath.Join(t.dir, "import/big-skill")
	if err := os.MkdirAll(big, 0o755); err != nil {
		t.failf("%v", err)
	}
	data := []byte(strings.Repeat("x", 16<<10))
	for i := range bigFiles {
		if err := os.WriteFile(filepath.Join(big, "note-"+strconv.Itoa(i)+".md"), data, 0o644); err != nil {
			t.failf("%v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(big, "SKILL.md"), []byte(skill("big-skill", "Too large to copy at once.")), 0o644); err != nil {
		t.failf("%v", err)
	}
	importFolder(t, big)
	master := t.path(".aghub")
	// A staging directory or the Master itself: the first of its files.
	for end := time.Now().Add(20 * time.Second); count(master) < 50; time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.failf("the copy never started")
		}
	}
	t.signal("KILL")
	t.exited()
	entries, _ := os.ReadDir(master)
	var left []string
	for _, e := range entries {
		left = append(left, fmt.Sprintf("%s (%d files)", e.Name(), count(filepath.Join(master, e.Name()))))
	}
	granted := count(t.path(".claude/skills/big-skill/"))
	t.notef("after kill -9: ~/.aghub holds %s; the agent sees %d of %d files", strings.Join(left, ", "), granted, bigFiles+1)
	if granted != 0 && granted != bigFiles+1 {
		t.failf("the agent is left with part of a skill")
	}
	if count(master) > bigFiles+1 {
		t.failf("unexpected files in the Master store")
	}
	t.onDisk(".claude/skills/my-notes/SKILL.md")
	t.launch()
	t.page("Skills")
	t.wait("ms2-canary", "my-notes")
	t.shot("after-kill")
	importFolder(t, big)
	whole := func() bool {
		resolved, err := filepath.EvalSymlinks(t.path(".claude/skills/big-skill"))
		return err == nil && count(resolved) == bigFiles+1
	}
	if !eventually(30*time.Second, whole) {
		t.shot("import-again")
		// ../go copies straight into the Master, as crates/core does: the part a
		// killed import leaves has no SKILL.md and refuses every later one.
		if strings.Contains(t.dump(), "does not parse") {
			panic(open("a killed import leaves a partial Master that blocks importing the skill again"))
		}
		t.failf("importing again does not give the whole skill:\n%s", t.dump())
	}
}

// memory: the welcome dialog plays a video; after it, the pages are walked.
func memory(t *T) {
	t.wait("Welcome to Aghub")
	time.Sleep(5 * time.Second)
	t.notef("footprint with the welcome video: %.0f MB", t.footprint())
	t.closeWelcome()
	t.page("Skills")
	t.wait("ms2-canary")
	time.Sleep(5 * time.Second)
	t.notef("after closing it: %.0f MB", t.footprint())
	var at1 float64
	for round := 1; round <= 20; round++ {
		for _, p := range pages {
			t.front()
			t.mustAX("press", "Button", p)
			time.Sleep(150 * time.Millisecond)
		}
		if round == 1 || round%5 == 0 {
			time.Sleep(3 * time.Second)
			mb := t.footprint()
			t.notef("after %d rounds: %.0f MB", round, mb)
			if round == 1 {
				at1 = mb
			} else if round == 20 && mb-at1 > 60 {
				t.failf("it keeps growing: %.0f MB after one round, %.0f MB after 20", at1, mb)
			}
		}
	}
}
