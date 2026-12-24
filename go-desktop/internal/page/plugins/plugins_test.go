package plugins

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

const (
	design = "frontend-design@claude-plugins-official"
	docs   = "context7@claude-plugins-official"
)

// backend is what the stub forwards to: the recordings, with every write kept,
// routes that can be made to fail, and the detail of the plugin asked for.
type backend struct {
	inner http.Handler

	mu   sync.Mutex
	sent []string
	// fails answers a request whose "METHOD path" or body holds the key.
	fails map[string]string
	// answers takes the place of the recording for a path.
	answers map[string]string
	// hold, while open, keeps every write unanswered.
	hold chan struct{}
	// holdReads keeps the reads of that path unanswered.
	holdReads string
}

func (b *backend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	body, _ := io.ReadAll(r.Body)
	line := r.Method + " " + path
	if r.URL.RawQuery != "" {
		query, _ := url.QueryUnescape(r.URL.RawQuery)
		line += "?" + query
	}
	if len(body) > 0 {
		line += " " + string(body)
	}
	b.mu.Lock()
	b.sent = append(b.sent, line)
	failure, hold := "", b.hold
	for match, reason := range b.fails {
		if strings.Contains(line, match) {
			failure = reason
		}
	}
	answer := b.answers[path]
	held := b.holdReads != "" && b.holdReads == path
	b.mu.Unlock()
	if held {
		<-r.Context().Done()
		return
	}
	if r.Method != http.MethodGet && hold != nil {
		select {
		case <-hold:
		case <-r.Context().Done():
			return
		}
	}
	if failure != "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": failure, "code": "PLUGIN_FAILED"})
		return
	}
	if answer != "" {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, answer)
		return
	}
	b.inner.ServeHTTP(w, r)
}

// writes are the requests that change something.
func (b *backend) writes() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(b.sent), func(s string) bool { return strings.HasPrefix(s, "GET ") })
}

func (b *backend) count(prefix string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, s := range b.sent {
		if s == prefix || strings.HasPrefix(s, prefix+"?") {
			n++
		}
	}
	return n
}

func (b *backend) set(change func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	change()
}

type fixture struct {
	pagetest.Page
	*backend
	t *testing.T
	// options are the stub's without what fails it.
	options stub.Options
}

func open(t *testing.T, o stub.Options) fixture {
	t.Helper()
	b := &backend{inner: stub.PluginDetails(stub.New(stub.Options{Page: "plugins", Empty: o.Empty})), fails: map[string]string{}, answers: map[string]string{}}
	server := httptest.NewServer(b)
	t.Cleanup(func() {
		server.CloseClientConnections()
		server.Close()
	})
	o.Upstream, _ = url.Parse(server.URL)
	healthy := stub.Options{Page: "plugins", Upstream: o.Upstream}
	return fixture{pagetest.Open(t, "/cc-plugins", View, o, nil), b, t, healthy}
}

func (f fixture) tr(key string, args ...any) string { return f.Env.T.T(key, args...) }

func (f fixture) click(name string) {
	f.t.Helper()
	if err := f.Click(name); err != nil {
		f.t.Fatal(err)
	}
	f.Advance(50 * time.Millisecond)
}

// until waits for what a write, which Settle does not see, leads to.
func (f fixture) until(what string, ok func() bool) {
	f.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		f.Advance(50 * time.Millisecond)
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("no %s; sent %q, shown %q", what, f.writes(), f.Texts())
}

func (f fixture) says(text string) bool {
	return slices.ContainsFunc(f.Texts(), func(s string) bool { return strings.Contains(s, text) })
}

func (f fixture) see(text string) {
	f.t.Helper()
	f.until("text "+text, func() bool { return f.says(text) })
}

// sends waits for the writes to be exactly want.
func (f fixture) sends(want ...string) {
	f.t.Helper()
	f.until("requests "+strings.Join(want, " | "), func() bool { return len(f.writes()) >= len(want) })
	if got := f.writes(); !slices.Equal(got, want) {
		f.t.Fatalf("sent %q, want %q", got, want)
	}
}

func TestShowsAndSelects(t *testing.T) {
	f := open(t, stub.Options{})
	for _, text := range []string{"frontend-design", "superpowers", "context7", "figma-bridge", "design-review-繁體中文檢查清單", "v1.2.0"} {
		if !f.says(text) {
			t.Fatalf("%q is not shown in %q", text, f.Texts())
		}
	}
	f.click("context7")
	f.until("its detail", func() bool {
		return f.count("GET plugins/detail?plugin_id="+docs) > 0 || f.count("GET plugins/detail") > 1
	})
	f.Settle(t)
	if f.says("figma-bridge") {
		t.Fatalf("the detail did not follow the selection: %q", f.Texts())
	}
}

