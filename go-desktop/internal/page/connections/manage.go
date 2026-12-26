package connections

// components/manage-connections-dialog.tsx.

import (
	"context"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

const scrollAfter = 50 * time.Millisecond

type dialog struct {
	m                               *Manager
	open, confirm, showErrors       *ui.Signal[bool]
	label, target, user, port, path *ui.Signal[string]

	editing string // the id being edited, "" while adding
	result  *TestResult
	written int // counts edits of the form: a late result describes an older one

	testing, reinstalling, removing, disconnecting bool

	hosts        []SSHConfigHost
	hostsErr     error
	hostsAsking  bool
	localVersion string
}

func newDialog(m *Manager) *dialog {
	d := &dialog{
		m: m, open: ui.NewSignal(false), confirm: ui.NewSignal(false), showErrors: ui.NewSignal(false),
		label: ui.NewSignal(""), target: ui.NewSignal(""), user: ui.NewSignal(""), port: ui.NewSignal(""), path: ui.NewSignal(""),
	}
	t := m.e.T
	ui.Watch(d.form, func(logic.ConnectionForm, logic.ConnectionForm) {
		d.written++
		if d.result != nil {
			d.result = nil
			m.e.Changed()
		}
	})
	ui.Watch(d.open.Get, func(open, _ bool) {
		if !open {
			d.reset()
		}
	})
	kit.ScrollModal(d.open, kit.ModalOptions{Title: t.T("connManageTitle"), Width: 512, Close: t.T("menu.close")}, 85, kit.Space4, 20, d.body, d.footer)
	kit.IconAlertDialog(d.confirm, "ExclamationTriangle", func() string { return t.T("connForceReinstallAction") }, kit.AlertOptions{
		Title: t.T("connForceReinstallConfirmTitle"), Body: t.T("connForceReinstallConfirmBody"), Width: 420,
		Cancel: t.T("cancel"), Close: t.T("menu.close"),
		OnConfirm: d.reinstall,
	})
	return d
}

func (d *dialog) form() logic.ConnectionForm {
	return logic.ConnectionForm{
		Label: d.label.Get(), SSHTarget: d.target.Get(), User: d.user.Get(), Port: d.port.Get(), RemoteAghubPath: d.path.Get(),
	}
}

func (d *dialog) fill(f logic.ConnectionForm) {
	d.label.Set(f.Label)
	d.target.Set(f.SSHTarget)
	d.user.Set(f.User)
	d.port.Set(f.Port)
	d.path.Set(f.RemoteAghubPath)
}

func (d *dialog) reset() {
	d.editing, d.result = "", nil
	d.fill(logic.ConnectionForm{})
	d.showErrors.Set(false)
	d.confirm.Set(false)
	d.m.e.Changed()
}

func (d *dialog) show() {
	d.open.Set(true)
	d.askHosts()
	go func() {
		version, err := d.m.backend.LocalAPIVersion(context.Background())
		if err == nil {
			d.m.e.Post(func() { d.localVersion = version })
		}
	}()
}

func (d *dialog) askHosts() {
	if d.hostsAsking {
		return
	}
	d.hostsAsking, d.hostsErr = true, nil
	d.m.e.Changed()
	go func() {
		hosts, err := d.m.backend.SSHConfigHosts(context.Background())
		d.m.e.Post(func() {
			d.hostsAsking, d.hostsErr = false, err
			if err == nil {
				d.hosts = hosts
			}
		})
	}()
}

func (d *dialog) busy() bool {
	d.m.e.Version()
	return d.testing || d.reinstalling || d.removing || d.disconnecting
}

func (d *dialog) body(scroll *ui.Element) {
	m, t := d.m, d.m.e.T
	ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
		kit.DynamicOn(func() string {
			m.e.Version()
			connections, read, err := m.remotes()
			parts := []string{d.editing, m.e.Connection}
			for _, c := range connections {
				parts = append(parts, c.ID, c.Label, c.SSHTarget)
			}
			if !read {
				parts = append(parts, "unread")
			}
			if err != nil {
				parts = append(parts, err.Error())
			}
			return strings.Join(parts, "\x00")
		}, func(string) { ui.Untrack(func() bool { d.list(); return true }) })
	})

	ui.Column().Style(
		s.Gap(kit.Space3), s.Align(s.Stretch), s.NoShrink(true), s.PaddingTop(kit.Space4),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Border),
	).Children(func() {
		kit.DynamicOn(func() bool { m.e.Version(); return d.editing != "" }, func(editing bool) {
			title := t.T("connAddConnection")
			if editing {
				title = t.T("connEditConnection")
			}
			kit.Text(title, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
		})
		d.fields()
		ui.Row().Style(s.Justify(s.End)).Children(func() {
			kit.DynamicOn(func() bool { m.e.Version(); return d.reinstalling }, func(running bool) {
				label := t.T("connForceReinstall")
				if running {
					label = t.T("connReinstalling")
				}
				// HeroUI's tertiary button in the danger color.
				b := ui.ButtonBase().Label(label).Style(
					s.Height(kit.ButtonSm), s.PaddingX(kit.Space3), s.Gap(kit.Space2), s.Radius(kit.RadiusCard), s.Align(s.Center),
					s.Background(kit.Default), s.Hover(s.Background(kit.DefaultHover)), s.Cursor(s.CursorPointer),
					s.Disabled(s.Opacity(.5)),
				).Disabled(d.busy)
				b.OnClick(func() {
					if d.valid() {
						d.confirm.Set(true)
					}
				})
				b.Children(func() {
					kit.Icon("ArrowPath", 16, kit.Danger)
					kit.Line(label, kit.TextSm, kit.LineSm, kit.Danger).Style(s.FontWeight(s.Medium))
				})
			})
		})
		kit.DynamicOn(func() string {
			m.e.Version()
			switch {
			case d.reinstalling:
				return "running"
			case d.result != nil:
				return "result " + d.localVersion
			}
			return ""
		}, func(panel string) {
			if panel == "" {
				return
			}
			if panel == "running" {
				d.progress()
			} else {
				ui.Untrack(func() bool { d.results(); return true })
			}
			// The outcome shows without scrolling for it, once it is laid out.
			m.window.After(scrollAfter, func() { scroll.ScrollTo(0, math.MaxFloat32) })
		})
	})
}

