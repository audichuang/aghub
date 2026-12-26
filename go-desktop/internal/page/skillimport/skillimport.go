// Package skillimport is where skills come from: components/
// create-skill-panel.tsx, import-skill-panel.tsx, import-github-skill-panel.tsx,
// source-detail.tsx, source-skill-row.tsx, sync-github-skill-dialog.tsx,
// source-credential-binding-dialog.tsx, shared-skill-install-modal.tsx and
// install-target-selector.tsx.
//
// The exported constructors open queries, so call them while a component or a
// ui.DynamicOn body is made. A panel fills its parent and scrolls in it.
package skillimport

import (
	"context"
	"regexp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// Forward is the X-Aghub-Git-Tokens header for requests about source. A local
// connection sends none, which a nil Forward does.
type Forward func(ctx context.Context, source string) (string, error)

func (f Forward) header(ctx context.Context, source string) (string, error) {
	if f == nil {
		return "", nil
	}
	return f(ctx, source)
}

func (f Forward) bind(source string) query.Forward {
	if f == nil {
		return nil
	}
	return func(ctx context.Context) (string, error) { return f(ctx, source) }
}

// async runs call off the UI thread, and then on it.
func async[T any](e *page.Env, call func(context.Context) (T, error), then func(T, error)) {
	go func() {
		v, err := call(context.Background())
		e.Post(func() { then(v, err) })
	}()
}

// gone reports, later, that the component being made has left the screen: what
// lands after that has nowhere to show and is told in a toast.
func gone() func() bool {
	left := false
	ui.OnCleanup(func() { left = true })
	return func() bool { return left }
}

var userinfo = regexp.MustCompile(`(://)[^/\s@]+@`)

// redact drops the user and password of any address in s, which is where a
// pasted token ends up.
func redact(s string) string { return userinfo.ReplaceAllString(s, "$1") }

// unbroken is a stretch no line can end in: a slash, a dash or a question mark
// ends one.
var unbroken = regexp.MustCompile(`[^\s/?-]{30,}`)

// breakable lets a line end anywhere within what is too long for one, as an
// address with its query, which would run out of its card.
func breakable(text string) string {
	return unbroken.ReplaceAllStringFunc(text, func(run string) string {
		return strings.Join(strings.Split(run, ""), "\u200b")
	})
}

// said is a message of the server as it is shown.
func said(message string) string { return breakable(redact(message)) }

func reason(err error) string { return said(err.Error()) }

// loadError is page.LoadError as wide as the cards beside it.
func loadError(e *page.Env, why string, retry func()) {
	page.LoadError(e, why, retry).Style(s.MaxWidth(s.Percent(100)))
}

func projectRoot(root string) *string {
	if root == "" {
		return nil
	}
	return &root
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func scopeOf(root string) string {
	if root == "" {
		return "global"
	}
	return "project"
}

// running is a submit button while its action runs: a spinner before the
// words for it.
func running(label string) {
	kit.BusyButton(kit.Primary, kit.ButtonMd, "Spinner", label, func() bool { return true }, nil).Disabled(true)
}

// scroller is the panels' "h-full overflow-y-auto p-4 sm:p-6".
func scroller(body func()) ui.Element {
	view := ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Align(s.Stretch))
	view.Children(func() {
		ui.Column().Style(s.Padding(kit.Space6), s.Align(s.Stretch), s.NoShrink(true)).Children(body)
	})
	return view
}

// bodyInset is the side padding of a dialog's body: HeroUI's reaches 3px past
// the dialog's own.
func bodyInset(padding float32) float32 { return padding - 3 }

// panelCard is a Card headed by the panel's title.
func panelCard(title string, body func()) {
	kit.Card().Style(s.Gap(kit.Space3)).Children(func() {
		ui.Text(title).Role(ui.RoleHeading).Level(2).Style(
			s.FontSize(kit.TextXl), s.FixedLineHeight(kit.LineXl), s.FontWeight(s.Semibold), s.TextColor(kit.Foreground),
		)
		body()
	})
}

// errorAlert shows message() while there is one.
func errorAlert(message func() string) {
	kit.DynamicOn(message, func(text string) {
		if text != "" {
			kit.Notice(kit.NoticeOptions{Status: kit.StatusDanger, Description: text}).Style(s.MarginBottom(kit.Space4))
		}
	})
}

// withAgents makes body once the agents are known. The React app shows "no
// agents" while they load and when reading them fails.
func withAgents(e *page.Env, body func([]api.AgentInfo)) {
	type state struct{ loaded, failed, list string }
	kit.DynamicOn(func() state {
		a := e.Agents()
		var st state
		if a.Loaded {
			st.loaded = "yes"
			for _, info := range a.UsableInfo() {
				st.list += info.ID + "\n"
			}
		} else if a.Err != nil {
			st.failed = reason(a.Err)
		}
		return st
	}, func(st state) {
		switch {
		case st.loaded != "":
			body(e.Agents().UsableInfo())
		case st.failed != "":
			loadError(e, st.failed, e.RetryAgents)
		default:
			ui.Row().Style(s.Justify(s.Center), s.Padding(kit.Space4)).Children(func() { kit.Spinner(24) })
		}
	})
}

func mutable(agents []api.AgentInfo, scope string) []api.AgentInfo {
	return slices.DeleteFunc(agents, func(a api.AgentInfo) bool { return !logic.SupportsSkillMutation(a, scope) })
}

// agentTags is AgentSelector with variant "secondary": the picker over chosen,
// framed red with problem() under it while it returns one.
func agentTags(e *page.Env, label string, agents []api.AgentInfo, chosen *ui.Signal[[]string], problem func() string) {
	ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
		if len(agents) == 0 {
			kit.Label(label)
			kit.Text(e.T.T("noAgentsAvailable"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.FontWeight(s.Medium))
			kit.Text(e.T.T("noAgentsAvailableHelp"), kit.TextXS, kit.LineXS, kit.Muted)
			return
		}
		options := make([]kit.Option, len(agents))
		for i, a := range agents {
			options[i] = kit.Option{ID: a.ID, Label: a.DisplayName}
		}
		// HeroUI's tag group sets its label closer than the field's error.
		ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
			kit.Label(label)
			kit.InvalidTagGroup(label, options, chosen, func() bool { return problem() != "" })
		})
		kit.DynamicOn(problem, func(message string) {
			if message != "" {
				kit.ErrorText(message)
			}
		})
	})
}

