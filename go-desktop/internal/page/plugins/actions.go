package plugins

// plugin-detail/use-plugin-detail-actions.ts and the mutations of
// requests/plugins.ts.

import (
	"context"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

func (v *view) success(title, description string) {
	v.e.Toast(kit.ToastOptions{Status: kit.StatusSuccess, Title: title, Description: description})
}

func (v *view) danger(title, description string) {
	v.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: title, Description: description})
}

// run sends a write off the UI thread and calls done on it. A second press
// while the first is out does nothing.
func (v *view) run(key string, send func(context.Context) error, done func(error)) {
	if v.busy[key] {
		return
	}
	v.busy[key] = true
	v.e.Changed()
	go func() {
		err := send(context.Background())
		v.e.Post(func() {
			delete(v.busy, key)
			done(err)
		})
	}()
}

func (v *view) toggle(p api.CCPluginResponse) {
	enable := !p.Enabled
	v.run("toggle "+p.ID, func(ctx context.Context) error {
		_, err := v.e.Queries.TogglePlugin(ctx, v.e.API, p, enable)
		return err
	}, func(err error) {
		if err == nil {
			return
		}
		title := v.e.T.T("disablePlugin")
		if enable {
			title = v.e.T.T("enablePlugin")
		}
		v.danger(title, p.Name+": "+err.Error())
	})
}

// updatedVersion is what the update answer ends with.
var updatedVersion = regexp.MustCompile(`\(version: ([^()]+)\)$`)

// updatedTitle names the version now installed, or says there was nothing
// newer. The React app named the version from before the update either way, and
// wrote "vv1.0.0" or "v#abc1234".
func (v *view) updatedTitle(answer api.CCPluginUpdateResponse, installed string) string {
	if !answer.RestartRequired {
		return v.e.T.T("sourceStateCurrent")
	}
	if m := updatedVersion.FindStringSubmatch(answer.Message); m != nil {
		installed = m[1]
	}
	shown := logic.FormatPluginVersion(installed)
	if bare, ok := strings.CutPrefix(shown, "v"); ok {
		return v.e.T.T("pluginUpdated", "version", bare)
	}
	return strings.Replace(v.e.T.T("pluginUpdated", "version", shown), "v"+shown, shown, 1)
}

func (v *view) update(p api.CCPluginResponse, scope string) {
	installed := p.Version
	for _, s := range p.Scopes {
		if s.Scope == scope {
			installed = s.Version
		}
	}
	var answer api.CCPluginUpdateResponse
	var via api.ZIPNote
	v.run("update "+p.ID, func(ctx context.Context) (err error) {
		answer, err = v.e.API.UpdatePlugin(via.Context(ctx), api.CCPluginUpdateRequest{PluginID: p.ID, Scope: scope})
		if err == nil {
			v.e.Queries.PluginsWritten()
		}
		return err
	}, func(err error) {
		if err != nil {
			v.danger(err.Error(), "")
			return
		}
		hint := ""
		if answer.RestartRequired {
			hint = v.e.T.T("pluginUpdateRestartHint")
		}
		v.success(page.ViaZIP(v.e.T, v.updatedTitle(answer, installed), &via), hint)
	})
}

// reinstall uninstalls, keeping the data, and installs. Either half may have
// happened when it fails, so what is shown goes stale either way.
func (v *view) reinstall(p api.CCPluginResponse, scope string) {
	var via api.ZIPNote
	v.run("reinstall "+p.ID, func(ctx context.Context) error {
		_, err := v.e.API.ReinstallPlugin(via.Context(ctx), p.ID, scope, true)
		v.e.Queries.PluginsRemoved()
		return err
	}, func(err error) {
		if err != nil {
			v.danger(err.Error(), "")
			return
		}
		v.success(page.ViaZIP(v.e.T, v.e.T.T("pluginReinstalled"), &via), "")
	})
}

func (v *view) uninstall(p api.CCPluginResponse, scope string) {
	v.run("uninstall "+p.ID, func(ctx context.Context) error {
		_, err := v.e.API.UninstallPlugin(ctx, api.CCPluginUninstallRequest{PluginID: p.ID, Scope: scope})
		// A request that timed out may still have removed it.
		v.e.Queries.PluginsRemoved()
		return err
	}, func(err error) {
		if err != nil {
			v.danger(err.Error(), "")
			return
		}
		v.success(v.e.T.T("pluginUninstalled"), "")
	})
}

func (v *view) askUninstall(p api.CCPluginResponse, scope, name string) {
	t := v.e.T
	v.ask(&confirmation{
		title: t.T("confirmUninstallTitle"), confirm: t.T("uninstall"), status: kit.StatusDanger,
		body: func() string { return t.T("confirmUninstallDescription", "name", name) },
		run: func() {
			v.askOpen.Set(false)
			v.uninstall(p, scope)
		},
	})
}

func (v *view) askReinstall(p api.CCPluginResponse, scope string) {
	t := v.e.T
	v.ask(&confirmation{
		title: t.T("confirmReinstallTitle"), confirm: t.T("reinstall"), status: kit.StatusWarning,
		body: func() string { return t.T("confirmReinstallDescription", "name", p.Name) },
		run: func() {
			v.askOpen.Set(false)
			v.reinstall(p, scope)
		},
	})
}

func (v *view) openFolder(id, scope string) {
	v.run("folder "+id, func(ctx context.Context) error {
		return v.e.API.OpenPluginFolder(ctx, id, scope)
	}, func(err error) {
		if err != nil {
			v.danger(v.e.T.T("openFolder"), err.Error())
		}
	})
}

func (v *view) openInEditor(id, scope, skill string, editor api.CodeEditorType) {
	v.run("edit "+id+" "+skill, func(ctx context.Context) error {
		return v.e.API.OpenPluginSkillInEditor(ctx, api.CCPluginOpenSkillInEditorRequest{
			PluginID: id, Scope: scope, SkillName: skill, Editor: editor,
		})
	}, func(err error) {
		if err != nil {
			v.danger(v.e.T.T("editInEditor"), err.Error())
		}
	})
}

func (v *view) openURL(c *ui.Context, url string) {
	c.OpenURLThen(url, func(err error) {
		if err != nil {
			v.danger(v.e.T.T("openRepository"), err.Error())
		}
	})
}
