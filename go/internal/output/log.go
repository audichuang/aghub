package output

import (
	"fmt"
	"io"
)

// Log is the Rust CLI's stderr logger: commentary is "# "-prefixed and printed
// under -v only, warnings always. The zero value discards both.
type Log struct {
	W       io.Writer
	Verbose bool
}

func (l Log) Debugf(format string, args ...any) {
	if l.W != nil && l.Verbose {
		fmt.Fprintf(l.W, "# "+format+"\n", args...)
	}
}

func (l Log) Warnf(format string, args ...any) {
	if l.W != nil {
		fmt.Fprintf(l.W, "warning: "+format+"\n", args...)
	}
}
