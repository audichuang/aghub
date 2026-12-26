package parity

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// Two aghub processes that change one file of the user's, or one provider, at
// the same time both get their change in, which the Rust build does not promise.

// whileAsking repeats calls against url until run is done.
func whileAsking(t *testing.T, s *sandbox, url string, calls []apiCall, run func()) {
	t.Helper()
	done := make(chan struct{})
	var asking sync.WaitGroup
	asking.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			default:
			}
			if a := ask(t, s, url, calls[i%len(calls)]); a.status >= 300 {
				t.Errorf("%s: %+v", calls[i%len(calls)].request, a)
				return
			}
		}
	})
	defer asking.Wait()
	defer close(done)
	run()
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func TestCodexConfigKeepsBothWriters(t *testing.T) {
	s := apiSandbox(t, tempBase(t), "g")
	defer s.wipe()
	unbackedAgents(s)
	url, _ := startAPI(t, s, goBin, "0")
	const n = 15
	whileAsking(t, s, url, []apiCall{
		send("PUT "+codexAPI+"/profiles/work/provider", `{"provider_id":"acme"}`),
		send("PUT "+codexAPI+"/profiles/work/provider", `{"provider_id":"inline"}`),
	}, func() {
		for i := range n {
			if r := s.exec(goBin, line(fmt.Sprintf("-a codex add mcps -n srv%d --command run", i))...); r.code != 0 {
				t.Error(r)
			}
		}
	})
	text := fileText(t, filepath.Join(s.Home, ".codex", "config.toml"))
	for i := range n {
		if !strings.Contains(text, fmt.Sprintf("[mcp_servers.srv%d]", i)) {
			t.Errorf("srv%d was added and is lost", i)
		}
	}
}

func TestClaudeSettingsKeepBothWriters(t *testing.T) {
	s := apiSandbox(t, tempBase(t), "g")
	defer s.wipe()
	pluginHome(nil)(s)
	provider, _ := startAPI(t, s, goBin, "0")
	plugin, _ := startAPI(t, s, goBin, "0")
	path := filepath.Join(s.Home, ".claude", "settings.json")
	whileAsking(t, s, provider, []apiCall{send("DELETE "+claudeAPI+"/state", "")}, func() {
		for i := range 30 {
			a := ask(t, s, plugin, send("POST /plugins/config", fmt.Sprintf(`{"plugin_id":"kit@mk","config":"{\"z\":\"try%d\"}"}`, i)))
			if text := fileText(t, path); a.status != 200 || !strings.Contains(text, fmt.Sprintf(`"try%d"`, i)) {
				t.Errorf("config %d is lost: %+v\n%s", i, a, text)
			}
		}
	})
}

// Update reads the whole row and writes it back.
func TestProviderKeepsBothUpdates(t *testing.T) {
	s := newSandbox(t, tempBase(t), "g")
	defer s.wipe()
	goDB(s)
	sqlite(s, seedRows...)
	for i := range 10 {
		fields := map[string]string{
			"display-name": fmt.Sprintf("Name%d", i), "api-base-url": fmt.Sprintf("https://u%d.example", i), "preset": fmt.Sprintf("preset%d", i),
		}
		var all sync.WaitGroup
		for name, value := range fields {
			all.Go(func() {
				if r := s.exec(goBin, "inference", "update", idA, "--"+name, value); r.code != 0 {
					t.Error(r)
				}
			})
		}
		all.Wait()
		got := s.exec(goBin, "inference", "get", idA, "--json").stdout
		for name, value := range fields {
			if !strings.Contains(got, `"`+value+`"`) {
				t.Errorf("round %d: %s was set and is lost\n%s", i, name, got)
			}
		}
	}
}

// claudeLog is the fake claude's record of being asked for the plugins.
var claudeLog = regexp.MustCompile(`(?m)^<ROOT>/claude/log .*\n`)

// Where another process holds the mutation lock, which Rust does not look at
// for these files, the write is refused and changes nothing.
func TestConfigWritesWhileLocked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("one home per write, but Windows has the one real profile")
	}
	base := tempBase(t)
	state := filepath.Join(base, "state")
	t.Setenv("XDG_STATE_HOME", state)
	calls := []apiCall{
		send("PUT "+codexAPI+"/profile", `{"profile_id":"work"}`),
		send("PUT "+codexAPI+"/profiles/work/provider", `{"provider_id":"acme"}`),
		send("DELETE "+codexAPI+"/state", ""),
		send("DELETE "+codexAPI+"/providers/acme", ""),
		send("POST "+codexAPI+"/providers/acme/sync", ""),
		send("PUT "+opencodeAPI+"/acme", `{"name":"Renamed"}`),
		send("DELETE "+opencodeAPI+"/env", ""),
		send("POST "+opencodeAPI+"/acme/sync", ""),
		send("DELETE "+claudeAPI+"/state", ""),
		send("DELETE "+claudeAPI+"/providers/x", ""),
		send("PUT "+claudeAPI+"/providers/x", `{"api_key":"sk-new"}`),
		send("POST "+claudeAPI+"/providers/x/sync", ""),
		send("PUT /inference/providers/acme", `{"display_name":"New"}`),
		send("DELETE /inference/providers/acme", ""),
		send("POST /plugins/config", `{"plugin_id":"kit@mk","config":"{}"}`),
		send("DELETE /plugins/config?plugin_id=kit%40mk", ""),
		send("PUT /agents/disabled", `{"agents":["codex"]}`),
	}
	commands := []string{
		"inference update " + idA + " --display-name New --json", "inference delete " + idA + " --yes --json", "agents disable zed --json",
	}
	var sides []*sandbox
	scopes := []lock.Scope{lock.Global}
	for i := range len(calls) + len(commands) {
		s := apiSandbox(t, base, fmt.Sprint("g", i))
		s.Vars["XDG_STATE_HOME"] = state
		unbackedAgents(s)
		pluginHome(nil)(s)
		goDB(s)
		sqlite(s, seedRows...)
		sides = append(sides, s)
		scopes = append(scopes, lock.Project(s.Home))
	}
	defer sides[0].wipe()
	held, err := lock.Acquire("parity", scopes...)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	var all sync.WaitGroup
	for i, s := range sides {
		// One server each: in one, they would queue up behind each other.
		var url string
		if i < len(calls) {
			url, _ = startAPI(t, s, goBin, "0")
		}
		files := func() string { return claudeLog.ReplaceAllString(s.writeTree(), "") }
		before := files()
		all.Go(func() {
			var name, answer string
			if i < len(calls) {
				a := ask(t, s, url, calls[i])
				name, answer = calls[i].request, fmt.Sprint(a.status, a.body)
			} else {
				name = commands[i-len(calls)]
				r := s.exec(goBin, line(name)...)
				answer = fmt.Sprint(r.code+408, r.stdout)
			}
			if !strings.HasPrefix(answer, "409") || !strings.Contains(answer, "SKILL_MUTATION_LOCK_BUSY") {
				t.Errorf("%s: %s", name, answer)
			}
			if after := files(); after != before {
				t.Errorf("%s changed files\n%s", name, lineDiff(before, after))
			}
		})
	}
	all.Wait()
}
