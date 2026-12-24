package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	mygo "github.com/egoist/mygo"
	"github.com/syndtr/goleveldb/leveldb"

	"github.com/audichuang/aghub/go-desktop/internal/store"
)

// webview stores theme and language as the Tauri build's webview on this system
// does, in a home of the test's own.
func webview(t *testing.T, theme, language string) {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, home)
	}
	switch runtime.GOOS {
	case "darwin":
		file := filepath.Join(home, "Library/WebKit/com.akrc.aghub/WebsiteData/Default/h/h/LocalStorage/localstorage.sqlite3")
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		// WebKit keeps UTF-16 blobs; sqlite3 reads the text back as such.
		sql := "PRAGMA encoding='UTF-16le'; CREATE TABLE ItemTable (key TEXT UNIQUE, value BLOB NOT NULL);" +
			"INSERT INTO ItemTable VALUES ('theme', CAST('" + theme + "' AS BLOB)), ('language', CAST('" + language + "' AS BLOB));"
		if out, err := exec.Command("/usr/bin/sqlite3", "-init", os.DevNull, file, sql).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	case "windows":
		db, err := leveldb.OpenFile(filepath.Join(home, "com.akrc.aghub", "EBWebView", "Default", "Local Storage", "leveldb"), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for key, value := range map[string]string{"theme": theme, "language": language} {
			if err := db.Put([]byte("_http://tauri.localhost\x00\x01"+key), []byte("\x01"+value), nil); err != nil {
				t.Fatal(err)
			}
		}
	default:
		t.Skip("internal/store covers the webview of Linux")
	}
}

func TestAnUpgradeKeepsThemeAndLanguage(t *testing.T) {
	for stored, want := range map[string]mygo.ThemeSource{
		"dark": mygo.ThemeDark, "light": mygo.ThemeLight, "system": mygo.ThemeSystem, "sepia": mygo.ThemeSystem,
	} {
		webview(t, stored, "zh-TW")
		prefs, err := store.OpenDefault()
		if err != nil {
			t.Fatal(err)
		}
		if theme, language, err := Preferences(prefs); theme != want || language != "zh-TW" || err != nil {
			t.Errorf("%s: %q %q %v", stored, theme, language, err)
		}
	}
}

func TestUnreadablePreferencesFollowTheSystem(t *testing.T) {
	file := filepath.Join(t.TempDir(), "store.json")
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if theme, language, err := Preferences(store.Open(file)); theme != mygo.ThemeSystem || language != "" || err == nil {
		t.Errorf("%q %q %v", theme, language, err)
	}
	if b, _ := os.ReadFile(file); string(b) != "{" {
		t.Errorf("the file became %q", b)
	}
}
