package plugins

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/testhome"
)

// blockedWorld is a claude behind git, and the ZIPs the web still serves.
type blockedWorld struct {
	*testhome.PluginWorld
	t    *testing.T
	in   *Installer
	zips map[string]string // clone URL -> ZIP
}

const marketURL, toolURL = "https://github.com/acme/market.git", "https://github.com/acme/tool.git"

func newBlockedWorld(t *testing.T, gitMode string) *blockedWorld {
	t.Helper()
	setHome(t)
	t.Setenv("AGHUB_DATA_DIR", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	w := &blockedWorld{PluginWorld: testhome.NewPluginWorld(t, gitMode), t: t, zips: map[string]string{}}
	open, web, least, after, hung, patience := OpenArchive, git.WebAnswers, git.ReachTimeout, git.WatchAfter, knownHangTimeout, git.Patience
	git.WebAnswers = func(string) bool { return true }
	git.ReachTimeout, git.WatchAfter, git.Patience = time.Second, 500*time.Millisecond, 3*time.Second
	OpenArchive = func(source git.SourceRef) *git.Archive {
		if file, ok := w.zips[source.URL]; ok {
			return git.NewFileArchive(file)
		}
		return git.NewFileArchive(filepath.Join(w.Dir, "blocked.zip"))
	}
	t.Cleanup(func() {
		OpenArchive, git.WebAnswers, git.ReachTimeout, git.WatchAfter, knownHangTimeout, git.Patience = open, web, least, after, hung, patience
		git.ForgetHang(marketURL)
	})
	var err error
	if w.in, err = NewInstaller(NewSystemGit(), output.Log{}); err != nil {
		t.Fatal(err)
	}
	return w
}

// repoFiles is acme/market: "near" is a folder of it, "far" has its own repository,
// "self" names the marketplace's repository as its source.
func repoFiles(near string) map[string]string {
	return map[string]string{
		".claude-plugin/marketplace.json": `{"name":"acme","owner":{"name":"A"},"kept":1,"plugins":[
			{"name":"near","source":"./plugins/near"},
			{"name":"self","source":{"source":"git-subdir","url":"acme/market","path":"plugins/near"}},
			{"name":"far","source":{"source":"github","repo":"acme/tool"}}]}`,
		"plugins/near/.claude-plugin/plugin.json": manifest("near", near),
	}
}

func manifest(name, version string) string {
	if version == "" {
		return `{"name":"` + name + `","description":"d"}`
	}
	return `{"name":"` + name + `","description":"d","version":"` + version + `"}`
}

func tool(version string) map[string]string {
	return map[string]string{".claude-plugin/plugin.json": manifest("far", version)}
}

func (w *blockedWorld) serve(near, far string) {
	w.zips[marketURL] = w.Zip("acme/market", 'a', repoFiles(near))
	w.zips[toolURL] = w.Zip("acme/tool", 'b', tool(far))
}

func (w *blockedWorld) apply(req Request) Result {
	w.t.Helper()
	out, err := w.in.Apply(req)
	if err != nil {
		w.t.Fatalf("%+v: %v\n%s", req, err, strings.Join(w.Calls(), "\n"))
	}
	return out
}

func id(name string) ID { return ID{Name: name, Source: "acme"} }

// The three ways git fails: at once, by hanging, and by not being there. Each
// ends with the plugins installed and updated.
func TestBlockedGitStillInstallsAndUpdates(t *testing.T) {
	for mode, says := range map[string]string{
		"fail": "git could not reach github.com; used the ZIP download: ",
		"hang": "git could not reach github.com; used the ZIP download: ",
		"none": "git is not installed; used the ZIP download: ",
	} {
		t.Run(mode, func(t *testing.T) {
			w := newBlockedWorld(t, mode)
			w.serve("1.0.0", "1.4.0")
			start := time.Now()
			added := w.apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal})
			if added.Marketplace.Name != "acme" || strings.Join(added.Notes, "|") != says+"acme/market@aaaaaaa" {
				t.Fatalf("%+v", added)
			}
			if mode == "hang" {
				// claude, which waits for a minute, was cut short.
				if _, sure := git.Hangs(marketURL); !sure || time.Since(start) > 30*time.Second {
					t.Fatal(sure, w.Calls(), time.Since(start))
				}
			}
			copied := w.Marketplaces()["acme"]
			if want := copyPathOf("acme"); copied != want {
				t.Fatal(copied, want)
			}
			if got := w.apply(Request{Op: OpInstall, ID: id("far"), Scope: ScopeGlobal}); got.Info.Version != "1.4.0" {
				t.Fatalf("%+v", got)
			}
			if got := w.apply(Request{Op: OpInstall, ID: id("near"), Scope: ScopeGlobal}); got.Info.Version != "1.0.0" {
				t.Fatalf("%+v", got)
			}
			catalog := readFile(t, filepath.Join(copied, ".claude-plugin/marketplace.json"))
			for _, want := range []string{`"./_aghub/far"`, `"./plugins/near"`, `"kept"`} {
				if !strings.Contains(catalog, want) {
					t.Error(want, "missing in", catalog)
				}
			}
			state, _ := readOrigin("acme")
			if state.Repo != "acme/market" || state.Commit != strings.Repeat("a", 40) || state.Plugins["far"].Commit != strings.Repeat("b", 40) {
				t.Fatalf("%+v", state)
			}

			// The next update goes the same way although the marketplace is local.
			w.serve("1.1.0", "2.0.0")
			got := w.apply(Request{Op: OpUpdate, ID: id("far"), Scope: ScopeGlobal})
			if got.Info.Version != "2.0.0" || !strings.Contains(strings.Join(got.Notes, "|"), "far@acme has a new major version: 1.4.0 -> 2.0.0") {
				t.Fatalf("%+v", got)
			}
			// An update of another plugin keeps the one already held.
			if got := w.apply(Request{Op: OpUpdate, ID: id("near"), Scope: ScopeGlobal}); got.Info.Version != "1.1.0" {
				t.Fatalf("%+v", got)
			}
			if !strings.Contains(readFile(t, filepath.Join(copied, "_aghub/far/.claude-plugin/plugin.json")), "2.0.0") {
				t.Error("the held plugin was lost")
			}
			// Git works again: nothing has to be undone, adding once more included.
			w.Git("ok")
			git.ForgetHang(marketURL)
			w.serve("1.2.0", "2.0.0")
			w.apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal})
			w.apply(Request{Op: OpRefresh})
			if got := w.apply(Request{Op: OpUpdate, ID: id("near"), Scope: ScopeGlobal}); got.Info.Version != "1.2.0" {
				t.Fatalf("%+v", got)
			}
		})
	}
}

