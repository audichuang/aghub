package model

import (
	"bytes"
	"encoding/json"

	"github.com/audichuang/aghub/go/internal/serdeyaml"
)

// ResourceScope selects which config layers a command reads.
type ResourceScope int

const (
	GlobalOnly ResourceScope = iota
	ProjectOnly
	Both
)

// Label is the scope string JSON payloads carry.
func (s ResourceScope) Label() string {
	switch s {
	case ProjectOnly:
		return "project"
	case Both:
		return "both"
	}
	return "global"
}

// ConfigSource says which layer a loaded resource came from.
type ConfigSource string

const (
	SourceGlobal  ConfigSource = "global"
	SourceProject ConfigSource = "project"
)

// WriteScope is the single target of a mutation. An empty ProjectRoot means
// the global store.
type WriteScope struct {
	ProjectRoot string
}

// Kind is the config layer the scope writes.
func (s WriteScope) Kind() ResourceScope {
	if s.ProjectRoot == "" {
		return GlobalOnly
	}
	return ProjectOnly
}

// TransportType is the serialized tag of an McpTransport.
type TransportType string

const (
	Stdio          TransportType = "stdio"
	SSE            TransportType = "sse"
	StreamableHTTP TransportType = "streamable_http"
)

// DefaultRemoteTransport is the --transport default (the CLI spelling).
const DefaultRemoteTransport = "streamable-http"

// McpTransport is a tagged union: Command/Args/Env for stdio, URL/Headers for
// the remote kinds. A nil Env or Headers means absent.
type McpTransport struct {
	Type    TransportType
	Command string
	Args    []string
	Env     map[string]string
	URL     string
	Headers map[string]string
	Timeout *uint64 // seconds
}

// MarshalJSON writes the per-variant key order and null handling of the Rust
// enum.
func (t McpTransport) MarshalJSON() ([]byte, error) {
	if t.Type == Stdio {
		args := t.Args
		if args == nil {
			args = []string{}
		}
		return marshalPlain(struct {
			Type    TransportType     `json:"type"`
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
			Timeout *uint64           `json:"timeout,omitempty"`
		}{t.Type, t.Command, args, t.Env, t.Timeout})
	}
	return marshalPlain(struct {
		Type    TransportType     `json:"type"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
		Timeout *uint64           `json:"timeout,omitempty"`
	}{t.Type, t.URL, t.Headers, t.Timeout})
}

// marshalPlain is json.Marshal without HTML escaping, which an outer encoder's
// SetEscapeHTML(false) cannot undo. Every MarshalJSON must use it.
func marshalPlain(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return buf.Bytes(), err
}

// McpServer is one configured MCP server.
type McpServer struct {
	Name      string        `json:"name"`
	Enabled   bool          `json:"enabled"`
	Transport McpTransport  `json:"transport"`
	Timeout   *uint64       `json:"timeout,omitempty"`
	Source    *ConfigSource `json:"-"`
}

// Skill is one installed skill. Tools must be non-nil to serialize as [].
type Skill struct {
	Name          string        `json:"name"`
	Enabled       bool          `json:"enabled"`
	Description   *string       `json:"description"`
	Author        *string       `json:"author"`
	Version       *string       `json:"version"`
	Content       *string       `json:"-"`
	Tools         []string      `json:"tools"`
	SourcePath    *string       `json:"source_path,omitempty"`
	CanonicalPath *string       `json:"canonical_path,omitempty"`
	Source        *ConfigSource `json:"-"`
}

// SubAgent is one sub-agent definition.
type SubAgent struct {
	Name        string        `json:"name"`
	Description *string       `json:"description"`
	Instruction *string       `json:"-"`
	SourcePath  *string       `json:"source_path,omitempty"`
	Source      *ConfigSource `json:"-"`
	// ExtraFrontmatter is the mapping of frontmatter keys aghub does not model,
	// nil when there are none. Writers must carry it over: a rename, a transfer
	// or a save that rewrites sibling files would otherwise drop those keys.
	ExtraFrontmatter *serdeyaml.Node `json:"-"`
}
