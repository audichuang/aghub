package mcp

// components/create-mcp-panel.tsx, edit-mcp-panel.tsx and env-editor.tsx.

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

var transportKinds = []string{"stdio", "sse", "streamable_http"}

// serverForm is what the create and edit panels type in.
type serverForm struct {
	name, kind, command, args, url, timeout *ui.Signal[string]
	env, headers                            *kit.KeyValues
	// Errors show once a submit was tried.
	submitted, pending, advanced *ui.Signal[bool]
}

func newServerForm(from api.McpResponse) *serverForm {
	t := from.Transport
	timeout := ""
	if from.Timeout != nil {
		timeout = strconv.FormatInt(*from.Timeout, 10)
	}
	kind := t.Type
	if kind == "" {
		kind = "stdio"
	}
	return &serverForm{
		name: ui.NewSignal(from.Name), kind: ui.NewSignal(kind), command: ui.NewSignal(t.Command),
		args: ui.NewSignal(logic.FormatArgs(t.Args)), url: ui.NewSignal(t.URL), timeout: ui.NewSignal(timeout),
		env: kit.NewKeyValues(sortedPairs(t.Env)...), headers: kit.NewKeyValues(sortedPairs(t.Headers)...),
		submitted: ui.NewSignal(false), pending: ui.NewSignal(false), advanced: ui.NewSignal(false),
	}
}

// sortedPairs are the rows of an env or header map, which has no order.
func sortedPairs(m *map[string]string) []kit.Pair {
	if m == nil {
		return nil
	}
	var out []kit.Pair
	for _, k := range slices.Sorted(maps.Keys(*m)) {
		out = append(out, kit.Pair{Key: k, Value: (*m)[k]})
	}
	return out
}

func keyPairs(m *kit.KeyValues) []logic.KeyPair {
	var out []logic.KeyPair
	for _, p := range m.Pairs() {
		out = append(out, logic.KeyPair{Key: p.Key, Value: p.Value})
	}
	return out
}

// The messages of each field, "" while it is valid; all follow the form.

func (v *view) nameError(f *serverForm) string {
	if f.submitted.Get() && strings.TrimSpace(f.name.Get()) == "" {
		return v.e.T.T("validationNameRequired")
	}
	return ""
}

func (v *view) commandError(f *serverForm) string {
	if f.submitted.Get() && f.kind.Get() == "stdio" && strings.TrimSpace(f.command.Get()) == "" {
		return v.e.T.T("validationCommandRequired")
	}
	return ""
}

func (v *view) urlError(f *serverForm) string {
	if f.submitted.Get() && f.kind.Get() != "stdio" {
		if key := logic.ValidateHTTPURL(f.url.Get()); key != "" {
			return v.e.T.T(key) //keys: validationUrlRequired validationUrlInvalid validationUrlProtocol
		}
	}
	return ""
}

func (v *view) timeoutError(f *serverForm) string {
	if f.submitted.Get() {
		if key := logic.ValidatePositiveInteger(f.timeout.Get()); key != "" {
			return v.e.T.T(key) //keys: validationTimeoutPositiveInteger
		}
	}
	return ""
}

func (v *view) pairsError(f *serverForm, m *kit.KeyValues) string {
	if f.submitted.Get() {
		if key := logic.KeyPairErrorMessage(logic.ValidateKeyPairs(keyPairs(m))); key != "" {
			return v.e.T.T(key) //keys: validationKeyRequired validationValueRequired validationDuplicateKey
		}
	}
	return ""
}

// check marks the form submitted and reports that it may be sent.
func (v *view) check(f *serverForm) bool {
	f.submitted.Set(true)
	// A message folded away would make the button look dead.
	if v.timeoutError(f) != "" {
		f.advanced.Set(true)
	}
	pairs := f.env
	if f.kind.Peek() != "stdio" {
		pairs = f.headers
	}
	return v.nameError(f) == "" && v.commandError(f) == "" && v.urlError(f) == "" &&
		v.timeoutError(f) == "" && v.pairsError(f, pairs) == ""
}

func (f *serverForm) transport() api.TransportDto {
	return logic.TransportFromForm(f.kind.Peek(), logic.TransportForm{
		Command: f.command.Peek(), Args: f.args.Peek(), Env: keyPairs(f.env),
		URL: f.url.Peek(), Headers: keyPairs(f.headers), Timeout: f.timeout.Peek(),
	})
}