// git lists the refs and every download breaks, as behind some proxies.
func TestGitThatOnlyListsFallsBack(t *testing.T) {
	const says = "git could not reach github.com; used the ZIP download: acme/market@aaaaaaa"
	w := newBlockedWorld(t, "no pack")
	w.serve("1.0.0", "1.4.0")
	added := w.apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal})
	if strings.Join(added.Notes, "|") != says || w.Marketplaces()["acme"] != copyPathOf("acme") {
		t.Fatalf("%+v %v", added, w.Calls())
	}
	for name, req := range map[string]Request{
		"install": {Op: OpInstall, ID: id("far"), Scope: ScopeGlobal},
		"refresh": {Op: OpRefresh, Target: "acme", Args: []string{"acme"}},
		"all":     {Op: OpRefresh},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBlockedWorld(t, "no pack")
			w.Cloned("acme", "acme/market", repoFiles("1.0.0"))
			w.serve("1.1.0", "1.0.0")
			if out := w.apply(req); len(out.Notes) != 1 || w.Marketplaces()["acme"] != copyPathOf("acme") {
				t.Fatalf("%+v %v", out, w.Calls())
			}
		})
	}
}

// A failure that is not the network's keeps claude's answer: a copy is never
// turned back.
func TestNoCopyForAFailureThatIsNotTheNetworks(t *testing.T) {
	for mode, source := range map[string]string{"gone": "acme/market", "no pack": "acme/market#no-such-branch"} {
		t.Run(mode, func(t *testing.T) {
			w := newBlockedWorld(t, mode)
			w.serve("1.0.0", "1.4.0")
			_, err := w.in.Apply(Request{Op: OpAdd, Source: source, Scope: ScopeGlobal})
			if err == nil || !strings.HasPrefix(err.Error(), "claude plugin marketplace add") || len(w.Marketplaces()) != 0 {
				t.Fatal(err, w.Marketplaces())
			}
		})
	}
}

