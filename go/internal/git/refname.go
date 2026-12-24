package git

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// checkRefName validates a possibly partial ref name with gix's rules and texts.
func checkRefName(name string) error {
	const (
		dotStart = "Reference name cannot start with a dot"
		lock     = "Reference name cannot end with '.lock'"
	)
	switch {
	case name == "":
		return errors.New("Reference name cannot be empty")
	case strings.HasSuffix(name, "/"):
		return errors.New("Reference name cannot end with a slash")
	case strings.HasPrefix(name, "/"):
		return errors.New("Reference name cannot start with a slash")
	}
	var previous byte
	slash := 0
	for i := range len(name) {
		c := name[i]
		switch {
		case c < 0x20 || c == 0x7f || strings.IndexByte("\\^:[? ~", c) >= 0:
			return errors.New("Reference name contains invalid byte: \"" + escapeByte(c) + "\"")
		case c == '*':
			return errors.New("Reference name cannot contain '*'")
		case c == '.' && previous == '.':
			return errors.New("Reference name cannot contain repeated dots")
		case c == '.' && previous == '/':
			return errors.New(dotStart)
		case c == '{' && previous == '@':
			return errors.New("Reference name cannot contain '@{'")
		case c == '/' && previous == '/':
			return errors.New("Reference name cannot contain repeated slashes")
		case c == '/':
			if strings.HasSuffix(name[slash:i], ".lock") {
				return errors.New(lock)
			}
			slash = i
		}
		previous = c
	}
	switch {
	// Past the first byte: a lone ".lock" is reported for its dot.
	case strings.HasSuffix(name[slash+1:], ".lock"):
		return errors.New(lock)
	case name[0] == '.':
		return errors.New(dotStart)
	case previous == '.':
		return errors.New("Reference name cannot end with a dot")
	case name == "@":
		return errors.New("Reference name is reserved and cannot be used: \"@\"")
	}
	return nil
}

func escapeByte(c byte) string {
	switch c {
	case 0:
		return "\\0"
	case '\t':
		return "\\t"
	case '\n':
		return "\\n"
	case '\r':
		return "\\r"
	case '\\':
		return "\\\\"
	}
	if c < 0x20 || c == 0x7f {
		return fmt.Sprintf("\\x%02x", c)
	}
	return string(c)
}

// findRemoteRef resolves a validated name to the one full ref the remote
// advertises for it, as gix's clone does: exact, then branch, then tag, then
// git's other expansions. git clone --branch knows only branches and tags and
// cannot tell refs/tags/x from a branch x.
func findRemoteRef(ctx context.Context, r remote, name string, shallow bool) (string, error) {
	refs, err := lsRemote(ctx, r)
	if err != nil {
		return "", err
	}
	return selectFullName(refs, name, shallow)
}

func selectFullName(refs []Ref, name string, shallow bool) (string, error) {
	// The name doubles as a refspec there, where '+' forces and '@' is HEAD.
	spec := strings.TrimPrefix(name, "+")
	if spec == "" || spec == "@" {
		spec = "HEAD"
	}
	var matched, visible []string
	for _, ref := range refs {
		match := specMatches(spec, ref.Name)
		if match {
			matched = append(matched, ref.Name)
		}
		// A shallow clone maps only what the name matches, a full one also
		// every branch and tag.
		if match || !shallow && (strings.HasPrefix(ref.Name, "refs/heads/") || strings.HasPrefix(ref.Name, "refs/tags/")) {
			visible = append(visible, ref.Name)
		}
	}
	exact := []string{name}
	if !strings.HasPrefix(name, "refs/") {
		exact = append(exact, "refs/heads/"+name, "refs/tags/"+name)
	}
	for _, full := range exact {
		if slices.Contains(visible, full) {
			return full, nil
		}
	}
	switch len(matched) {
	case 0:
		return "", fmt.Errorf("The remote didn't have any ref that matched '%s'", name)
	case 1:
		return matched[0], nil
	}
	return "", fmt.Errorf("The remote has %d refs for '%s', try to use a specific name: %s, input=\"%s\"",
		len(matched), name, strings.Join(matched, ", "), name)
}

func specMatches(spec, full string) bool {
	if strings.HasPrefix(spec, "refs/") {
		return spec == full
	}
	// A full object id is never looked up by name.
	return !isSHA(spec) && slices.Contains([]string{
		spec, "refs/" + spec, "refs/tags/" + spec, "refs/heads/" + spec,
		"refs/remotes/" + spec, "refs/remotes/" + spec + "/HEAD",
	}, full)
}

// fetchedCommit peels FETCH_HEAD to a commit.
func fetchedCommit(gitDir string) (string, error) {
	oid, err := revParse(gitDir, "FETCH_HEAD^{commit}")
	if err == nil {
		return oid, nil
	}
	git := func(args ...string) string {
		out, _ := run(plumbing(context.Background(), remote{}, append([]string{"--git-dir=" + gitDir}, args...)...), nil)
		return strings.TrimSpace(string(out))
	}
	if kind := git("cat-file", "-t", "FETCH_HEAD^{}"); kind == "tree" || kind == "blob" {
		return "", fmt.Errorf("Last encountered object %s was %s while trying to peel to commit",
			git("rev-parse", "--short", "FETCH_HEAD^{}"), kind)
	}
	return "", err
}
