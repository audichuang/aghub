package store

// The Tauri build keeps theme and language not in store.json but in the
// localStorage of its webview, which each system stores its own way: SQLite
// under WebKit, LevelDB under WebView2. Only copies are opened, so the old
// app's data is never written to.

import (
	"cmp"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/syndtr/goleveldb/leveldb"
	"github.com/syndtr/goleveldb/leveldb/opt"
)

var webKeys = []string{"theme", "language"}

// webStoragePath is the directory the Tauri webview keeps localStorage under.
func webStoragePath(goos string, env func(string) string, home func() (string, error)) (string, error) {
	switch goos {
	case "darwin":
		h, err := home()
		return filepath.Join(h, "Library", "WebKit", appIdentifier, "WebsiteData"), err
	case "windows":
		local := env("LOCALAPPDATA")
		if local == "" {
			return "", os.ErrNotExist
		}
		return filepath.Join(local, appIdentifier, "EBWebView", "Default", "Local Storage", "leveldb"), nil
	default:
		p, err := pathFor(goos, env, home)
		return filepath.Join(filepath.Dir(p), "localstorage"), err
	}
}

// readWebStorage returns what it finds of webKeys; nothing found, or nothing
// readable, is an empty map, and the app then follows the system.
func readWebStorage(goos, dir string) map[string]string {
	tmp, err := os.MkdirTemp("", "aghub-webview-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(tmp)
	if goos == "windows" {
		return readLevelDB(dir, tmp)
	}
	// The second is the layout of an older WebKit and of WebKitGTK. The origin
	// of the first is a hashed directory name, and only this app's is in there.
	files, _ := filepath.Glob(filepath.Join(dir, "Default", "*", "*", "LocalStorage", "localstorage.sqlite3"))
	if goos != "darwin" {
		files = []string{filepath.Join(dir, "tauri_localhost_0.localstorage")}
	} else {
		files = append(files, filepath.Join(dir, "LocalStorage", "tauri_localhost_0.localstorage"))
	}
	modified := func(file string) int64 {
		var last int64
		for _, f := range []string{file, file + "-wal"} {
			if info, err := os.Stat(f); err == nil {
				last = max(last, info.ModTime().UnixNano())
			}
		}
		return last
	}
	// Oldest first, so that the latest written wins.
	slices.SortFunc(files, func(a, b string) int { return cmp.Compare(modified(a), modified(b)) })
	out := map[string]string{}
	for i, file := range files {
		readSQLite(file, filepath.Join(tmp, string(rune('a'+i%26))), out)
	}
	return out
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closed := out.Close(); err == nil {
		err = closed
	}
	return err
}

// readSQLite asks the sqlite3 every Mac has.
// shortcut: a Linux without the sqlite3 command keeps neither setting; link a
// SQLite driver if that turns out to matter.
func readSQLite(file, copyTo string, out map[string]string) {
	sqlite, err := exec.LookPath("sqlite3")
	if runtime.GOOS == "darwin" {
		sqlite, err = "/usr/bin/sqlite3", nil
	}
	if err != nil || copyFile(file, copyTo) != nil {
		return
	}
	_ = copyFile(file+"-wal", copyTo+"-wal") // absent once checkpointed
	b, err := exec.Command(sqlite, "-init", os.DevNull, "-batch", "-noheader", "-list", copyTo,
		"SELECT key, hex(value) FROM ItemTable WHERE key IN ('theme','language')").Output()
	if err != nil {
		return
	}
	for line := range strings.Lines(string(b)) {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "|")
		if raw, err := hex.DecodeString(value); ok && err == nil {
			out[key] = decodeUTF16(raw)
		}
	}
}

func decodeUTF16(b []byte) string {
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(units))
}

// readLevelDB reads Chromium's localStorage: "_<origin>\x00\x01<key>", the
// value led by 0 for UTF-16 and 1 for Latin-1.
func readLevelDB(dir, tmp string) map[string]string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		// The lock is the running app's and cannot be read on Windows.
		if e.IsDir() || e.Name() == "LOCK" {
			continue
		}
		if copyFile(filepath.Join(dir, e.Name()), filepath.Join(tmp, e.Name())) != nil {
			return nil
		}
	}
	db, err := leveldb.OpenFile(tmp, &opt.Options{ReadOnly: true})
	if err != nil {
		return nil
	}
	defer db.Close()
	out := map[string]string{}
	for _, origin := range []string{"http://tauri.localhost", "https://tauri.localhost"} {
		for _, key := range webKeys {
			v, err := db.Get([]byte("_"+origin+"\x00\x01"+key), nil)
			if err != nil || len(v) == 0 {
				continue
			}
			if v[0] == 0 {
				out[key] = decodeUTF16(v[1:])
			} else {
				// Theme and language names are ASCII, which Latin-1 extends.
				out[key] = string(v[1:])
			}
		}
	}
	return out
}