// A marketplace claude cloned while git worked: installing a plugin of another
// repository, and refreshing all, turn it into a copy.
func TestClonedMarketplaceFallsBack(t *testing.T) {
	for name, req := range map[string]Request{
		"install": {Op: OpInstall, ID: id("far"), Scope: ScopeGlobal},
		"refresh": {Op: OpRefresh, Target: "acme", Args: []string{"acme"}},
		"all":     {Op: OpRefresh},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBlockedWorld(t, "fail")
			w.Cloned("acme", "acme/market", repoFiles("1.0.0"))
			w.serve("1.1.0", "1.0.0")
			if out := w.apply(req); len(out.Notes) != 1 {
				t.Fatalf("%+v", out)
			}
			if w.Marketplaces()["acme"] != copyPathOf("acme") {
				t.Fatal(w.Marketplaces(), w.Calls())
			}
		})
	}
}

// Anthropic's marketplaces cannot become copies: claude answers for them, and
// the others are still converted.
func TestAnthropicMarketplaceStaysWithClaude(t *testing.T) {
	w := newBlockedWorld(t, "fail")
	const official = "claude-plugins-official"
	w.Cloned(official, "anthropics/"+official, repoFiles("1.0.0"))
	w.Cloned("acme", "acme/market", repoFiles("1.0.0"))
	w.serve("1.1.0", "1.0.0")
	OpenArchive = func(open func(git.SourceRef) *git.Archive) func(git.SourceRef) *git.Archive {
		return func(source git.SourceRef) *git.Archive {
			if strings.Contains(source.URL, "anthropics") {
				t.Error("downloaded", source.URL)
			}
			return open(source)
		}
	}(OpenArchive)
	for _, req := range []Request{{Op: OpRefresh}, {Op: OpRefresh, Target: official, Args: []string{official}}} {
		_, err := w.in.Apply(req)
		if err == nil || !strings.HasPrefix(err.Error(), "claude plugin marketplace update") {
			t.Fatal(req, err)
		}
	}
	if w.Marketplaces()["acme"] != copyPathOf("acme") {
		t.Fatal(w.Marketplaces(), w.Calls())
	}
}

// Where no ZIP can stand in, a git that hangs costs seconds, not claude's own
// minutes, and the user gets the reason.
func TestHangingGitWithoutAZipFailsSoon(t *testing.T) {
	w := newBlockedWorld(t, "hang")
	knownHangTimeout = 3 * time.Second
	w.Cloned("official", "anthropics/official", repoFiles("1.0.0"))
	far := ID{Name: "far", Source: "official"}
	for _, req := range []Request{
		{Op: OpInstall, ID: far, Scope: ScopeGlobal},
		{Op: OpUpdate, ID: far, Scope: ScopeGlobal},
		{Op: OpRefresh, Target: "official", Args: []string{"official"}},
		{Op: OpRefresh},
	} {
		start := time.Now()
		_, err := w.in.Apply(req)
		var said *ZipError
		if !errors.As(err, &said) || !strings.Contains(err.Error(), "git got no answer within ") || !strings.Contains(err.Error(), "Anthropic") {
			t.Fatalf("%+v: %v", req, err)
		}
		if took := time.Since(start); took > 20*time.Second {
			t.Error(req, took)
		}
	}
	// Cut short, a real install leaves the plugin enabled, so none is started.
	if calls := strings.Join(w.Calls(), "\n"); strings.Contains(calls, "install far@official") {
		t.Error(calls)
	}
	// What claude does without git still works.
	if out := w.apply(Request{Op: OpInstall, ID: ID{Name: "near", Source: "official"}, Scope: ScopeGlobal}); out.Info.Version != "1.0.0" {
		t.Fatalf("%+v", out)
	}
	// And a git that works again gives claude its whole time.
	w.Git("ok")
	if out := w.apply(Request{Op: OpInstall, ID: far, Scope: ScopeGlobal}); out.Info.Version != "from-git" {
		t.Fatalf("%+v", out)
	}
}

