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

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
)

var (
	agentList = &jsonc.Type{Kind: jsonc.List, Optional: true, Elem: &jsonc.Type{Kind: jsonc.String}}
	agentFile = &jsonc.Type{Kind: jsonc.Struct, Name: "AgentSettingsFile", Fields: []jsonc.Field{
		{Name: "enabled", Type: agentList}, {Name: "disabled", Type: agentList},
	}}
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
	v, err := jsonc.Decode(text, agentFile)
	if err != nil {
		return nil, false, err
	}
	file := v.(*jsonc.Object)
	list := func(name string) (ids []any, set bool) {
		v, _ := file.Get(name)
		ids, set = v.([]any)
		return ids, set
	}
	on, allowList := list("enabled")
	off, _ := list("disabled")
	for _, id := range model.AllAgents {
		if allowList && !slices.Contains(on, any(string(id))) || !allowList && slices.Contains(off, any(string(id))) {
			disabled = append(disabled, id)
		}
	}
	return disabled, true, nil
}
