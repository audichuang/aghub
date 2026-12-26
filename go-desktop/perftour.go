//go:build perftour

// A measuring build: it opens the skills page, photographs three pages, walks
// every page AGHUB_TOUR_ROUNDS (5) times and quits, logging times and memory to
// tour.txt. Never shipped, and only run over a temporary home, since it adds a
// project to the preferences.
//
//	go build -tags perftour, then AGHUB_TOUR=<folder> [AGHUB_TOUR_PROJECT=<folder>]
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	mygo "github.com/egoist/mygo"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

var started = time.Now()

func init() {
	out := os.Getenv("AGHUB_TOUR")
	if out == "" {
		return
	}
	tour = func(w *mygo.Window, model func() *app.Model) { go walk(out, w, model) }
}

func walk(out string, w *mygo.Window, model func() *app.Model) {
	report, err := os.Create(filepath.Join(out, "tour.txt"))
	if err != nil {
		panic(err)
	}
	say := func(format string, args ...any) { fmt.Fprintf(report, format+"\n", args...) }
	defer mygo.App.Quit()
	defer report.Close()

	// ui runs fn on the UI thread and waits for it.
	var m *app.Model
	ui := func(fn func()) {
		done := make(chan struct{})
		m.Env().Post(func() { fn(); close(done) })
		<-done
	}
	for m = model(); m == nil; m = model() {
		time.Sleep(5 * time.Millisecond)
	}
	// The frame that made the model mounts it; a Post before that is dropped.
	time.Sleep(50 * time.Millisecond)
	// The first page is MCP, once the app has sent itself there.
	for ready := false; !ready; time.Sleep(10 * time.Millisecond) {
		ui(func() { ready = m.Ready() && m.Location() != "/" })
	}
	say("first page filled after %d ms", time.Since(started).Milliseconds())
	ui(func() { m.Navigate("/skills") })
	for filled := false; !filled; time.Sleep(10 * time.Millisecond) {
		ui(func() { filled = m.Selected() != "" })
		if time.Since(started) > 20*time.Second {
			ui(func() { say("never filled: ready %v loaded %v at %s", m.Ready(), m.Loaded(), m.Location()) })
			return
		}
	}
	say("skills list filled %d ms after the process started, at %.3f", time.Since(started).Milliseconds(),
		float64(time.Now().UnixMilli())/1000)

	settle := func(path string) {
		ui(func() { m.Navigate(path) })
		for quiet := 0; quiet < 5; time.Sleep(60 * time.Millisecond) {
			var loaded bool
			ui(func() { loaded = m.Loaded() })
			if loaded {
				quiet++
			} else {
				quiet = 0
			}
		}
	}
	memory := func(when string) {
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		pid := strconv.Itoa(os.Getpid())
		rss, _ := exec.Command("/bin/ps", "-o", "rss=", "-p", pid).Output()
		footprint, err := exec.Command("/usr/bin/footprint", "-p", pid).CombinedOutput()
		line := ""
		for l := range strings.SplitSeq(string(footprint), "\n") {
			if strings.Contains(l, "Footprint:") {
				line = strings.TrimSpace(l)
			}
		}
		say("%s: rss %s KB; %s %v; go heap %d KB", when, strings.TrimSpace(string(rss)), line, errText(err), stats.HeapAlloc>>10)
	}
	memory("skills page")

	pages := []string{"/skills", "/mcp", "/inference-providers", "/coverage", "/skills-sh", "/sub-agents", "/cc-plugins",
		"/settings?tab=appearance", "/settings?tab=agents", "/settings?tab=integrations", "/settings?tab=logs", "/settings?tab=application"}
	if at := os.Getenv("AGHUB_TOUR_PROJECT"); at != "" {
		var id string
		ui(func() {
			p, err := m.Env().Store.AddProject(logic.LocalConnectionID, filepath.Base(at), at)
			if err != nil {
				say("project: %v", err)
				return
			}
			id = p.ID
			m.Env().Queries.ProjectsChanged(logic.LocalConnectionID)
		})
		pages = append(pages, "/projects/"+id)
	}
	for _, shot := range []struct{ name, path string }{
		{"skills", "/skills"}, {"mcp", "/mcp"}, {"settings-agents", "/settings?tab=agents"},
	} {
		settle(shot.path)
		time.Sleep(time.Second)
		png, err := w.CapturePage()
		if err == nil {
			err = os.WriteFile(filepath.Join(out, shot.name+".png"), png, 0o644)
		}
		say("shot %s %s", shot.name, errText(err))
	}
	rounds, err := strconv.Atoi(os.Getenv("AGHUB_TOUR_ROUNDS"))
	if err != nil {
		rounds = 5
	}
	for round := 1; round <= rounds; round++ {
		for _, path := range pages {
			settle(path)
		}
		time.Sleep(time.Second)
		memory("after round " + strconv.Itoa(round))
	}
	say("PATH=%s", os.Getenv("PATH"))
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