// A plugin without a version is refreshed by claude, which compares the files.
func TestDownloadedZipUpdatesAPluginWithoutVersion(t *testing.T) {
	w := newBlockedWorld(t, "fail")
	w.apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal, Archive: w.Zip("acme/market", 'a', repoFiles(""))})
	w.apply(Request{Op: OpInstall, ID: id("near"), Scope: ScopeGlobal})
	update := Request{Op: OpRefresh, Target: "acme", Args: []string{"acme"}, Archive: w.Zip("acme/market", 'b', repoFiles(""))}
	w.apply(update)
	if !slices.Contains(w.Calls(), "plugin update near@acme --scope user") {
		t.Fatal(w.Calls())
	}
	w.Fail("plugin update")
	if _, err := w.in.Apply(update); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatal(err)
	}
}

// Once git was found to hang, claude is not kept waiting for it again, not by the
// next command either.
func TestAHangIsRemembered(t *testing.T) {
	w := newBlockedWorld(t, "hang")
	w.Cloned("acme", "acme/market", repoFiles("1.0.0"))
	w.serve("1.0.0", "1.0.0")
	w.apply(Request{Op: OpInstall, ID: id("far"), Scope: ScopeGlobal})
	calls := w.GitCalls()
	if out := w.apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal}); len(out.Notes) != 1 {
		t.Fatalf("%+v", out)
	}
	if got := w.GitCalls(); len(got) != len(calls) || strings.Contains(strings.Join(w.Calls(), "\n"), "add acme/market") {
		t.Error(got, w.Calls())
	}
}

// A git that got stuck once, or takes its time each time, is not worth turning a
// marketplace into a copy, which cannot be undone.
func TestSlowGitChangesNothing(t *testing.T) {
	for _, mode := range []string{"slow once", "slow"} {
		t.Run(mode, func(t *testing.T) { slowGitChangesNothing(t, mode) })
	}
}

func slowGitChangesNothing(t *testing.T, mode string) {
	w := newBlockedWorld(t, mode)
	git.Patience = 10 * time.Second
	w.Cloned("acme", "acme/market", repoFiles("1.0.0"))
	OpenArchive = func(git.SourceRef) *git.Archive { t.Error("downloaded a ZIP"); return git.NewFileArchive("x") }
	for _, req := range []Request{{Op: OpRefresh}, {Op: OpRefresh, Target: "acme", Args: []string{"acme"}}, {Op: OpInstall, ID: id("far"), Scope: ScopeGlobal}} {
		w.apply(req)
		git.ForgetHang(marketURL)
		w.Git(mode)
	}
	if got := w.Marketplaces()["acme"]; got == copyPathOf("acme") || len(testhome.Tree(copiesRoot())) != 0 {
		t.Error(got)
	}
}

func TestClaudeAloneWhenItSucceedsOrFailsOtherwise(t *testing.T) {
	w := newBlockedWorld(t, "ok")
	git.WatchAfter = time.Minute // a slow machine is not a hang, which asks git
	w.Cloned("acme", "acme/market", repoFiles("1.0.0"))
	OpenArchive = func(git.SourceRef) *git.Archive { t.Error("downloaded a ZIP"); return git.NewFileArchive("x") }
	if out := w.apply(Request{Op: OpInstall, ID: id("far"), Scope: ScopeGlobal}); out.Info.Version != "from-git" || out.Notes != nil {
		t.Fatalf("%+v", out)
	}
	// Only an install asks git first, to not leave half of one behind.
	asked := w.GitCalls()
	w.apply(Request{Op: OpRefresh})
	if got := w.GitCalls(); len(asked) == 0 || len(got) != len(asked) {
		t.Error(asked, got)
	}
	w.Fail("plugin install")
	if _, err := w.in.Apply(Request{Op: OpInstall, ID: id("far"), Scope: ScopeGlobal}); err == nil || err.Error() != "claude plugin install far@acme --scope user: boom" {
		t.Fatal(err)
	}
	// Git blocked, but the plugin does not exist: claude's words stand.
	w.Fail("")
	w.Git("fail")
	if _, err := w.in.Apply(Request{Op: OpInstall, ID: id("nope"), Scope: ScopeGlobal}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatal(err)
	}
}

