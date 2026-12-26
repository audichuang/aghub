package inference

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go/internal/format"
	"github.com/audichuang/aghub/go/internal/jsonc"
)

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func text(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// member walks a JSONC file; nil means absent.
func member(t *testing.T, path string, keys ...string) any {
	t.Helper()
	v, err := jsonc.ParseTyped(text(t, path), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		o, _ := v.(*jsonc.Object)
		v, _ = o.Get(k)
	}
	return v
}

func wantMember(t *testing.T, path string, want any, keys ...string) {
	t.Helper()
	if got := member(t, path, keys...); got != want {
		t.Errorf("%v = %#v, want %#v", keys, got, want)
	}
}

// tomlValue is the string at the last key, through tables.
func tomlValue(t *testing.T, path string, keys ...string) (string, bool) {
	t.Helper()
	doc, err := format.ParseTOMLDocument(text(t, path))
	if err != nil {
		t.Fatal(err)
	}
	table := doc.Root
	for _, k := range keys[:len(keys)-1] {
		var ok bool
		if table, ok = table.Table(k); !ok {
			return "", false
		}
	}
	return table.String(keys[len(keys)-1])
}

func wantTOML(t *testing.T, path, want string, keys ...string) {
	t.Helper()
	if got, _ := tomlValue(t, path, keys...); got != want {
		t.Errorf("%v = %q, want %q", keys, got, want)
	}
}

func wantNoTOML(t *testing.T, path string, keys ...string) {
	t.Helper()
	if got, ok := tomlValue(t, path, keys...); ok {
		t.Errorf("%v = %q, want none", keys, got)
	}
}

func storeAt(dir string) (Store, FileCredentials) {
	keys := FileCredentials{filepath.Join(dir, "keys.json")}
	return Store{Dir: filepath.Join(dir, "app"), Credentials: keys}, keys
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func noError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
