package app

import (
	"errors"
	"time"

	"github.com/egoist/mygo/ui"
)

// Settle runs a Tester's frames until the model has loaded what it fetches and
// the answers are on screen, for the tests and cmd/uishots.
func (m *Model) Settle(tt *ui.Tester, done func() bool) error {
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		tt.Advance(50 * time.Millisecond)
		if done == nil && m.Loaded() || done != nil && done() {
			// The detail's own reads start once the list is in.
			for range 5 {
				time.Sleep(20 * time.Millisecond)
				tt.Advance(100 * time.Millisecond)
			}
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return errors.New("the window did not settle in 20s")
}

// Query is what the search field holds.
func (m *Model) Query() string { return m.query.Peek() }

// Selected is the name of the skill the panel shows.
func (m *Model) Selected() string {
	g, _ := activeGroup(m.groups, m.selected.Peek(), m.agent.Peek())
	return g.Name
}

// Ready reports that the agents are known, so the page is mounted.
func (m *Model) Ready() bool { return m.ready }