func TestCopyIsPutBack(t *testing.T) {
	w := newBlockedWorld(t, "fail")
	w.serve("1.2.0", "1.0.0")
	w.apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal})
	w.apply(Request{Op: OpInstall, ID: id("near"), Scope: ScopeGlobal})
	w.apply(Request{Op: OpInstall, ID: id("far"), Scope: ScopeGlobal})
	before := testhome.Tree(copiesRoot())
	refused := func(t *testing.T, req Request, want string) {
		t.Helper()
		_, err := w.in.Apply(req)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%v, want %q", err, want)
		}
		after := testhome.Tree(copiesRoot())
		if len(after) != len(before) {
			t.Fatal("files differ", after)
		}
		for path, content := range before {
			if after[path] != content {
				t.Errorf("%s changed to %s", path, after[path])
			}
		}
		if v := w.Installed()["near@acme"]; v != "1.2.0" {
			t.Error("installed", v)
		}
	}
	// claude fails after the new copy is in place.
	w.serve("1.3.0", "1.1.0")
	w.Fail("plugin update")
	refused(t, Request{Op: OpUpdate, ID: id("near"), Scope: ScopeGlobal}, "boom")
	w.Fail("marketplace update")
	refused(t, Request{Op: OpRefresh, Target: "acme", Args: []string{"acme"}}, "boom")
	w.Fail("")
	// Never downgrade, and a version that vanished is not "newer".
	w.serve("1.1.9", "1.0.0")
	refused(t, Request{Op: OpUpdate, ID: id("near"), Scope: ScopeGlobal}, "version 1.1.9, older than the installed 1.2.0")
	w.serve("1.2.0", "")
	refused(t, Request{Op: OpUpdate, ID: id("far"), Scope: ScopeGlobal}, "gives no version")
}

func TestZipFailureListsRoutesAndTheHandImport(t *testing.T) {
	w := newBlockedWorld(t, "fail")
	_, err := w.in.Apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal})
	var zipped *ZipError
	if !errors.As(err, &zipped) {
		t.Fatal(err)
	}
	for _, want := range []string{"Routes tried:", "git: fatal: unable to access", "ZIP download: ",
		"Download https://github.com/acme/market/archive/HEAD.zip in a browser",
		"aghub-cli plugin marketplace add acme/market --archive <file.zip>"} {
		if !strings.Contains(err.Error(), want) {
			t.Error(want, "missing in", err)
		}
	}
	if strings.Contains(err.Error(), w.Dir) || len(w.Marketplaces()) != 0 {
		t.Error(err, w.Marketplaces())
	}

	// The browser's ZIP, and nothing from the network.
	OpenArchive = func(git.SourceRef) *git.Archive { t.Error("downloaded a ZIP"); return git.NewFileArchive("x") }
	file := w.Zip("acme/market", 'c', repoFiles("1.0.0"))
	out := w.apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal, Archive: file})
	if strings.Join(out.Notes, "") != "Imported from the ZIP file: acme/market@ccccccc" {
		t.Fatalf("%+v", out)
	}
	w.apply(Request{Op: OpInstall, ID: id("self"), Scope: ScopeGlobal})
	w.apply(Request{Op: OpInstall, ID: id("near"), Scope: ScopeGlobal})
	// A plugin of another repository: its own ZIP goes through the same command.
	update := Request{Op: OpRefresh, Target: "acme", Args: []string{"acme"}, Archive: w.Zip("acme/tool", 'd', tool("3.0.0"))}
	w.apply(update)
	if got := w.apply(Request{Op: OpInstall, ID: id("far"), Scope: ScopeGlobal, Archive: ""}); got.Info.Version != "3.0.0" {
		t.Fatalf("%+v", got)
	}
	// And the marketplace's own again: installed plugins move with it, the held
	// one stays.
	update.Archive = w.Zip("acme/market", 'e', repoFiles("1.5.0"))
	w.apply(update)
	if w.Installed()["near@acme"] != "1.5.0" || w.Installed()["far@acme"] != "3.0.0" {
		t.Fatal(w.Installed())
	}
	update.Archive = w.Zip("acme/tool", 'f', tool("3.1.0"))
	w.apply(update)
	if w.Installed()["far@acme"] != "3.1.0" {
		t.Fatal(w.Installed())
	}
}