func TestSearch(t *testing.T) {
	f := open(t, stub.Options{})
	f.click(f.tr("searchPlugins"))
	f.Type("superp")
	f.Advance(100 * time.Millisecond)
	if _, ok := f.AccessNamed("context7"); ok {
		t.Fatalf("context7 still listed: %q", f.Texts())
	}
	f.Type("zzzzz")
	f.see(f.tr("noPluginsMatch"))
	// React's field has this button too, but cuts it off.
	// Its name is the kit's, in English.
	f.click("Clear search")
	f.see("context7")
}

func TestRefresh(t *testing.T) {
	f := open(t, stub.Options{})
	skills := query.Observe(f.Env.Queries, query.SkillList(f.Env.API, "global", ""))
	defer skills.Close()
	f.until("the skills", func() bool { return skills.State().HasData })
	lists, skillLists := f.count("GET plugins"), f.count("GET agents/all/skills")
	f.click(f.tr("refreshPlugins"))
	f.until("both read again", func() bool {
		return f.count("GET plugins") == lists+1 && f.count("GET agents/all/skills") == skillLists+1
	})
	f.Settle(t)
	f.see("figma-bridge")

	// A refresh that fails says why and keeps what was read.
	f.set(func() { f.fails["GET plugins"] = "claude is gone" })
	f.click(f.tr("refreshPlugins"))
	f.see("claude is gone")
	f.see("superpowers")
}

func TestGroupsFold(t *testing.T) {
	f := open(t, stub.Options{})
	group := "obra/superpowers-marketplace"
	listed := func() bool { _, ok := f.AccessNamed("superpowers"); return ok }
	if !listed() {
		t.Fatalf("shown %q", f.Texts())
	}
	f.click(group)
	f.until("it folded", func() bool { return !listed() })
	// A search opens it, and leaves it folded after.
	f.click(f.tr("searchPlugins"))
	f.Type("superp")
	f.until("the match", listed)
	for range "superp" {
		f.Key(0, ui.KeyBackspace)
	}
	f.until("it folded again", func() bool { return !listed() })
	f.click(group)
	f.until("it open", listed)
}

func TestLoadingIsNotEmpty(t *testing.T) {
	f := open(t, stub.Options{Delay: time.Hour})
	if f.says(f.tr("noPluginsInstalled")) || f.says("frontend-design") {
		t.Fatalf("loading shows %q", f.Texts())
	}
}

func TestMarketLoadingIsNotEmpty(t *testing.T) {
	f := open(t, stub.Options{})
	f.set(func() { f.holdReads = "plugins-market" })
	f.click(f.tr("installFromMarket"))
	f.until("the request", func() bool { return f.count("GET plugins-market") == 1 })
	f.Advance(time.Second)
	if f.says(f.tr("noPluginsFound")) || f.says(f.tr("availablePluginsCount", "count", 0)) {
		t.Fatalf("loading says there is none: %q", f.Texts())
	}
}

func TestLongNameStaysInTheDetail(t *testing.T) {
	const long = "繁體中文超長名稱外掛-用來確認清單與標題在很窄的欄位裡會正確截斷而不是撐破版面"
	f := open(t, stub.Options{})
	f.click(long)
	f.until("its detail", func() bool { return f.count("GET plugins/detail?plugin_id="+long+"@本機社群市集") == 1 })
	f.Settle(t)
	titles := 0
	for _, el := range f.AccessAll() {
		// The page alone: the list column is the first 320.
		if el.Name == long && el.UnclippedBounds.X > 320 {
			titles++
			if right := el.UnclippedBounds.X + el.UnclippedBounds.W; right > 1200 {
				t.Fatalf("the title ends at %v", right)
			}
		}
	}
	if titles != 1 {
		t.Fatalf("%d titles in %q", titles, f.Texts())
	}
	// The actions are still there beside it.
	f.click(f.tr("uninstallPlugin"))
	f.see(f.tr("confirmUninstallDescription", "name", long))
}

func TestEmpty(t *testing.T) {
	f := open(t, stub.Options{Empty: true})
	f.see(f.tr("noPluginsInstalled"))
	f.see(f.tr("pluginsEmptyStateHint"))
	f.click(f.tr("browseMarketplace"))
	f.see(f.tr("noPluginsFound"))
}

