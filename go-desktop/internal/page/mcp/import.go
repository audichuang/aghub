package mcp

// components/import-mcp-panel.tsx.

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

// imported is the server an mcpServers JSON names first, ready to send.
type imported struct {
	name string
	body api.CreateMcpRequest
}

// parseImport reads the first server of text, or returns the key of why not.
func parseImport(text string) (imported, string) {
	dup := jsontext.AllowDuplicateNames(true)
	raw := jsontext.Value(text)
	if !raw.IsValid(dup) {
		return imported{}, "invalidJson"
	}
	var top struct {
		McpServers jsontext.Value `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &top, dup) != nil || top.McpServers.Kind() != '{' {
		return imported{}, "parseError"
	}
	// A map would lose which server comes first.
	d := jsontext.NewDecoder(bytes.NewReader(top.McpServers), dup)
	if _, err := d.ReadToken(); err != nil || d.PeekKind() == '}' {
		return imported{}, "parseError"
	}
	token, err := d.ReadToken()
	if err != nil {
		return imported{}, "parseError"
	}
	name := token.String()
	var c logic.McpImportConfig
	if err := json.UnmarshalDecode(d, &c); err != nil {
		return imported{}, "parseError"
	}
	kind := logic.ImportedTransportType(c)
	if kind == "" {
		return imported{}, "parseError"
	}
	var timeout *int64
	if c.Timeout != nil {
		if *c.Timeout != math.Trunc(*c.Timeout) {
			return imported{}, "parseError"
		}
		n := int64(*c.Timeout)
		timeout = &n
	}
	t := api.TransportDto{Type: kind, Timeout: timeout}
	if kind == "stdio" {
		t.Command, t.Args, t.Env = c.Command, c.Args, c.Env
		if t.Args == nil {
			t.Args = []string{}
		}
	} else {
		t.URL, t.Headers = c.URL, c.Headers
	}
	return imported{name: name, body: api.CreateMcpRequest{Name: name, Transport: t, Timeout: timeout}}, ""
}

func (v *view) importPanel() {
	t := v.e.T
	text := ui.NewSignal("")
	submitted, problem := ui.NewSignal(false), ui.NewSignal("")
	open, pending := ui.NewSignal(false), ui.NewSignal(false)
	agents := v.defaultAgents()
	refused := ui.NewSignal("")
	var parsed imported

	message := func() string {
		if submitted.Get() && strings.TrimSpace(text.Get()) == "" {
			return t.T("validationJsonRequired")
		}
		return problem.Get()
	}
	parse := func() {
		submitted.Set(true)
		problem.Set("")
		if strings.TrimSpace(text.Peek()) == "" {
			return
		}
		server, key := parseImport(text.Peek())
		if key != "" {
			problem.Set(t.T(key)) //keys: invalidJson parseError
			return
		}
		parsed = server
		refused.Set("")
		open.Set(true)
	}
	confirm := func() {
		if pending.Peek() {
			return
		}
		chosen := agents.Peek()
		if len(chosen) == 0 {
			refused.Set(t.T("validationAgentsRequired"))
			return
		}
		refused.Set("")
		pending.Set(true)
		results := make([]api.AgentOpResultResponse, len(chosen))
		body := parsed.body
		v.run(func(ctx context.Context) {
			// One at a time, so a refusal is put down to its agent.
			for i, agent := range chosen {
				results[i] = api.AgentOpResultResponse{Agent: agent, Ok: true}
				if _, err := v.e.API.CreateMcp(ctx, agent, "global", body, ""); err != nil {
					why := reason(err)
					results[i].Ok, results[i].Error = false, &why
				}
			}
		}, func() {
			pending.Set(false)
			message, failed := v.failures(results)
			switch {
			case len(failed) == 0:
				open.Set(false)
				if v.panel.Peek().kind == "import" {
					v.done("")
				}
				return
			case len(failed) == len(results):
				why := make([]string, len(results))
				for i, r := range results {
					why[i] = *r.Error
				}
				message = strings.Join(slices.Compact(why), "; ")
			}
			// Trying again must not create where it worked.
			agents.Set(failed)
			refused.Set(message)
		})
	}

	column(func() {
		kit.Card().Children(func() {
			title(t.T("importFromJson"))
			kit.Form(func() {
				kit.Field(t.T("jsonConfig"), kit.FieldOptions{Required: true, Error: message, Description: t.T("jsonConfigHelp")}, func() ui.Element {
					in := kit.TextArea(text, 3, true).Placeholder(t.T("jsonConfigPlaceholder"))
					in.Style(s.Height(300), s.Font("monospace"))
					in.OnChange(func() { problem.Set("") })
					return in.Element
				})
				ui.Row().Style(s.MarginTop(kit.Space2), s.Gap(kit.Space2), s.Justify(s.End)).Children(func() {
					kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { v.done("") })
					kit.Button(kit.Primary, kit.ButtonMd, "", t.T("parseAndImport"), parse)
				})
			}, parse)
		})
	})

	kit.Modal(open, kit.ModalOptions{Title: t.T("confirmImport"), Close: t.T("menu.close")}, func() {
		padded(kit.Space4, func() {
			kit.DynamicOn(func() string {
				if len(agents.Get()) == 0 {
					return ""
				}
				return refused.Get()
			}, func(why string) {
				if why != "" {
					kit.Notice(kit.NoticeOptions{Status: kit.StatusDanger, Description: why})
				}
			})
			kind := parsed.body.Transport.Type
			target, label := parsed.body.Transport.URL, "URL"
			if kind == "stdio" {
				target, label = parsed.body.Transport.Command, t.T("command")
			}
			for _, row := range [][2]string{{t.T("serverName"), parsed.name}, {t.T("transportType"), kind}, {label, target}} {
				ui.Column().Style(s.Gap(kit.Space1)).Children(func() {
					kit.Text(strings.ToUpper(row[0]), kit.TextXS, kit.LineXS, kit.Muted).Style(s.LetterSpacing(0.3))
					kit.Text(row[1], kit.TextSm, kit.LineSm, kit.Foreground)
				})
			}
			v.agentPicker(t.T("selectAgentsForMcp"), agents, func() string {
				if len(agents.Get()) == 0 {
					return refused.Get()
				}
				return ""
			})
		})
	}, func() {
		kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) })
		kit.DynamicOn(pending.Get, func(on bool) {
			label := t.T("confirm")
			if on {
				label = t.T("importing")
			}
			kit.Button(kit.Primary, kit.ButtonMd, "", label, confirm).Disabled(pending.Get)
		})
	})
}