// remotes are the stored connections; read reports that the file answered and
// err why it could not be.
func (m *Manager) remotes() (list []logic.Connection, read bool, err error) {
	list = m.e.Connections()[1:]
	state := m.e.ConnectionsState()
	return list, state.HasData, state.Err
}

func (d *dialog) list() {
	m, t := d.m, d.m.e.T
	connections, read, err := m.remotes()
	switch {
	case !read && err != nil:
		page.LoadError(m.e, err.Error(), func() { m.e.Queries.ConnectionsChanged() })
		return
	case !read:
		ui.Row().Style(s.Justify(s.Center), s.PaddingY(kit.Space2)).Children(func() { kit.Spinner(20) })
		return
	case len(connections) == 0:
		kit.Text(t.T("connNoRemotes"), kit.TextSm, kit.LineSm, kit.Muted)
		return
	}
	for _, c := range connections {
		border := kit.Border
		if d.editing == c.ID {
			border = kit.Accent
		}
		ui.Row().Role(ui.RoleGroup).Label(c.Label).Key(c.ID).Style(
			s.Gap(kit.Space2), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Padding(kit.Space2, kit.Space3),
			s.Radius(kit.RadiusSm), s.BorderWidth(1), s.BorderColor(border),
		).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
				kit.Line(c.Label, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
				kit.Line(c.SSHTarget, kit.TextXS, kit.LineXS, kit.Muted)
			})
			ui.Row().Style(s.Gap(kit.Space1), s.NoShrink(true)).Children(func() {
				if c.ID == m.e.Connection {
					d.rowButton("ArrowLeftStartOnRectangle", t.T("connDisconnect"), kit.Danger, func() { d.disconnect(c.ID) })
				}
				d.rowButton("PencilSquare", t.T("connEdit"), kit.Muted, func() { d.edit(c) })
				d.rowButton("Trash", t.T("connRemove"), kit.Danger, func() { d.remove(c.ID) })
			})
		})
	}
}

