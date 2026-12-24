package logic

// hooks/use-multi-select.ts and hooks/use-plugin-install-state.ts.

import (
	"slices"
	"time"
)

// MultiSelect turns the key set a list reports after a click into the selection
// the app keeps: a plain click selects one, meta toggles, shift takes a range.
type MultiSelect struct {
	Always bool // multi-select mode: a plain click toggles
	last   string
}

// Click takes the keys selected before, those the list reports now and the keys
// in the order shown. It returns the new selection and the clicked key, "" when
// the sets do not differ. For a list that is one group of several, grouped keeps
// what is selected outside ordered.
func (m *MultiSelect) Click(selected, reported, ordered []string, shift, meta, grouped bool) (next []string, clicked string) {
	var outside []string
	if grouped {
		outside = filter(selected, func(k string) bool { return !slices.Contains(ordered, k) })
		selected = filter(selected, func(k string) bool { return slices.Contains(ordered, k) })
	}
	differs := func(from, to []string) string {
		if i := slices.IndexFunc(from, func(k string) bool { return !slices.Contains(to, k) }); i >= 0 {
			return from[i]
		}
		return ""
	}
	if clicked = differs(reported, selected); clicked == "" {
		clicked = differs(selected, reported)
	}
	if clicked == "" {
		return union(outside, reported), ""
	}
	from, to := slices.Index(ordered, m.last), slices.Index(ordered, clicked)
	switch {
	case shift && m.last != "" && (!grouped || from >= 0):
		if from < 0 || to < 0 {
			return union(outside, selected, []string{clicked}), clicked
		}
		span := ordered[min(from, to) : max(from, to)+1]
		if grouped {
			return union(outside, selected, span), clicked
		}
		return union(span), clicked
	case !m.Always && !meta:
		if grouped {
			m.last = clicked // even with shift held, as the hook does
			return []string{clicked}, clicked
		}
		next = []string{clicked}
	default:
		next = ToggleSelection(selected, clicked)
	}
	if !shift {
		m.last = clicked
	}
	return union(outside, next), clicked
}

// minInstalling keeps a fast install visible.
const minInstalling = 800 * time.Millisecond

// InstallFeedbackDelay is how long "installing" stays after the install ended.
func InstallFeedbackDelay(started, now time.Time) time.Duration {
	return max(0, minInstalling-now.Sub(started))
}
