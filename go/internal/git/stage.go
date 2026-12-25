package git

import (
	"bytes"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/model"
)

// StagedEntryMode is the git tree entry mode as relevant to staging.
type StagedEntryMode int

const (
	Regular    StagedEntryMode = iota // 100644
	Executable                        // 100755
	Symlink                           // 120000, bytes are the link target
	Gitlink                           // 160000, never written
)

// StagedEntry is one fetched tree entry, path relative to the repo root.
type StagedEntry struct {
	Path  string
	Bytes []byte
	Mode  StagedEntryMode
}

// StageErrorKind mirrors the variants of the Rust StageError.
type StageErrorKind int

const (
	UnsafePath StageErrorKind = iota
	SymlinkEscapes
	SymlinkAbsolute
	SymlinkSelf
	SymlinkCycle
	Collision
	SymlinkUnsupported
	StageIO
)

var stageMessages = [...]string{
	"unsafe or escaping entry path",
	"symlink target escapes its selected root",
	"symlink target is absolute",
	"symlink target is self-referential",
	"symlink cycle detected",
	"destination already exists",
	"symlink not supported on this platform",
	"IO error",
}

// StageError is returned by StageTreeEntries.
type StageError struct {
	Kind   StageErrorKind
	Detail string
}

func (e *StageError) Error() string { return stageMessages[e.Kind] + ": " + e.Detail }

func stageErr(kind StageErrorKind, detail string) error { return &StageError{kind, detail} }

// StageTreeEntries writes entries into the private staging dir dest, byte
// identical to a clone. Everything is validated before the first write; on error
// the caller discards dest.
func StageTreeEntries(entries []StagedEntry, selectionRoots []string, dest string) error {
	return stageEntries(entries, nil, selectionRoots, dest)
}

// stageEntries is StageTreeEntries where a file entry named in files takes its
// content from that file instead of Bytes.
func stageEntries(entries []StagedEntry, files map[string]string, selectionRoots []string, dest string) error {
	if err := validateBeforeWrite(entries, selectionRoots, dest); err != nil {
		return err
	}
	if err := os.MkdirAll(dest, 0o777); err != nil {
		return stageErr(StageIO, model.IOMessage(err))
	}
	for _, e := range entries {
		if e.Mode == Gitlink {
			continue
		}
		if err := stageOne(e, files[e.Path], dest); err != nil {
			return err
		}
	}
	return nil
}

func validateBeforeWrite(entries []StagedEntry, selectionRoots []string, dest string) error {
	var roots []string
	for _, root := range selectionRoots {
		if root != "" {
			if _, err := validateEntryPath(root); err != nil {
				return err
			}
		}
		roots = append(roots, root)
	}
	paths := map[string]bool{}
	links := map[string]string{}
	for _, e := range entries {
		if e.Mode == Gitlink {
			continue
		}
		rel, err := validateEntryPath(e.Path)
		if err != nil {
			return err
		}
		if paths[rel] || pathExists(filepath.Join(dest, rel)) {
			return stageErr(Collision, e.Path)
		}
		paths[rel] = true
		// The owning root is the longest one containing the entry.
		root, owned := "", false
		for _, r := range roots {
			if pathIsInRoot(rel, r) && (!owned || len(r) > len(root)) {
				root, owned = r, true
			}
		}
		if !owned {
			return stageErr(UnsafePath, e.Path)
		}
		if e.Mode != Symlink {
			continue
		}
		target, err := resolveSymlinkTarget(rel, e.Bytes, e.Path)
		switch {
		case err != nil:
			return err
		case !pathIsInRoot(target, root):
			return stageErr(SymlinkEscapes, e.Path)
		case target == rel:
			return stageErr(SymlinkSelf, e.Path)
		case target == "" || strings.HasPrefix(rel, target+"/"):
			return stageErr(SymlinkCycle, e.Path)
		}
		links[rel] = target
	}
	return validateSymlinkGraph(links)
}