// rowButton is HeroUI's small tertiary icon button with an icon of its own color.
func (d *dialog) rowButton(icon, label string, color s.Color, click func()) {
	b := ui.ButtonBase().Label(label).Style(
		s.Width(kit.ButtonSm), s.Height(kit.ButtonSm), s.Radius(kit.ButtonSm/2), s.Align(s.Center), s.Justify(s.Center),
		s.Background(kit.Default), s.Hover(s.Background(kit.DefaultHover)), s.Cursor(s.CursorPointer), s.Disabled(s.Opacity(.5)),
	).Disabled(d.busy)
	b.OnClick(click)
	b.Children(func() { kit.Icon(icon, 16, color) })
}

func (d *dialog) edit(c logic.Connection) {
	d.editing, d.result = c.ID, nil
	d.fill(logic.ConnectionToForm(c))
	d.showErrors.Set(false)
	d.m.e.Changed()
}

// problem is the field's error once a save or a test was asked for.
func (d *dialog) problem(pick func(logic.ConnectionFormErrors) string) func() string {
	return func() string {
		if !d.showErrors.Get() {
			return ""
		}
		key := pick(logic.ValidateConnectionForm(d.form()))
		if key == "" {
			return ""
		}
		return d.m.e.T.T(key) //keys: connRequiredLabel connRequiredSshTarget connInvalidPort
	}
}

func (d *dialog) fields() {
	m, t := d.m, d.m.e.T
	input := func(value *ui.Signal[string], placeholder string) func() ui.Element {
		return func() ui.Element { return kit.Input(value, false).Placeholder(placeholder).Element }
	}
	kit.Field(t.T("connFieldLabel"), kit.FieldOptions{
		Required: true, Error: d.problem(func(e logic.ConnectionFormErrors) string { return e.Label }),
	}, input(d.label, t.T("connFieldLabelPlaceholder")))

	ui.Row().Style(s.Gap(kit.Space2), s.Align(s.End)).Children(func() {
		kit.Field(t.T("connFieldSshTarget"), kit.FieldOptions{
			Required: true, Error: d.problem(func(e logic.ConnectionFormErrors) string { return e.SSHTarget }),
		}, input(d.target, t.T("connFieldSshTargetPlaceholder"))).Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
		kit.DynamicOn(func() string {
			m.e.Version()
			key := []string{t.T("connChooseSshAlias")}
			if !d.hostsAsking && d.hostsErr == nil && len(d.hosts) == 0 {
				key[0] = t.T("connNoSshAliases")
			}
			for _, h := range d.hosts {
				key = append(key, h.Alias, h.HostName)
			}
			return strings.Join(key, "\x00")
		}, func(key string) {
			label, _, _ := strings.Cut(key, "\x00")
			b := ui.ButtonBase().Label(label).Style(
				s.Height(36), s.PaddingX(kit.Space4), s.Gap(kit.Space2), s.Radius(kit.RadiusCard), s.Background(kit.Default),
				s.Align(s.Center), s.Cursor(s.CursorPointer), s.Disabled(s.Opacity(.5)),
			).Disabled(func() bool { return d.busy() || d.hostsAsking || len(d.hosts) == 0 })
			b.Children(func() {
				kit.Line(label, kit.TextSm, kit.LineSm, kit.AccentSoftForeground).Style(s.FontWeight(s.Medium))
				kit.Icon("ChevronDown", 16, kit.Muted)
			})
			items := make([]kit.MenuItem, len(d.hosts))
			for i, h := range d.hosts {
				items[i] = kit.MenuItem{Label: h.Alias, Description: h.HostName, OnClick: func() { d.target.Set(h.Alias) }}
			}
			kit.DropdownStart(b, t.T("connSshAliases"), items, 256, 320)
		})
	})
	kit.DynamicOn(func() string {
		m.e.Version()
		if d.hostsErr == nil {
			return ""
		}
		return m.message(d.hostsErr)
	}, func(reason string) {
		if reason != "" {
			page.LoadError(m.e, reason, d.askHosts)
		}
	})

	kit.Field(t.T("connFieldUser"), kit.FieldOptions{}, input(d.user, t.T("connFieldUserPlaceholder")))
	kit.Field(t.T("connFieldPort"), kit.FieldOptions{Error: d.problem(func(e logic.ConnectionFormErrors) string { return e.Port })}, func() ui.Element {
		group := kit.NumberField(d.port, 1, 65535, kit.NumberOptions{
			Name: t.T("connFieldPort"), Placeholder: t.T("connFieldPortPlaceholder"), Decrease: "\u2212", Increase: "+",
		})
		group.Style(s.Width(192))
		return group.Element
	})
	kit.Field(t.T("connFieldRemotePath"), kit.FieldOptions{}, input(d.path, t.T("connFieldRemotePathPlaceholder")))
}

