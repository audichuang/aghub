package inference

import (
	"path/filepath"
	"strings"
	"testing"
)

// JSON files with a byte order mark read like those without and keep it.
func TestByteOrderMark(t *testing.T) {
	const mark = "\ufeff"
	dir := t.TempDir()
	s, _ := storeAt(dir)
	marked := func(path string) string {
		t.Helper()
		got := text(t, path)
		if !strings.HasPrefix(got, mark) || strings.Count(got, mark) != 1 {
			t.Errorf("%s: %q", filepath.Base(path), got)
		}
		return got
	}

	claude := Claude{filepath.Join(dir, "settings.json")}
	put(t, claude.ConfigPath, mark+`{"theme":"dark"}`)
	p := anthropicProvider(t, s, "acme", "https://x.example", "secret")
	binding := must[AgentBinding](t)(claude.AddBinding(s, p, "secret", true))
	if got := marked(claude.ConfigPath); !strings.Contains(got, "secret") || !strings.Contains(got, "dark") {
		t.Errorf("settings.json: %s", got)
	}

	open := openCodeAt(t, mark+"{\n  // mine\n  \"theme\": \"x\"\n}\n", mark+"{}")
	must[AgentBinding](t)(open.AddProvider("acme", completionsProvider("https://x.example"), "secret"))
	if got := marked(open.ConfigPath); !strings.Contains(got, "// mine") || !strings.Contains(marked(open.AuthPath), "secret") {
		t.Errorf("opencode.json: %s", got)
	}
	must[AgentBinding](t)(open.RemoveProvider("acme"))
	if marked(open.ConfigPath); strings.Contains(marked(open.AuthPath), "secret") {
		t.Error("the key is still in auth.json")
	}

	// The deletion that takes only the key out of settings.json.
	put(t, claude.ConfigPath, mark+`{"theme":"dark","env":{"ANTHROPIC_BASE_URL":"https://x.example","ANTHROPIC_AUTH_TOKEN":"secret"}}`)
	must[Binding](t)(s.DeleteBinding(claudeID, binding.ID))
	noError(t, claude.removeLeftover(s, p, "secret", nil))
	if got := marked(claude.ConfigPath); got != mark+`{"theme":"dark"}` {
		t.Errorf("settings.json: %s", got)
	}

	codex := NewCodex(filepath.Join(dir, "config.toml"))
	put(t, codex.AuthPath, mark+`{"OPENAI_API_KEY":"secret"}`)
	if key, ok, err := codex.sharedKey(); key != "secret" || !ok || err != nil {
		t.Errorf("auth.json: %q %v %v", key, ok, err)
	}
}