func pathIsInRoot(path, root string) bool {
	return root == "" || path == root || strings.HasPrefix(path, root+"/")
}

func validateSymlinkGraph(links map[string]string) error {
	for _, start := range slices.Sorted(maps.Keys(links)) {
		path := start
		seen := map[string]bool{}
		for {
			link, suffix, ok := firstLinkInPath(path, links)
			if !ok {
				break
			}
			if seen[link] {
				return stageErr(SymlinkCycle, start)
			}
			seen[link] = true
			switch target := links[link]; {
			case suffix == "":
				path = target
			case target == "":
				path = suffix
			default:
				path = target + "/" + suffix
			}
		}
	}
	return nil
}

// firstLinkInPath is the shortest link that is path or one of its ancestors.
func firstLinkInPath(path string, links map[string]string) (link, suffix string, ok bool) {
	for i := 0; i <= len(path); i++ {
		if i == len(path) || path[i] == '/' {
			if _, found := links[path[:i]]; found {
				return path[:i], strings.TrimPrefix(path[i:], "/"), true
			}
		}
	}
	return "", "", false
}

func stageOne(e StagedEntry, file, dest string) error {
	rel, err := validateEntryPath(e.Path)
	if err != nil {
		return err
	}
	target := filepath.Join(dest, rel)
	if pathExists(target) {
		return stageErr(Collision, e.Path)
	}
	// Rust refuses links off unix.
	if e.Mode == Symlink && runtime.GOOS == "windows" {
		if err := os.MkdirAll(filepath.Dir(target), 0o777); err != nil {
			return stageErr(StageIO, model.IOMessage(err))
		}
		return stageErr(SymlinkUnsupported, e.Path)
	}
	if err = os.MkdirAll(filepath.Dir(target), 0o777); err == nil {
		switch e.Mode {
		case Symlink:
			err = os.Symlink(string(e.Bytes), target)
		case Executable:
			if err = writeEntry(target, e.Bytes, file); err == nil {
				err = os.Chmod(target, 0o755)
			}
		default:
			err = writeEntry(target, e.Bytes, file)
		}
	}
	if err != nil {
		return stageErr(StageIO, model.IOMessage(err))
	}
	return nil
}

// writeEntry is os.WriteFile from data, or from file when one is named.
func writeEntry(target string, data []byte, file string) error {
	if file == "" {
		return os.WriteFile(target, data, 0o666)
	}
	src, err := os.Open(file)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o666)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	return err
}

// IsValidEntryPath reports whether StageTreeEntries accepts path.
func IsValidEntryPath(path string) bool {
	_, err := validateEntryPath(path)
	return err == nil
}

// validateEntryPath rejects absolute, empty and '.'/'..' components and unsafe
// names; it returns the path unchanged.
func validateEntryPath(path string) (string, error) {
	for _, part := range strings.Split(path, "/") {
		if !IsSafeTreeEntryName([]byte(part)) {
			return "", stageErr(UnsafePath, path)
		}
	}
	return path, nil
}

func pathExists(p string) bool {
	// Lstat: a broken symlink counts, so it is never overwritten.
	_, err := os.Lstat(p)
	return err == nil
}

// resolveSymlinkTarget resolves target lexically against the link's parent.
func resolveSymlinkTarget(linkRel string, target []byte, entryPath string) (string, error) {
	if bytes.HasPrefix(target, []byte("/")) {
		return "", stageErr(SymlinkAbsolute, entryPath)
	}
	if !utf8.Valid(target) {
		return "", stageErr(SymlinkEscapes, entryPath)
	}
	stack := strings.Split(linkRel, "/")
	stack = stack[:len(stack)-1]
	for _, c := range strings.Split(string(target), "/") {
		switch c {
		case "", ".":
		case "..":
			if len(stack) == 0 {
				return "", stageErr(SymlinkEscapes, entryPath)
			}
			stack = stack[:len(stack)-1]
		default:
			stack = append(stack, c)
		}
	}
	return strings.Join(stack, "/"), nil
}
