package format

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/atomicfile"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// ReadFile is Rust's fs::read_to_string: "" and fs.ErrNotExist for a missing
// file, every other failure as an I/O error.
func ReadFile(path string) (string, error) {
	content, err := paths.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", fs.ErrNotExist
	case heldByAnother(err):
		// Rust names no file, but the user can only fix this one by knowing which.
		return "", &model.Error{Code: model.CodeIO, Message: "IO error: " + path + ": " + model.IOMessage(err)}
	case err != nil:
		return "", model.IOError(err)
	case !utf8.Valid(content):
		return "", model.IOError(errors.New("stream did not contain valid UTF-8"))
	}
	return string(content), nil
}

// ERROR_SHARING_VIOLATION and ERROR_LOCK_VIOLATION; elsewhere 32 is EPIPE.
func heldByAnother(err error) bool {
	return runtime.GOOS == "windows" && (errors.Is(err, syscall.Errno(32)) || errors.Is(err, syscall.Errno(33)))
}

// Load reads the servers of a config file; a missing file holds none.
func Load(d *agents.Dialect, path string) ([]model.McpServer, error) {
	content, err := ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(d, content)
}

// Save writes servers into the config file behind path, atomically unless the
// file has other hard links.
func Save(d *agents.Dialect, path string, servers []model.McpServer) error {
	backing, err := BackingPath(path)
	if err != nil {
		return err
	}
	original, err := ReadFile(backing)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	content, err := Serialize(d, servers, original)
	if err != nil {
		return err
	}
	info, err := os.Stat(backing)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		info = nil
	case err != nil:
		return model.IOError(err)
	case runtime.GOOS != "windows" && atomicfile.HardLinked(backing, info): // Rust checks on unix only
		// A rename would split the link, so this rewrites in place.
		if err := atomicfile.WriteFile(backing, []byte(content), 0o666); err != nil {
			return model.IOError(err)
		}
		return nil
	case info.Mode().Perm()&0o222 == 0:
		return model.IOError(errors.New("MCP backing is read-only"))
	}
	// Rust works on the canonical path, so a failed temp file is named as one.
	return Replace(lock.Verbatim(backing), content, info, nil, true)
}

// Replace renames a new file holding content over path (see atomicfile.Replace).
// check runs just before the rename. named is for the writers that use the
// tempfile crate in Rust, whose failed create or write names the temp file.
func Replace(path, content string, keep fs.FileInfo, check func() error, named bool) error {
	var refused error
	err := atomicfile.Replace(path, []byte(content), keep, 0o666, func(string) error {
		if check != nil {
			refused = check()
		}
		return refused
	})
	var temp *atomicfile.TempError
	switch {
	case err == nil:
		return nil
	case refused != nil:
		return refused
	}
	failed := model.IOError(err)
	if named && errors.As(err, &temp) {
		failed.Message += " at path " + jsonc.Quote(temp.Name)
	}
	return failed
}

// BackingPath is the file a write to path must replace: a symlink is followed,
// a dangling one is an error. It creates the parent directory.
func BackingPath(path string) (string, error) {
	parent := filepath.Dir(path)
	if err := lock.MkdirAll(parent); err != nil {
		return "", model.IOError(err)
	}
	resolved, err := lock.Canonicalize(path)
	if err == nil {
		return resolved, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", model.IOError(err)
	}
	switch _, lstat := os.Lstat(path); {
	case lstat == nil:
		return "", model.IOError(err)
	case !errors.Is(lstat, fs.ErrNotExist):
		return "", model.IOError(lstat)
	}
	dir, err := lock.Canonicalize(parent)
	if err != nil {
		return "", model.IOError(err)
	}
	return dir + string(os.PathSeparator) + filepath.Base(path), nil
}

// Fit is how completely a dialect can hold a server.
type Fit int

const (
	Exact       Fit = iota // written and read back unchanged
	Lossy                  // some field has no place in the dialect
	Unsupported            // refused, dropped, or its on/off state flipped
)

// FitOf round-trips the real server through the agent's serializer and parser.
func FitOf(d *agents.Descriptor, server model.McpServer) Fit {
	advertised := d.MCPRemote
	if server.Transport.Type == model.Stdio {
		advertised = d.MCPStdio
	}
	if !advertised || d.MCP == nil {
		return Unsupported
	}
	probe := server
	probe.Name = "aghub-transport-probe"
	written, err := Serialize(d.MCP, []model.McpServer{probe}, "")
	if err != nil {
		return Unsupported
	}
	reparsed, err := Parse(d.MCP, written)
	if err != nil {
		return Unsupported
	}
	i := slices.IndexFunc(reparsed, func(s model.McpServer) bool { return s.Name == probe.Name })
	if i < 0 || reparsed[i].Enabled != probe.Enabled {
		return Unsupported
	}
	// An absent map and an empty one are the same configuration.
	a, b := reparsed[i].Transport, probe.Transport
	if a.Type == b.Type && a.Command == b.Command && a.URL == b.URL && slices.Equal(a.Args, b.Args) &&
		maps.Equal(a.Env, b.Env) && maps.Equal(a.Headers, b.Headers) && equalSeconds(a.Timeout, b.Timeout) {
		return Exact
	}
	return Lossy
}

func equalSeconds(a, b *uint64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// Equal is Rust's equality of two loaded servers: unlike FitOf it tells an
// absent map from an empty one.
func Equal(a, b model.McpServer) bool {
	x, y := a.Transport, b.Transport
	return a.Name == b.Name && a.Enabled == b.Enabled && equalSeconds(a.Timeout, b.Timeout) &&
		x.Type == y.Type && x.Command == y.Command && x.URL == y.URL && slices.Equal(x.Args, y.Args) &&
		(x.Env == nil) == (y.Env == nil) && maps.Equal(x.Env, y.Env) &&
		(x.Headers == nil) == (y.Headers == nil) && maps.Equal(x.Headers, y.Headers) &&
		equalSeconds(x.Timeout, y.Timeout)
}
