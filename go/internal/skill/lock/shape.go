package lock

import "github.com/audichuang/aghub/go/internal/settings"

// The Rust lock types, only to word why a file could not be read.

func required(name string, kind settings.Kind) settings.Field {
	return settings.Field{Name: name, Shape: settings.Shape{Kind: kind}}
}

func optional(name string, kind settings.Kind) settings.Field {
	return settings.Field{Name: name, Shape: settings.Shape{Kind: kind, Optional: true}}
}

func lockShape(name string, entry settings.Shape, more ...settings.Field) settings.Shape {
	skills := settings.Field{Name: "skills", Shape: settings.Shape{Kind: settings.Map, Elem: &entry}}
	return settings.Shape{Kind: settings.Struct, Name: name,
		Fields: append([]settings.Field{required("version", settings.U32), skills}, more...)}
}

var globalShape = lockShape("SkillLockFile",
	settings.Shape{Kind: settings.Struct, Name: "SkillLockEntry", Fields: []settings.Field{
		required("source", settings.String), required("sourceType", settings.String),
		required("sourceUrl", settings.String), optional("ref", settings.String),
		optional("skillPath", settings.String), required("skillFolderHash", settings.String),
		optional("contentHash", settings.String), optional("refCommit", settings.String),
		required("installedAt", settings.String), required("updatedAt", settings.String),
		optional("pluginName", settings.String),
	}},
	settings.Field{Name: "dismissed", Shape: settings.Shape{Kind: settings.Struct, Optional: true,
		Name: "DismissedPrompts", Fields: []settings.Field{optional("findSkillsPrompt", settings.Bool)}}},
	optional("lastSelectedAgents", settings.Strings),
)

var localShape = lockShape("LocalSkillLockFile",
	settings.Shape{Kind: settings.Struct, Name: "LocalSkillLockEntry", Fields: []settings.Field{
		required("source", settings.String), optional("ref", settings.String),
		required("sourceType", settings.String), optional("skillPath", settings.String),
		required("computedHash", settings.String), optional("refCommit", settings.String),
		optional("sourceUrl", settings.String),
	}},
)

// explain replaces a decode failure with serde_json's account of it.
func explain[T any](data []byte, shape settings.Shape, decode func([]byte) (*T, error)) (*T, error) {
	file, err := decode(data)
	if err != nil {
		if worded := settings.Check(data, shape); worded != nil {
			err = worded
		}
	}
	return file, err
}