func (d *dialog) footer() {
	m, t := d.m, d.m.e.T
	kit.DynamicOn(func() bool { m.e.Version(); return d.testing }, func(testing bool) {
		label := t.T("connTestConnection")
		if testing {
			label = t.T("connTesting")
		}
		kit.Button(kit.Secondary, kit.ButtonMd, "", label, d.test).Disabled(d.busy)
	})
	kit.Button(kit.Primary, kit.ButtonMd, "", t.T("connSave"), d.save).Disabled(d.busy)
}

// valid shows what is wrong with the form and reports that nothing is.
func (d *dialog) valid() bool {
	d.showErrors.Set(true)
	return logic.IsConnectionFormValid(d.form())
}

func (d *dialog) save() {
	m := d.m
	if d.busy() || !d.valid() {
		return
	}
	c, done := logic.FormToConnection(d.form()), "connAdded"
	var err error
	if d.editing != "" {
		c.ID, done = d.editing, "connUpdated"
		err = m.e.Store.UpdateConnection(c)
	} else {
		_, err = m.e.Store.AddConnection(c)
	}
	if err != nil {
		// The form keeps what was typed.
		m.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: m.e.T.T("connSaveError"), Description: err.Error()})
		return
	}
	m.e.Queries.ConnectionsChanged()
	m.toast(kit.StatusSuccess, m.e.T.T(done)) //keys: connAdded connUpdated
	d.reset()
}

// remove tears the remote's tunnel down before forgetting it.
func (d *dialog) remove(id string) {
	m := d.m
	if d.busy() {
		return
	}
	active := id == m.e.Connection
	d.removing = true
	m.e.Changed()
	go func() {
		// Also one left while it connected, or that stayed up in the background.
		err := m.backend.Disconnect(context.Background(), id)
		m.e.Post(func() {
			d.removing = false
			if err == nil {
				err = m.e.Store.RemoveConnection(id)
			}
			if err != nil {
				m.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: m.e.T.T("connRemoveError"), Description: m.message(err)})
				return
			}
			if active {
				m.SetActive(local)
			}
			m.e.Queries.ConnectionsChanged()
			m.toast(kit.StatusSuccess, m.e.T.T("connRemoved"))
			if d.editing == id {
				d.reset()
			}
		})
	}()
}

func (d *dialog) disconnect(id string) {
	m := d.m
	if d.busy() {
		return
	}
	d.disconnecting = true
	m.e.Changed()
	go func() {
		err := m.backend.Disconnect(context.Background(), id)
		m.e.Post(func() {
			d.disconnecting = false
			if err != nil {
				m.toast(kit.StatusDanger, m.message(err))
				return
			}
			m.toast(kit.StatusSuccess, m.e.T.T("connDisconnect"))
			// Unlike React, which stays on the host it just cut off, its pages
			// failing until the window regains focus.
			if m.e.Connection == id {
				m.SetActive(local)
			}
		})
	}()
}

