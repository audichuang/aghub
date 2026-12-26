package inference

// ProviderDetail of inference-providers.tsx.

import (
	"context"
	"encoding/json/v2"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

const noKey = "••••••••••••••••••••••••"

func (v *view) formatLabel(format api.InferenceProviderFormatDto) string {
	t := v.e.T
	switch format {
	case api.InferenceProviderFormatDtoAnthropic:
		return t.T("inferenceFormatAnthropic")
	case api.InferenceProviderFormatDtoOpenaiCompletions:
		return t.T("inferenceFormatOpenAiCompletions")
	case api.InferenceProviderFormatDtoOpenaiResponses:
		return t.T("inferenceFormatOpenAiResponses")
	}
	return t.T("providerFormat")
}

// redact takes a key out of a message, as a server or a proxy may quote back
// what it was sent.
func redact(message, key string) string {
	if key == "" {
		return message
	}
	return strings.ReplaceAll(message, key, "••••")
}

// detail shows the provider of latinName, "" when there is none.
func (v *view) detail(latinName string) {
	t := v.e.T
	if latinName == "" {
		v.noProvider()
		return
	}
	// What the key buttons are at, kept while the provider is read again.
	revealed := ui.NewSignal("")
	revealing, copying := ui.NewSignal(false), ui.NewSignal(false)
	deleting, confirm := ui.NewSignal(false), ui.NewSignal(false)
	left := gone()
	c := ui.Current()

	// password asks for the key, telling why it could not be had.
	password := func(busy *ui.Signal[bool], fallback string, got func(string)) {
		if busy.Peek() {
			return
		}
		busy.Set(true)
		go func() {
			res, err := v.e.API.ProviderPassword(context.Background(), latinName)
			v.e.Post(func() {
				busy.Set(false)
				if *left {
					return
				}
				if err != nil {
					message := err.Error()
					if message == "" {
						message = fallback
					}
					v.danger(message)
					return
				}
				got(res.APIKey)
			})
		}()
	}
	reveal := func() {
		if revealed.Peek() != "" {
			revealed.Set("")
			return
		}
		password(revealing, t.T("inferenceProviderPasswordLoadFailed"), revealed.Set)
	}
	write := func(text, done, failed string, after func()) {
		c.WriteClipboardThen(text, func(err error) {
			after()
			if err != nil {
				v.danger(failed + ": " + redact(err.Error(), text))
				return
			}
			v.success(done)
		})
	}
	copyKey := func() {
		send := func(key string) {
			write(key, t.T("providerApiKeyCopied"), t.T("providerApiKeyCopyFailed"), func() {})
		}
		if key := revealed.Peek(); key != "" {
			send(key)
			return
		}
		password(copying, t.T("providerApiKeyCopyFailed"), send)
	}
	remove := func() {
		if deleting.Peek() {
			return
		}
		deleting.Set(true)
		go func() {
			err := v.e.API.DeleteProvider(context.Background(), latinName)
			if err == nil {
				v.e.Queries.ProviderDeleted(latinName)
			} else {
				// The server takes the agents' references away before the
				// provider, and may have stopped half way.
				v.e.Queries.ProvidersChanged()
			}
			v.e.Post(func() {
				deleting.Set(false)
				if err != nil {
					v.danger(err.Error())
					return
				}
				confirm.Set(false)
				v.success(t.T("inferenceProviderDeleted"))
				if !*left || v.panel.Peek().kind == detailPanel {
					v.show("")
				}
			})
		}()
	}

	kit.DynamicOn(func() string {
		p, ok := v.find(latinName)
		if !ok {
			return ""
		}
		b, _ := json.Marshal(p)
		return string(b)
	}, func(raw string) {
		var p api.InferenceProviderResponse
		if raw == "" || json.Unmarshal([]byte(raw), &p) != nil {
			return
		}
		scroller(func() {
			kit.Card().Children(func() {
				ui.Row().Style(s.Justify(s.SpaceBetween), s.Gap(kit.Space3), s.Align(s.Start)).Children(func() {
					ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space3), s.Align(s.Center)).Children(func() {
						v.providerIcon(p.Format, p.Preset)
						kit.Line(p.DisplayName, kit.TextXl, kit.LineXl, kit.Foreground).
							Style(s.FontWeight(s.Semibold)).Role(ui.RoleHeading).Level(2)
					})
					ui.Row().Style(s.Gap(kit.Space2), s.NoShrink(true)).Children(func() {
						iconButton(button{
							icon: "Pencil", label: t.T("editInferenceProvider"), tip: t.T("edit"), size: 44, mark: kit.Muted,
							click: func() { v.edit(latinName) },
						})
						iconButton(button{
							icon: "Trash", label: t.T("deleteInferenceProvider"), tip: t.T("delete"), size: 44, mark: kit.Muted,
							hover: kit.Danger, click: func() { confirm.Set(true) },
						})
					})
				})
				ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Stretch)).Children(func() {
					section(t.T("providerFormat"), func() {
						monoValue(func() string { return v.formatLabel(p.Format) }).Tooltip(v.formatLabel(p.Format))
					})
					section(t.T("providerApiBaseUrl"), func() {
						monoValue(func() string { return p.APIBaseURL }).Tooltip(p.APIBaseURL)
					})
					section(t.T("providerApiKey"), func() {
						ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
							preview := p.MaskedAPIKey
							if preview == "" {
								preview = noKey
							}
							// The tooltip keeps the masked form: a revealed key is not
							// put into a second place.
							monoValue(func() string {
								if key := revealed.Get(); key != "" {
									return key
								}
								return preview
							}).Tooltip(preview).Style(s.Grow(1), s.Basis(s.Px(0)))
							kit.DynamicOn(func() bool { return revealed.Get() != "" }, func(shown bool) {
								label, icon := t.T("revealProviderApiKey"), "Eye"
								if shown {
									label, icon = t.T("hideProviderApiKey"), "EyeSlash"
								}
								iconButton(button{icon: icon, label: label, filled: true, pending: revealing.Get, click: reveal})
							})
							iconButton(button{
								icon: "ClipboardDocument", label: t.T("copyProviderApiKey"), filled: true, pending: copying.Get, click: copyKey,
							})
						})
					})
					section(t.T("providerModels"), func() {
						if len(p.Models) == 0 {
							kit.Text(t.T("noProviderModels"), kit.TextSm, kit.LineSm, kit.Muted)
							return
						}
						ui.Row().Style(s.Wrap(true), s.Gap(kit.Space2)).Children(func() {
							for _, name := range p.Models {
								chip := ui.ButtonBase().Style(
									s.PaddingX(kit.Space2_5), s.PaddingY(kit.Space1), s.Radius(kit.RadiusSm), s.MaxWidth(s.Percent(100)),
									s.Background(kit.SurfaceSecondary), s.Hover(s.Background(kit.Default)), s.Cursor(s.CursorPointer),
								).Label(t.T("copyProviderModelName", "name", name)).Tooltip(name)
								chip.OnClick(func() {
									write(name, t.T("providerModelNameCopied"), t.T("providerModelNameCopyFailed"), func() {})
								})
								chip.Children(func() { kit.Line(name, kit.TextXS, 20, kit.Foreground).Style(s.Font("monospace")) })
							}
						})
					})
				})
			})
		})
		kit.AlertDialog(confirm, kit.AlertOptions{
			Title: t.T("deleteInferenceProvider"), Body: t.T("deleteInferenceProviderConfirm", "name", p.DisplayName),
			Width: 420, Danger: true, Cancel: t.T("cancel"), Confirm: t.T("delete"), Close: t.T("menu.close"),
			// Not Pending, which would put a spinner in place of the label.
			OnConfirm: remove, Disabled: deleting.Get,
		})
	})
}

