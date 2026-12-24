// Package settings reads which agents the user manages.
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
)

// ReadDisabled returns the agents that are off in <app data>/agents.json.
// configured is false when nobody has chosen yet (every agent is managed).
//
// The file is an allow-list ("enabled"), so an agent it predates is off; a
// v2.34.0 file stored the complement ("disabled").
func ReadDisabled() (disabled []model.AgentType, configured bool, err error) {
	text, err := os.ReadFile(paths.Join(paths.AppDataDir(), "agents.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errors.New(model.IOMessage(err))
	}
	if !utf8.Valid(text) {
		return nil, false, errors.New("stream did not contain valid UTF-8")
	}
	var file struct {
		Enabled  *[]string `json:"enabled"`
		Disabled *[]string `json:"disabled"`
	}
	if !bytes.HasPrefix(bytes.TrimLeft(text, " \t\r\n"), []byte("{")) {
		return nil, false, errors.New("invalid type: expected struct AgentSettingsFile")
	}
	if err := json.Unmarshal(text, &file); err != nil {
		return nil, false, err
	}
	for _, id := range model.AllAgents {
		switch {
		case file.Enabled != nil:
			if !slices.Contains(*file.Enabled, string(id)) {
				disabled = append(disabled, id)
			}
		case file.Disabled != nil:
			if slices.Contains(*file.Disabled, string(id)) {
				disabled = append(disabled, id)
			}
		}
	}
	return disabled, true, nil
}
