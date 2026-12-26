package inference

import (
	"embed"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// logos are the React app's src/assets/inference-provider; marks are the two
// of @lobehub/icons-static-svg it shows for a provider without a preset.
//
//go:embed logos marks
var art embed.FS

var (
	parsed  sync.Map // embedded path to *ui.SVG
	fetched sync.Map // logo id to *ui.SVG, nil while it is on its way
)

// embedded is the drawing at path, nil when the app ships none.
func embedded(path string) *ui.SVG {
	if v, ok := parsed.Load(path); ok {
		return v.(*ui.SVG)
	}
	var svg *ui.SVG
	if b, err := art.ReadFile(path); err == nil {
		svg, _ = ui.ParseSVG(b)
	}
	parsed.Store(path, svg)
	return svg
}

// logoURL is where the logo of a preset the app does not ship is.
var logoURL = func(id string) string { return "https://models.dev/logos/" + url.PathEscape(id) + ".svg" }

var logoClient = &http.Client{Timeout: 10 * time.Second}

// logo is the source of a preset's logo, nothing until it is there.
func (v *view) logo(id string) func() ui.ImageSource {
	svg := embedded("logos/" + id + ".svg")
	if svg == nil {
		if _, started := fetched.LoadOrStore(id, (*ui.SVG)(nil)); !started {
			go v.fetchLogo(id)
		}
	}
	return func() ui.ImageSource {
		v.e.Version()
		if svg != nil {
			return svg
		}
		if got, ok := fetched.Load(id); ok && got.(*ui.SVG) != nil {
			return got.(*ui.SVG)
		}
		return nil
	}
}

func (v *view) fetchLogo(id string) {
	res, err := logoClient.Get(logoURL(id))
	if err != nil {
		fetched.Delete(id) // asked again when the logo is next drawn
		return
	}
	defer res.Body.Close()
	// A logo is a few KB; what comes from elsewhere is held to that.
	b, err := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	if err != nil || res.StatusCode != http.StatusOK {
		return
	}
	if svg, err := ui.ParseSVG(b); err == nil {
		fetched.Store(id, svg)
		v.e.Post(nil)
	}
}

func (v *view) presetMark(logo string) { kit.Logo(v.logo(logo)) }

// providerIcon is the preset's logo, or the mark of the format without one.
func (v *view) providerIcon(format api.InferenceProviderFormatDto, preset *string) {
	if preset != nil && *preset != "" {
		v.presetMark(*preset)
		return
	}
	name := "openai"
	if format == api.InferenceProviderFormatDtoAnthropic {
		name = "anthropic"
	}
	ui.Icon(embedded("marks/"+name+".svg")).Style(
		s.Width(kit.Space4), s.Height(kit.Space4), s.TextColor(kit.Foreground), s.NoShrink(true),
	)
}
