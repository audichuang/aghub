package cli

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/plugins"
	"github.com/audichuang/aghub/go/internal/testhome"
)

// A git that answers nothing, its credential helpers included, must not hold up
// the ZIP route.
func TestPluginUpdateWithAGitThatHangs(t *testing.T) {
	isolate(t)
	w := testhome.NewPluginWorld(t, "none")
	files := func(version string) map[string]string {
		return map[string]string{
			".claude-plugin/marketplace.json": `{"name":"acme","plugins":[{"name":"near","source":"./near"}]}`,
			"near/.claude-plugin/plugin.json": `{"name":"near","version":"` + version + `"}`,
		}
	}
	file := w.Zip("acme/market", 'a', files("1.0.0"))
	open, timeout, web := plugins.OpenArchive, git.HelperTimeout, git.WebAnswers
	git.WebAnswers = func(string) bool { return true }
	plugins.OpenArchive = func(git.SourceRef) *git.Archive { return git.NewFileArchive(file) }
	git.HelperTimeout = 2 * time.Second
	t.Cleanup(func() {
		plugins.OpenArchive, git.HelperTimeout, git.WebAnswers = open, timeout, web
		git.ForgetHang("https://github.com")
	})
	run := func(args ...string) {
		t.Helper()
		if code, stdout, stderr := runCLI(args...); code != 0 {
			t.Fatalf("%v: exit %d\n%s%s", args, code, stdout, stderr)
		}
	}
	run("plugin", "marketplace", "add", "acme/market")
	run("plugin", "install", "near@acme")
	w.Git("hang")
	file = w.Zip("acme/market", 'b', files("2.0.0"))
	start := time.Now()
	run("plugin", "update", "near@acme")
	// The fake git answers after a minute.
	if took := time.Since(start); took > 40*time.Second || w.Installed()["near@acme"] != "2.0.0" {
		t.Fatal(took, w.Installed())
	}
}

// Where no ZIP can be downloaded either, doing what the messages say, word for
// word, ends with the plugin installed: inside the marketplace or in a repository
// of its own, starting from nothing or from a marketplace claude cloned before.
func TestTheMessagesLeadToTheInstalledPlugin(t *testing.T) {
	browser := map[string]map[string]string{
		"https://github.com/acme/market/archive/HEAD.zip": {
			".claude-plugin/marketplace.json": `{"name":"acme","plugins":[{"name":"near","source":"./near"},
				{"name":"far","source":{"source":"github","repo":"acme/tool"}},
				{"name":"pinned","source":{"source":"git-subdir","url":"acme/tools","path":"p","ref":"v1"}}]}`,
			"near/.claude-plugin/plugin.json": `{"name":"near","version":"1.0.0"}`,
		},
		"https://github.com/acme/tool/archive/HEAD.zip": {".claude-plugin/plugin.json": `{"name":"far","version":"3.0.0"}`},
		"https://github.com/acme/tools/archive/v1.zip":  {"p/.claude-plugin/plugin.json": `{"name":"pinned","version":"4.0.0"}`},
	}
	open := plugins.OpenArchive
	plugins.OpenArchive = func(git.SourceRef) *git.Archive { return git.NewFileArchive("blocked.zip") }
	t.Cleanup(func() { plugins.OpenArchive = open })
	for _, cloned := range []bool{false, true} {
		for plugin, version := range map[string]string{"near": "1.0.0", "far": "3.0.0", "pinned": "4.0.0"} {
			isolate(t)
			w := testhome.NewPluginWorld(t, "fail")
			if cloned {
				w.Cloned("acme", "acme/market", browser["https://github.com/acme/market/archive/HEAD.zip"])
			}
			// follow runs a command, and what a failure says to run.
			var follow func(args []string, depth int)
			follow = func(args []string, depth int) {
				t.Helper()
				code, stdout, stderr := runCLI(args...)
				if code == 0 {
					return
				}
				_, advice, ok := strings.Cut(stdout+stderr, "\nDownload ")
				address, rest, _ := strings.Cut(advice, " in a browser, then run:\n")
				files := browser[address]
				if !ok || files == nil || depth > 2 {
					t.Fatalf("%q: exit %d\n%s%s", args, code, stdout, stderr)
				}
				file := w.Zip(strings.Join(strings.Split(address, "/")[3:5], "/"), 'a', files)
				if strings.HasSuffix(address, "/v1.zip") {
					file = w.ZipOf("acme/tools", "1", 'a', files)
				}
				for _, next := range strings.Split(strings.TrimSpace(rest), "\n") {
					args := strings.Fields(strings.TrimPrefix(strings.TrimSpace(next), "aghub-cli "))
					if i := slices.Index(args, "<file.zip>"); i >= 0 {
						args[i] = file
					}
					follow(args, depth+1)
				}
			}
			if !cloned {
				follow([]string{"plugin", "marketplace", "add", "acme/market"}, 0)
			}
			follow([]string{"plugin", "install", plugin + "@acme"}, 0)
			if got := w.Installed()[plugin+"@acme"]; got != version {
				t.Errorf("%s (cloned: %t): %q\n%s", plugin, cloned, got, strings.Join(w.Calls(), "\n"))
			}
		}
	}
}

// The last resort on a network where only a browser can download (Go only).
func TestMarketplaceFromADownloadedZip(t *testing.T) {
	isolate(t)
	w := testhome.NewPluginWorld(t, "fail")
	catalog := func(version string) map[string]string {
		return map[string]string{
			".claude-plugin/marketplace.json": `{"name":"acme","plugins":[{"name":"near","source":"./near"}]}`,
			"near/.claude-plugin/plugin.json": `{"name":"near","version":"` + version + `"}`,
		}
	}
	for _, step := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"plugin", "marketplace", "add", "acme/market", "--archive", w.Zip("acme/market", 'a', catalog("1.0.0"))}, 0,
			"Imported from the ZIP file: acme/market@aaaaaaa\nAdded marketplace acme (local:"},
		{[]string{"plugin", "install", "near@acme"}, 0, "Installed near@acme 1.0.0"},
		{[]string{"plugin", "marketplace", "update", "acme", "--archive", w.Zip("acme/market", 'b', catalog("2.0.0"))}, 0,
			"Imported from the ZIP file: acme/market@bbbbbbb\nnear@acme has a new major version: 1.0.0 -> 2.0.0\nUpdated marketplace acme\n"},
		{[]string{"plugin", "marketplace", "update", "--archive", "x.zip"}, 1, "--archive needs the NAME"},
		{[]string{"plugin", "marketplace", "update", "acme", "--archive", w.Zip("acme/other", 'c', catalog("1.0.0"))}, 1, "another repository"},
	} {
		code, stdout, stderr := runCLI(step.args...)
		if code != step.code || !strings.Contains(stdout+stderr, step.want) {
			t.Fatalf("%v: exit %d\n%s%s", step.args, code, stdout, stderr)
		}
	}
	if got := w.Installed()["near@acme"]; got != "2.0.0" {
		t.Error(got)
	}
}