// failures are the agents a fan-out did not reach, and why.
type failures struct {
	ids, lines []string
}

// eachAgent sends call for every agent at once, as the React panels do, and
// answers when all have.
func eachAgent(e *page.Env, ids []string, call func(context.Context, string) error, done func(failures)) {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = e.Agents().Name(id)
	}
	async(e, func(ctx context.Context) (failures, error) {
		errs := make([]chan error, len(ids))
		for i, id := range ids {
			errs[i] = make(chan error, 1)
			go func() { errs[i] <- call(ctx, id) }()
		}
		var f failures
		for i, id := range ids {
			if err := <-errs[i]; err != nil {
				line := e.Why(api.ErrorCode(err), reason(err))
				if len(ids) > 1 {
					line = names[i] + ": " + line
				}
				f.ids, f.lines = append(f.ids, id), append(f.lines, line)
			}
		}
		return f, nil
	}, func(f failures, _ error) {
		// A request that failed may still have written something.
		e.Queries.SkillsWritten()
		done(f)
	})
}

func (f failures) text() string { return strings.Join(f.lines, "\n") }

// busyDialog makes view each time open turns true, and keeps the dialog while
// busy is true: the X, Escape and a press outside only write open. The watch
// stands outside the branch, which closing would take away with it, and before
// it, to answer first.
func busyDialog(open, busy *ui.Signal[bool], view func()) {
	ui.Watch(open.Get, func(shown, _ bool) {
		if !shown && busy.Peek() {
			open.Set(true)
		}
	})
	kit.DynamicOn(open.Get, func(shown bool) {
		if shown {
			view()
		}
	})
}
