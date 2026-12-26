package e2e_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

// The test binary under this name stands for the claude CLI, with one plugin.
func actAsClaude() {
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") != "claude" {
		return
	}
	switch args := strings.Join(os.Args[1:], " "); {
	case args == "--version":
		fmt.Println("2.0.0 (Claude Code)")
	case args == "plugin list --json":
		fmt.Printf(`[{"id":"sample@market","version":"1.0.0","scope":"user","enabled":true,"installPath":%q}]`, os.Getenv("AGHUB_E2E_PLUGIN"))
	case strings.HasPrefix(args, "plugin marketplace list"):
		fmt.Println("[]")
	default:
		fmt.Println("{}")
	}
	os.Exit(0)
}

func seed(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Every page over a filled machine, five times: none shows a failure, and the
// heap does not keep growing.
func TestEveryPageFiveRounds(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	claude := filepath.Join(bin, "claude")
	if runtime.GOOS == "windows" {
		claude += ".exe"
	}
	if err := linkOrCopy(self, claude); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	plugin := filepath.Join(t.TempDir(), "sample")
	t.Setenv("AGHUB_E2E_PLUGIN", plugin)

	seed(t, filepath.Join(plugin, ".claude-plugin", "plugin.json"), `{"name":"sample","description":"A sample plugin."}`)
	for i := range 50 {
		name := fmt.Sprintf("walk-%02d", i)
		seed(t, at(".claude", "skills", name, "SKILL.md"), "---\nname: "+name+"\ndescription: Sample skill "+name+".\n---\n\n# "+name+"\n")
	}
	seed(t, at(".claude.json"), `{"mcpServers":{"walk-server":{"type":"stdio","command":"true"}}}`)
	seed(t, at(".claude", "agents", "walker.md"), "---\nname: walker\ndescription: Walks.\n---\n\nWalk.\n")
	project := filepath.Join(t.TempDir(), "walk-project")
	seed(t, filepath.Join(project, ".claude", "skills", "in-project", "SKILL.md"), "---\nname: in-project\ndescription: d\n---\n")
	if out, err := exec.Command("git", "init", "-q", project).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	// Filled before the window reads anything.
	w := open(t)
	added, err := w.prefs.AddProject(logic.LocalConnectionID, "walk-project", project)
	if err != nil {
		t.Fatal(err)
	}

	// Each page and a text only its data has; skills.sh shows its featured list.
	pages := []struct{ path, marker string }{
		{"/skills", "walk-00"}, {"/mcp", "walk-server"}, {"/inference-providers", "Claude Code"},
		{"/coverage", "walk-00"}, {"/skills-sh", ""}, {"/sub-agents", "walker"}, {"/cc-plugins", "sample"},
		{"/projects/" + added.ID, "in-project"},
		{"/settings?tab=appearance", ""}, {"/settings?tab=agents", "OpenAI Codex"}, {"/settings?tab=integrations", "VS Code"},
		{"/settings?tab=logs", ""}, {"/settings?tab=application", "AkaraChen"},
	}
	var heaps []uint64
	for round := range 5 {
		for _, p := range pages {
			w.m.Navigate(p.path)
			w.settle()
			if p.marker != "" {
				w.sees(p.marker)
			}
			if round == 0 {
				w.dump(p.path)
				shown := strings.Join(w.Texts(), "\n")
				for _, key := range []string{"errorBoundaryTitle", "connStatusError", "unknownError"} {
					if strings.Contains(shown, tr.T(key)) { //keys: errorBoundaryTitle connStatusError unknownError
						t.Errorf("%s shows a failure: %q", p.path, w.Texts())
						break
					}
				}
			}
		}
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		heaps = append(heaps, stats.HeapAlloc)
	}
	t.Logf("heap after each round: %v", heaps)
	// The first rounds fill the caches.
	if heaps[4] > heaps[1]+heaps[1]/5 {
		t.Errorf("the heap keeps growing: %v", heaps)
	}
}
