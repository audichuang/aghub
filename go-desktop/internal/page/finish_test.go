package page_test

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// A refused choice of agents frames every tag red, as agent-selector.tsx does.
func TestAgentSelectorFramesTagsWhenRefused(t *testing.T) {
	agents := []api.AgentInfo{{ID: "claude", DisplayName: "Claude Code"}}
	red := func(message string) bool {
		chosen := ui.NewSignalFunc[[]string](nil, slices.Equal[[]string])
		p := pagetest.Open(t, "/", func(e *page.Env, _ *ui.Route) {
			page.AgentSelector(e.T, agents, chosen, page.AgentSelectorOptions{Error: message})
		}, stub.Options{}, nil)
		tag, ok := p.AccessNamed("Claude Code")
		if !ok {
			t.Fatal("no tag")
		}
		// The middle of the tag's left edge, where its frame would run.
		img := p.Image()
		scale := float32(img.Bounds().Dx()) / 1200
		b := tag.Bounds
		c := img.RGBAAt(int(b.X*scale), int((b.Y+b.H/2)*scale))
		return int(c.R)-int(c.G) > 80
	}
	if !red("pick one") {
		t.Error("no frame on a refused choice")
	}
	if red("") {
		t.Error("a frame with nothing refused")
	}
}