// payload is the connection a test or a reinstall is given.
func (d *dialog) payload() logic.Connection {
	c := logic.FormToConnection(d.form())
	if c.ID = d.editing; c.ID == "" {
		c.ID = "test"
	}
	return c
}

// run sends the form to call; its result shows under the form as long as the
// form still says what was sent.
func (d *dialog) run(flag *bool, call func(context.Context, logic.Connection) (TestResult, error), failed string, reinstalled bool) {
	m := d.m
	c, written := d.payload(), d.written
	*flag, d.result = true, nil
	m.e.Changed()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		result, err := call(ctx, c)
		m.e.Post(func() {
			*flag = false
			if err != nil {
				m.toast(kit.StatusDanger, m.e.T.T(failed, "message", m.message(err))) //keys: connTestFailed connReinstallFailed
				return
			}
			if written == d.written && d.open.Peek() {
				d.result = &result
			}
			status, title := m.outcome(result, reinstalled)
			m.toast(status, title)
		})
	}()
}

func (d *dialog) test() {
	if d.busy() || !d.valid() {
		return
	}
	d.run(&d.testing, d.m.backend.Test, "connTestFailed", false)
}

func (d *dialog) reinstall() {
	d.confirm.Set(false)
	if d.busy() || !d.valid() {
		return
	}
	d.run(&d.reinstalling, d.m.backend.Reinstall, "connReinstallFailed", true)
}

// outcome is what the toast says of a result.
func (m *Manager) outcome(r TestResult, reinstalled bool) (kit.Status, string) {
	said := func(status kit.Status, key, message string) (kit.Status, string) {
		version := "?"
		if r.APIVersion != nil {
			version = *r.APIVersion
		}
		return status, m.e.T.T(key, "message", logic.RemoteOutputSummary(message), "version", version) //keys: connTestUnreachable connTestInstallFailed connTestApiMissing connTestIncompatible connReinstalledOk connTestInstalledOk connTestReachableOk
	}
	switch {
	case !r.Reachable:
		return said(kit.StatusDanger, "connTestUnreachable", r.Message)
	case r.InstallAttempted && !r.InstallSucceeded:
		return said(kit.StatusDanger, "connTestInstallFailed", r.installMessage())
	case !r.APIPresent:
		return said(kit.StatusDanger, "connTestApiMissing", r.Message)
	case !r.Compatible:
		return said(kit.StatusWarning, "connTestIncompatible", r.Message)
	case reinstalled:
		return said(kit.StatusSuccess, "connReinstalledOk", r.Message)
	case r.InstallAttempted:
		return said(kit.StatusSuccess, "connTestInstalledOk", r.Message)
	}
	return said(kit.StatusSuccess, "connTestReachableOk", r.Message)
}

func (r TestResult) installMessage() string {
	if r.InstallMessage != nil {
		return *r.InstallMessage
	}
	return r.Message
}

type stepState int

const (
	stepMuted stepState = iota
	stepOK
	stepWarning
	stepError
)

type testStep struct {
	label, detail string
	state         stepState
}

