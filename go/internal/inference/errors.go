package inference

import (
	"fmt"
	"strings"
)

// FileError is an agent file that does not parse. Its path is apart from the
// message so that a surface can leave it out.
type FileError struct{ What, Agent, Path, Message string }

func (e *FileError) Error() string {
	return fmt.Sprintf("invalid %s %s at %s: %s", e.Agent, e.What, e.Path, e.Message)
}

// Kind groups the errors of this package as the Rust build's variants do.
type Kind int

const (
	KindStore       Kind = iota // the database or a file
	KindInvalid                 // bad input or an unsupported operation
	KindExists                  // the name is taken
	KindNotFound                // no such provider or binding
	KindKeyring                 // the keyring refused
	KindUnavailable             // the keyring cannot be reached
)

// The messages are this package's own (Rust's Display texts), so their opening
// words name the variant.
var kindPrefixes = []struct {
	prefix string
	kind   Kind
}{
	{"provider latin name ", KindInvalid},
	{"provider API ", KindInvalid},
	{"model name cannot be empty", KindInvalid},
	{"agent provider id cannot be empty", KindInvalid},
	{"unsupported inference provider format: ", KindInvalid},
	{"provider already exists: ", KindExists},
	{"inference model already exists: ", KindExists},
	{"provider not found: ", KindNotFound},
	{"keyring error: ", KindKeyring},
	{"credential backend unavailable: ", KindUnavailable},
}

// KindOf classifies an error of this package.
func KindOf(err error) Kind {
	message := err.Error()
	for _, p := range kindPrefixes {
		if strings.HasPrefix(message, p.prefix) {
			return p.kind
		}
	}
	// "<agent> does not support <capability>"
	if agent, _, ok := strings.Cut(message, " does not support "); ok && !strings.Contains(agent, " ") {
		return KindInvalid
	}
	return KindStore
}
