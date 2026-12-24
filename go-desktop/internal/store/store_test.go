package store

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

func open(t *testing.T, content string) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "store.json")
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Open(path), path
}

func stored(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func same(t *testing.T, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got)
	var g any
	_ = json.Unmarshal(b, &g)
	if !reflect.DeepEqual(g, w) {
		t.Errorf("got %s\nwant %s", b, want)
	}
}

func TestPathIsTheTauriStore(t *testing.T) {
	home := func() (string, error) { return filepath.FromSlash("/h"), nil }
	env := map[string]string{"APPDATA": "/r", "XDG_DATA_HOME": "relative"}
	for goos, want := range map[string]string{
		"darwin":  "/h/Library/Application Support/com.akrc.aghub/store.json",
		"linux":   "/h/.local/share/com.akrc.aghub/store.json",
		"windows": "/r/com.akrc.aghub/store.json",
	} {
		got, err := pathFor(goos, func(k string) string { return env[k] }, home)
		if err != nil || got != filepath.FromSlash(want) {
			t.Errorf("%s: %q, %v", goos, got, err)
		}
	}
}

// A file as the current app leaves it, with members this build does not know.
const existing = `{
  "version": 7,
  "future": {"big": 9007199254740993, "html": "<a&b>"},
  "projects": [{"name": "one", "path": "/one", "id": "1", "pinned": true}],
  "starredSkills": ["x"],
  "integrationPreferences": {"codeEditor": "zed", "terminal": "kitty"},
  "connections": [{"id": "c1", "label": "box", "sshTarget": "me@box", "port": 2222}]
}`

