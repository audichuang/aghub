package main

// The Claude Code plugins page.

import (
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
		{name: "plugins-error", stub: stub.Options{Fail: true}},
		{name: "plugins-detail-error", stub: stub.Options{Broken: "plugins/detail"}},
		{name: "plugins-multiselect", act: click(t.T("multiSelect"), "context7")},
		{name: "plugins-bulk-confirm", act: click(t.T("multiSelect"), "context7", t.T("deleteSelected"))},
		{name: "plugins-confirm-uninstall", act: click(t.T("uninstallPlugin"))},
		{name: "plugins-confirm-reinstall", act: click(t.T("reinstallPlugin"))},
		{name: "plugins-failed", stub: stub.Options{Broken: "plugins/update"}, act: after(t.T("updatePlugin"))},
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
		{name: "plugins-market-error", stub: stub.Options{Broken: "plugins-market"}, act: click(open)},
		{name: "plugins-market-uninstall", act: click(open, t.T("uninstallPlugin")+" "+design)},
		{name: "plugins-sources", act: click(open, sources)},
		{name: "plugins-sources-typed", act: func(m *app.Model, tt *ui.Tester) error {
			if err := click(open, sources, t.T("marketplaceAddLabel"))(m, tt); err != nil {
				return err
			}
			tt.Type("acme/marketplace")
			return nil
		}},
		{name: "plugins-sources-empty", stub: stub.Options{Empty: true}, act: click(open, sources)},
		{name: "plugins-sources-error", stub: stub.Options{Broken: "plugins/marketplaces"}, act: click(open, sources)},
	} {
		sc.at = at
		scenes = append(scenes, sc)
	}
}