// A marketplace that moves a plugin's pinned commit: the held content stays, and
// the ZIP the note asks for is judged by the new pin.
func TestNewPinTakesItsZip(t *testing.T) {
	w := newBlockedWorld(t, "fail")
	market := func(sha string) map[string]string {
		return map[string]string{".claude-plugin/marketplace.json": `{"name":"acme","plugins":[
			{"name":"far","source":{"source":"github","repo":"acme/tool","sha":"` + strings.Repeat(sha, 40) + `"}}]}`}
	}
	bring := func(file string) Result { return w.apply(Request{Op: OpRefresh, Target: "acme", Archive: file}) }
	w.apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal, Archive: w.Zip("acme/market", 'a', market("b"))})
	bring(w.ZipOf("acme/tool", strings.Repeat("b", 40), 'b', tool("1.0.0")))
	w.apply(Request{Op: OpInstall, ID: id("far"), Scope: ScopeGlobal})
	out := bring(w.Zip("acme/market", 'c', market("d")))
	if want := "acme/tool/archive/" + strings.Repeat("d", 40) + ".zip"; len(out.Notes) != 2 || !strings.Contains(out.Notes[1], want) {
		t.Fatalf("%q", out.Notes)
	}
	if o, _ := readOrigin("acme"); o.Plugins["far"].Commit != strings.Repeat("b", 40) || w.Installed()["far@acme"] != "1.0.0" {
		t.Fatalf("%+v %v", o, w.Installed())
	}
	bring(w.ZipOf("acme/tool", strings.Repeat("d", 40), 'd', tool("1.1.0")))
	if got := w.Installed()["far@acme"]; got != "1.1.0" {
		t.Error(got)
	}
	// And the same marketplace again asks for nothing.
	if out := bring(w.Zip("acme/market", 'c', market("d"))); len(out.Notes) != 1 {
		t.Errorf("%q", out.Notes)
	}
}

// The ZIP of a repository with several plugins brings all of them.
func TestZipOfSeveralPlugins(t *testing.T) {
	w := newBlockedWorld(t, "fail")
	market := map[string]string{".claude-plugin/marketplace.json": `{"name":"acme","plugins":[
		{"name":"one","source":{"source":"git-subdir","url":"acme/tools","path":"one"}},
		{"name":"two","source":{"source":"git-subdir","url":"acme/tools","path":"two"}},
		{"name":"pinned","source":{"source":"github","repo":"acme/tools","sha":"cccccccccccccccccccccccccccccccccccccccc"}},
		{"name":"far","source":{"source":"github","repo":"acme/tool"}}]}`}
	w.apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal, Archive: w.Zip("acme/market", 'a', market)})
	w.apply(Request{Op: OpRefresh, Target: "acme", Archive: w.Zip("acme/tools", 'b', map[string]string{
		"one/.claude-plugin/plugin.json": manifest("one", "1.0.0"), "two/.claude-plugin/plugin.json": manifest("two", "2.0.0")})})
	for name, version := range map[string]string{"one": "1.0.0", "two": "2.0.0"} {
		if got := w.apply(Request{Op: OpInstall, ID: id(name), Scope: ScopeGlobal}); got.Info.Version != version {
			t.Fatalf("%+v", got)
		}
	}
}

// A plugin claude downloads by itself: an update still brings the new marketplace,
// an install takes the one that is there.
func TestPluginThatIsAnArchive(t *testing.T) {
	w := newBlockedWorld(t, "fail")
	market := func(version string) map[string]string {
		return map[string]string{".claude-plugin/marketplace.json": `{"name":"acme","plugins":[{"name":"packed","version":"` + version +
			`","source":{"source":"archive","url":"https://dl.example/p.zip"}}]}`}
	}
	w.zips[marketURL] = w.Zip("acme/market", 'a', market("1.0.0"))
	w.apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal})
	w.zips[marketURL] = w.Zip("acme/market", 'b', market("1.1.0"))
	if out := w.apply(Request{Op: OpInstall, ID: id("packed"), Scope: ScopeGlobal}); out.Info.Version != "1.0.0" || out.Notes != nil {
		t.Errorf("%+v", out)
	}
	if out := w.apply(Request{Op: OpUpdate, ID: id("packed"), Scope: ScopeGlobal}); out.Info.Version != "1.1.0" || len(out.Notes) != 1 {
		t.Errorf("%+v", out)
	}
}

