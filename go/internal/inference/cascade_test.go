package inference

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type cascadeFixture struct {
	store    Store
	keys     FileCredentials
	provider Provider
	claude   Claude
	codex    Codex
	openCode OpenCode
}

func seedCascade(t *testing.T) cascadeFixture {
	dir := t.TempDir()
	s, keys := storeAt(dir)
	p := must[Provider](t)(s.Create(Input{LatinName: "acme", DisplayName: "acme", Format: OpenAIResponses,
		APIBaseURL: "https://api.openai.com/v1", APIKey: "secret"}))
	return cascadeFixture{s, keys, p, Claude{filepath.Join(dir, "claude.json")}, NewCodex(filepath.Join(dir, "config.toml")),
		OpenCode{filepath.Join(dir, "opencode.json"), filepath.Join(dir, "oc-auth.json")}}
}

func (f cascadeFixture) bind(t *testing.T, agents ...string) {
	t.Helper()
	for _, agent := range agents {
		must[Binding](t)(f.store.CreateBinding(agent, f.provider.ID, nil))
	}
}

func (f cascadeFixture) references() error {
	return DeleteProviderReferences(f.store, f.provider, f.claude, f.codex, f.openCode)
}

func (f cascadeFixture) bindings(t *testing.T, agent string) int {
	t.Helper()
	return len(must[[]Binding](t)(f.store.Bindings(agent)))
}

func TestCascadeRemovesBindingsAndIsIdempotent(t *testing.T) {
	f := seedCascade(t)
	f.bind(t, "claude", "codex")
	noError(t, f.references())
	noError(t, f.references())
	if f.bindings(t, "claude") != 0 || f.bindings(t, "codex") != 0 {
		t.Fatal("bindings left")
	}
}

func TestCascadeRemovesMatchingOpenCodeProvider(t *testing.T) {
	f := seedCascade(t)
	must[AgentBinding](t)(f.openCode.AddInventoryProvider(NormalizeInventoryProvider(f.provider), "secret"))
	noError(t, f.references())
	if left := must[AgentState](t)(f.openCode.LoadProviders()).Providers; len(left) != 0 {
		t.Fatalf("left = %+v", left)
	}
}

func TestCascadeSkipsOpenCodeWithoutKey(t *testing.T) {
	f := seedCascade(t)
	noError(t, f.store.DeleteAPIKey(f.provider.ID))
	put(t, f.openCode.ConfigPath, "not JSON")
	noError(t, f.references())
}

// A failure part way keeps what was done, the provider and its key.
func TestCascadeStopsAtTheFirstError(t *testing.T) {
	f := seedCascade(t)
	f.bind(t, "claude", "codex")
	put(t, f.codex.ConfigPath, "model_providers = 1\n")
	err := f.references()
	want := "invalid codex provider config at config.toml: `model_providers` must be a table"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
	if f.bindings(t, "claude") != 0 || text(t, f.codex.ConfigPath) != "model_providers = 1\n" || stored(t, f.keys, f.provider.ID) != "secret" {
		t.Fatal("unexpected state")
	}
	must[Provider](t)(f.store.Get(f.provider.ID))
}

// Claude is the one step that restores its row when the config write fails.
func TestClaudeRemovalRestoresRowWhenWriteFails(t *testing.T) {
	f := seedCascade(t)
	b := must[AgentBinding](t)(f.claude.AddBinding(f.store, f.provider, "secret", true))
	before := text(t, f.claude.ConfigPath)
	noError(t, os.Chmod(f.claude.ConfigPath, 0o400))
	t.Cleanup(func() { os.Chmod(f.claude.ConfigPath, 0o600) })
	if file, err := os.OpenFile(f.claude.ConfigPath, os.O_WRONLY, 0); err == nil {
		file.Close()
		t.Skip("this user ignores file modes")
	}
	if err := f.references(); err == nil {
		t.Fatal("removal succeeded")
	}
	if got := must[Binding](t)(f.store.Binding("claude", b.ID)); got.ProviderID != f.provider.ID {
		t.Fatalf("row = %+v", got)
	}
	if text(t, f.claude.ConfigPath) != before {
		t.Fatal("config changed")
	}
}

type brokenKeys struct{ CredentialStore }

func (brokenKeys) APIKey(string) (string, bool, error) { return "", false, errors.New("backend down") }
func (brokenKeys) DeleteAPIKey(string) error           { panic("must not be reached") }

func TestCascadeFailsClosedWithoutCredentials(t *testing.T) {
	f := seedCascade(t)
	f.bind(t, "claude")
	s := f.store
	s.Credentials = brokenKeys{f.keys}
	if _, err := DeleteProviderCascade(s, f.provider); err == nil || err.Error() != "backend down" {
		t.Fatalf("err = %v", err)
	}
	if f.bindings(t, "claude") != 1 {
		t.Fatal("binding gone")
	}
	must[Provider](t)(f.store.Get(f.provider.ID))
}

// racingKeys commits another key right after the first read, as a concurrent
// writer would.
type racingKeys struct {
	FileCredentials
	raced *bool
}

func (r racingKeys) APIKey(id string) (string, bool, error) {
	key, found, err := r.FileCredentials.APIKey(id)
	if !*r.raced {
		*r.raced = true
		err = errors.Join(err, r.SetAPIKey(id, "concurrently-committed-key"))
	}
	return key, found, err
}

func TestCascadeRollbackRestoresTheCurrentKey(t *testing.T) {
	f := seedCascade(t)
	exec(t, f.store, "CREATE TRIGGER abort_provider_delete BEFORE DELETE ON inference_providers BEGIN SELECT RAISE(ABORT, 'simulated sql failure'); END")
	s := f.store
	s.Credentials = racingKeys{f.keys, new(bool)}
	must[string](t)(func() (string, error) { key, _, err := s.APIKey(f.provider.ID); return key, err }())
	noError(t, f.references())
	if _, err := s.Delete(f.provider.ID); err == nil {
		t.Fatal("delete succeeded")
	}
	if got := stored(t, f.keys, f.provider.ID); got != "concurrently-committed-key" {
		t.Fatalf("key = %q", got)
	}
	must[Provider](t)(f.store.Get(f.provider.ID))
}
