// Package store reads and writes the preferences file the Tauri build keeps
// through tauri-plugin-store, so that an upgrade keeps them. The file stays
// readable by that build: one JSON object, members neither side knows kept.
package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

// The Tauri bundle identifier names the directory, not the application.
const appIdentifier = "com.akrc.aghub"

// DefaultPath is where the Tauri store plugin keeps store.json: BaseDirectory
// AppData, the data directory plus the bundle identifier.
func DefaultPath() (string, error) {
	return pathFor(runtime.GOOS, os.Getenv, os.UserHomeDir)
}

func pathFor(goos string, env func(string) string, home func() (string, error)) (string, error) {
	var base string
	switch goos {
	case "windows":
		if base = env("APPDATA"); base == "" {
			return "", errors.New("APPDATA is not set")
		}
	case "darwin":
		h, err := home()
		if err != nil {
			return "", err
		}
		base = filepath.Join(h, "Library", "Application Support")
	default:
		// A relative XDG_DATA_HOME is ignored, as the dirs crate ignores it.
		if base = env("XDG_DATA_HOME"); !filepath.IsAbs(base) {
			h, err := home()
			if err != nil {
				return "", err
			}
			base = filepath.Join(h, ".local", "share")
		}
	}
	return filepath.Join(base, appIdentifier, "store.json"), nil
}

// Store is the preferences file. It holds nothing in memory: every call reads
// the file, so what another process wrote in between is not undone.
type Store struct {
	path string
	mu   sync.Mutex
	// webStorage reads the Tauri webview's settings; nil for none.
	webStorage func() map[string]string
}

// Open is the file at path alone, with no webview to take settings over from.
func Open(path string) *Store { return &Store{path: path} }

// OpenDefault is the file of the installed app, beside its webview's data.
func OpenDefault() (*Store, error) {
	return openFor(runtime.GOOS, os.Getenv, os.UserHomeDir)
}

func openFor(goos string, env func(string) string, home func() (string, error)) (*Store, error) {
	path, err := pathFor(goos, env, home)
	if err != nil {
		return nil, err
	}
	s := Open(path)
	if dir, err := webStoragePath(goos, env, home); err == nil {
		s.webStorage = func() map[string]string { return readWebStorage(goos, dir) }
	}
	return s, nil
}

type document = map[string]json.RawMessage

// read refuses a file it cannot parse, so that no write replaces it.
func (s *Store) read() (document, error) {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return document{}, nil
	}
	if err != nil {
		return nil, err
	}
	doc := document{}
	// Empty is what a write cut short leaves; there is nothing in it to lose.
	if len(bytes.TrimSpace(b)) == 0 {
		return doc, nil
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	if doc == nil {
		return document{}, nil
	}
	return doc, nil
}

func (s *Store) write(doc document) error {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return err
	}
	path := s.path
	// A symlinked file must stay a link to the same place.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".store-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // gone already after the rename
	_, err = tmp.Write(bytes.TrimSuffix(out.Bytes(), []byte("\n")))
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closed := tmp.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// update is one read-modify-write. Nothing is written when change fails.
func (s *Store) update(change func(document) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.read()
	if err != nil {
		return err
	}
	if err := change(doc); err != nil {
		return err
	}
	return s.write(doc)
}

// lookup decodes a member; false when it is missing or null.
func lookup(doc document, key string, into any) (bool, error) {
	raw, ok := doc[key]
	if !ok || string(raw) == "null" {
		return false, nil
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return false, fmt.Errorf("preference %q: %w", key, err)
	}
	return true, nil
}

func put(doc document, key string, value any) error {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return err
	}
	doc[key] = bytes.TrimSpace(out.Bytes())
	return nil
}

// Get decodes the member key into into. A value of another shape is an error,
// never the fallback: the next write would be based on it.
func (s *Store) Get(key string, into any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.read()
	if err != nil {
		return false, err
	}
	return lookup(doc, key, into)
}

func (s *Store) Set(key string, value any) error {
	return s.update(func(doc document) error { return put(doc, key, value) })
}

func (s *Store) Delete(key string) error {
	return s.update(func(doc document) error {
		delete(doc, key)
		return nil
	})
}