func TestAnUpgradeKeepsWhatTheFileHolds(t *testing.T) {
	s, path := open(t, existing)
	if err := s.Migrate(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != existing {
		t.Fatal("a current file must not be rewritten")
	}
	added, err := s.AddProject(logic.LocalConnectionID, "two", "/two")
	if err != nil || len(added.ID) != 36 {
		t.Fatalf("%+v, %v", added, err)
	}
	if err := s.SaveIntegrationPreferences(logic.IntegrationPreferences{CodeEditor: "cursor"}); err != nil {
		t.Fatal(err)
	}
	doc := stored(t, path)
	same(t, doc["projects"].([]any)[0], `{"name":"one","path":"/one","id":"1","pinned":true}`)
	same(t, doc["integrationPreferences"], `{"codeEditor":"cursor","terminal":"kitty"}`)
	b, _ := os.ReadFile(path)
	for _, kept := range []string{"9007199254740993", "<a&b>"} {
		if !contains(b, kept) {
			t.Errorf("%s was rewritten: %s", kept, b)
		}
	}
	if err := s.RemoveProject(logic.LocalConnectionID, added.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := s.Projects(logic.LocalConnectionID); err != nil || len(list) != 1 || list[0].Name != "one" {
		t.Errorf("%+v, %v", list, err)
	}
	if other, _ := s.Projects("c1"); len(other) != 0 {
		t.Errorf("a remote has its own projects: %+v", other)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("a temporary file was left: %v", entries)
	}
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode changed to %v", info.Mode())
	}
}

func contains(b []byte, s string) bool { return strings.Contains(string(b), s) }

func TestConnectionsAndTheRest(t *testing.T) {
	s, _ := open(t, existing)
	c, err := s.AddConnection(logic.Connection{Label: "new", SSHTarget: "h"})
	if err != nil {
		t.Fatal(err)
	}
	c.Label = "renamed"
	if err := s.UpdateConnection(c); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveConnection("c1"); err != nil {
		t.Fatal(err)
	}
	list, _ := s.Connections()
	if len(list) != 1 || list[0].Label != "renamed" || list[0].ID != c.ID {
		t.Errorf("%+v", list)
	}
	if err := s.SetAghubCLIPath("/bin/x"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAghubCLIPath(""); err != nil {
		t.Fatal(err)
	}
	var v string
	if ok, _ := s.Get("aghubCliPath", &v); ok {
		t.Error("the member must be deleted, not blanked")
	}
	if err := s.SetTheme("dark"); err != nil {
		t.Fatal(err)
	}
	if theme, _ := s.Theme(); theme != "dark" {
		t.Errorf("theme %q", theme)
	}
	if !logic.ClaimCredentialSpeedHint([]logic.HintSource{{SourceType: "github", CredentialStatus: "missing"}}, time.Now(), s) {
		t.Error("first claim")
	}
	if legacy, err := s.LegacyDisabledAgents("c1"); legacy != nil || err != nil {
		t.Errorf("%v %v", legacy, err)
	}
}

func TestDisabledAgentsLiveOnTheServerWhenItHasThem(t *testing.T) {
	old, stored := true, `{"agents":[],"configured":false}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if old {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "PUT" {
			b, _ := io.ReadAll(r.Body)
			stored = strings.TrimSuffix(string(b), "}") + `,"configured":true}`
		}
		io.WriteString(w, stored)
	}))
	defer server.Close()
	s, _ := open(t, "{}")
	if err := s.SetLegacyDisabledAgents(logic.LocalConnectionID, []string{"a", "gone"}); err != nil {
		t.Fatal(err)
	}
	source := s.DisabledAgentsSource(t.Context(), api.New(server.URL+"/api/v1"), "c1", []string{"a", "b"}, []string{"a"})
	loaded := func(want ...string) {
		t.Helper()
		if got, err := logic.LoadDisabledAgents(source); err != nil || !slices.Equal(got, want) {
			t.Errorf("%v %v, want %v", got, err, want)
		}
	}

	loaded("a", "gone") // an older remote inherits this machine's choice
	if err := logic.SetAgentDisabled(source, "b", true); err != nil {
		t.Fatal(err)
	}
	loaded("a", "gone", "b")
	if local, _ := s.LegacyDisabledAgents(logic.LocalConnectionID); !slices.Equal(local, []string{"a", "gone"}) {
		t.Errorf("the toggle on a remote changed this machine's: %v", local)
	}

	old = false
	loaded("a", "b") // seeds the server, without ids it does not know
	if err := logic.SetAgentDisabled(source, "a", false); err != nil {
		t.Fatal(err)
	}
	loaded("b")
	if legacy, _ := s.LegacyDisabledAgents("c1"); len(legacy) != 3 {
		t.Errorf("written here too: %v", legacy)
	}
}

func TestMigrationsAreTheApps(t *testing.T) {
	s, path := open(t, "")
	if err := s.Migrate(); err != nil {
		t.Fatal(err)
	}
	same(t, stored(t, path), `{"version":7,"projects":[],"disabledAgents":[],"integrationPreferences":{},
		"starredSkills":[],"starredMcps":[],
		"onboardingProgress":{"hasSeenWelcome":false,"completedTours":{"productMap":false,"projectWorkflow":false}},
		"sidebarItems":[{"id":"mcp","visible":true},{"id":"inferenceProviders","visible":true},{"id":"skills","visible":true},
			{"id":"coverage","visible":true},{"id":"skillsSh","visible":true},{"id":"subAgents","visible":true},{"id":"plugins","visible":true}]}`)

	s, path = open(t, `{"version":6,"projects":[{"id":"1"}],"sidebarItems":[{"id":"sources","visible":true},{"id":"mcp","visible":false}]}`)
	if err := s.Migrate(); err != nil {
		t.Fatal(err)
	}
	same(t, stored(t, path), `{"version":7,"projects":[{"id":"1"}],"sidebarItems":[{"id":"mcp","visible":false}]}`)
	items, _ := s.SidebarItems()
	if len(items) != len(logic.SidebarEntries) || items[0].Visible {
		t.Errorf("%+v", items)
	}
}

func TestAFileThatCannotBeReadIsNeverReplaced(t *testing.T) {
	for _, content := range []string{"{\"projects\": [", "[1]", `{"projects": "nope"}`} {
		s, path := open(t, content)
		if _, err := s.AddProject(logic.LocalConnectionID, "n", "/p"); err == nil {
			t.Errorf("%s: no error", content)
		}
		if b, _ := os.ReadFile(path); string(b) != content {
			t.Errorf("%s became %s", content, b)
		}
	}
}

func TestASymlinkStaysALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	_, target := open(t, existing)
	link := filepath.Join(t.TempDir(), "store.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := Open(link).SetTheme("light"); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Lstat(link); info.Mode()&fs.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	if theme, _ := Open(target).Theme(); theme != "light" {
		t.Error("the target was not written")
	}
}
