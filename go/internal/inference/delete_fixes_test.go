package inference

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An agent config may hold the address as typed while the inventory holds its
// normalised form; the Rust build then left the key behind.
func TestCascadeRemovesTypedAddress(t *testing.T) {
	for _, c := range []struct {
		name, stored, typed string
		format              Format
		key                 string
		removed             bool
	}{
		{"typed origin", "https://x.example/v1", "https://x.example", OpenAIResponses, "secret", true},
		{"typed case, port and slash", "https://x.example/v1", " https://X.EXAMPLE:443/ ", OpenAICompletions, "secret", true},
		{"anthropic trailing slash", "https://x.example", "https://x.example/", Anthropic, "secret", true},
		{"stored slash, typed bare", "https://x.example/", "https://x.example", Anthropic, "secret", true},
		{"another path", "https://x.example/v1", "https://x.example/v2", OpenAIResponses, "secret", false},
		// Anthropic appends /v1 itself, so these are two addresses.
		{"anthropic /v1", "https://x.example/v1", "https://x.example", Anthropic, "secret", false},
		{"another key", "https://x.example/v1", "https://x.example", OpenAIResponses, "other", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			s, _ := storeAt(dir)
			p := must[Provider](t)(s.Create(Input{LatinName: "acme", DisplayName: "acme", Format: c.format,
				APIBaseURL: c.stored, APIKey: "secret"}))
			must[Binding](t)(s.CreateBinding(claudeID, p.ID, nil))
			claude := Claude{filepath.Join(dir, "claude.json")}
			put(t, claude.ConfigPath, `{"env":{"ANTHROPIC_BASE_URL":"`+c.typed+`","ANTHROPIC_AUTH_TOKEN":"`+c.key+`"}}`)
			openCode := OpenCode{filepath.Join(dir, "opencode.json"), filepath.Join(dir, "auth.json")}
			put(t, openCode.ConfigPath, `{"provider":{"typed":{"options":{"baseURL":"`+c.typed+`","apiKey":"`+c.key+`"}}}}`)

			noError(t, DeleteProviderReferences(s, p, claude, NewCodex(filepath.Join(dir, "config.toml")), openCode))
			if removed := member(t, claude.ConfigPath, "env") == nil; removed != c.removed {
				t.Errorf("claude removed = %v: %s", removed, text(t, claude.ConfigPath))
			}
			if removed := member(t, openCode.ConfigPath, "provider", "typed") == nil; removed != c.removed {
				t.Errorf("opencode removed = %v: %s", removed, text(t, openCode.ConfigPath))
			}
		})
	}
}

// settings.json as another provider wrote it stays, though the leaving one has
// the same address once normalised and the same key.
func TestCascadeLeavesTheExactOwner(t *testing.T) {
	dir := t.TempDir()
	s, _ := storeAt(dir)
	add := func(name, url string) Provider {
		p := must[Provider](t)(s.Create(Input{LatinName: name, DisplayName: name, Format: OpenAIResponses,
			APIBaseURL: url, APIKey: "secret"}))
		must[Binding](t)(s.CreateBinding(claudeID, p.ID, nil))
		return p
	}
	leaving := add("leaving", "https://x.example/v1")
	add("owner", "https://x.example")
	claude := Claude{filepath.Join(dir, "claude.json")}
	settings := `{"env":{"ANTHROPIC_BASE_URL":"https://x.example","ANTHROPIC_AUTH_TOKEN":"secret"}}`
	put(t, claude.ConfigPath, settings)
	noError(t, DeleteProviderReferences(s, leaving, claude, NewCodex(filepath.Join(dir, "config.toml")),
		OpenCode{filepath.Join(dir, "opencode.json"), filepath.Join(dir, "auth.json")}))
	if got := text(t, claude.ConfigPath); got != settings {
		t.Errorf("settings = %s", got)
	}
}

