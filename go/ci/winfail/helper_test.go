//go:build windows && winfail

package winfail

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// sleepEnv makes this binary do nothing but stay alive: a process whose working
// directory or image is in the way.
const sleepEnv = "AGHUB_WINFAIL_SLEEP"

const installedList = `[{"id":"a@b","version":"1.2.3","scope":"user","enabled":true,"installPath":"C:/p","installedAt":"2026-01-01T00:00:00Z","lastUpdated":"2026-01-02T00:00:00Z"}]`

// helper runs the other roles of this binary.
func helper() (int, bool) {
	if os.Getenv(sleepEnv) != "" {
		time.Sleep(2 * time.Minute)
		return 0, true
	}
	if !strings.HasPrefix(strings.ToLower(filepath.Base(os.Args[0])), "claude") {
		return 0, false
	}
	// claude: list what is installed; anything else changes settings.json.
	line := strings.Join(os.Args[1:], " ")
	switch {
	case line == "plugin list --json":
		os.Stdout.WriteString(installedList)
	case line == "plugin marketplace list --json":
		os.Stdout.WriteString(`[{"name":"x","source":"github","repo":"o/x","installLocation":"C:/l/x"}]`)
	case strings.HasPrefix(line, "plugin "):
		path := filepath.Join(os.Getenv("USERPROFILE"), ".claude", "settings.json")
		old, err := os.ReadFile(path)
		if err != nil {
			os.Stderr.WriteString(err.Error())
			return 1, true
		}
		temp := path + ".claude-tmp"
		if err := os.WriteFile(temp, []byte(strings.Replace(string(old), "false", "true", 1)), 0o644); err != nil {
			os.Remove(temp)
			os.Stderr.WriteString(err.Error())
			return 1, true
		}
		if err := os.Rename(temp, path); err != nil {
			os.Remove(temp)
			os.Stderr.WriteString(err.Error())
			return 1, true
		}
	}
	return 0, true
}