func TestListFailsAndRetries(t *testing.T) {
	f := open(t, stub.Options{Fail: true})
	f.see(f.tr("errorBoundaryTitle"))
	if f.says(f.tr("noPluginsInstalled")) {
		t.Fatalf("a failure reads as empty: %q", f.Texts())
	}
	f.Stub.Set(f.options)
	f.click(f.tr("retry"))
	f.see("figma-bridge")
}

func TestDetailBeingReadSpins(t *testing.T) {
	f := open(t, stub.Options{})
	f.set(func() { f.holdReads = "plugins/detail" })
	f.click("context7")
	f.until("the request", func() bool { return f.count("GET plugins/detail?plugin_id="+docs) == 1 })
	f.Advance(time.Second)
	if _, ok := f.AccessNamed("Loading"); !ok {
		t.Fatalf("a detail being read shows as one with nothing in it: %q", f.Texts())
	}
}

func TestDetailFailureSaysWhy(t *testing.T) {
	f := open(t, stub.Options{Broken: "plugins/detail"})
	f.see("status code 500")
	// What the list answered still shows.
	if !f.says("frontend-design") {
		t.Fatalf("shown %q", f.Texts())
	}
	f.Stub.Set(f.options)
	f.click(f.tr("retry"))
	f.see("figma-bridge")
}

func TestEnableAndDisable(t *testing.T) {
	f := open(t, stub.Options{})
	f.click(f.tr("disablePlugin"))
	f.sends("POST plugins/disable?plugin_id=" + design)
}

func TestToggleFailureSaysWhy(t *testing.T) {
	f := open(t, stub.Options{})
	f.set(func() { f.fails["plugins/disable"] = "Failed to disable plugin" })
	f.click(f.tr("disablePlugin"))
	f.see("Failed to disable plugin")
	// The switch is back on.
	f.until("the switch back", func() bool { _, ok := f.AccessNamed(f.tr("disablePlugin")); return ok })
}

func TestUpdate(t *testing.T) {
	f := open(t, stub.Options{})
	read := f.count("GET plugins")
	f.click(f.tr("updatePlugin"))
	f.sends(`POST plugins/update {"plugin_id":"` + design + `","scope":"global"}`)
	f.see(f.tr("pluginUpdated", "version", "1.3.0"))
	f.see(f.tr("pluginUpdateRestartHint"))
	f.until("a reread", func() bool { return f.count("GET plugins") > read })
}

// Nothing newer is a success of its own, not "updated to" the version it had.
func TestUpdateWithNothingNewer(t *testing.T) {
	f := open(t, stub.Options{})
	f.set(func() {
		f.answers["plugins/update"] = `{"success":true,"message":"Plugin is already up to date","restart_required":false}`
	})
	f.click(f.tr("updatePlugin"))
	f.sends(`POST plugins/update {"plugin_id":"` + design + `","scope":"global"}`)
	f.see(f.tr("sourceStateCurrent"))
	if f.says(f.tr("pluginUpdated", "version", "1.2.0")) || f.says(f.tr("pluginUpdateRestartHint")) {
		t.Fatalf("shown %q", f.Texts())
	}
}

// A failed write shows the reason alone, as the React app does.
func TestFailedWritesSayWhy(t *testing.T) {
	for _, c := range []struct {
		name, path string
		act        func(f fixture)
	}{
		{"update", "plugins/update", func(f fixture) { f.click(f.tr("updatePlugin")) }},
		{"uninstall", "plugins/uninstall", func(f fixture) { f.click(f.tr("uninstallPlugin")); f.click(f.tr("uninstall")) }},
		{"reinstall", "plugins/uninstall", func(f fixture) { f.click(f.tr("reinstallPlugin")); f.click(f.tr("reinstall")) }},
		{"install", "plugins/install", func(f fixture) { f.market(); f.click(f.tr("install") + " code-review") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := open(t, stub.Options{})
			f.set(func() { f.fails[c.path] = "disk is full" })
			c.act(f)
			f.see("disk is full")
			f.Advance(time.Second)
			for _, text := range f.Texts() {
				if text == "code-review@claude-plugins-official" {
					t.Fatalf("shown %q", f.Texts())
				}
			}
			if n := len(f.writes()); n != 1 {
				t.Fatalf("sent %q", f.writes())
			}
		})
	}
}

// It may have been removed before the failure, by a request that timed out say.
func TestFailedUninstallReadsAgain(t *testing.T) {
	f := open(t, stub.Options{})
	f.set(func() { f.fails["plugins/uninstall"] = "disk is full" })
	read := f.count("GET plugins")
	f.click(f.tr("uninstallPlugin"))
	f.click(f.tr("uninstall"))
	f.see("disk is full")
	f.until("a reread", func() bool { return f.count("GET plugins") > read })
}