func textField(label string, value *ui.Signal[string], placeholder string, required bool, message func() string) {
	kit.Field(label, kit.FieldOptions{Required: required, Error: message}, func() ui.Element {
		in := kit.Input(value, true).Placeholder(placeholder)
		return in.Element
	})
}

// fields are the inputs both panels share, up to the agents.
func (v *view) fields(f *serverForm) {
	t := v.e.T
	textField(t.T("name"), f.name, t.T("serverName"), true, func() string { return v.nameError(f) })
	kit.Field(t.T("transportType"), kit.FieldOptions{}, func() ui.Element {
		return kit.SelectBox(f.kind, transportKinds, kit.SelectOptions{Secondary: true, NoMark: true})
	})
	kit.DynamicOn(func() bool { return f.kind.Get() == "stdio" }, func(stdio bool) {
		ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Stretch)).Children(func() {
			if stdio {
				textField(t.T("command"), f.command, "npx", true, func() string { return v.commandError(f) })
				textField(t.T("args"), f.args, "-y @modelcontextprotocol/server-filesystem", false, nil)
				v.envEditor(f)
				return
			}
			placeholder := "http://localhost:3000/mcp"
			if f.kind.Peek() == "sse" {
				placeholder = "http://localhost:3000/sse"
			}
			textField("URL", f.url, placeholder, true, func() string { return v.urlError(f) })
			ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
				kit.Label(t.T("headers"))
				kit.KeyValueEditor(f.headers, kit.KeyValueOptions{
					Key: t.T("httpHeaderEditor.keyPlaceholder"), Value: t.T("httpHeaderEditor.valuePlaceholder"),
					Remove: t.T("remove"), Add: t.T("keyPairEditor.addPair"), Secondary: true,
					Error: func() string { return v.pairsError(f, f.headers) },
				})
			})
		})
	})
}

func (v *view) envEditor(f *serverForm) {
	t := v.e.T
	c := ui.Current()
	ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
		kit.Label(t.T("env"))
		kit.KeyValueEditor(f.env, kit.KeyValueOptions{
			Key: t.T("envEditor.keyPlaceholder"), Value: t.T("envEditor.valuePlaceholder"),
			Remove: t.T("remove"), Add: t.T("keyPairEditor.addPair"), Secondary: true,
			Error: func() string { return v.pairsError(f, f.env) },
		})
		kit.Button(kit.Ghost, kit.ButtonSm, "ClipboardDocument", t.T("envEditor.importFromClipboard"), func() {
			pairs := parseEnv(c.Clipboard().Text())
			if len(pairs) == 0 {
				v.toast(kit.StatusDanger, t.T("unknownError"), t.T("envEditor.importFromClipboard"))
				return
			}
			f.env.Set(pairs...)
		}).Style(s.AlignSelf(s.Start))
	})
}

var (
	exportPrefix = regexp.MustCompile(`(?m)^[ \t]*export[ \t]+`)
	// dotenv's LINE.
	envLine = regexp.MustCompile("(?m)^\\s*(?:export\\s+)?([\\w.-]+)(?:\\s*=\\s*?|:\\s+?)(\\s*'(?:\\\\'|[^'])*'|\\s*\"(?:\\\\\"|[^\"])*\"|\\s*`(?:\\\\`|[^`])*`|[^#\r\n]+)?\\s*(?:#.*)?$")
)

// parseEnv is env-editor.tsx's clipboard import: the export keywords stripped,
// then dotenv's parse. A repeated key keeps its last value.
func parseEnv(text string) []kit.Pair {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	var out []kit.Pair
	at := map[string]int{}
	for _, m := range envLine.FindAllStringSubmatch(exportPrefix.ReplaceAllString(text, ""), -1) {
		key, value := m[1], strings.TrimSpace(m[2])
		if len(value) >= 2 {
			if q := value[0]; (q == '"' || q == '\'' || q == '`') && value[len(value)-1] == q {
				value = value[1 : len(value)-1]
				if q == '"' {
					value = strings.ReplaceAll(strings.ReplaceAll(value, `\n`, "\n"), `\r`, "\r")
				}
			}
		}
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, kit.Pair{Key: key})
		}
		out[i].Value = value
	}
	return out
}

