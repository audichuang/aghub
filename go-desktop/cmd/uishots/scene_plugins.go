package main

// The Claude Code plugins page.

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func init() {
	t := i18n.Load("zh-Hant")
	const design = "frontend-design"
	// click presses each in turn, waiting for what the press asks for.
	click := func(names ...string) func(*app.Model, *ui.Tester) error {
		return func(m *app.Model, tt *ui.Tester) error {
			for _, name := range names {
				if err := tt.Click(name); err != nil {
					return err
				}
				tt.Advance(100 * time.Millisecond)
				if err := m.Settle(tt, nil); err != nil {
					return err
				}
			}
			return nil
		}
	}
	// after is click, then waits for the answer to a write.
	after := func(names ...string) func(*app.Model, *ui.Tester) error {
		press := click(names...)
		return func(m *app.Model, tt *ui.Tester) error {
			if err := press(m, tt); err != nil {
				return err
			}
			for range 10 {
				time.Sleep(20 * time.Millisecond)
				tt.Advance(100 * time.Millisecond)
			}
			return nil
		}
	}
	// press clicks without waiting: what it asks for is never answered.
	press := func(name string, before ...string) func(*app.Model, *ui.Tester) error {
		ready := click(before...)
		return func(m *app.Model, tt *ui.Tester) error {
			if err := ready(m, tt); err != nil {
				return err
			}
			if err := tt.Click(name); err != nil {
				return err
			}
			for range 5 {
				time.Sleep(20 * time.Millisecond)
				tt.Advance(100 * time.Millisecond)
			}
			return nil
		}
	}
	// typed opens the marketplaces tab and types a source to add.
	typed := func(m *app.Model, tt *ui.Tester) error {
		if err := click(t.T("installFromMarket"), t.T("pluginMarketTabMarketplaces"), t.T("marketplaceAddLabel"))(m, tt); err != nil {
			return err
		}
		tt.Type("acme/marketplace")
		return nil
	}
	const long = "繁體中文超長名稱外掛-用來確認清單與標題在很窄的欄位裡會正確截斷而不是撐破版面"
	open := t.T("installFromMarket")
	sources := t.T("pluginMarketTabMarketplaces")
	at := "/cc-plugins"
	for _, sc := range []scene{
		{name: "plugins-data"},
		{name: "plugins-scrolled", act: func(_ *app.Model, tt *ui.Tester) error {
			tt.Wheel(ui.Point{X: 800, Y: 500}, 0, 2000, true, 0)
			return nil
		}},
		{name: "plugins-search-none", act: func(_ *app.Model, tt *ui.Tester) error {
			if err := tt.Focus(t.T("searchPlugins")); err != nil {
				return err
			}
			tt.Type("找不到的外掛")
			return nil
		}},
		{name: "plugins-empty", stub: stub.Options{Empty: true}},
		{name: "plugins-loading", stub: stub.Options{Delay: time.Hour}, loading: true},
		{name: "plugins-error", stub: pluginsBackend("", "GET plugins ")},
		{name: "plugins-detail-error", stub: pluginsBackend("", "GET plugins/detail ")},
		{name: "plugins-multiselect", act: click(t.T("multiSelect"), "context7")},
		{name: "plugins-bulk-confirm", act: click(t.T("multiSelect"), "context7", t.T("deleteSelected"))},
		{name: "plugins-confirm-uninstall", act: click(t.T("uninstallPlugin"))},
		{name: "plugins-confirm-reinstall", act: click(t.T("reinstallPlugin"))},
		{name: "plugins-failed", stub: pluginsBackend("", "plugins/update"), act: after(t.T("updatePlugin"))},
		{name: "plugins-market", act: click(open)},
		{name: "plugins-market-selected", act: click(open, t.T("select")+" security-guidance")},
		{name: "plugins-market-search-none", act: func(m *app.Model, tt *ui.Tester) error {
			if err := click(open)(m, tt); err != nil {
				return err
			}
			// The market's field is above the page's.
			if err := tt.Click(t.T("searchPlugins")); err != nil {
				return err
			}
			tt.Type("找不到的外掛")
			return nil
		}},
		{name: "plugins-market-empty", stub: stub.Options{Empty: true}, act: click(open)},
		{name: "plugins-market-error", stub: pluginsBackend("", "GET plugins-market "), act: click(open)},
		{name: "plugins-market-uninstall", act: click(open, t.T("uninstallPlugin")+" "+design)},
		{name: "plugins-sources", act: click(open, sources)},
		{name: "plugins-sources-typed", act: typed},
		{name: "plugins-long-name", stub: pluginsBackend("", ""), act: click(long)},
		{name: "plugins-detail-loading", stub: pluginsBackend("GET plugins/detail", ""), loading: true},
		{name: "plugins-market-loading", stub: pluginsBackend("GET plugins-market", ""), act: press(open)},
		{name: "plugins-sources-loading", stub: pluginsBackend("GET plugins/marketplaces", ""), act: press(sources, open)},
		{name: "plugins-pending-update", stub: pluginsBackend("POST plugins/update", ""), act: press(t.T("updatePlugin"))},
		{name: "plugins-pending-uninstall", stub: pluginsBackend("POST plugins/uninstall", ""), act: press(t.T("uninstall"), t.T("uninstallPlugin"))},
		{name: "plugins-pending-bulk", stub: pluginsBackend("POST plugins/uninstall", ""), act: press(t.T("deleteSelected"), t.T("multiSelect"), "context7", t.T("deleteSelected"))},
		{name: "plugins-pending-install", stub: pluginsBackend("POST plugins/install", ""), act: press(t.T("install")+" security-guidance", open)},
		{name: "plugins-pending-add", stub: pluginsBackend("POST plugins/marketplaces", ""), act: func(m *app.Model, tt *ui.Tester) error {
			if err := typed(m, tt); err != nil {
				return err
			}
			return press(t.T("marketplaceAddSubmit"))(m, tt)
		}},
		{name: "plugins-partial-install", stub: pluginsBackend("", `"security-guidance@`), act: after(open, t.T("pluginInstallAll"))},
		{name: "plugins-partial-uninstall", stub: pluginsBackend("", `"context7@`), act: after(t.T("multiSelect"), "context7", t.T("deleteSelected"), t.T("deleteSelected"))},
		{name: "plugins-sources-empty", stub: stub.Options{Empty: true}, act: click(open, sources)},
		{name: "plugins-sources-error", stub: pluginsBackend("", "GET plugins/marketplaces "), act: click(open, sources)},
	} {
		sc.at = at
		scenes = append(scenes, sc)
	}
}

// pluginsBackend is an API for the states the stub's options cannot make:
// requests starting with hold, as "POST plugins/update", are never answered and
// those holding fail in their path or body answer 400, as JSON like aghub-api,
// where stub.Options.Fail and Broken answer text, which shows no reason.
func pluginsBackend(hold, fail string) stub.Options {
	inner := stub.PluginDetails(stub.New(stub.Options{Page: "plugins"}))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		line := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1/") + " " + string(body)
		switch {
		case hold != "" && strings.HasPrefix(line, hold):
			<-r.Context().Done()
		case fail != "" && strings.Contains(line, fail):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":"stub failure","code":"PLUGIN_FAILED"}`)
		default:
			r.Body = io.NopCloser(bytes.NewReader(body))
			inner.ServeHTTP(w, r)
		}
	}))
	upstream, err := url.Parse(server.URL)
	if err != nil {
		panic(err)
	}
	return stub.Options{Upstream: upstream}
}
