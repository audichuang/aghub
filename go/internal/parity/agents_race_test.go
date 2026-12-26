package parity

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
)

// Every process that says it switched an agent off has done so, however many
// run at once, which the Rust build does not promise.
func TestAgentSettingsRace(t *testing.T) {
	s := newSandbox(t, tempBase(t), "g")
	defer s.wipe()
	ids := model.AllAgents[:20]
	results := make([]result, len(ids))
	var all sync.WaitGroup
	for i, id := range ids {
		all.Go(func() { results[i] = s.exec(goBin, "agents", "disable", string(id)) })
	}
	all.Wait()
	list := s.exec(goBin, "agents", "list", "--json")
	type row struct {
		ID      string
		Managed bool
	}
	var listed struct{ Agents []row }
	if err := json.Unmarshal([]byte(list.stdout), &listed); err != nil || len(listed.Agents) == 0 {
		t.Fatal(err, list.stdout, list.stderr)
	}
	var lost []string
	for i, id := range ids {
		on := slices.Contains(listed.Agents, row{string(id), true})
		if results[i].code != 0 {
			t.Error(id, results[i].stderr)
		} else if on {
			lost = append(lost, string(id))
		}
	}
	if len(lost) > 0 {
		t.Error("reported as disabled and still managed: ", strings.Join(lost, ", "))
	}
}
