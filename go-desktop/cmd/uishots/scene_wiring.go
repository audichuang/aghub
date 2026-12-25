package main

// The panels of internal/page/skillimport where the skills page holds them. The
// React baselines are the skillimport scenes of the same state, whose harness
// shot the panel alone, so only the right-hand side compares: copy them as
// wired-<state>-<theme>.png.

import (
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func init() {
	const repo = "https://github.com/acme/agent-skills"
	tr := i18n.Load("zh-Hant")
	var install sync.Once
	var net *stub.SubagentsNet
	// What the React run answers in place of the stub's own sources.
	sources := stub.SubagentsRule{Method: "GET", Path: "skills/sources?", Status: 200, Body: `{"sources":[{"source":"acme/agent-skills","sourceUrl":"` + repo + `","sourceType":"github","scope":"global","skillCount":5,"isPrivate":true,"credentialStatus":"needed"}]}`}
	seed := func(*store.Store) error {
		install.Do(func() {
			net = stub.NewSubagentsNet(http.DefaultTransport)
			http.DefaultTransport = net
		})
		net.Set(sources)
		return nil
	}
	add := func(name, at string, keys ...string) {
		sc := scene{name: "wired-" + name, at: at, stub: stub.Options{Page: "skillimport"}, prefs: seed}
		if len(keys) > 0 {
			sc.act = func(_ *app.Model, tt *ui.Tester) error {
				for _, key := range keys {
					if err := tt.Click(tr.T(key)); err != nil { //keys: addSkill createCustomSkill importFromFile importRemoteSource
						return err
					}
					tt.Advance(500 * time.Millisecond)
				}
				tt.MoveTo(ui.Point{X: 1, Y: 1})
				return nil
			}
		}
		scenes = append(scenes, sc)
	}
	add("create", "/skills", "addSkill", "createCustomSkill")
	add("folder", "/skills", "addSkill", "importFromFile")
	add("git", "/skills", "addSkill", "importRemoteSource")
	add("source", "/skills?source="+url.QueryEscape(repo))
}