// noProvider stands for the detail when there is no provider to show.
func (v *view) noProvider() {
	t := v.e.T
	kit.DynamicOn(func() string {
		st := v.providers.State()
		switch {
		case st.HasData:
			return "none"
		case st.Fetching:
			return "loading"
		}
		return "error " + errorKey(st.Err)
	}, func(state string) {
		ui.Column().Style(s.Grow(1), s.Gap(kit.Space4), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			switch {
			case state == "loading":
				kit.Spinner(32)
			case state == "none":
				kit.Text(t.T("noInferenceProviders"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.MarginBottom(kit.Space2))
				kit.SpacedButton(kit.Primary, kit.ButtonMd, kit.Space2, "Plus", t.T("createInferenceProvider"), v.create)
			default:
				kit.ErrorState(kit.ErrorLabels{
					Title: t.T("errorBoundaryTitle"), Description: t.T("errorBoundaryDescription"),
					Retry: t.T("retry"), Details: t.T("errorBoundaryDetailsToggle"),
				}, strings.TrimPrefix(state, "error "), v.providers.Refetch).Style(s.AlignSelf(s.Stretch))
			}
		})
	})
}

func section(title string, body func()) {
	ui.Column().Style(s.Gap(kit.Space1_5), s.PaddingY(kit.Space1), s.Align(s.Stretch)).Children(func() {
		kit.Text(strings.ToUpper(title), kit.TextXS, kit.LineXS, kit.Muted).
			Style(s.FontWeight(s.Medium), s.LetterSpacing(.6)).Role(ui.RoleHeading).Level(3)
		body()
	})
}

// monoValue is a value in a filled monospace box, which wraps.
func monoValue(value func() string) ui.Element {
	box := ui.Row().Style(
		s.PaddingX(kit.Space3), s.PaddingY(kit.Space2), s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary),
		s.MinWidth(s.Px(0)), s.NoShrink(true),
	)
	box.Children(func() {
		ui.Text(value).Style(
			s.Font("monospace"), s.FontSize(kit.TextXS), s.FixedLineHeight(20), s.TextColor(kit.Foreground),
			s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)),
		)
	})
	return box
}
