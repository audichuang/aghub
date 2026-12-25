package plugins

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/testhome"
)

func TestParseID(t *testing.T) {
	for _, c := range []struct{ in, name, source string }{
		{"demo@https://github.com/org/repo", "demo", "https://github.com/org/repo"},
		{"demo@plugins/custom/demo", "demo", "plugins/custom/demo"},
	} {
		id, err := ParseID(c.in)
		if err != nil || id != (ID{c.name, c.source}) || id.String() != c.in {
			t.Errorf("%s: %+v %v", c.in, id, err)
		}
	}
	for _, bad := range []string{"demo", "@x", "x@"} {
		if _, err := ParseID(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// Concurrent updates must not lose each other's plugin.
func TestUpdateSettingsKeepsConcurrentChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	var ids []ID
	for _, text := range []string{"alpha@example", "beta@example", "gamma@example", "delta@example"} {
		id, err := ParseID(text)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() {
			err := UpdateSettings(path, output.Log{}, func(o *jsonc.Object) {
				config := jsonc.NewObject()
				config.Set("k", "v")
				o.Set(id.String(), config)
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	settings, err := LoadSettings(path, output.Log{})
	if err != nil || len(settings.PluginConfig.Keys()) != 4 {
		t.Fatalf("%v %v", settings.PluginConfig.Keys(), err)
	}
	for _, id := range ids {
		got, _ := settings.Config(id)
		o, _ := got.(*jsonc.Object)
		if o == nil || !slices.Equal(o.Keys(), []string{"k"}) {
			t.Errorf("%s: %v", id, got)
			continue
		}
		if v, _ := o.Get("k"); v != "v" {
			t.Errorf("%s: %v", id, v)
		}
	}
}

func TestUpdateSettingsKeepsOtherKeysInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, `{"theme":"dark","pluginConfig":{},"after":1}`)
	if err := UpdateSettings(path, output.Log{}, func(o *jsonc.Object) { o.Set("alpha@example", jsonc.NewObject()) }); err != nil {
		t.Fatal(err)
	}
	if o := value(t, readFile(t, path)).(*jsonc.Object); !slices.Equal(o.Keys(), []string{"theme", "pluginConfig", "after"}) {
		t.Errorf("keys: %v", o.Keys())
	}
}

func TestSettingsSaveRefusesANonObject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, "[]")
	if err := UpdateSettings(path, output.Log{}, func(*jsonc.Object) {}); err == nil || readFile(t, path) != "[]" {
		t.Errorf("%v %s", err, readFile(t, path))
	}
}

func TestManifest(t *testing.T) {
	m, err := parseManifest([]byte(`{"name":"demo","description":"test","author":"GLINCKER Team",
		"skills":["./SKILL.md"],"commands":["./commands/setup.md"]}`))
	if err != nil || m.Author.Name != "GLINCKER Team" || !slices.Equal(m.Skills, []string{"./SKILL.md"}) ||
		!slices.Equal(m.Commands, []string{"./commands/setup.md"}) {
		t.Errorf("string author and array paths: %+v %v", m, err)
	}
	m, err = parseManifest([]byte(`{"name":"telegram","description":"Telegram bridge","version":"0.0.4"}`))
	if err != nil || !m.Author.IsEmpty() {
		t.Errorf("missing author: %+v %v", m, err)
	}
	m, err = parseManifest([]byte(`{"name":"x","author":[{"name":"A","url":"u"},"B",{"email":"e"}],"skills":" s ","agents":[1,""]}`))
	if err != nil || m.Author.Name != "A, B" || *m.Author.URL != "u" || *m.Author.Email != "e" ||
		!slices.Equal(m.Skills, []string{"s"}) || len(m.Agents) != 0 {
		t.Errorf("mixed: %+v %v", m, err)
	}
	for _, bad := range []string{`{}`, `{"name":"x","skills":5}`, `{"name":"x","description":null}`} {
		if _, err := parseManifest([]byte(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestCapabilities(t *testing.T) {
	root := filepath.Join(t.TempDir(), "p")
	writeFile(t, filepath.Join(root, ".claude-plugin/plugin.json"), `{"name":"p","skills":"extra"}`)
	writeFile(t, filepath.Join(root, "hooks/hooks.json"),
		`{"hooks":{"Stop":[{"matcher":"*","hooks":[{"type":"command","command":"x","timeout":5}]}]}}`)
	writeFile(t, filepath.Join(root, ".mcp.json"), `{"_note":{},"version":{},"docs":{"command":"node"}}`)
	p := &Info{InstallPath: root}
	hooks, err := p.ReadHooks()
	if err != nil || *hooks["Stop"][0].Hooks[0].Timeout != 5 {
		t.Errorf("hooks: %+v %v", hooks, err)
	}
	servers, err := p.ReadMCPConfig(output.Log{})
	if err != nil || len(servers) != 1 || servers["docs"].Type != "stdio" || *servers["docs"].Command != "node" {
		t.Errorf("mcp: %+v %v", servers, err)
	}
	if !p.HasHooks() || !p.HasMCP() || p.HasSkills() {
		t.Error("capabilities")
	}
	if !p.OwnsPath(filepath.Join(root, "skills/x")) || p.OwnsPath(root+"2") {
		t.Error("owns path")
	}
	want := []string{filepath.Join(root, "skills"), root + string(filepath.Separator) + ".claude/skills", filepath.Join(root, "extra")}
	if got := p.AllSkillsDirs(); !slices.Equal(got, want) {
		t.Errorf("skills dirs: %q", got)
	}
}

func cliEntry(enabled bool) InstalledPlugin {
	return InstalledPlugin{ID: "foo@bar", Version: "1.0.0", Scope: "user", Enabled: enabled, InstallPath: "/tmp/x",
		InstalledAt: "2026-01-01T00:00:00.000Z", LastUpdated: "2026-01-02T00:00:00.000Z"}
}

func TestBuildInfo(t *testing.T) {
	for _, c := range []struct {
		entries []InstalledPlugin
		enabled bool
	}{
		{[]InstalledPlugin{cliEntry(true)}, true},
		{[]InstalledPlugin{cliEntry(false)}, false},
		{[]InstalledPlugin{cliEntry(false), cliEntry(true)}, true},
		{[]InstalledPlugin{cliEntry(false), cliEntry(false)}, false},
	} {
		info, ok := buildInfo("foo@bar", c.entries)
		if !ok || info.Enabled != c.enabled || info.Scopes[0].Scope != "global" {
			t.Errorf("%+v: %+v", c.entries, info)
		}
	}
}

func TestRootsCache(t *testing.T) {
	roots := func(n string) []Root { return []Root{{n, "/p/" + n}} }
	calls := 0
	run := func(c *rootsCache, key registryKey, now time.Time, result []Root) []Root {
		return c.cached(key, now, func() ([]Root, error) {
			calls++
			if result == nil {
				return nil, errors.New("unreadable")
			}
			return result, nil
		})
	}
	expect := func(got []Root, want string, n int) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(roots(want)) || calls != n {
			t.Errorf("got %v after %d calls, want %s after %d", got, calls, want, n)
		}
	}
	now := time.Now()
	none := registryKey{path: "/none"}

	cache := &rootsCache{}
	expect(run(cache, none, now, roots("a")), "a", 1)
	expect(run(cache, none, now, roots("b")), "a", 1) // same key within the TTL
	expect(run(cache, none, now.Add(rootsTTL), roots("b")), "b", 2)

	file := filepath.Join(t.TempDir(), "installed_plugins.json")
	writeFile(t, file, "{}")
	first := keyOf(file)
	cache, calls = &rootsCache{}, 0
	expect(run(cache, first, now, roots("a")), "a", 1)
	writeFile(t, file, `{"version":2}`)
	if !first.exists || keyOf(file) == first {
		t.Fatal("the key does not follow the file")
	}
	expect(run(cache, keyOf(file), now, roots("b")), "b", 2)

	cache, calls = &rootsCache{}, 0
	if got := run(cache, none, now, nil); len(got) != 0 {
		t.Error(got)
	}
	expect(run(cache, none, now, roots("a")), "a", 2) // a failed load is not kept
}

func TestManager(t *testing.T) {
	home := setHome(t)
	dir := filepath.Join(home, "plugin")
	writeFile(t, filepath.Join(dir, "skills/s/SKILL.md"), "x")
	writeFile(t, filepath.Join(home, ".claude/settings.json"), `{"pluginConfig":{"demo@m":{"k":1}}}`)
	testhome.InstallClaude(t, fmt.Sprintf(`[{"id":"demo@m","version":"1","scope":"user","enabled":true,"installPath":%q}]`,
		filepath.ToSlash(dir)))
	dir = filepath.ToSlash(dir)

	m, err := NewManager(output.Log{})
	if err != nil {
		t.Fatal(err)
	}
	id := ID{"demo", "m"}
	if !m.IsEnabled(id) || m.IsEnabled(ID{"x", "y"}) || m.Owning(dir+"/skills/s") == nil {
		t.Errorf("%+v", m.Plugins)
	}
	if err := m.SetConfig(ID{"other", "m"}, "v"); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveConfig(id); err != nil {
		t.Fatal(err)
	}
	stored, err := LoadSettings(filepath.Join(home, ".claude/settings.json"), output.Log{})
	if err != nil || !slices.Equal(stored.PluginConfig.Keys(), []string{"other@m"}) ||
		!slices.Equal(m.Settings.PluginConfig.Keys(), []string{"other@m"}) {
		t.Errorf("%v %v %v", stored.PluginConfig.Keys(), m.Settings.PluginConfig.Keys(), err)
	}
	if got := OwnedRoots(output.Log{}); len(got) != 1 || got[0] != (Root{"demo", dir}) {
		t.Errorf("roots: %v", got)
	}
}
