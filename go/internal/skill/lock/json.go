package lock

import (
	"maps"
	"slices"
	"strconv"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
)

// The Rust lock types. They decide what a lock file may hold; the decoders
// below only pick up what jsonc.Decode has already checked.

func required(name string, kind jsonc.Kind) jsonc.Field {
	return jsonc.Field{Name: name, Type: &jsonc.Type{Kind: kind}}
}

func optional(name string, kind jsonc.Kind) jsonc.Field {
	return jsonc.Field{Name: name, Type: &jsonc.Type{Kind: kind, Optional: true}}
}

func lockType(name string, entry *jsonc.Type, more ...jsonc.Field) *jsonc.Type {
	skills := jsonc.Field{Name: "skills", Type: &jsonc.Type{Kind: jsonc.Map, Elem: entry}}
	return &jsonc.Type{Kind: jsonc.Struct, Flatten: true, Name: name,
		Fields: append([]jsonc.Field{required("version", jsonc.U32), skills}, more...)}
}

var (
	globalEntryType = &jsonc.Type{Kind: jsonc.Struct, Flatten: true, Name: "SkillLockEntry", Fields: []jsonc.Field{
		required("source", jsonc.String), required("sourceType", jsonc.String),
		required("sourceUrl", jsonc.String), optional("ref", jsonc.String),
		optional("skillPath", jsonc.String), required("skillFolderHash", jsonc.String),
		optional("contentHash", jsonc.String), optional("refCommit", jsonc.String),
		required("installedAt", jsonc.String), required("updatedAt", jsonc.String),
		optional("pluginName", jsonc.String),
	}}
	globalType = lockType("SkillLockFile", globalEntryType,
		jsonc.Field{Name: "dismissed", Type: &jsonc.Type{Kind: jsonc.Struct, Flatten: true, Optional: true,
			Name: "DismissedPrompts", Fields: []jsonc.Field{optional("findSkillsPrompt", jsonc.Bool)}}},
		jsonc.Field{Name: "lastSelectedAgents", Type: &jsonc.Type{Kind: jsonc.List, Optional: true,
			Elem: &jsonc.Type{Kind: jsonc.String}}},
	)
	localEntryType = &jsonc.Type{Kind: jsonc.Struct, Flatten: true, Name: "LocalSkillLockEntry", Fields: []jsonc.Field{
		required("source", jsonc.String), optional("ref", jsonc.String),
		required("sourceType", jsonc.String), optional("skillPath", jsonc.String),
		required("computedHash", jsonc.String), optional("refCommit", jsonc.String),
		optional("sourceUrl", jsonc.String),
	}}
	localType = lockType("LocalSkillLockFile", localEntryType)
)

// take removes a member and returns it, nil if absent or null. What is left of
// the object in the end is the entry's Extra.
func take[T any](o *jsonc.Object, name string) *T {
	v, _ := o.Get(name)
	o.Delete(name)
	if t, ok := v.(T); ok {
		return &t
	}
	return nil
}

func takeVersion(o *jsonc.Object) uint32 {
	n, _ := strconv.ParseUint(string(*take[jsonc.Number](o, "version")), 10, 32)
	return uint32(n)
}

func takeSkills[E any](o *jsonc.Object, decode func(*jsonc.Object) E) map[string]E {
	skills := *take[*jsonc.Object](o, "skills")
	out := map[string]E{}
	for name, entry := range skills.All() {
		out[name] = decode(entry.(*jsonc.Object))
	}
	return out
}

func extra(o *jsonc.Object) map[string]any { return maps.Collect(o.All()) }

// skillsObject writes the skills map in BTreeMap order.
func skillsObject[E any](skills map[string]E, object func(E) *jsonc.Object) *jsonc.Object {
	o := jsonc.NewObject()
	for _, name := range slices.Sorted(maps.Keys(skills)) {
		o.Set(name, object(skills[name]))
	}
	return o
}

func version(v uint32) jsonc.Number { return jsonc.Number(strconv.FormatUint(uint64(v), 10)) }

func setOptional(o *jsonc.Object, key string, value *string) {
	if value != nil {
		o.Set(key, *value)
	}
}

// flatten appends the unmodelled fields in BTreeMap (byte) order.
func flatten(o *jsonc.Object, extra map[string]any) {
	for _, k := range slices.Sorted(maps.Keys(extra)) {
		if _, ok := o.Get(k); !ok {
			o.Set(k, extra[k])
		}
	}
}

// encode writes a lock file: 2-space pretty plus a trailing newline.
func encode(o *jsonc.Object) []byte {
	text, err := output.Marshal(o)
	if err != nil {
		panic("lock: unsupported JSON value: " + err.Error()) // Extra holds decoded JSON
	}
	return append(text, '\n')
}