// steps is buildTestSteps; version is what this desktop needs, "" unknown.
func (m *Manager) steps(r TestResult, version string) [3]testStep {
	t := m.e.T
	expected := version
	if expected == "" {
		expected = "?"
	}
	ssh := testStep{t.T("connTestStepSsh"), t.T("connTestStepSshOk"), stepOK}
	api := testStep{t.T("connTestStepApi"), t.T("connTestStepSkipped"), stepMuted}
	install := testStep{t.T("connTestStepInstall"), t.T("connTestStepSkipped"), stepMuted}
	if !r.Reachable {
		ssh.detail, ssh.state = m.hinted(logic.RemoteOutputSummary(r.Message)), stepError
		return [3]testStep{ssh, api, install}
	}
	switch {
	case !r.APIPresent:
		api.detail, api.state = t.T("connTestStepApiMissing"), stepError
	case r.APIVersion == nil:
		api.detail, api.state = t.T("connTestStepApiPresent"), stepWarning
	case r.Compatible:
		api.detail, api.state = t.T("connTestStepApiCompatibleVersion", "version", *r.APIVersion), stepOK
	default:
		api.detail, api.state = t.T("connTestStepApiIncompatibleVersion", "version", *r.APIVersion, "expected", expected), stepWarning
	}
	if r.APIPresent && r.Compatible {
		api.state = stepOK
	}
	switch {
	case r.InstallAttempted && r.InstallSucceeded:
		install.detail, install.state = t.T("connTestStepInstallOk"), stepOK
	case r.InstallAttempted:
		install.detail, install.state = logic.RemoteOutputSummary(r.installMessage()), stepError
	case r.APIPresent && r.Compatible:
		install.detail = t.T("connTestStepInstallNotNeeded")
	case r.APIPresent:
		install.detail, install.state = t.T("connTestStepInstallNeedsUpdate", "expected", expected), stepWarning
	default:
		install.detail, install.state = t.T("connTestStepInstallNotRun"), stepWarning
	}
	return [3]testStep{ssh, api, install}
}

func (d *dialog) results() {
	t, version := d.m.e.T, d.localVersion
	if d.result == nil {
		return
	}
	ui.Column().Role(ui.RoleStatus).Label(t.T("connTestResultTitle")).Style(
		s.Padding(kit.Space2_5, kit.Space3), s.Radius(kit.RadiusSm), s.BorderWidth(1), s.BorderColor(kit.Border),
		s.Background(kit.SurfaceSecondary), s.Align(s.Stretch), s.NoShrink(true),
	).Children(func() {
		kit.Text(t.T("connTestResultTitle"), kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
		if version != "" {
			kit.Text(t.T("connTestExpectedApiVersion", "version", version), kit.TextXS, kit.LineXS, kit.Muted).Style(s.MarginTop(kit.Space0_5))
		}
		ui.Column().Style(s.MarginTop(kit.Space2), s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
			for _, step := range d.m.steps(*d.result, version) {
				ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Start)).Children(func() {
					stepIcon(step.state)
					ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
						kit.Text(step.label, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
						kit.Text(step.detail, kit.TextXS, kit.LineXS, kit.Muted).Selectable()
					})
				})
			}
		})
	})
}

func stepIcon(state stepState) {
	switch state {
	case stepOK:
		kit.Icon("CheckCircle", 16, kit.Success).Style(s.MarginTop(kit.Space0_5))
	case stepWarning:
		kit.Icon("ExclamationTriangle", 16, kit.Warning).Style(s.MarginTop(kit.Space0_5))
	case stepError:
		kit.Icon("XCircle", 16, kit.Danger).Style(s.MarginTop(kit.Space0_5))
	default:
		ui.Box().Style(
			s.Width(12), s.Height(12), s.Radius(6), s.Background(kit.Muted.Alpha(.4)), s.MarginTop(kit.Space1), s.NoShrink(true),
		)
	}
}

func (d *dialog) progress() {
	t := d.m.e.T
	ui.Row().Role(ui.RoleStatus).Label(t.T("connReinstallProgressTitle")).Style(
		s.Gap(kit.Space2), s.Align(s.Start), s.Padding(kit.Space2_5, kit.Space3), s.Radius(kit.RadiusSm),
		s.BorderWidth(1), s.BorderColor(kit.Warning.Alpha(.4)), s.Background(kit.Warning.Alpha(.1)), s.NoShrink(true),
	).Children(func() {
		kit.SpinnerColor(16, kit.Warning).Style(s.MarginTop(kit.Space0_5))
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
			kit.Text(t.T("connReinstallProgressTitle"), kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
			kit.Text(t.T("connReinstallProgressDetail"), kit.TextXS, kit.LineXS, kit.Muted)
		})
	})
}
