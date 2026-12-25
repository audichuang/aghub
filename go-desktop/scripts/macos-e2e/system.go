package main

// What the system tells the app while it is open. scripts/macos-sysevents.m,
// loaded into this run's own copy, plays the system: the settings of the Mac
// the run is on are never changed.

import (
	"image"
	"image/png"
	"os"
	"strconv"
	"strings"
	"time"
)

func init() {
	scenarios = append(scenarios,
		scenario{name: "system-appearance", system: true, run: systemAppearance},
		scenario{name: "display-1x", system: true, run: displayScale},
		scenario{name: "sleep-wake", system: true, run: sleepWake},
	)
}

// tell has the system say something, and waits until the app was told.
func (t *T) tell(what string) {
	line := "ms2: " + what + "\n"
	before := strings.Count(t.read("../app.log"), line)
	if out, err := output(nil, "", "notifyutil", "-p", "aghub-ms2."+strconv.Itoa(t.pid)+"."+what); err != nil {
		t.failf("notifyutil: %s", out)
	}
	t.until("the app was told "+what, func() bool { return strings.Count(t.read("../app.log"), line) > before })
	time.Sleep(time.Second)
}

func decode(t *T, file string) image.Image {
	f, err := os.Open(file)
	if err != nil {
		t.failf("%v", err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.failf("%s: %v", file, err)
	}
	return img
}

func (t *T) picture() image.Image { return decode(t, t.screenshotFile()) }

func gray(img image.Image, x, y int) int {
	r, g, b, _ := img.At(x, y).RGBA()
	return int(299*(r>>8)+587*(g>>8)+114*(b>>8)) / 1000
}

// sample visits a grid of an image's pixels, enough to judge a window by.
func sample(img image.Image, visit func(x, y int)) (n int) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += 3 {
		for x := b.Min.X; x < b.Max.X-1; x += 3 {
			visit(x, y)
			n++
		}
	}
	return n
}

// brightness is 0 for black to 255.
func brightness(img image.Image) int {
	sum := 0
	n := sample(img, func(x, y int) { sum += gray(img, x, y) })
	return sum / n
}

// changed is the share of pixels two pictures of the window differ in.
func changed(a, b image.Image) float64 {
	if a.Bounds() != b.Bounds() {
		return 1
	}
	differ := 0
	n := sample(a, func(x, y int) {
		if d := gray(a, x, y) - gray(b, x, y); d > 6 || d < -6 {
			differ++
		}
	})
	return float64(differ) / float64(n)
}

// sharpness is the mean step between neighbouring pixels: drawn at half the
// display's scale, the edges of the text are spread over two.
func sharpness(img image.Image) float64 {
	sum := 0
	n := sample(img, func(x, y int) { sum += max(gray(img, x, y)-gray(img, x+1, y), gray(img, x+1, y)-gray(img, x, y)) })
	return float64(sum) / float64(n)
}

// looks waits for a dark or a light window.
func (t *T) looks(dark bool) {
	var got int
	if !eventually(5*time.Second, func() bool { got = brightness(t.picture()); return dark && got < 70 || !dark && got > 200 }) {
		t.failf("dark should be %v, but the window's mean brightness is %d of 255", dark, got)
	}
}

func systemAppearance(t *T) {
	t.page("Skills")
	t.press("Button", "my-notes")
	for _, theme := range []string{"dark", "light", "dark"} {
		t.tell(theme)
		t.looks(theme == "dark")
		t.wait("~/.claude/skills/my-notes")
		t.shot("system-turned-" + theme)
	}
	// A theme chosen in the app no longer follows the system, until System is.
	t.page("Settings")
	t.press("RadioButton", "Light")
	t.looks(false)
	t.tell("light")
	t.tell("dark")
	t.looks(false)
	t.press("RadioButton", "System")
	t.looks(true)
}

func displayScale(t *T) {
	t.page("Skills")
	t.press("Button", "my-notes")
	time.Sleep(time.Second)
	own, tree := t.picture(), t.positioned()
	_, _, w, _ := t.frame()
	if own.Bounds().Dx() < 2*w {
		t.notef("this display is 1x: the whole run is drawn at 1x")
		return
	}
	t.tell("display-1x")
	low := t.picture()
	t.shot("drawn-at-1x")
	t.notef("mean step between pixels: %.2f at 2x, %.2f at 1x", sharpness(own), sharpness(low))
	if sharpness(low) > .85*sharpness(own) {
		t.failf("the window is not drawn at 1x")
	}
	if now := t.positioned(); now != tree {
		t.failf("at 1x something moved:\n%s", now)
	}
	t.press("Button", "Content")
	t.wait("Body of my-notes")
	t.press("Button", "Content")
	t.tell("display-own")
	if d := changed(own, t.picture()); d > .01 {
		t.failf("back at 2x %.1f%% of the window differs from before", 100*d)
	}
}

// sleepWake stops the app (and with it the server inside) between the two notifications, which
// is what a sleeping Mac does to them. The Mac itself stays awake.
func sleepWake(t *T) {
	const asleep = 45 * time.Second
	t.page("Skills")
	t.wait("ms2-canary")
	pid := t.pid
	t.tell("sleep")
	signal := t.signal
	defer signal("CONT")
	signal("STOP")
	if err := os.CopyFS(t.path(".claude/skills/while-asleep"), os.DirFS(t.dir+"/import/folder-skill")); err != nil {
		t.failf("%v", err)
	}
	renamed := skill("while-asleep", "Added while the app slept.")
	if err := os.WriteFile(t.path(".claude/skills/while-asleep/SKILL.md"), []byte(renamed), 0o644); err != nil {
		t.failf("%v", err)
	}
	time.Sleep(asleep)
	signal("CONT")
	t.tell("wake")
	t.press("Button", "Refresh skills")
	t.wait("while-asleep")
	t.shot("awake-again")
	// And it still writes.
	t.press("Button", "my-notes")
	t.press("Button", "Delete Skill")
	t.press("Button", "Delete All")
	t.offDisk(".claude/skills/my-notes")
	if ids := pids(); len(ids) != 1 || ids[0] != pid {
		t.failf("woke as %v, slept as %d", ids, pid)
	}
}
