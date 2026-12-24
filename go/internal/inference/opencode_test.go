package inference

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/jsonc"
)

func openCodeAt(t *testing.T, config, auth string) OpenCode {
	dir := t.TempDir()
	a := OpenCode{filepath.Join(dir, "opencode.json"), filepath.Join(dir, "auth.json")}
	if config != "" {
		put(t, a.ConfigPath, config)
	}
	if auth != "" {
		put(t, a.AuthPath, auth)
	}
	return a
}

func completionsProvider(url string) Provider {
	return Provider{ID: "inventory-id", LatinName: "openrouter", DisplayName: "OpenRouter", Format: OpenAICompletions,
		APIBaseURL: url, Models: []string{"anthropic/claude-sonnet-4-5"}}
}

const routerURL = "https://openrouter.ai/api/v1"

func TestOpenCodeLoadScansConfigAndAuth(t *testing.T) {
	a := openCodeAt(t, `{
		"$schema": "https://opencode.ai/config.json",
		"model": "myprovider/my-model",
		"small_model": "myprovider/small-model",
		"provider": {"myprovider": {"npm": "@ai-sdk/openai-compatible", "name": "My Provider",
			"options": {"baseURL": "https://api.example.com/v1"}, "models": {"my-model": { "name": "My Model" }}}}
	}`, `{
		"myprovider": { "type": "api", "key": "secret" },
		"auth-only": { "type": "oauth", "access": "a", "refresh": "r", "expires": 1 }
	}`)
	state := must[AgentState](t)(a.LoadProviders())
	p, only := providerByID(t, state.Providers, "myprovider"), providerByID(t, state.Providers, "auth-only")
	if len(state.Providers) != 2 || p.Name != "My Provider" || *p.Format != OpenAICompletions || p.Credential.Type != AgentStoreCredential ||
		*p.Credential.ID != "myprovider" || *p.Models[0].Name != "My Model" || only.Source != SourceStoredCredential || only.Format != nil ||
		*state.DefaultModel.QualifiedModelID != "myprovider/my-model" || *state.SmallModel.QualifiedModelID != "myprovider/small-model" {
		t.Fatalf("state = %+v", state)
	}
}

func TestOpenCodeLoadDetectsEnvKey(t *testing.T) {
	a := openCodeAt(t, `{"provider": {"env-provider": {"options": {"apiKey": "{env:OPENROUTER_API_KEY}"}}}}`, "")
	got := must[AgentState](t)(a.LoadProviders()).Providers[0].Credential
	if got != (Credential{Type: EnvVarCredential, Name: "OPENROUTER_API_KEY"}) {
		t.Fatalf("credential = %+v", got)
	}
}

func TestOpenCodeAddWritesConfigAndAuth(t *testing.T) {
	a := openCodeAt(t, "", "")
	b := must[AgentBinding](t)(a.AddProvider("openrouter", completionsProvider(routerURL), "sk-test"))
	if b.ID != "openrouter" {
		t.Fatalf("binding = %+v", b)
	}
	wantMember(t, a.ConfigPath, "@ai-sdk/openai-compatible", "provider", "openrouter", "npm")
	wantMember(t, a.ConfigPath, routerURL, "provider", "openrouter", "options", "baseURL")
	wantMember(t, a.ConfigPath, nil, "provider", "openrouter", "options", "apiKey")
	wantMember(t, a.AuthPath, "api", "openrouter", "type")
	wantMember(t, a.AuthPath, "sk-test", "openrouter", "key")
	if info := must[os.FileInfo](t)(os.Stat(a.AuthPath)); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("auth mode = %v", info.Mode())
	}
}

func TestOpenCodeBaseURL(t *testing.T) {
	for url, want := range map[string]string{
		"https://api.tu-zi.com":                  "https://api.tu-zi.com/v1",
		"https://api.z.ai/api/coding/paas/v4/":   "https://api.z.ai/api/coding/paas/v4",
		" HTTPS://API.Example.com:443/ ":         "https://api.example.com/v1",
		"https://api.example.com?x=1":            "https://api.example.com/?x=1",
		"not a url/":                             "not a url",
		"https://api.example.com/a/../v2/?q=a b": "https://api.example.com/v2/?q=a%20b",
	} {
		a := openCodeAt(t, "", "")
		must[AgentBinding](t)(a.AddProvider("tuzi", completionsProvider(url), "sk-test"))
		wantMember(t, a.ConfigPath, want, "provider", "tuzi", "options", "baseURL")
	}
}

func TestOpenCodeAddKeepsComments(t *testing.T) {
	a := openCodeAt(t, `{
		// user-managed defaults
		"model": "existing/model",
		"provider": {
			"existing": {
				// keep endpoint note
				"npm": "@ai-sdk/openai-compatible"
			}
		}
	}`, `{
		// logged in from opencode
		"existing": { "type": "api", "key": "old" }
	}`)
	must[AgentBinding](t)(a.AddProvider("openrouter", completionsProvider(routerURL), "sk-test"))
	config := text(t, a.ConfigPath)
	if !strings.Contains(config, "// user-managed defaults") || !strings.Contains(config, "// keep endpoint note") || strings.Contains(config, `"apiKey"`) {
		t.Fatalf("config = %s", config)
	}
	wantMember(t, a.ConfigPath, routerURL, "provider", "openrouter", "options", "baseURL")
	if auth := text(t, a.AuthPath); !strings.Contains(auth, "// logged in from opencode") {
		t.Fatalf("auth = %s", auth)
	}
	wantMember(t, a.AuthPath, "sk-test", "openrouter", "key")
}