func TestScopeChoosesWhereTheyGo(t *testing.T) {
	f := open(t, stub.Options{})
	f.click(f.tr("scope"))
	f.click("project")
	f.click(f.tr("updatePlugin"))
	f.sends(`POST plugins/update {"plugin_id":"` + design + `","scope":"project"}`)
}

func TestPendingUpdateIsSentOnce(t *testing.T) {
	f := open(t, stub.Options{})
	hold := make(chan struct{})
	f.set(func() { f.hold = hold })
	f.click(f.tr("updatePlugin"))
	f.until("the request", func() bool { return len(f.writes()) == 1 })
	f.Click(f.tr("updatePlugin"))
	f.Advance(200 * time.Millisecond)
	if n := len(f.writes()); n != 1 {
		t.Fatalf("sent %d times", n)
	}
	close(hold)
	f.see(f.tr("pluginUpdated", "version", "1.3.0"))
}

func TestUninstallAsksFirst(t *testing.T) {
	f := open(t, stub.Options{})
	f.click(f.tr("uninstallPlugin"))
	f.see(f.tr("confirmUninstallDescription", "name", "frontend-design"))
	f.click(f.tr("cancel"))
	f.Advance(time.Second)
	if w := f.writes(); len(w) != 0 {
		t.Fatalf("cancel sent %q", w)
	}
	f.click(f.tr("uninstallPlugin"))
	f.click(f.tr("uninstall"))
	f.sends(`POST plugins/uninstall {"plugin_id":"` + design + `","scope":"global","keep_data":false,"prune":false}`)
	f.see(f.tr("pluginUninstalled"))
}

func TestReinstall(t *testing.T) {
	f := open(t, stub.Options{})
	f.click(f.tr("reinstallPlugin"))
	f.click(f.tr("reinstall"))
	f.sends(
		`POST plugins/uninstall {"plugin_id":"`+design+`","scope":"global","keep_data":true,"prune":false}`,
		`POST plugins/install {"plugin_id":"`+design+`","scope":"global"}`,
	)
	f.see(f.tr("pluginReinstalled"))
}

func TestReinstallThatStopsHalfway(t *testing.T) {
	f := open(t, stub.Options{})
	f.set(func() { f.fails["plugins/install"] = "Failed to install plugin" })
	read := f.count("GET plugins")
	f.click(f.tr("reinstallPlugin"))
	f.click(f.tr("reinstall"))
	f.see("Failed to install plugin")
	f.until("a reread", func() bool { return f.count("GET plugins") > read })
}

// twoPlugins checks frontend-design and context7 and asks to uninstall them.
func twoPlugins(f fixture) {
	f.t.Helper()
	f.click(f.tr("multiSelect"))
	f.click("context7")
	f.see("2/4")
	f.click(f.tr("deleteSelected"))
	f.see(f.tr("bulkUninstallPluginsConfirm", "count", 2))
}

func TestMultiSelectDone(t *testing.T) {
	f := open(t, stub.Options{})
	f.click(f.tr("multiSelect"))
	f.click("context7")
	f.see("2/4")
	f.click(f.tr("doneSelecting"))
	f.until("the bar gone", func() bool { return !f.says("2/4") })
	// Nothing stays checked for the next time.
	f.click(f.tr("multiSelect"))
	f.Advance(time.Second)
	if f.says("/4") {
		t.Fatalf("still checked: %q", f.Texts())
	}
	if w := f.writes(); len(w) != 0 {
		t.Fatalf("sent %q", w)
	}
}

func TestBulkUninstall(t *testing.T) {
	f := open(t, stub.Options{})
	twoPlugins(f)
	f.click(f.tr("deleteSelected"))
	f.until("three requests", func() bool { return len(f.writes()) == 3 })
	got := f.writes()
	slices.Sort(got)
	want := []string{
		`POST plugins/uninstall {"plugin_id":"` + docs + `","scope":"global","keep_data":false,"prune":false}`,
		`POST plugins/uninstall {"plugin_id":"` + design + `","scope":"global","keep_data":false,"prune":false}`,
		`POST plugins/uninstall {"plugin_id":"` + design + `","scope":"project","keep_data":false,"prune":false}`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("sent %q", got)
	}
	f.see(f.tr("pluginsUninstalled", "count", 2))
}

func TestBulkUninstallThatPartlyFails(t *testing.T) {
	f := open(t, stub.Options{})
	f.set(func() { f.fails[`"`+docs] = "Failed to uninstall plugin" })
	twoPlugins(f)
	f.click(f.tr("deleteSelected"))
	f.see(docs + " (global): Failed to uninstall plugin")
	// The dialog stays for another try.
	f.see(f.tr("bulkDeleteConfirmTitle"))
}

