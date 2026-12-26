package remote

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
)

// DirectoryEntry is a folder of a machine.
type DirectoryEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// DirectoryListing is what is in a folder of a machine: ".." first, then its
// folders by name.
type DirectoryListing struct {
	Path    string           `json:"path"`
	Entries []DirectoryEntry `json:"entries"`
}

// ListDirectories lists the folders in dir on the machine; "" and "~" are its
// home.
func ListDirectories(ctx context.Context, c Connection, dir string) (DirectoryListing, error) {
	if dir == "" || dir == "~" {
		dir = "~/"
	}
	// The names end with a NUL: they may hold anything else.
	r := c.ssh(ctx, "dir="+shellPath(dir)+`
if [ ! -d "$dir" ]; then printf 'not a directory: %s\n' "$dir" >&2; exit 2; fi
cd -- "$dir" || exit 2
here="$(pwd -P && echo .)" || exit 2 # $() would eat a newline ending the name
here="${here%$'\n'.}"
printf '\0PWD\t%s\0' "$here"
find "$here" -mindepth 1 -maxdepth 1 -type d -print0 2>/dev/null
exit 0`, nil)
	switch {
	case r.unreachable():
		return DirectoryListing{}, unreachable(r.detail("ssh"))
	case r.code != 0:
		return DirectoryListing{}, failed("remoteDirectoryFailed", r.detail("the remote directory list"))
	}
	l, ok := parseDirectories(r.stdout)
	if !ok {
		return DirectoryListing{}, failed("remoteDirectoryFailed", "the remote directory output did not include the folder")
	}
	return l, nil
}

func parseDirectories(out string) (l DirectoryListing, ok bool) {
	l.Entries = []DirectoryEntry{}
	for record := range strings.SplitSeq(out, "\x00") {
		if here, found := strings.CutPrefix(record, "PWD\t"); found {
			l.Path = here
			continue
		}
		// Before the folder comes what the login profile prints.
		if l.Path != "" && strings.HasPrefix(record, "/") {
			l.Entries = append(l.Entries, DirectoryEntry{Name: path.Base(record), Path: record})
		}
	}
	slices.SortFunc(l.Entries, func(a, b DirectoryEntry) int { return cmp.Compare(a.Name, b.Name) })
	if parent := path.Dir(l.Path); parent != l.Path {
		l.Entries = slices.Insert(l.Entries, 0, DirectoryEntry{Name: "..", Path: parent})
	}
	return l, strings.HasPrefix(l.Path, "/")
}
