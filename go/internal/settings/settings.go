// Package settings reads which agents the user manages.
package settings

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"syscall"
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
	path := paths.Join(paths.AppDataDir(), "agents.json")
	text, err := os.ReadFile(path)
	if err != nil && runtime.GOOS == "windows" {
		// Rust cannot open a directory at all (ERROR_ACCESS_DENIED); Go opens it
		// and fails on the read with something else.
		if info, statErr := os.Stat(path); statErr == nil && info.IsDir() {
			err = syscall.Errno(5)
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errors.New(model.IOMessage(err))
	}
	if !utf8.Valid(text) {
		return nil, false, errors.New("stream did not contain valid UTF-8")
	}
	file, err := parseAgentFile(text)
	if err != nil {
		return nil, false, err
	}
	for _, id := range model.AllAgents {
		switch {
		case file.enabled != nil:
			if !slices.Contains(*file.enabled, string(id)) {
				disabled = append(disabled, id)
			}
		case file.disabled != nil:
			if slices.Contains(*file.disabled, string(id)) {
				disabled = append(disabled, id)
			}
		}
	}
	return disabled, true, nil
}
