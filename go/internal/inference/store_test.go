package inference

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The embedded migrations must stay byte copies of the Rust ones: a checksum
// that differs makes each build refuse the other's database.
func TestMigrationsMatchRust(t *testing.T) {
	const rust = "../../../crates/inference/migrations"
	names, err := filepath.Glob(filepath.Join(rust, "*.sql"))
	if err != nil || len(names) == 0 {
		t.Skip("Rust sources not present")
	}
	if len(names) != len(migrations()) {
		t.Fatalf("Rust has %d migrations, Go embeds %d", len(names), len(migrations()))
	}
	for _, name := range names {
		want, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := migrationFiles.ReadFile("migrations/" + filepath.Base(name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s differs: %v", filepath.Base(name), err)
		}
	}
}

func newStore(t *testing.T) (Store, FileCredentials) {
	t.Helper()
	dir := t.TempDir()
	keys := FileCredentials{filepath.Join(dir, "keys.json")}
	return Store{Dir: filepath.Join(dir, "app"), Credentials: keys}, keys
}

func exec(t *testing.T, s Store, statement string) {
	t.Helper()
	db, err := s.open()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.exec(statement); err != nil {
		t.Fatal(err)
	}
}

func input() Input {
	return Input{LatinName: "acme", DisplayName: "Acme", Format: Anthropic, APIBaseURL: "https://x", APIKey: "sk-secret-0123456789", Models: []string{"m1", "m2"}}
}

func stored(t *testing.T, keys FileCredentials, id string) string {
	t.Helper()
	key, _, err := keys.APIKey(id)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestCreateUpdateDelete(t *testing.T) {
	s, keys := newStore(t)
	p, err := s.Create(input())
	if err != nil {
		t.Fatal(err)
	}
	if p.MaskedAPIKey != "sk-**************789" || stored(t, keys, p.ID) != "sk-secret-0123456789" {
		t.Fatalf("masked %q, stored %q", p.MaskedAPIKey, stored(t, keys, p.ID))
	}
	key, name := "other-key", "Renamed"
	if _, err := s.Update(p.ID, Patch{APIKey: &key, DisplayName: &name}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(p.ID)
	if err != nil || got.DisplayName != name || got.MaskedAPIKey != "o*******y" || strings.Join(got.Models, ",") != "m1,m2" || stored(t, keys, p.ID) != key {
		t.Fatalf("after update: %+v %v", got, err)
	}
	if _, err := s.Delete(p.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := s.List(); err != nil || len(list) != 0 || stored(t, keys, p.ID) != "" {
		t.Fatalf("after delete: %v %v", list, err)
	}
}

// A write that fails after the key was stored must leave neither behind.
func TestCreateRollsBack(t *testing.T) {
	s, keys := newStore(t)
	exec(t, s, "CREATE TRIGGER boom BEFORE INSERT ON inference_models BEGIN SELECT RAISE(ABORT, 'boom'); END")
	var warnings bytes.Buffer
	s.Warn = &warnings
	_, err := s.Create(input())
	if err == nil || !strings.HasPrefix(err.Error(), "database error: error returned from database: (code: 1811) boom") {
		t.Fatalf("err = %v", err)
	}
	list, err := s.List()
	data, _ := os.ReadFile(keys.Path)
	if err != nil || len(list) != 0 || string(data) != "{}" || warnings.Len() != 0 {
		t.Fatalf("left behind: %v %s %v %s", list, data, err, &warnings)
	}
}

func TestUpdateRestoresKey(t *testing.T) {
	s, keys := newStore(t)
	p, err := s.Create(input())
	if err != nil {
		t.Fatal(err)
	}
	exec(t, s, "CREATE TRIGGER boom BEFORE UPDATE ON inference_providers BEGIN SELECT RAISE(ABORT, 'boom'); END")
	key := "other-key"
	if _, err := s.Update(p.ID, Patch{APIKey: &key}); err == nil {
		t.Fatal("update succeeded")
	}
	if got := stored(t, keys, p.ID); got != input().APIKey {
		t.Fatalf("key = %q, want the previous one", got)
	}
}

func TestDeleteRestoresKey(t *testing.T) {
	s, keys := newStore(t)
	p, err := s.Create(input())
	if err != nil {
		t.Fatal(err)
	}
	exec(t, s, "CREATE TRIGGER boom BEFORE DELETE ON inference_providers BEGIN SELECT RAISE(ABORT, 'boom'); END")
	if _, err := s.Delete(p.ID); err == nil {
		t.Fatal("delete succeeded")
	}
	if got := stored(t, keys, p.ID); got != input().APIKey {
		t.Fatalf("key = %q, want it back", got)
	}
}

// The key-only writes and the agent bindings, which no command reaches yet.
func TestKeyWritesAndBindings(t *testing.T) {
	s, keys := newStore(t)
	p, err := s.Create(input())
	if err != nil {
		t.Fatal(err)
	}
	preview := func() string {
		got, err := s.Get(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.MaskedAPIKey
	}
	if err := s.SetAPIKey(p.ID, "replacement-key"); err != nil || stored(t, keys, p.ID) != "replacement-key" || preview() != "re***********ey" {
		t.Fatalf("set: %v %q", err, preview())
	}
	if err := s.DeleteAPIKey(p.ID); err != nil || stored(t, keys, p.ID) != "" || preview() != "" {
		t.Fatalf("delete key: %v %q", err, preview())
	}

	one := "m1"
	b, err := s.CreateBinding("claude", p.ID, &one)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertBinding(Binding{b.ID, "codex", p.ID, nil}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateBinding("claude", b.ID, nil); err != nil {
		t.Fatal(err)
	}
	if list, err := s.Bindings("claude"); err != nil || len(list) != 1 || list[0].Model != nil || list[0].ProviderID != p.ID {
		t.Fatalf("bindings: %+v %v", list, err)
	}
	if _, err := s.CreateBinding("claude", "nope", nil); err == nil || err.Error() != "provider not found: nope" {
		t.Fatalf("unknown provider: %v", err)
	}
	if _, err := s.DeleteBinding("claude", b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Binding("claude", b.ID); err == nil || err.Error() != "provider not found: "+b.ID {
		t.Fatalf("deleted binding: %v", err)
	}
	if _, err := s.Binding("codex", b.ID); err != nil {
		t.Fatalf("the other agent's binding is gone: %v", err)
	}
	// Deleting the provider takes its bindings with it.
	if _, err := s.Delete(p.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := s.Bindings("codex"); err != nil || len(list) != 0 {
		t.Fatalf("bindings left: %+v %v", list, err)
	}
}

func TestCorruptCredentialFile(t *testing.T) {
	for _, content := range []string{"null", `{"id":null}`, "[]", ""} {
		_, keys := newStore(t)
		if err := os.WriteFile(keys.Path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := keys.SetAPIKey("id", "k"); err == nil {
			t.Errorf("%q: accepted", content)
		}
		if data, _ := os.ReadFile(keys.Path); string(data) != content {
			t.Errorf("%q: overwritten with %s", content, data)
		}
	}
}

// Characters that mean something in a SQLite URI or driver DSN.
func TestOddDataDirectory(t *testing.T) {
	names := []string{"a b%20#c"}
	if runtime.GOOS != "windows" {
		names = append(names, "q?x=1")
	}
	for _, name := range names {
		s, _ := newStore(t)
		s.Dir = filepath.Join(s.Dir, name)
		if _, err := s.List(); err != nil {
			t.Fatalf("%q: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(s.Dir, FileName)); err != nil {
			t.Fatalf("%q: database is elsewhere: %v", name, err)
		}
	}
}

func TestMaskAndFormat(t *testing.T) {
	for key, want := range map[string]string{
		"a": "*", "abcd": "****", "abcde": "a***e", " abcdefghijkl ": "ab********kl",
		strings.Repeat("金", 60): strings.Repeat("金", 6) + strings.Repeat("*", 48) + strings.Repeat("金", 6),
	} {
		if got := maskAPIKey(key); got != want {
			t.Errorf("maskAPIKey(%q) = %q, want %q", key, got, want)
		}
	}
	if got, err := ParseFormat(" OpenAI-Responses "); got != OpenAIResponses || err != nil {
		t.Errorf("ParseFormat = %q %v", got, err)
	}
	if _, err := ParseFormat("openaİ_responses"); err == nil {
		t.Error("Unicode folding accepted a format Rust refuses")
	}
}