func (v *view) advancedFields(f *serverForm) {
	t := v.e.T
	kit.Disclosure(t.T("advanced"), f.advanced, func() {
		textField(t.T("timeout"), f.timeout, "60", false, func() string { return v.timeoutError(f) })
	})
}

// column is the scrolled column a panel sits in.
func column(body func()) {
	ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Padding(kit.Space6), s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true)).Children(body)
	})
}

func title(text string) {
	kit.Text(text, kit.TextXl, kit.LineXl, kit.Foreground).Style(s.FontWeight(s.Semibold)).Role(ui.RoleHeading)
}

// alert shows message while it has one.
func alert(status kit.Status, message func() string) {
	kit.DynamicOn(message, func(text string) {
		if text != "" {
			kit.Notice(kit.NoticeOptions{Status: status, Description: text})
		}
	})
}

// failures says which agents a batch was written for and which refused it, in
// their words, and returns the refusing ones.
func (v *view) failures(results []api.AgentOpResultResponse) (message string, failed []string) {
	t := v.e.T
	var done, reasons []string
	for _, r := range results {
		if r.Ok {
			done = append(done, r.Agent)
			continue
		}
		failed = append(failed, r.Agent)
		reasons = append(reasons, r.Agent+": "+orDefault(r.Error, "failed"))
	}
	if len(done) > 0 {
		message = t.T("batchCreateSucceededOn", "agents", strings.Join(done, ", ")) + " "
	}
	return message + t.T("batchCreateFailedOn", "failures", strings.Join(reasons, "; ")), failed
}

// agentPicker is page.AgentSelector of the agents that take servers, with the
// "secondary" tags the shared one cannot draw.
func (v *view) agentPicker(label string, chosen *ui.Signal[[]string], message func() string) {
	t := v.e.T
	type state struct {
		agents int
		text   string
	}
	kit.DynamicOn(func() state { return state{len(v.capable()), message()} }, func(now state) {
		ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
			agents := v.capable()
			if len(agents) == 0 {
				kit.Label(label)
				kit.Text(t.T("noTargetAgents"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.FontWeight(s.Medium))
				return
			}
			options := make([]kit.Option, len(agents))
			for i, a := range agents {
				options[i] = kit.Option{ID: a.ID, Label: a.DisplayName}
			}
			// HeroUI's tag group keeps its label 4px off the tags.
			ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
				kit.Label(label)
				kit.FilledTagGroup(label, options, chosen, now.text != "")
			})
			if now.text != "" {
				kit.ErrorText(now.text)
			}
		})
	})
}

func (v *view) defaultAgents() *ui.Signal[[]string] {
	var first []string
	if capable := v.capable(); len(capable) > 0 {
		first = []string{capable[0].ID}
	}
	return ui.NewSignalFunc(first, slices.Equal[[]string])
}

func (v *view) createPanel() {
	t := v.e.T
	f := newServerForm(api.McpResponse{})
	agents := v.defaultAgents()
	batch, failed := ui.NewSignal(""), ui.NewSignal("")
	submit := func() {
		if !v.check(f) || len(agents.Peek()) == 0 || f.pending.Peek() {
			return
		}
		body := api.BatchCreateMcpRequest{Agents: agents.Peek(), MCP: api.CreateMcpRequest{
			Name: strings.TrimSpace(f.name.Peek()), Transport: f.transport(),
		}}
		body.MCP.Timeout = body.MCP.Transport.Timeout
		batch.Set("")
		failed.Set("")
		f.pending.Set(true)
		var result api.AgentBatchResponse
		var err error
		v.run(func(ctx context.Context) {
			result, err = v.e.API.CreateMcpBatch(ctx, "global", body, "")
		}, func() {
			f.pending.Set(false)
			switch {
			case err != nil:
				failed.Set(t.T("createError", "error", reason(err)))
			case result.FailedCount > 0:
				// Retrying as is must not create again where it worked.
				message, rest := v.failures(result.Results)
				batch.Set(message)
				agents.Set(rest)
			case v.panel.Peek().kind == "create":
				v.done(logic.McpMergeKey(body.MCP.Transport))
			}
		})
	}
	column(func() {
		alert(kit.StatusDanger, failed.Get)
		alert(kit.StatusDanger, batch.Get)
		kit.Card().Children(func() {
			title(t.T("createMcpServer"))
			kit.Form(func() {
				v.fields(f)
				v.agentPicker(t.T("agents"), agents, func() string {
					if f.submitted.Get() && len(agents.Get()) == 0 {
						return t.T("validationAgentsRequired")
					}
					return ""
				})
				v.advancedFields(f)
				ui.Row().Style(
					// CSS keeps a sticky row inside the scroller's padding; MyGo
					// measures from its edge.
					s.Position(s.Sticky), s.Bottom(kit.Space6), s.MarginTop(-kit.Space4), s.PaddingY(kit.Space3), s.Gap(kit.Space2), s.Justify(s.End),
					s.Background(kit.Surface),
				).Children(func() {
					kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { v.done("") })
					kit.DynamicOn(f.pending.Get, func(pending bool) {
						label := t.T("create")
						if pending {
							label = t.T("creating")
						}
						kit.Button(kit.Primary, kit.ButtonMd, "", label, submit).
							Disabled(func() bool { return f.pending.Get() || len(v.capable()) == 0 })
					})
				})
			}, submit)
		})
	})
}

