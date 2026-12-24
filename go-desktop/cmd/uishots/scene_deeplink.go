package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/deeplink"
	"github.com/audichuang/aghub/go-desktop/internal/platform"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// The links of the baselines; every value in them is made up.
const (
	linkSkill = "aghub://import?type=skill&source=anthropics/skills&name=pdf&title=PDF%20Processing&author=Anthropic&description=%E8%AE%80%E5%8F%96%E3%80%81%E5%90%88%E4%BD%B5%E8%88%87%E5%A1%AB%E5%AF%AB%20PDF%20%E8%A1%A8%E5%96%AE%E3%80%82"
	linkStdio = "aghub://import?type=mcp&payload=eyJuYW1lIjoiZ2l0aHViIiwidHJhbnNwb3J0Ijp7InR5cGUiOiJzdGRpbyIsImNvbW1hbmQiOiJucHgiLCJhcmdzIjpbIi15IiwiQG1vZGVsY29udGV4dHByb3RvY29sL3NlcnZlci1naXRodWIiXSwiZW52Ijp7IkdJVEhVQl9IT1NUIjoiZ2l0aHViLmV4YW1wbGUuY29tIiwiR0lUSFVCX1BFUlNPTkFMX0FDQ0VTU19UT0tFTiI6ImV4YW1wbGUtdG9rZW4tbm90LXJlYWwifX0sInRpbWVvdXQiOjMwfQ"
	linkHTTP  = "aghub://import?type=mcp&payload=eyJuYW1lIjoi5paH5Lu25pCc5bCL5pyN5YuZLei2hemVt-WQjeeoseeUqOS-hueiuuiqjeaPm-ihjOiIh-aIquaWt-ihjOeCuuaYr-WQpuWSjOe2sumggeeJiOS4gOiHtCIsInRyYW5zcG9ydCI6eyJ0eXBlIjoic3RyZWFtYWJsZV9odHRwIiwidXJsIjoiaHR0cHM6Ly9tY3AuZXhhbXBsZS5jb20vYXBpL3YxL3NlYXJjaD93b3Jrc3BhY2U9ZGVzaWduLXN5c3RlbSZsb2NhbGU9emgtSGFudCIsImhlYWRlcnMiOnsiQXV0aG9yaXphdGlvbiI6IkJlYXJlciBleGFtcGxlLXRva2VuLW5vdC1yZWFsIn19fQ"
)

// linkServer is the stub with an install that answer answers.
func linkServer(answer http.HandlerFunc) *url.URL {
	recorded := stub.New(stub.Options{Page: "deeplink"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/skills/install") {
			answer(w, r)
			return
		}
		recorded.ServeHTTP(w, r)
	}))
	u, err := url.Parse(server.URL)
	if err != nil {
		panic(err)
	}
	return u
}

var (
	linkHanging = sync.OnceValue(func() *url.URL {
		return linkServer(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	})
	// As aghub-api refuses; stub.Options.Broken answers text/plain.
	linkRefused = sync.OnceValue(func() *url.URL {
		return linkServer(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":"stub failure","code":"INTERNAL"}`)
		})
	})
)

func linkScene(name, link string, o stub.Options, seed func(*store.Store) error, steps ...connStep) {
	o.Page = "deeplink"
	scenes = append(scenes, scene{
		name: "deeplink-" + name, at: "/skills", stub: o,
		prefs: func(prefs *store.Store) error {
			deeplink.Clear()
			if intent, _ := logic.ParseDeepLink(link); intent != nil {
				deeplink.Deliver(*intent)
			}
			if seed != nil {
				return seed(prefs)
			}
			return nil
		},
		act: func(_ *app.Model, tt *ui.Tester) error {
			// The next scene's window must not find this link.
			defer deeplink.Clear()
			connWait(tt)
			for _, step := range steps {
				if err := step(tt); err != nil {
					return err
				}
			}
			tt.MoveTo(ui.Point{X: 600, Y: 20})
			connWait(tt)
			return nil
		},
	})
}

// linkBottom reaches what a long review leaves below the fold.
func linkBottom(tt *ui.Tester) error {
	tt.Scroll(ui.Point{X: 600, Y: 400}, 0, 4000)
	connWait(tt)
	return nil
}

func init() {
	project := func(prefs *store.Store) error {
		_, err := prefs.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
		return err
	}
	install := connClick("安裝")
	linkScene("skill", linkSkill, stub.Options{}, nil)
	linkScene("skill-selected", linkSkill, stub.Options{}, project, connClick("Codex", "安裝到專案"))
	linkScene("skill-installing", linkSkill, stub.Options{Upstream: linkHanging()}, nil, connClick("Claude Code"), install)
	linkScene("skill-done", linkSkill, stub.Options{}, nil, connClick("Claude Code", "Codex"), install)
	linkScene("skill-failed", linkSkill, stub.Options{Upstream: linkRefused()}, nil, connClick("Claude Code"), install)
	linkScene("mcp-stdio", linkStdio, stub.Options{}, nil)
	linkScene("mcp-consent", linkStdio, stub.Options{}, nil, linkBottom, connClick("Claude Code", "我了解此匯入會持久保存一個可執行命令，供代理稍後執行。"))
	linkScene("mcp-http", linkHTTP, stub.Options{}, nil)
	connView("deeplink-invalid", nil, func(model *app.Model) func(int) {
		var links platform.Links
		links.Receive(logic.ParseDeepLink("aghub://import?type=mcp&payload=bm90"))
		links.Ready(ui.Current(), i18n.Load("zh-Hant"))
		model.View()
		return nil
	})
}
