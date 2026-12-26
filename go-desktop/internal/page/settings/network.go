package settings

// The network check: "aghub-cli doctor --network" in the window (native app only).

import (
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// adviceKeys word the server's advice codes.
var adviceKeys = map[string]string{
	"useApiThenGit": "networkAdviceUseApiThenGit", "useGit": "networkAdviceUseGit",
	"useApiAndZip": "networkAdviceUseApiAndZip", "useZip": "networkAdviceUseZip",
	"apiOnly": "networkAdviceApiOnly", "importByHand": "networkAdviceImportByHand",
	"proxySignedIn": "networkAdviceProxySignedIn", "proxySignInRefused": "networkAdviceProxySignInRefused",
	"proxySignInUnsupported": "networkAdviceProxySignInUnsupported", "proxyPassword": "networkAdviceProxyPassword",
	"pacFollowed": "networkAdvicePacFollowed", "pacUnread": "networkAdvicePacUnread",
	"pacFailed": "networkAdvicePacFailed", "interceptor": "networkAdviceInterceptor",
}

// advice is the report's advice in the app's language. A line without a code,
// or with one this build does not know, keeps the server's English.
func advice(t i18n.Table, r *api.NetworkReport) []string {
	out := slices.Clone(r.Advice)
	for i, note := range r.AdviceCodes {
		adviceKey := adviceKeys[note.Code]
		if adviceKey == "" || i >= len(out) {
			continue
		}
		v := note.Values
		out[i] = t.T(adviceKey, "schemes", v["schemes"], "error", v["error"], "name", v["name"]) //keys: networkAdviceUseApiThenGit networkAdviceUseGit networkAdviceUseApiAndZip networkAdviceUseZip networkAdviceApiOnly networkAdviceImportByHand networkAdviceProxySignedIn networkAdviceProxySignInRefused networkAdviceProxySignInUnsupported networkAdviceProxyPassword networkAdvicePacFollowed networkAdvicePacUnread networkAdvicePacFailed networkAdviceInterceptor
	}
	return out
}

func (v *view) network() {
	t, c := v.e.T, ui.Current()
	report := ui.NewSignalFunc[*api.NetworkReport](nil, nil)
	running := ui.NewSignal(false)
	check := func() {
		if running.Peek() {
			return
		}
		running.Set(true)
		var got api.NetworkReport
		client := v.e.API
		v.run(func(ctx context.Context) (err error) {
			got, err = client.NetworkCheck(ctx)
			return err
		}, func(err error) {
			running.Set(false)
			if err != nil {
				v.toast(kit.StatusDanger, t.T("networkCheck"), err.Error())
				return
			}
			report.Set(&got)
		})
	}
	card().Children(func() {
		setting(t.T("networkCheck"), t.T("networkCheckDescription"), func() {
			kit.BusyButton(kit.Secondary, kit.ButtonSm, "ArrowPath", t.T("networkCheckRun"), running.Get, check).Disabled(running.Get)
		})
		kit.DynamicOn(report.Get, func(r *api.NetworkReport) {
			if r == nil {
				return
			}
			none := t.T("networkNone")
			proxy := none
			switch r.Proxy.Source {
			case "environment":
				proxy = t.T("networkProxyEnvironment", "url", r.Proxy.URL)
			case "system":
				proxy = t.T("networkProxySystem", "url", r.Proxy.URL)
			}
			fact := func(name, value string) {
				ui.Row().Style(s.Gap(kit.Space4), s.Align(s.Start)).Children(func() {
					kit.Text(name, kit.TextSm, kit.LineSm, kit.Muted).Style(s.Width(140), s.NoShrink(true))
					kit.Text(value, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0))).Selectable()
				})
			}
			ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
				fact(t.T("networkProxy"), proxy)
				if r.Proxy.PACURL != "" {
					fact(t.T("networkPac"), r.Proxy.PACURL)
				}
				login := none
				if len(r.Proxy.AuthSchemes) > 0 {
					login = strings.Join(r.Proxy.AuthSchemes, ", ")
				}
				fact(t.T("networkLogin"), login)
				authority := none
				if r.Interceptor != "" {
					authority = r.Interceptor
				}
				fact(t.T("networkAuthority"), authority)
			})
			names := map[string]string{
				"github-api": "GitHub API", "git-https": "git (HTTPS)",
				"zip-download": t.T("routeZipDownload"), "release-download": t.T("routeReleaseDownload"),
			}
			ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
				for _, route := range r.Routes {
					ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Start)).Children(func() {
						icon, color, said := "CheckCircle", kit.Success, t.T("networkRouteOk")
						if !route.OK {
							icon, color, said = "XCircle", kit.Danger, t.T("networkRouteFailed")
						}
						kit.Icon(icon, 16, color).Style(s.MarginTop(kit.Space0_5)).Label(said)
						ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
							kit.Text(names[route.Route], kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
							kit.Text(route.Detail, kit.TextXS, kit.LineXS, kit.Muted).Selectable()
						})
					})
				}
			})
			for _, line := range advice(t, r) {
				kit.Text(line, kit.TextSm, kit.LineSm, kit.Foreground).Selectable()
			}
			ui.Row().Style(s.Justify(s.End)).Children(func() {
				kit.Button(kit.Secondary, kit.ButtonSm, "ClipboardDocument", t.T("copy"), func() {
					c.WriteClipboardThen(r.Share, func(err error) {
						if err != nil {
							v.toast(kit.StatusDanger, t.T("copy"), err.Error())
							return
						}
						v.success(t.T("copied"))
					})
				})
			})
		})
	})
}