// Plugins of other repositories stay behind when only the marketplace can be had:
// the user is told, and the rest goes on.
func TestPluginsThatNeedTheirOwnZip(t *testing.T) {
	w := newBlockedWorld(t, "fail")
	w.serve("1.0.0", "1.0.0")
	w.apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal})
	w.apply(Request{Op: OpInstall, ID: id("near"), Scope: ScopeGlobal})
	w.apply(Request{Op: OpInstall, ID: id("far"), Scope: ScopeGlobal})
	delete(w.zips, toolURL)
	w.zips[marketURL] = w.Zip("acme/market", 'c', repoFiles("1.1.0"))
	want := "far@acme comes from acme/tool and still needs its own ZIP to be updated. Download https://github.com/acme/tool/archive/HEAD.zip in a browser, then run:\n" +
		"  aghub-cli plugin marketplace update acme --archive <file.zip>"
	for _, archive := range []string{"", w.zips[marketURL]} {
		out := w.apply(Request{Op: OpRefresh, Target: "acme", Archive: archive})
		if len(out.Notes) != 2 || out.Notes[1] != want {
			t.Errorf("%q", out.Notes)
		}
	}
	if got := w.Installed(); got["near@acme"] != "1.1.0" || got["far@acme"] != "1.0.0" {
		t.Error(got)
	}
	// The marketplace out of reach as well: the plugin's own repository is enough.
	delete(w.zips, marketURL)
	w.zips[toolURL] = w.Zip("acme/tool", 'd', tool("1.2.0"))
	if out := w.apply(Request{Op: OpUpdate, ID: id("far"), Scope: ScopeGlobal}); out.Info.Version != "1.2.0" {
		t.Errorf("%+v", out)
	}
}

// A crash between the two renames leaves the old copy aside; the next run puts
// it back.
func TestCrashedSwapIsRecovered(t *testing.T) {
	w := newBlockedWorld(t, "fail")
	w.serve("1.0.0", "1.0.0")
	w.apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal})
	if err := os.Rename(copyDirOf("acme"), filepath.Join(copiesRoot(), ".old-acme")); err != nil {
		t.Fatal(err)
	}
	w.apply(Request{Op: OpInstall, ID: id("near"), Scope: ScopeGlobal})
	if w.Installed()["near@acme"] != "1.0.0" {
		t.Fatal(w.Installed())
	}
	// A plugin nobody has: claude's answer, not the ZIP route's.
	if _, err := w.in.Apply(Request{Op: OpUpdate, ID: id("nope"), Scope: ScopeGlobal}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatal(err)
	}
}

func TestVersionOrder(t *testing.T) {
	for _, c := range [][2]string{{"1.2.3", "1.2.4"}, {"1.9", "1.10"}, {"1.0.0-rc1", "1.0.0"}, {"0.9.9", "v1.0.0"},
		{"1.0.0-rc.2", "1.0.0-rc.10"}, {"1.0.0-alpha", "1.0.0-alpha.1"}, {"1.0.0-alpha.1", "1.0.0-alpha.beta"},
		{"1.0.0-beta.11", "1.0.0-rc.1"}, {"1.0.0-9", "1.0.0-a"}, {"1.0.0-rc.99999999999999999999", "1.0.0-rc.100000000000000000000"}} {
		if !versionLess(c[0], c[1]) || versionLess(c[1], c[0]) {
			t.Error(c)
		}
	}
	for _, s := range []string{"unknown", "719bc4d77075", "", "1.x"} {
		if _, _, ok := parseVersion(s); ok {
			t.Error(s)
		}
	}
}

// A stop while another process holds the lock leaves no copy and tells claude nothing.
func TestStopWhileAMarketplaceWaits(t *testing.T) {
	w := newBlockedWorld(t, "fail")
	held, release := make(chan struct{}), make(chan struct{})
	go func() {
		guard, err := lockCopies()
		close(held)
		<-release
		if err == nil {
			guard.Release()
		}
	}()
	<-held
	resume := func() {}
	defer func() { resume() }()
	time.AfterFunc(time.Second, func() { resume = git.Stop(); close(release) })
	_, err := w.in.Apply(Request{Op: OpAdd, Source: "acme/market", Scope: ScopeGlobal, Archive: w.Zip("acme/market", 'a', repoFiles(""))})
	if calls := strings.Join(w.Calls(), "\n"); err == nil || strings.Contains(calls, "marketplace add") || len(copyNames()) != 0 {
		t.Errorf("%v\n%s", err, calls)
	}
}
