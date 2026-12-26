package inference

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/atomicfile"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
)

func ioError(err error) error { return fmt.Errorf("IO error: %s", model.IOMessage(err)) }

// readText is fs::read_to_string; a missing file is not an error.
func readText(path string) (content string, found bool, err error) {
	content, err = paths.ReadText(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", false, nil
	case err != nil:
		return "", false, ioError(err)
	}
	return content, true, nil
}

// readJSON is readText without the byte order mark, which writeJSON keeps.
func readJSON(path string) (content string, found bool, err error) {
	content, found, err = readText(path)
	_, content = jsonc.CutMark(content)
	return content, found, err
}

// marked is content with the byte order mark of the file it replaces.
func marked(path, content string) (string, error) {
	old, _, err := readText(path)
	mark, _ := jsonc.CutMark(old)
	return mark + content, err
}

func writeJSON(path, content string) error {
	content, err := marked(path, content)
	if err != nil {
		return err
	}
	return writeText(path, content)
}

// makeParent is create_dir_all(path.parent()). The parent is cut off as
// written: cleaning it could name another directory behind a symlink.
func makeParent(path string) error {
	parent, _ := filepath.Split(path)
	if trimmed := strings.TrimRight(parent, string(os.PathSeparator)); trimmed != "" {
		parent = trimmed
	}
	if err := paths.MkdirAll(parent); err != nil {
		return ioError(err)
	}
	return nil
}

// writeOp names a write of a provider or of an agent's config in the error of a
// busy mutation lock. The lock is held from before the first read, so that
// neither another aghub process nor its MCP writer, which has the same files,
// loses a change.
const writeOp = "inference provider write"

// writeText is where the Rust adapters use fs::write, which truncates first;
// here a crash or a full disk leaves the old config whole.
func writeText(path, content string) error {
	if err := atomicfile.WriteFile(path, []byte(content), 0o666); err != nil {
		if errors.Is(err, atomicfile.ErrHeld) {
			return fmt.Errorf("IO error: %w", err)
		}
		return ioError(err)
	}
	return nil
}

// join is PathBuf::join.
var join = paths.Join

// underHome is dirs::home_dir().join(elem).
func underHome(elem ...string) (string, error) {
	dir := paths.Home()
	if dir == "" {
		return "", errors.New("IO error: home directory not found")
	}
	for _, e := range elem {
		dir = paths.Join(dir, e)
	}
	return dir, nil
}

// baseDir is $env, set or empty, else fallback under the home directory.
func baseDir(env, fallback string) (string, error) {
	if dir, ok := os.LookupEnv(env); ok {
		return dir, nil
	}
	return underHome(fallback)
}

func invalidConfig(agentID, path, message string) error {
	return &FileError{"provider config", agentID, path, message}
}

func invalidCredentialStore(agentID, path, message string) error {
	return &FileError{"credential store", agentID, path, message}
}

func notFound(what string) error { return fmt.Errorf("provider not found: %s", what) }

var errEmptyAgentProviderID = errors.New("agent provider id cannot be empty")

// cleanAgentID trims an agent-local provider id.
func cleanAgentID(id string) (string, error) {
	if id = strings.TrimSpace(id); id == "" {
		return "", errEmptyAgentProviderID
	}
	return id, nil
}

// cleanRouteID also drops trailing slashes, as Codex and OpenCode ids do.
func cleanRouteID(id string) (string, error) {
	if id = strings.TrimRight(strings.TrimSpace(id), "/"); id == "" {
		return "", errEmptyAgentProviderID
	}
	return id, nil
}

func ptr[T any](v T) *T { return &v }

// envRef is $name when it is set to UTF-8 text.
func envRef(name string) (string, bool) {
	value, ok := os.LookupEnv(name)
	return value, ok && utf8.ValidString(value)
}
