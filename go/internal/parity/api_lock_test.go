package parity

import (
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// Another process holds a project's mutation lock. Only what needs that lock
// fails; a write queued behind it in the same server outlasts the wait of the
// ones before it, and whatever takes no lock answers at once.
func TestAPIBusyLock(t *testing.T) {
	oracle, version := apiOracle(t)
	base := tempBase(t)
	const mcp = `{"name":"q","transport":{"type":"stdio","command":"x"}}`
	calls := []apiCall{ // sent in this order, a second apart: a busy machine reorders closer ones
		send("POST /agents/cursor/mcps?scope=project&project_root={PROJ}", mcp),
		send("POST /agents/claude/mcps?scope=project&project_root={PROJ}", mcp),
		send("POST /agents/cursor/mcps?scope=project&project_root={PROJ}/free", mcp),
		send("POST /agents/cursor/mcps", "{"),
		send("POST /agents/cursor/mcps?scope=nope", mcp),
		send("PUT /agents/disabled", `{"agents":[]}`),
		get("/agents/cursor/mcps?scope=project&project_root={PROJ}"),
	}
	type answer struct {
		apiAnswer
		atOnce bool
	}
	type side struct {
		s       *sandbox
		url     string
		answers []answer
		tree    string
	}
	start := func(name, bin, as string) *side {
		s := apiSandbox(t, base, name)
		s.mkdir(s.Project + "/free")
		url, _ := startAPI(t, s, bin, as)
		return &side{s: s, url: url, answers: make([]answer, len(calls))}
	}
	run := func(sides ...*side) {
		var scopes []lock.Scope
		for _, x := range sides {
			scopes = append(scopes, lock.Project(x.s.Project))
		}
		held, err := lock.Acquire("parity", scopes...)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Release()
		var waiting sync.WaitGroup
		for i, c := range calls {
			for _, x := range sides {
				waiting.Go(func() {
					began := time.Now()
					a := ask(t, x.s, x.url, c)
					x.answers[i] = answer{a, time.Since(began) < 5*time.Second}
				})
			}
			time.Sleep(time.Second)
		}
		waiting.Wait()
	}
	var o, g *side
	if runtime.GOOS == "windows" { // the oracle uses the one real profile
		o = start("o", oracle, "")
		run(o)
		o.tree = o.s.writeTree()
		o.s.wipe()
		g = start("g", goBin, version)
		run(g)
		g.tree = g.s.writeTree()
	} else {
		o, g = start("o", oracle, ""), start("g", goBin, version)
		run(o, g)
		o.tree, g.tree = o.s.writeTree(), g.s.writeTree()
	}
	// Intentional: with Go the selection of agents waits for the lock too, here
	// behind the requests of the same server.
	if g.answers[5].atOnce {
		t.Error("PUT /agents/disabled did not wait for the mutation lock")
	}
	g.answers[5].atOnce = true
	for i, c := range calls {
		if g.answers[i] != o.answers[i] {
			t.Errorf("%s:\n--- oracle %+v\n--- go %+v", c.request, o.answers[i], g.answers[i])
		}
	}
	if g.tree != o.tree {
		t.Error("files differ\n" + lineDiff(o.tree, g.tree))
	}
	// The scenario itself, so that both sides failing alike is no pass.
	want := []int{409, 409, 201, 400, 400, 200, 200}
	var got []int
	for _, a := range o.answers {
		got = append(got, a.status)
	}
	if !slices.Equal(got, want) || !strings.Contains(o.answers[0].body, "SKILL_MUTATION_LOCK_BUSY") ||
		o.answers[2].atOnce || !o.answers[5].atOnce {
		t.Errorf("not the intended scenario: %+v", o.answers)
	}
	g.s.wipe()
}
