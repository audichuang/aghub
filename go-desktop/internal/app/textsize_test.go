package app

import (
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// Under a large text size the pages keep a readable width and scroll sideways,
// where they used to wrap a character a line.
func TestPagesStayReadableAtLargeTextSizes(t *testing.T) {
	m, tt := open(t, stub.New(stub.Options{}))
	shot := func(name string) {
		if dir := os.Getenv("AGHUB_SHOTS"); dir != "" {
			f, err := os.Create(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			png.Encode(f, tt.Image())
		}
	}
	for at, c := range map[string]struct{ file, text string }{
		"/settings":         {"settings", "選擇你偏好的配色方案"},
		"/skills?skill=pdf": {"skill-detail", "Use this skill whenever the user wants to do anything with PDF files"},
	} {
		m.Navigate(at)
		for _, scale := range []float32{1, 1.5, 2} {
			tt.SetPreferences(ui.Preferences{TextScale: scale})
			if err := m.Settle(tt, nil); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			name := "textsize-" + c.file + "-" + strconv.Itoa(int(scale*100))
			shot(name)
			// The window is 1200x800 over scale; bring the page's far side in.
			tt.Scroll(ui.Point{X: 1200/scale - 40, Y: 800/scale - 100}, 2000, 0)
			tt.Advance(time.Second)
			shot(name + "-scrolled")
			whole := ""
			for _, text := range tt.Texts() {
				if strings.HasPrefix(text, c.text) {
					whole = text
				}
			}
			r, ok := tt.Find(whole)
			if !ok || r.W < 100 {
				t.Errorf("%s at %v: %q is %v wide (found %v)", at, scale, c.text, r.W, ok)
			}
			tt.Scroll(ui.Point{X: 1200/scale - 40, Y: 800/scale - 100}, -2000, 0)
			tt.Advance(time.Second)
		}
	}
}
