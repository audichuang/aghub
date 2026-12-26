package skill

import (
	"errors"
	"slices"
	"strings"
)

// Path is a validated repo-relative POSIX skill folder path ("" is the root
// skill): the only shape allowed to reach a fetch or install join.
type Path string

// Why ParsePath refused.
var (
	ErrAbsolutePath    = errors.New("absolute path")
	ErrParentTraversal = errors.New("path escapes with '..'")
)

// ParsePath validates input, reading backslashes as "/", on every platform.
func ParsePath(input string) (Path, error) {
	norm := strings.ReplaceAll(input, `\`, "/")
	if strings.HasPrefix(norm, "/") || len(norm) > 1 && norm[1] == ':' {
		return "", ErrAbsolutePath
	}
	if slices.Contains(strings.Split(norm, "/"), "..") {
		return "", ErrParentTraversal
	}
	return Path(norm), nil
}

// ResolveUnder joins the path under root; the root skill is root itself.
func (p Path) ResolveUnder(root string) string {
	if p == "" {
		return root
	}
	return join(root, string(p))
}
