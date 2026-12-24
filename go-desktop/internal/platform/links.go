package platform

import (
	"log"
	"log/slog"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

// Links answers the deep links as src/App.tsx does. The one that starts the app
// arrives before the window has a view, so its answer waits for Ready.
type Links struct {
	c      *ui.Context
	t      i18n.Table
	failed []string
}

// Receive is the link function of Prepare.
func (l *Links) Receive(intent *logic.DeepLinkIntent, errKey string) {
	if intent == nil {
		slog.Warn("deep link: " + errKey)
		l.failed = append(l.failed, errKey)
		l.show()
		return
	}
	// The import dialog is not ported. Not the URL: an MCP link can carry
	// secrets.
	log.Printf("deep link: %s %q", intent.Kind, intent.Name)
}

// Ready gives the window's context and strings; call it in the view.
func (l *Links) Ready(c *ui.Context, t i18n.Table) {
	l.c, l.t = c, t
	c.Post(l.show)
}

func (l *Links) show() {
	if l.c == nil {
		return
	}
	for _, key := range l.failed {
		// The type kit.Toasts draws as HeroUI's toast.danger.
		l.c.AddToast(ui.Toast{Title: l.t.T(key), Type: "danger"})
	}
	l.failed = nil
}