func TestPluginLinks(t *testing.T) {
	f := open(t, stub.Options{})
	f.click(f.tr("openRepository"))
	if got := f.OpenedURLs(); !slices.Equal(got, []string{"https://github.com/anthropics/claude-plugins-official"}) {
		t.Fatalf("opened %q", got)
	}
	f.FailOpenURL(errors.New("no browser"))
	f.click(f.tr("openRepository"))
	f.see("no browser")

	f.click(f.tr("openFolder"))
	f.sends("POST plugins/open-folder?plugin_id=" + design + "&scope=global")
	f.click(f.tr("editInEditor") + " frontend-design")
	f.until("the editor request", func() bool { return len(f.writes()) == 2 })
	want := `POST plugins/open-skill-in-editor {"plugin_id":"` + design + `","scope":"global","skill_name":"frontend-design","editor":"vs_code"}`
	if got := f.writes()[1]; got != want {
		t.Fatalf("sent %q", got)
	}
}

// Without the editors there is nothing to edit with, and React only hides the
// button.
func TestEditorsThatCannotBeReadSayWhy(t *testing.T) {
	f := open(t, stub.Options{Broken: "integrations/code-editors"})
	f.see("status code 500")
	if _, ok := f.AccessNamed(f.tr("editInEditor") + " frontend-design"); ok {
		t.Error("an edit button with no editor")
	}
}

func TestCopyServer(t *testing.T) {
	f := open(t, stub.Options{})
	f.Resize(1200, 2400) // the server cards are below the fold
	f.click(f.tr("copy") + " figma-bridge")
	if got := f.Clipboard(); !strings.HasPrefix(got, "npx -y @figma/mcp-server") {
		t.Fatalf("copied %q", got)
	}
	f.see(f.tr("copied"))
	f.click(f.tr("copyConfig") + " figma-bridge")
	var config map[string]map[string]any
	if err := json.Unmarshal([]byte(f.Clipboard()), &config); err != nil || config["mcpServers"]["figma-bridge"] == nil {
		t.Fatalf("copied %q: %v", f.Clipboard(), err)
	}
	f.FailClipboard(errors.New("denied"))
	f.click(f.tr("copyConfig") + " design-tokens")
	f.see("denied")
}

func TestShowMoreVariables(t *testing.T) {
	f := open(t, stub.Options{})
	f.Resize(1200, 2400)
	if f.says("NODE_ENV") {
		t.Fatalf("all variables shown: %q", f.Texts())
	}
	f.click(f.tr("showMore", "count", 1))
	f.see("NODE_ENV")
	f.click(f.tr("showLess"))
	f.until("them folded", func() bool { return !f.says("NODE_ENV") })
}

func installLine(id string) string {
	return `POST plugins/install {"plugin_id":"` + id + `","scope":"global"}`
}

func (f fixture) market() {
	f.t.Helper()
	f.click(f.tr("installFromMarket"))
	f.Settle(f.t)
	f.see(f.tr("availablePluginsCount", "count", 8))
}

func TestMarketInstall(t *testing.T) {
	f := open(t, stub.Options{})
	f.market()
	f.click(f.tr("install") + " code-review")
	f.sends(installLine("code-review@claude-plugins-official"))
	f.see(f.tr("pluginInstalled", "id", "code-review@claude-plugins-official"))
	f.see("4.5萬")
}

func TestMarketInstallIsPendingAndSentOnce(t *testing.T) {
	f := open(t, stub.Options{})
	f.market()
	hold := make(chan struct{})
	f.set(func() { f.hold = hold })
	f.click(f.tr("install") + " code-review")
	f.until("the request", func() bool { return len(f.writes()) == 1 })
	f.Click(f.tr("install") + " code-review")
	f.click(f.tr("pluginInstallAll"))
	f.until("the rest", func() bool { return len(f.writes()) == 2 })
	f.Advance(200 * time.Millisecond)
	// One install of each at a time, and none twice by the batch.
	if got := f.writes(); got[1] == got[0] {
		t.Fatalf("sent %q", got)
	}
	close(hold)
	f.until("all of them", func() bool { return len(f.writes()) == 4 })
}