// The sweeps run after the bindings are gone: a failed write must leave the
// file whole, the provider kept and a retry able to finish.
func TestCascadeSweepFailureCanBeRetried(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores file modes")
	}
	for name, file := range map[string]struct{ file, content string }{
		"claude": {"claude.json", `{"model":"mine","env":{"ANTHROPIC_BASE_URL":"https://x.example","ANTHROPIC_AUTH_TOKEN":"secret","ANTHROPIC_MODEL":"bound"}}`},
		"codex":  {"config.toml", "[model_providers.twin]\nbase_url = \"https://x.example\"\nexperimental_bearer_token = \"secret\"\n"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s, _ := storeAt(dir)
			p := must[Provider](t)(s.Create(Input{LatinName: "acme", DisplayName: "acme", Format: OpenAIResponses,
				APIBaseURL: "https://x.example", APIKey: "secret"}))
			must[Binding](t)(s.CreateBinding(claudeID, p.ID, ptr("bound")))
			path := filepath.Join(dir, file.file)
			put(t, path, file.content)
			noError(t, os.Chmod(path, 0o400))
			remove := func() error {
				return DeleteProviderReferences(s, p, Claude{filepath.Join(dir, "claude.json")}, NewCodex(filepath.Join(dir, "config.toml")),
					OpenCode{filepath.Join(dir, "opencode.json"), filepath.Join(dir, "auth.json")})
			}
			if err := remove(); err == nil || text(t, path) != file.content {
				t.Fatalf("err = %v, file = %s", err, text(t, path))
			}
			if name == "claude" {
				if rows := must[[]Binding](t)(s.Bindings(claudeID)); len(rows) != 1 || *rows[0].Model != "bound" {
					t.Fatalf("bindings = %+v", rows)
				}
			}
			noError(t, os.Chmod(path, 0o600))
			noError(t, remove())
			want := map[string]string{"claude": `{"model":"mine"}`, "codex": ""}[name]
			if got := text(t, path); got != want {
				t.Errorf("after the retry: %q", got)
			}
		})
	}
}

// Rust does not open a config.toml without a bound table for writing, so apart
// from the removed table every byte stays.
func TestCascadeKeepsCodexBytes(t *testing.T) {
	const twin = "\n# twin\n[model_providers.twin]\nbase_url = \"https://x.example\"\nexperimental_bearer_token = \"secret\"\n"
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	// The blank line and comment above the table go with it.
	const head, tail = "# header\nmodel = \"m\"   # keep\ntext = \"\"\"\na\n\nb\"\"\"\n", "\n[tui]\ntheme = \"dark\"\n\n# end\n"
	for name, c := range map[string]struct{ before, after string }{
		"lf":               {head + twin + tail, head + tail},
		"crlf":             {crlf(head + twin + tail), crlf(head + tail)},
		"mixed":            {crlf(head) + twin + tail, crlf(head) + tail},
		"byte order mark":  {"\ufeff" + head + twin + tail, "\ufeff" + head + tail},
		"no final newline": {crlf(head+twin+tail) + "# x", crlf(head+tail) + "# x"},
		"table at the end": {crlf(head+"[tui]\n") + "[model_providers.twin]\r\n" + crlf(strings.TrimSpace(strings.SplitAfter(twin, "]\n")[1])), crlf(head + "[tui]\n")},
		// Set apart by a blank line, a comment is not the table's.
		"comment apart":                  {crlf(head + "# mine\n\n# twin\n[model_providers.twin]\n" + strings.SplitAfter(twin, "]\n")[1] + tail), crlf(head + "# mine\n\n" + tail)},
		"comment between removed tables": {head + twin + "# mine\n\n[model_providers.twin.http_headers]\nx = \"y\"\n" + tail, head + "# mine\n\n" + tail},
		"comment in the removed table":   {head + strings.Replace(twin, "\nexp", "\n# gone\n\nexp", 1) + tail, head + tail},
		"dotted keys apart":              {"tui.a = 1\nx = 1\ntui.b = 2\n" + twin, "tui.a = 1\nx = 1\ntui.b = 2\n"},
		"inline sibling": {"# a\n\nmodel_providers = { b = {}, twin = { base_url = \"https://x.example\", experimental_bearer_token = \"secret\" } }\r\nx = 1\n",
			"# a\n\nmodel_providers = { b = {}}\nx = 1\n"},
		"models stay":       {"model = \"mine\"\nmodel_provider = \"twin\"\n" + twin, "model = \"mine\"\n"},
		"selection cleared": {crlf(head + "[profiles.p]\nmodel_provider = \"twin\"\nx = 1\n" + twin), crlf(head + "[profiles.p]\nx = 1\n")},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s, _ := storeAt(dir)
			p := must[Provider](t)(s.Create(Input{LatinName: "acme", DisplayName: "acme", Format: OpenAIResponses,
				APIBaseURL: "https://x.example", APIKey: "secret"}))
			codex := NewCodex(filepath.Join(dir, "config.toml"))
			put(t, codex.ConfigPath, c.before)
			noError(t, DeleteProviderReferences(s, p, Claude{filepath.Join(dir, "claude.json")}, codex,
				OpenCode{filepath.Join(dir, "opencode.json"), filepath.Join(dir, "auth.json")}))
			if got := text(t, codex.ConfigPath); got != c.after {
				t.Errorf("got  %q\nwant %q", got, c.after)
			}
		})
	}
}
