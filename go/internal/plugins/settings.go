package plugins

// settings.json keeps two plugin maps. pluginConfig (per-plugin user config) is
// ours; enabledPlugins belongs to `claude plugin enable/disable`, and its state
// is read from `claude plugin list --json`.

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/audichuang/aghub/go/internal/atomicfile"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// Settings is the plugin part of Claude Code's settings.json.
type Settings struct{ PluginConfig *jsonc.Object }

// Config is the user config of a plugin.
func (s Settings) Config(id ID) (any, bool) { return s.PluginConfig.Get(id.String()) }

// userHome is a variable for the tests: Windows takes the home from the Known
// Folder API, which no environment variable redirects.
var userHome = paths.Home

// SettingsPath is ~/.claude/settings.json.
func SettingsPath() (string, error) {
	home := userHome()
	if home == "" {
		return "", errors.New("Cannot find home directory")
	}
	return paths.Join(home, ".claude/settings.json"), nil
}

// readText is fs::read_to_string.
func readText(path string) ([]byte, error) {
	text, err := paths.ReadText(path)
	if err != nil {
		return nil, osError(err)
	}
	return []byte(text), nil
}

// LoadSettings reads path; a missing file or an unusable pluginConfig is empty.
func LoadSettings(path string, log output.Log) (Settings, error) {
	s := Settings{jsonc.NewObject()}
	if !paths.Exists(path) {
		return s, nil
	}
	data, err := readText(path)
	if err != nil {
		return s, wrap(err, "Failed to read settings from %s", paths.Native(path))
	}
	_, content := jsonc.CutMark(string(data))
	full, err := parseJSON([]byte(content))
	if err != nil {
		return s, wrap(err, "Failed to parse settings.json")
	}
	o, _ := full.(*jsonc.Object)
	if v, ok := o.Get("pluginConfig"); ok {
		if config, ok := v.(*jsonc.Object); ok {
			s.PluginConfig = config
		} else {
			log.Debugf("Failed to parse pluginConfig: %s", invalidType(v, "a map"))
		}
	}
	return s, nil
}

func (s Settings) save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return osError(err)
	}
	var full any = jsonc.NewObject()
	var mark string
	if paths.Exists(path) {
		data, err := readText(path)
		if err != nil {
			return err
		}
		var content string
		mark, content = jsonc.CutMark(string(data))
		if parsed, err := parseJSON([]byte(content)); err == nil {
			full = parsed
		}
	}
	o, ok := full.(*jsonc.Object)
	switch {
	case full == nil:
		o = jsonc.NewObject()
	case !ok:
		// The Rust build panics here; refusing keeps the file.
		return errors.New("settings.json is not a JSON object")
	}
	o.Set("pluginConfig", s.PluginConfig)
	text, err := output.Marshal(o)
	if err != nil {
		return err
	}
	text = append([]byte(mark), text...)
	// Rust renames a new file over path, which turns a symlinked settings.json
	// (dotfiles repositories) into a regular one and resets its mode.
	if atomicfile.WriteTarget(path, text, 0o666) == nil {
		return nil
	}
	// It leads where nothing can be written: replace it, as Rust does.
	info, _ := os.Stat(path)
	if err := atomicfile.Replace(path, text, info, 0o666, nil); err != nil {
		return wrap(osError(err), "Failed to replace settings at %s", paths.Native(path))
	}
	return nil
}

// UpdateSettings rewrites pluginConfig atomically, under the mutation lock: the
// providers of Claude Code are in the same file.
func UpdateSettings(path string, log output.Log, mutate func(config *jsonc.Object)) error {
	held, err := lock.AcquireConfig("plugin config write", "")
	if err != nil {
		return err
	}
	defer held.Release()
	s, err := LoadSettings(path, log)
	if err != nil {
		return err
	}
	mutate(s.PluginConfig)
	return s.save(path)
}