func (v *view) editPanel(key string) {
	t := v.e.T
	g, ok := v.group(key)
	if !ok {
		v.detailPane()
		return
	}
	primary := g.Items[0]
	f := newServerForm(primary)
	// The servers still to be written: a retry skips those already saved, which
	// a rename would no longer find.
	items := g.Items
	failed := ui.NewSignal("")
	submit := func() {
		if !v.check(f) || f.pending.Peek() {
			return
		}
		transport := f.transport()
		body := api.UpdateMcpRequest{Transport: &transport, Timeout: transport.Timeout}
		if name := strings.TrimSpace(f.name.Peek()); name != primary.Name {
			body.Name = &name
		}
		targets := items
		errs := make([]error, len(targets))
		failed.Set("")
		f.pending.Set(true)
		v.run(func(ctx context.Context) {
			var wg sync.WaitGroup
			for i, item := range targets {
				wg.Go(func() {
					_, errs[i] = v.e.API.UpdateMcp(ctx, item.Name, orDefault(item.Agent, "default"), sourceScope(item.Source), body, "")
				})
			}
			wg.Wait()
		}, func() {
			f.pending.Set(false)
			var left []api.McpResponse
			var reasons []string
			for i, err := range errs {
				if err != nil {
					left = append(left, targets[i])
					reasons = append(reasons, orDefault(targets[i].Agent, "default")+": "+reason(err))
				}
			}
			items = left
			switch {
			case len(left) > 0:
				failed.Set(t.T("saveError", "error", strings.Join(reasons, "; ")))
			case v.panel.Peek() == (panel{kind: "edit", key: key}):
				v.show(logic.McpMergeKey(transport))
			}
		})
	}
	column(func() {
		if len(g.Items) > 1 {
			names := make([]string, len(g.Items))
			for i, m := range g.Items {
				names[i] = "Default"
				if deref(m.Agent) != "" {
					names[i] = logic.Capitalize(*m.Agent)
				}
			}
			kit.Notice(kit.NoticeOptions{
				Status: kit.StatusWarning, Title: t.T("multipleAgents"),
				Description: t.T("changeWillApplyToAgents", "count", len(g.Items), "agents", strings.Join(names, ", ")),
			})
		}
		alert(kit.StatusDanger, failed.Get)
		kit.Card().Children(func() {
			title(t.T("editMcpServer"))
			kit.Form(func() {
				v.fields(f)
				v.advancedFields(f)
				ui.Row().Style(s.MarginTop(-kit.Space4), s.PaddingTop(kit.Space2), s.Gap(kit.Space2), s.Justify(s.End)).Children(func() {
					kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { v.show(key) })
					kit.DynamicOn(f.pending.Get, func(pending bool) {
						label := t.T("save")
						if pending {
							label = t.T("saving")
						}
						kit.Button(kit.Primary, kit.ButtonMd, "", label, submit).Disabled(f.pending.Get)
					})
				})
			}, submit)
		})
	})
}