func TestMarketScrollStays(t *testing.T) {
	f := open(t, stub.Options{})
	f.market()
	at, _ := f.Find("security-guidance")
	f.Wheel(at.Center(), 0, 100, true, 0)
	f.Advance(time.Second)
	scrolled, _ := f.Find("security-guidance")
	f.Env.Changed() // any answer remakes the rows
	f.Advance(time.Second)
	if now, _ := f.Find("security-guidance"); now != scrolled || scrolled == at {
		t.Fatalf("from %v to %v, then %v", at, scrolled, now)
	}
}

func TestMarketInstallAllGoesOnPastAFailure(t *testing.T) {
	f := open(t, stub.Options{})
	f.set(func() { f.fails[`"security-guidance@`] = "Failed to install plugin" })
	f.market()
	f.click(f.tr("pluginInstallAll"))
	// Every listed plugin is installed, one after another, in the list's order.
	f.sends(
		installLine("code-review@claude-plugins-official"),
		installLine("security-guidance@claude-plugins-official"),
		installLine("postgres-tools@claude-plugins-official"),
		installLine("episodic-memory@superpowers-marketplace"),
	)
	f.see("Failed to install plugin")
	// The one that failed is offered again.
	f.see(f.tr("pluginInstallableCount", "count", 1))
}

func TestMarketInstallSelected(t *testing.T) {
	f := open(t, stub.Options{})
	f.market()
	f.click(f.tr("select") + " security-guidance")
	f.see(f.tr("pluginSelectedCount", "count", 1))
	// What is ticked survives a look at the marketplaces.
	f.click(f.tr("pluginMarketTabMarketplaces"))
	f.Settle(t)
	f.click(f.tr("pluginMarketTabPlugins"))
	f.see(f.tr("pluginSelectedCount", "count", 1))
	f.click(f.tr("pluginInstallSelected"))
	f.sends(installLine("security-guidance@claude-plugins-official"))
}

func TestMarketRows(t *testing.T) {
	f := open(t, stub.Options{})
	f.market()
	f.click(f.tr("uninstallPlugin") + " context7")
	f.see(f.tr("confirmUninstallDescription", "name", "context7"))
	// Escape answers neither the question nor the market under it.
	f.Key(0, ui.KeyEscape)
	f.Advance(time.Second)
	f.see(f.tr("confirmUninstallDescription", "name", "context7"))
	f.see("episodic-memory")
	f.click(f.tr("uninstall"))
	f.sends(`POST plugins/uninstall {"plugin_id":"` + docs + `","scope":"global","keep_data":false,"prune":false}`)
	f.click(f.tr("updatePlugin") + " frontend-design")
	f.until("the update", func() bool { return len(f.writes()) == 2 })
	f.click(f.tr("enablePlugin") + " context7")
	f.until("the enable", func() bool { return len(f.writes()) == 3 })
	if got := f.writes()[2]; got != "POST plugins/enable?plugin_id="+docs {
		t.Fatalf("sent %q", got)
	}
}

func TestMarketFailsAndRetries(t *testing.T) {
	f := open(t, stub.Options{})
	f.set(func() { f.fails["GET plugins-market"] = "market is down" })
	f.click(f.tr("installFromMarket"))
	f.see("market is down")
	if f.says(f.tr("noPluginsFound")) || f.says(f.tr("availablePluginsCount", "count", 0)) {
		t.Fatalf("a failure reads as empty: %q", f.Texts())
	}
	f.set(func() { clear(f.fails) })
	f.click(f.tr("retry"))
	f.see("code-review")

	// A reading that fails later keeps the market.
	f.set(func() { f.fails["GET plugins-market"] = "market went away" })
	f.click(f.tr("install") + " code-review")
	f.see("market went away")
	f.see("code-review")
}

func TestMarketSearchAndCategory(t *testing.T) {
	f := open(t, stub.Options{})
	f.market()
	f.click(f.tr("searchPlugins"))
	f.Type("SECURITY")
	f.see(f.tr("showingPluginsCount", "filtered", 1, "total", 8))
	if !f.says("security-guidance") || f.says("postgres-tools") {
		t.Fatalf("the search shows %q", f.Texts())
	}
	f.Type(" zzzzz")
	f.see(f.tr("noPluginsFound"))
	// Leaving forgets the search, so that the next look shows all.
	f.closeMarket(1)
	f.market()

	f.click(f.tr("pluginMarketCategory"))
	f.click(f.tr("pluginCategories.database"))
	f.see(f.tr("showingPluginsCount", "filtered", 1, "total", 8))
	if !f.says("postgres-tools") || f.says("security-guidance") {
		t.Fatalf("the category shows %q", f.Texts())
	}
	// What is not listed is not installed by "all".
	f.click(f.tr("pluginInstallAll"))
	f.sends(installLine("postgres-tools@claude-plugins-official"))
	f.click(f.tr("pluginMarketCategory"))
	f.click(f.tr("all"))
	f.see(f.tr("availablePluginsCount", "count", 8))
	if w := f.writes(); len(w) != 1 {
		t.Fatalf("sent %q", w)
	}
}

