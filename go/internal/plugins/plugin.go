// Package plugins manages Claude Code plugins. It ports crates/cc-plugins:
// lifecycle and marketplace operations go through the `claude` CLI, discovery
// and materialization are done here.
package plugins

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
)

// manifestCandidates are where a plugin manifest may live, in priority order.
var manifestCandidates = []string{".claude-plugin/plugin.json", ".plugin/plugin.json", "plugin.json"}

// ID is a plugin id, "name@source".
type ID struct{ Name, Source string }

func (id ID) String() string { return id.Name + "@" + id.Source }

// ParseID splits at the last "@".
func ParseID(s string) (ID, error) {
	at := strings.LastIndexByte(s, '@')
	if at < 0 {
		return ID{}, fmt.Errorf("Invalid plugin ID format. Expected 'name@source', got: %s", s)
	}
	name, source := s[:at], s[at+1:]
	if name == "" || source == "" {
		return ID{}, fmt.Errorf("Plugin ID name and source must be non-empty, got: %s", s)
	}
	return ID{name, source}, nil
}

// SourceKind is where an installed plugin came from.
type SourceKind int

const (
	OfficialRegistry SourceKind = iota
	ThirdParty
	Local
)

const officialMarketplace = "claude-plugins-official"

// Source is the source part of an installed plugin's id.
type Source struct {
	Kind  SourceKind
	Value string // the URL or path
}

// ParseSource classifies the source part of an id.
func ParseSource(s string) Source {
	switch {
	case s == officialMarketplace:
		return Source{Kind: OfficialRegistry, Value: s}
	case strings.HasPrefix(s, "http"):
		return Source{Kind: ThirdParty, Value: s}
	}
	return Source{Kind: Local, Value: s}
}

func (s Source) String() string { return s.Value }

// Truncate cuts s to max characters, the last one being an ellipsis.
func Truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-1]) + "…"
}

// ContextError is a failure with what was being attempted, one link of a chain.
type ContextError struct {
	Context string
	Cause   error
}

func (e *ContextError) Error() string { return e.Context + ": " + e.Cause.Error() }

// Unwrap returns the cause.
func (e *ContextError) Unwrap() error { return e.Cause }

func wrap(cause error, format string, args ...any) error {
	return &ContextError{fmt.Sprintf(format, args...), cause}
}

// osError words an OS error as the Rust CLI prints it.
func osError(err error) error { return errors.New(model.IOMessage(err)) }

// Log is where warnings and -v messages go. The zero value discards them.
type Log struct {
	W       io.Writer
	Verbose bool
}

// Warnf prints "warning: ...".
func (l Log) Warnf(format string, args ...any) {
	if l.W != nil {
		fmt.Fprintf(l.W, "warning: "+format+"\n", args...)
	}
}

// Debugf prints "# ..." under -v.
func (l Log) Debugf(format string, args ...any) {
	if l.W != nil && l.Verbose {
		fmt.Fprintf(l.W, "# "+format+"\n", args...)
	}
}
