package page

// The onboarding tours point at parts of pages by name, where the React app
// selects [data-tour=name].

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

type anchorKey struct {
	e  *Env
	id string
}

var anchors sync.Map // anchorKey -> *ui.Element

// TourAnchor names el as id while what is being made shows, and returns it.
func TourAnchor(e *Env, id string, el ui.Element) ui.Element {
	key, held := anchorKey{e, id}, &el
	anchors.Store(key, held)
	ui.OnCleanup(func() { anchors.CompareAndDelete(key, held) })
	return el
}

// Anchored is the element named id that shows now.
func Anchored(e *Env, id string) (ui.Element, bool) {
	held, ok := anchors.Load(anchorKey{e, id})
	if !ok {
		return ui.Element{}, false
	}
	return *held.(*ui.Element), true
}
