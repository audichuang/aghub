package main

// What the end-to-end run cannot show on one Mac's display, drawn headless by
// MyGo: every scale, and the desktop's accessibility settings.

import (
	"errors"
	"image"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	prefs "github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func headless(t *testing.T, route string, width, height float32) *ui.Tester {
	t.Helper()
	server := httptest.NewServer(stub.New(stub.Options{Page: "skills"}))
	t.Cleanup(server.Close)
	saved := prefs.Open(filepath.Join(t.TempDir(), "store.json"))
	if err := errors.Join(saved.Migrate(), saved.SaveOnboardingProgress(logic.OnboardingProgress{HasSeenWelcome: true})); err != nil {
		t.Fatal(err)
	}
	m := app.New(api.New(server.URL+"/api/v1"), i18n.Load("en"), "", saved)
	m.Navigate(route)
	tt := ui.NewTester(m.View, width, height)
	t.Cleanup(tt.Close)
	// A spinner turns, which would count as something that moved.
	still := func() bool { return m.Loaded() && !tt.HasText("Loading") }
	if err := errors.Join(m.Settle(tt, nil), m.Settle(tt, still)); err != nil {
		t.Fatal(err)
	}
	tt.Advance(2 * time.Second)
	return tt
}

func bounds(tt *ui.Tester) (out []ui.Rect) {
	for _, a := range tt.AccessAll() {
		if a.Name == "Loading" {
			continue
		}
		out = append(out, a.Bounds)
	}
	return out
}

// cells averages a picture over 8x8 DIP cells, which hides how the edges of the
// text fall and shows anything missing or out of place.
func cells(img *image.RGBA, scale float64) (out []int) {
	cell := 8 * scale
	b := img.Bounds()
	for y := 0.0; y+cell <= float64(b.Dy()); y += cell {
		for x := 0.0; x+cell <= float64(b.Dx()); x += cell {
			sum, n := 0, 0
			for py := int(y); py < int(y+cell); py++ {
				for px := int(x); px < int(x+cell); px++ {
					sum += gray(img, px, py)
					n++
				}
			}
			out = append(out, sum/n)
		}
	}
	return out
}

func TestEveryScaleDrawsTheSame(t *testing.T) {
	for _, size := range [][2]float32{{1200, 800}, {1024, 600}} {
		tt := headless(t, "/skills", size[0], size[1])
		at1, places := cells(tt.Image(), 1), bounds(tt)
		for _, scale := range []float64{1.25, 1.5, 2, 3} {
			tt.SetScale(float32(scale))
			tt.Advance(time.Second)
			img := tt.Image()
			if got := img.Bounds().Dx(); got != int(float64(size[0])*scale) {
				t.Errorf("%v at %v: %d pixels wide", size, scale, got)
			}
			if !slices.Equal(bounds(tt), places) {
				t.Errorf("%v at %v: something moved", size, scale)
			}
			got, off := cells(img, scale), 0
			for i := range min(len(at1), len(got)) {
				if d := at1[i] - got[i]; d > 24 || d < -24 {
					off++
				}
			}
			if len(got) != len(at1) || off*100 > len(at1) {
				t.Errorf("%v at %v: %d of %d cells look different from 1x", size, scale, off, len(at1))
			}
		}
	}
}

// stillShare is the share of displaced pixels under which nothing moved.
const stillShare = .0002

// displaced is the share of pixels much brighter than both before and after the
// change img was taken during. In a dark window a fade passes between the two;
// text drawn anywhere but where it ends does not.
func displaced(img, before, after image.Image) float64 {
	if img.Bounds() != before.Bounds() || img.Bounds() != after.Bounds() {
		return 1
	}
	out := 0
	n := sample(img, func(x, y int) {
		if gray(img, x, y) > max(gray(before, x, y), gray(after, x, y))+40 {
			out++
		}
	})
	return float64(out) / float64(n)
}

func TestReduceMotionOnlyFades(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		tt := headless(t, "/skills", 1200, 800)
		tt.SetDark(true)
		tt.SetReduceMotion(reduce)
		if err := tt.Click("pdf"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(2 * time.Second)
		before := tt.Image()
		if err := tt.Click("Delete Skill"); err != nil {
			t.Fatal(err)
		}
		if !tt.HasText("Delete All") {
			t.Fatalf("reduce motion %v: the dialog did not open: %q", reduce, tt.Texts())
		}
		// A slow answer shows "Loading" first, and text that changes is not text that moves.
		for deadline := time.Now().Add(5 * time.Second); tt.HasText("Loading") && time.Now().Before(deadline); tt.Advance(0) {
			time.Sleep(time.Millisecond)
		}
		var opening []image.Image
		for range 8 {
			tt.Advance(16 * time.Millisecond)
			opening = append(opening, tt.Image())
		}
		tt.Advance(time.Second)
		after, moved := tt.Image(), 0.0
		for _, img := range opening {
			moved = max(moved, displaced(img, before, after))
		}
		t.Logf("reduce motion %v: %.3f%% displaced", reduce, 100*moved)
		if still := moved < stillShare; still != reduce {
			t.Errorf("reduce motion %v: %.3f%% of the window showed something out of place while the dialog opened", reduce, 100*moved)
		}
	}
}

func TestIncreaseContrastKeepsTheWindow(t *testing.T) {
	tt := headless(t, "/skills", 1200, 800)
	places, texts := bounds(tt), tt.Texts()
	tt.SetPreferences(ui.Preferences{HighContrast: true, TextScale: 1})
	tt.Advance(time.Second)
	if !slices.Equal(bounds(tt), places) || !slices.Equal(tt.Texts(), texts) {
		t.Error("Increase Contrast moved or changed something")
	}
}