// closeMarket presses the cross and the button of the footer, 0 and 1, which
// have one name.
func (f fixture) closeMarket(which int) {
	f.t.Helper()
	f.Advance(time.Second)
	var at []ui.Point
	for _, el := range f.AccessAll() {
		if el.Name == f.tr("menu.close") && el.Role == ui.RoleButton {
			at = append(at, el.Bounds.Center())
		}
	}
	if len(at) != 2 {
		f.t.Fatalf("%d ways to close", len(at))
	}
	slices.SortFunc(at, func(a, b ui.Point) int { return cmp.Compare(a.Y, b.Y) })
	f.ClickAt(at[which])
	f.until("the market gone", func() bool { return !f.says(f.tr("pluginMarketTabMarketplaces")) })
}

func TestMarketCloses(t *testing.T) {
	f := open(t, stub.Options{})
	for which := range 2 {
		f.market()
		f.closeMarket(which)
	}
	if w := f.writes(); len(w) != 0 {
		t.Fatalf("closing sent %q", w)
	}
}

func TestMarketGroupsFold(t *testing.T) {
	f := open(t, stub.Options{})
	f.Resize(1200, 2400)
	f.market()
	group := "x/superpowers-marketplace"
	if !f.says("episodic-memory") {
		t.Fatalf("shown %q", f.Texts())
	}
	f.click(group)
	f.until("it folded", func() bool { return !f.says("episodic-memory") })
	f.click(group)
	f.see("episodic-memory")
}

func (f fixture) sourcesTab() {
	f.t.Helper()
	f.click(f.tr("installFromMarket"))
	f.click(f.tr("pluginMarketTabMarketplaces"))
	f.Settle(f.t)
}

func TestSourcesLoadingIsNotEmpty(t *testing.T) {
	f := open(t, stub.Options{})
	f.set(func() { f.holdReads = "plugins/marketplaces" })
	f.click(f.tr("installFromMarket"))
	f.click(f.tr("pluginMarketTabMarketplaces"))
	f.until("the request", func() bool { return f.count("GET plugins/marketplaces") == 1 })
	f.Advance(time.Second)
	if !f.says(f.tr("marketplaceAddLabel")) || f.says(f.tr("marketplaceNoneTitle")) {
		t.Fatalf("loading shows %q", f.Texts())
	}
}

func TestSourcesEmpty(t *testing.T) {
	f := open(t, stub.Options{Empty: true})
	f.sourcesTab()
	f.see(f.tr("marketplaceNoneTitle"))
	// There is nothing to refresh.
	f.Click(f.tr("marketplaceRefreshAll"))
	f.Advance(200 * time.Millisecond)
	if w := f.writes(); len(w) != 0 {
		t.Fatalf("sent %q", w)
	}
}

func TestAddMarketplace(t *testing.T) {
	f := open(t, stub.Options{})
	f.sourcesTab()
	f.click(f.tr("marketplaceAddSubmit"))
	f.click(f.tr("marketplaceAddLabel"))
	f.Type("   ")
	f.Key(0, ui.KeyEnter)
	f.Advance(200 * time.Millisecond)
	if w := f.writes(); len(w) != 0 {
		t.Fatalf("a blank source sent %q", w)
	}
	f.set(func() { f.fails["POST plugins/marketplaces"] = "Failed to add marketplace 'acme/marketplace'" })
	f.Type("acme/marketplace ")
	f.Key(0, ui.KeyEnter)
	body := `POST plugins/marketplaces {"source":"acme/marketplace","scope":"global","sparse":[]}`
	f.sends(body)
	f.see("Failed to add marketplace 'acme/marketplace'")
	// What was typed is still there, for another try.
	f.click(f.tr("pluginMarketTabPlugins"))
	f.click(f.tr("pluginMarketTabMarketplaces"))
	f.set(func() { clear(f.fails) })
	f.click(f.tr("marketplaceAddSubmit"))
	f.sends(body, body)
	f.see(f.tr("marketplaceAdded", "name", "acme-marketplace"))
}

