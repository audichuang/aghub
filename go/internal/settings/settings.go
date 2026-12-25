// Package settings reads and stores which agents the user manages.
package settings

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

var (
	agentList = &jsonc.Type{Kind: jsonc.List, Optional: true, Elem: &jsonc.Type{Kind: jsonc.String}}
	agentFile = &jsonc.Type{Kind: jsonc.Struct, Name: "AgentSettingsFile", Fields: []jsonc.Field{
		{Name: "enabled", Type: agentList}, {Name: "disabled", Type: agentList},
	}}
)

// writing keeps two requests off the one temp file; like Rust, a write does not
// take the mutation lock.
var writing sync.Mutex

// WriteDisabled stores the selection as the allow-list of every other agent, by
// a temp file and a rename: a half-written file would read as "manage
// everything".
func WriteDisabled(disabled []string) error {
	on := []string{}
	for _, id := range model.AllAgents {
		if !slices.Contains(disabled, string(id)) {
			on = append(on, string(id))
		}
	}
	slices.Sort(on)
	dir := paths.AppDataDir()
	if err := lock.MkdirAll(dir); err != nil {
		return err
	}
	text, err := output.Marshal(struct {
		Enabled []string `json:"enabled"`
	}{on})
	if err != nil {
		return err
	}
	writing.Lock()
	defer writing.Unlock()
	path := paths.Join(dir, "agents.json")
	if err := os.WriteFile(path+".tmp", text, 0o666); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// ReadDisabled returns the agents that are off in <app data>/agents.json.
// configured is false when nobody has chosen yet (every agent is managed).
//
// The file is an allow-list ("enabled"), so an agent it predates is off; a
// v2.34.0 file stored the complement ("disabled").
func ReadDisabled() (disabled []model.AgentType, configured bool, err error) {
	path := paths.Join(paths.AppDataDir(), "agents.json")
	text, err := paths.ReadFile(path)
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
