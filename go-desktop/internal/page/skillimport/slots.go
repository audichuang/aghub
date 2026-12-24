package skillimport

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

func coverageByID(rows []api.AgentSkillCoverageDto) logic.Coverage {
	m := logic.Coverage{}
	for _, row := range rows {
		m[row.ID] = row
	}
	return m
}

func coverageReady(e *page.Env, q *page.Query[[]api.AgentSkillCoverageDto]) bool {
	return e.Agents().Loaded && q.State().HasData
}

// withCoverage makes body once the coverage is known. React shows a failed read
// as "nobody to link" and lets the install through with no agent.
func withCoverage(e *page.Env, q *page.Query[[]api.AgentSkillCoverageDto], body func(logic.Coverage)) {
	ui.DynamicOn(func() string {
		st := q.State()
		switch {
		case st.HasData:
			return "ok"
		case st.Err != nil:
			return "failed " + reason(st.Err)
		}
		return "loading"
	}, func(key string) {
		switch {
		case key == "ok":
			body(coverageByID(q.Observer.State().Data))
		case key == "loading":
			ui.Row().Style(s.Justify(s.Center), s.Padding(kit.Space2)).Children(func() { kit.Spinner(16) })
		default:
			page.LoadError(e, strings.TrimPrefix(key, "failed "), q.Refetch)
		}
	})
}

// slots are the agents that need a link, one group for each directory they
// write.
type slots struct {
	ids    []string
	agents []api.AgentInfo
	shared []string // "A + B" for each directory several write
}

func slotsOf(e *page.Env, agents []api.AgentInfo, coverage logic.Coverage) slots {
	installable := make([]string, len(agents))
	for i, a := range agents {
		installable[i] = a.ID
	}
	var out slots
	for _, group := range logic.GroupAgentsBySlot(installable, coverage) {
		var names []string
		for _, id := range group.Members {
			i := slices.Index(installable, id)
			out.ids, out.agents = append(out.ids, id), append(out.agents, agents[i])
			names = append(names, agents[i].DisplayName)
		}
		if group.Shared {
			out.shared = append(out.shared, strings.Join(names, " + "))
		}
	}
	return out
}

// keepSlotsWhole checks and unchecks a shared directory as one. React only
// ever adds the peers back, so a shared agent cannot be unchecked there.
func keepSlotsWhole(chosen *ui.Signal[[]string], coverage logic.Coverage, ids []string) {
	before := slices.Clone(chosen.Peek())
	ui.Watch(func() string { return strings.Join(chosen.Get(), "\n") }, func(string, string) {
		next := chosen.Peek()
		whole := logic.ChangeSharedSelection(before, next, coverage, ids)
		before = whole
		if !slices.Equal(slices.Sorted(slices.Values(whole)), slices.Sorted(slices.Values(next))) {
			chosen.Set(whole)
		}
	})
}

// picker is the "link targets" selector with the note on shared directories.
func (sl slots) picker(e *page.Env, chosen *ui.Signal[[]string], problem func() string) {
	t := e.T
	ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Stretch)).Children(func() {
		if len(sl.ids) == 0 {
			kit.Text(t.T("sourceInstallNoLinkTargets"), kit.TextXS, kit.LineXS, kit.Muted)
		} else {
			agentTags(e, t.T("sourceInstallLinkTargetsTitle"), sl.agents, chosen, problem)
		}
		if len(sl.shared) == 0 {
			return
		}
		ui.Column().Style(s.Gap(kit.Space1_5), s.Align(s.Stretch)).Children(func() {
			kit.Text(t.T("sourceInstallSharedSlotHint"), kit.TextXS, kit.LineXS, kit.Muted)
			ui.Row().Style(s.Wrap(true), s.Gap(kit.Space1_5), s.PaddingTop(kit.Space1)).Children(func() {
				for _, names := range sl.shared {
					kit.StatusChip(names, kit.StatusDefault, kit.ChipSecondary)
				}
			})
		})
	})
}