func TestPendingAddIsSentOnce(t *testing.T) {
	f := open(t, stub.Options{})
	f.sourcesTab()
	hold := make(chan struct{})
	f.set(func() { f.hold = hold })
	f.click(f.tr("marketplaceAddLabel"))
	f.Type("acme/marketplace")
	f.click(f.tr("marketplaceAddSubmit"))
	f.until("the request", func() bool { return len(f.writes()) == 1 })
	f.Click(f.tr("marketplaceAddSubmit"))
	f.Key(0, ui.KeyEnter)
	f.Advance(200 * time.Millisecond)
	if n := len(f.writes()); n != 1 {
		t.Fatalf("sent %d times", n)
	}
	close(hold)
	f.see(f.tr("marketplaceAdded", "name", "acme-marketplace"))
}

func TestMarketplaceRows(t *testing.T) {
	var revealed []string
	reveal = func(path string) { revealed = append(revealed, path) }
	f := open(t, stub.Options{})
	f.sourcesTab()
	if _, ok := f.AccessNamed(f.tr("marketplaceRemove") + " claude-plugins-official"); ok {
		t.Fatal("the official marketplace can be removed")
	}
	f.click("obra/superpowers-marketplace")
	if got := f.OpenedURLs(); !slices.Equal(got, []string{"https://github.com/obra/superpowers-marketplace"}) {
		t.Fatalf("opened %q", got)
	}
	// The recorded folder is not on this machine.
	f.click("/Users/dev/社群市集")
	f.see("社群市集: ") // the system's reason follows the path
	if len(revealed) != 0 {
		t.Fatalf("revealed %q", revealed)
	}

	f.click(f.tr("marketplaceRefresh") + " superpowers-marketplace")
	f.see(f.tr("marketplaceUpdatedOne", "name", "superpowers-marketplace"))
	f.click(f.tr("marketplaceRefreshAll"))
	f.see(f.tr("marketplaceUpdatedCount", "count", 3))
	f.click(f.tr("marketplaceRemove") + " superpowers-marketplace")
	f.see(f.tr("marketplaceRemoved", "name", "superpowers-marketplace"))
	f.sends(
		"POST plugins/marketplaces/superpowers-marketplace/update",
		"POST plugins/marketplaces/claude-plugins-official/update",
		"DELETE plugins/marketplaces/superpowers-marketplace",
	)
}

func TestMarketplaceFailures(t *testing.T) {
	f := open(t, stub.Options{})
	f.set(func() { f.fails["GET plugins/marketplaces"] = "claude CLI is not installed or not on PATH" })
	f.click(f.tr("installFromMarket"))
	f.click(f.tr("pluginMarketTabMarketplaces"))
	f.see("claude CLI is not installed or not on PATH")
	f.set(func() { clear(f.fails); f.fails["superpowers-marketplace"] = "no such marketplace" })
	f.click(f.tr("retry"))
	f.Settle(t)
	f.click(f.tr("marketplaceRemove") + " superpowers-marketplace")
	f.see(f.tr("marketplaceRemoveFailed", "name", "superpowers-marketplace"))
	f.see("no such marketplace")

	// A reading that fails later keeps the rows.
	f.set(func() { clear(f.fails); f.fails["GET plugins/marketplaces"] = "registry is locked" })
	f.click(f.tr("marketplaceRefreshAll"))
	f.see("registry is locked")
	f.see("obra/superpowers-marketplace")
}

func TestUpdatedTitle(t *testing.T) {
	v := &view{e: &page.Env{T: i18n.Load("en")}}
	for message, want := range map[string]string{
		"updated successfully (version: 1.3.0)":    "v1.3.0",
		"updated successfully (version: v1.3.0)":   "v1.3.0",
		"updated successfully (version: a1b2c3d4)": "#a1b2c3d4",
	} {
		got := v.updatedTitle(api.CCPluginUpdateResponse{Message: message, RestartRequired: true}, "0.1.0")
		if !strings.Contains(got, " "+want) || strings.Contains(got, "vv") || strings.Contains(got, "v#") {
			t.Errorf("updatedTitle(%q) = %q, want %q", message, got, want)
		}
	}
}

func TestCompactCount(t *testing.T) {
	for _, c := range []struct {
		n    int64
		lang string
		want string
	}{
		{7, "en", "7"}, {1234, "en", "1.2K"}, {15000, "en", "15K"}, {128400, "en", "128K"}, {999950, "en", "1M"},
		{9800, "zh-Hant", "9800"}, {128400, "zh-Hant", "13萬"}, {15000, "zh-Hant", "1.5萬"}, {96200, "zh-Hans", "9.6万"},
	} {
		if got := compactCount(c.n, c.lang); got != c.want {
			t.Errorf("compactCount(%d, %s) = %q, want %q", c.n, c.lang, got, c.want)
		}
	}
}
