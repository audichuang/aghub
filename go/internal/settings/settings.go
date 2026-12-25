// Package settings reads and stores which agents the user manages.
package settings

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/atomicfile"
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

// SetDisabled stores a whole selection: every agent not in disabled is managed.
func SetDisabled(disabled []string) error {
	held, err := guard()
	if err != nil {
		return err
	}
	defer held.Release()
	return write(func(id model.AgentType) bool { return !slices.Contains(disabled, string(id)) })
}

// SetManaged turns the named agents on or off, keeping every other choice.
func SetManaged(named []model.AgentType, managed bool) error {
	held, err := guard()
	if err != nil {
		return err
	}
	defer held.Release()
	disabled, _, err := ReadDisabled()
	if err != nil {
		return err
	}
	return write(func(id model.AgentType) bool {
		if slices.Contains(named, id) {
			return managed
		}
		return !slices.Contains(disabled, id)
	})
}

// guard, unlike Rust, lets one writer in at a time: of processes run together,
// each would otherwise drop the others' changes after all reported success.
func guard() (*lock.Guard, error) {
	held, err := lock.AcquireOptional("set managed agents", lock.Global)
	if err != nil {
		return nil, lock.Coded(err)
	}
	return held, nil
}

// write stores the allow-list. A half-written file would read as "manage
// everything". Unlike Rust, a symlinked agents.json stays a link and a private
// one keeps its mode.
func write(managed func(model.AgentType) bool) error {
	on := []string{}
	for _, id := range model.AllAgents {
		if managed(id) {
			on = append(on, string(id))
		}
	}
	slices.Sort(on)
	text, err := output.Marshal(struct {
		Enabled []string `json:"enabled"`
	}{on})
	if err != nil {
		return err
	}
	dir := paths.AppDataDir()
	if err := lock.MkdirAll(dir); err != nil {
		return errors.New(model.IOMessage(err))
	}
	path := paths.Join(dir, "agents.json")
	info, _ := os.Stat(path)
	// Also for a link the temporary file comes first: like Rust, a data directory
	// that takes none refuses the write.
	throughLink := errors.New("")
	err = atomicfile.Replace(path, text, info, 0o666, func(string) error {
		if link, err := os.Lstat(path); err != nil || link.Mode()&fs.ModeSymlink == 0 || atomicfile.WriteTarget(path, text, 0o666) != nil {
			return nil // a link that leads nowhere writable is replaced, as in Rust
		}
		return throughLink
	})
	if err != nil && err != throughLink {
		return errors.New(model.IOMessage(err))
	}
	return nil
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
