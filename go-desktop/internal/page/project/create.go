package project

// components/edit-project-dialog.tsx (CreateProjectDialog).

import (
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// PickFolder asks for a directory, "" when cancelled. It blocks, so it runs off
// the UI thread; tests replace it.
var PickFolder = func() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: mygo.FocusedWindow(), Directory: true})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// folderName is the last part of a path of either separator, as pathe's
// basename.
func folderName(path string) string {
	path = strings.TrimRight(strings.TrimSpace(path), `/\`)
	return path[strings.LastIndexAny(path, `/\`)+1:]
}

type projectForm struct {
	name, path         *ui.Signal[string]
	submitted, picking *ui.Signal[bool]
	failure            *ui.Signal[string]
	remotePicker       *ui.Signal[bool]
}

// CreateDialog is shown while open is true. The sidebar's "+" opens it.
func CreateDialog(e *page.Env, open *ui.Signal[bool]) {
	f := &projectForm{
		name: ui.NewSignal(""), path: ui.NewSignal(""), submitted: ui.NewSignal(false), picking: ui.NewSignal(false),
		failure: ui.NewSignal(""), remotePicker: ui.NewSignal(false),
	}
	// Every opening starts empty.
	opening := 0
	ui.Watch(open.Get, func(on, _ bool) {
		if !on {
			return
		}
		opening++
		f.name.Set("")
		f.path.Set("")
		f.failure.Set("")
		f.submitted.Set(false)
		f.picking.Set(false)
		f.remotePicker.Set(false)
	})

	fillName := func(path string) {
		if name := folderName(path); name != "" && strings.TrimSpace(f.name.Peek()) == "" {
			f.name.Set(name)
		}
	}
	choose := func(path string) {
		f.path.Set(path)
		fillName(path)
	}
	browse := func() {
		if f.picking.Peek() {
			return
		}
		f.picking.Set(true)
		f.failure.Set("")
		asked := opening
		go func() {
			path, err := PickFolder()
			e.Post(func() {
				// A dialog closed or opened anew meanwhile did not ask.
				if asked != opening {
					return
				}
				f.picking.Set(false)
				switch {
				case err != nil:
					// React only logs it.
					f.failure.Set(err.Error())
				case path != "":
					choose(path)
				}
			})
		}()
	}
	submit := func() {
		f.submitted.Set(true)
		name, path := strings.TrimSpace(f.name.Peek()), strings.TrimSpace(f.path.Peek())
		if name == "" || path == "" {
			return
		}
		if _, err := e.Store.AddProject(e.Connection, name, path); err != nil {
			f.failure.Set(err.Error())
			return
		}
		e.Queries.ProjectsChanged(e.Connection)
		open.Set(false)
	}

	required := func(value *ui.Signal[string], message string) func() string {
		return func() string {
			if f.submitted.Get() && strings.TrimSpace(value.Get()) == "" {
				return e.T.T(message) //keys: validationProjectPathRequired validationProjectNameRequired
			}
			return ""
		}
	}
	pathError := required(f.path, "validationProjectPathRequired")

	kit.Modal(open, kit.ModalOptions{Title: e.T.T("addProject"), Close: e.T.T("menu.close")}, func() {
		kit.Form(func() {
			// 5: HeroUI's body already has a margin of -3px at the sides.
			ui.Column().Style(s.Padding(kit.Space2, 5), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				kit.DynamicOn(f.failure.Get, func(why string) {
					if why == "" {
						return
					}
					kit.Notice(kit.NoticeOptions{Status: kit.StatusDanger, Description: why}).
						Label(why).Style(s.MarginBottom(kit.Space4))
				})
				kit.Fieldset("", func() {
					// React's fields are the fieldset's own, a gap-6 apart.
					ui.Column().Style(s.Gap(kit.Space6), s.Align(s.Stretch)).Children(func() {
						if e.Connection == logic.LocalConnectionID {
							folderArea(e, f, browse, pathError)
						} else {
							remotePath(e, f, fillName, pathError)
						}
						kit.Field(e.T.T("projectName"),
							kit.FieldOptions{Required: true, Error: required(f.name, "validationProjectNameRequired")},
							func() ui.Element {
								in := kit.Input(f.name, true)
								in.Placeholder(e.T.T("projectName"))
								return in.Element
							})
					})
				}, nil)
			})
			// The footer is inside the form, as React's.
			ui.Row().Style(s.PaddingTop(kit.Space1), s.Gap(kit.Space2), s.Justify(s.End), s.NoShrink(true)).Children(func() {
				kit.Button(kit.Secondary, kit.ButtonMd, "", e.T.T("cancel"), func() { open.Set(false) })
				kit.Button(kit.Primary, kit.ButtonMd, "", e.T.T("create"), submit)
			})
		}, submit)
		if e.Connection != logic.LocalConnectionID {
			directoryPicker(e, f.remotePicker, f.path.Peek, choose)
		}
	}, nil)
}

// folderArea is the local connection's picker: a dashed area, then the chosen
// path.
func folderArea(e *page.Env, f *projectForm, browse func(), pathError func() string) {
	ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
		kit.Label(e.T.T("projectPath"))
		area := ui.ButtonBase().Style(
			s.Height(128), s.Align(s.Center), s.Justify(s.Center), s.Direction(s.Vertical), s.Radius(kit.Radius), s.BorderWidth(2),
			s.BorderStyle(s.Dashed), s.BorderColor(kit.Border), s.Hover(s.Background(kit.SurfaceSecondary)),
			s.Cursor(s.CursorPointer),
		).Label(e.T.T("selectProjectFolder")).OnClick(browse)
		area.Children(func() {
			kit.Icon("FolderOutline", 40, kit.Muted).Style(s.MarginBottom(kit.Space2))
			kit.Line(e.T.T("selectProjectFolder"), kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
			kit.Line(e.T.T("clickToBrowse"), kit.TextXS, kit.LineXS, kit.Muted)
		})
		kit.DynamicOn(func() bool { return f.path.Get() != "" }, func(chosen bool) {
			if chosen {
				kit.Input(f.path, true).ReadOnly(true).Label(e.T.T("projectPath")).Style(s.MarginTop(kit.Space2))
			}
		})
		// React writes this too, but its FieldError draws nothing outside a field,
		// so "create" seems to do nothing.
		kit.DynamicOn(pathError, func(message string) {
			if message != "" {
				kit.ErrorText(message)
			}
		})
	})
}

// remotePath is a remote connection's path, typed or browsed on that machine.
func remotePath(e *page.Env, f *projectForm, fillName func(string), pathError func() string) {
	ui.Row().Style(s.Gap(kit.Space2), s.Align(s.End)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
			kit.Field(e.T.T("projectPath"), kit.FieldOptions{Required: true, Error: pathError}, func() ui.Element {
				in := kit.Input(f.path, true)
				in.Placeholder(e.T.T("remoteProjectPathPlaceholder"))
				in.OnFocus(func(focused bool) {
					if !focused {
						fillName(f.path.Peek())
					}
				})
				return in.Element
			})
		})
		if ListRemoteDirectories != nil {
			kit.Button(kit.Secondary, kit.ButtonMd, "", e.T.T("browseRemoteDirectory"), func() { f.remotePicker.Set(true) })
		}
	})
}