func TestOpenCodeUpdateProvider(t *testing.T) {
	a := openCodeAt(t, "", "")
	must[AgentBinding](t)(a.AddProvider("openrouter", completionsProvider(routerURL), "sk-old"))
	b := must[AgentBinding](t)(a.UpdateProvider("openrouter", ptr("OpenRouter Team"), ptr("sk-new")))
	if b.Name != "OpenRouter Team" {
		t.Fatalf("binding = %+v", b)
	}
	wantMember(t, a.ConfigPath, "OpenRouter Team", "provider", "openrouter", "name")
	wantMember(t, a.ConfigPath, routerURL, "provider", "openrouter", "options", "baseURL")
	wantMember(t, a.AuthPath, "sk-new", "openrouter", "key")
}

func TestOpenCodeNamesAuthOnlyProvider(t *testing.T) {
	a := openCodeAt(t, "", `{ "auth-only": { "type": "api", "key": "old" } }`)
	b := must[AgentBinding](t)(a.UpdateProvider("auth-only", ptr("Auth Only"), nil))
	if b.Name != "Auth Only" || b.Source != SourceCustom {
		t.Fatalf("binding = %+v", b)
	}
	wantMember(t, a.ConfigPath, "Auth Only", "provider", "auth-only", "name")
}

func TestOpenCodeAPIKey(t *testing.T) {
	local := func(key string) string { return `{"provider": {"local": {"options": { "apiKey": "` + key + `" }}}}` }
	for _, c := range []struct{ config, auth, want string }{
		{local("inline-key"), `{ "local": { "type": "api", "key": "auth-key" } }`, "auth-key"},
		{local("inline-key"), "", "inline-key"},
		{local("{file:secrets/openrouter-key}"), "", "file-key"},
	} {
		a := openCodeAt(t, c.config, c.auth)
		dir := filepath.Join(filepath.Dir(a.ConfigPath), "secrets")
		noError(t, os.MkdirAll(dir, 0o755))
		put(t, filepath.Join(dir, "openrouter-key"), "file-key\n")
		key, found, err := a.APIKey("local")
		if err != nil || !found || key != c.want {
			t.Errorf("key = %q %v %v, want %q", key, found, err, c.want)
		}
	}
}

func TestOpenCodeSaveKeepsInlineKey(t *testing.T) {
	a := openCodeAt(t, `{"provider": {"local": {"name": "Local", "options": {"baseURL": "https://api.example.com/v1", "apiKey": "inline-key"}}}}`, "")
	state := must[AgentState](t)(a.LoadProviders())
	if state.Providers[0].Credential.Type != InlineCredential {
		t.Fatalf("credential = %+v", state.Providers[0].Credential)
	}
	noError(t, a.SaveProviders(state))
	wantMember(t, a.ConfigPath, "inline-key", "provider", "local", "options", "apiKey")
}

func TestOpenCodeSaveLeavesAuthOnlyUnconfigured(t *testing.T) {
	a := openCodeAt(t, "", `{ "github-copilot": { "type": "oauth", "access": "a", "refresh": "r", "expires": 1 } }`)
	noError(t, a.SaveProviders(must[AgentState](t)(a.LoadProviders())))
	wantMember(t, a.ConfigPath, nil, "provider")
}

func TestOpenCodeRemoveProvider(t *testing.T) {
	a := openCodeAt(t, "", "")
	must[AgentBinding](t)(a.AddProvider("openrouter", completionsProvider(routerURL), "sk-test"))
	removed := must[AgentBinding](t)(a.RemoveProvider("openrouter"))
	state := must[AgentState](t)(a.LoadProviders())
	if removed.ID != "openrouter" || len(state.Providers) != 0 {
		t.Fatalf("left = %+v", state.Providers)
	}
	wantMember(t, a.AuthPath, nil, "openrouter")
}

func TestOpenCodeAcceptsComments(t *testing.T) {
	a := openCodeAt(t, `{
		// keep provider local to this test
		"provider": {"local": {
			/* OpenAI-compatible endpoint */
			"npm": "@ai-sdk/openai-compatible"
		}}
	}`, "")
	p := must[AgentState](t)(a.LoadProviders()).Providers[0]
	if p.ID != "local" || *p.Format != OpenAICompletions {
		t.Fatalf("provider = %+v", p)
	}
}

// Members serde declares are written first; the rest keep their order.
func TestOpenCodeSerializedOrder(t *testing.T) {
	v := must[any](t)(jsonc.ParseTyped(`{"z":1,"provider":{"b":{"x":1,"models":{},"npm":null},"a":{"options":{}}},"$schema":"s"}`, configType))
	got := must[[]byte](t)(json.Marshal(serialized(v, configType)))
	if want := `{"$schema":"s","provider":{"a":{},"b":{"x":1}},"z":1}`; string(got) != want {
		t.Fatalf("got %s", got)
	}
}
