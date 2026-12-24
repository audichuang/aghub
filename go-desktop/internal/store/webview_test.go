package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"unicode/utf16"

	"github.com/syndtr/goleveldb/leveldb"
)

// upgraded migrates the store of a fake home and reads the two settings.
func upgraded(t *testing.T, goos, home string) (theme, language string) {
	t.Helper()
	env := func(k string) string { return map[string]string{"APPDATA": home, "LOCALAPPDATA": home}[k] }
	s, err := openFor(goos, env, func() (string, error) { return home, nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(); err != nil {
		t.Fatal(err)
	}
	theme, _ = s.Theme()
	language, _ = s.Language()
	return theme, language
}

func utf16le(s string) (out []byte) {
	for _, u := range utf16.Encode([]rune(s)) {
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}

// webKit writes a localStorage database the way WebKit lays it out, leaving the
// rows in the write-ahead log as a running or killed app does.
func webKit(t *testing.T, file, theme, language string) {
	t.Helper()
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("no sqlite3")
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	sql := "CREATE TABLE IF NOT EXISTS ItemTable (key TEXT UNIQUE ON CONFLICT REPLACE, value BLOB NOT NULL ON CONFLICT FAIL);"
	for k, v := range map[string]string{"theme": theme, "language": language, "other": "x"} {
		sql += "INSERT INTO ItemTable VALUES('" + k + "', x'" + hexOf(utf16le(v)) + "');"
	}
	cmd := exec.Command("sqlite3", "-init", os.DevNull, "-cmd", ".dbconfig no_ckpt_on_close on", "-cmd", "PRAGMA journal_mode=WAL", file, sql)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func hexOf(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, 2*len(b))
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}

func TestThemeAndLanguageComeOverFromWebKit(t *testing.T) {
	for goos, at := range map[string]string{
		"darwin": "Library/WebKit/com.akrc.aghub/WebsiteData/Default/h1/h1/LocalStorage/localstorage.sqlite3",
		"linux":  ".local/share/com.akrc.aghub/localstorage/tauri_localhost_0.localstorage",
	} {
		home := t.TempDir()
		file := filepath.Join(home, filepath.FromSlash(at))
		webKit(t, file, "dark", "zh-Hant")
		before, _ := os.ReadFile(file)

		if theme, language := upgraded(t, goos, home); theme != "dark" || language != "zh-Hant" {
			t.Errorf("%s: %q %q", goos, theme, language)
		}
		if after, _ := os.ReadFile(file); string(after) != string(before) {
			t.Errorf("%s: the old app's database changed", goos)
		}
		// Once over, the file is what counts.
		webKit(t, file, "light", "en")
		if theme, language := upgraded(t, goos, home); theme != "dark" || language != "zh-Hant" {
			t.Errorf("%s, second start: %q %q", goos, theme, language)
		}
	}
}

func TestThemeAndLanguageComeOverFromWebView2(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "com.akrc.aghub", "EBWebView", "Default", "Local Storage", "leveldb")
	db, err := leveldb.OpenFile(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The running app holds the database open, its rows still in the log.
	defer db.Close()
	for k, v := range map[string]string{
		"_http://tauri.localhost\x00\x01theme":    "\x01dark",
		"_http://tauri.localhost\x00\x01language": "\x00" + string(utf16le("zh-TW")),
		"_http://localhost:1420\x00\x01theme":     "\x01light",
	} {
		if err := db.Put([]byte(k), []byte(v), nil); err != nil {
			t.Fatal(err)
		}
	}
	if theme, language := upgraded(t, "windows", home); theme != "dark" || language != "zh-TW" {
		t.Errorf("%q %q", theme, language)
	}
}

func TestNoWebviewDataMeansFollowTheSystem(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		if theme, language := upgraded(t, goos, t.TempDir()); theme != "" || language != "" {
			t.Errorf("%s: %q %q", goos, theme, language)
		}
	}
}
