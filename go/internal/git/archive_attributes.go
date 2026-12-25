package git

// Without a tree to compare with, the ZIP can only be trusted when no
// .gitattributes rule that rewrites or drops files can reach the selection.

import (
	"bytes"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type attrRule struct {
	dir     string // of the .gitattributes, "" is the root
	pattern []string
	rooted  bool // the pattern holds a "/", so it starts at dir
	attr    string
	line    string
}

var lfsPointer = []byte("version https://git-lfs.github.com/spec/")

// riskyAttr is the part of an attribute that makes git archive write other bytes
// than the blob, or none.
func riskyAttr(a string) string {
	name, value, _ := strings.Cut(a, "=")
	switch {
	case name == "export-ignore" || name == "export-subst" || name == "ident":
		return name
	case name == "eol" && value == "crlf", name == "filter" && value == "lfs":
		return name
	case name == "working-tree-encoding" && value != "":
		return name
	}
	return ""
}

func parseAttributes(dir string, content []byte) (rules []attrRule, macro string) {
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		var pattern, rest string
		if quoted, err := strconv.QuotedPrefix(line); err == nil && line[0] == '"' {
			pattern, _ = strconv.Unquote(quoted)
			rest = line[len(quoted):]
		} else if i := strings.IndexAny(line, " \t"); i > 0 {
			pattern, rest = line[:i], line[i:]
		} else {
			continue
		}
		for _, a := range strings.Fields(rest) {
			attr := riskyAttr(a)
			if attr == "" {
				continue
			}
			if strings.HasPrefix(pattern, "[attr]") {
				return nil, line
			}
			trimmed := strings.TrimSuffix(pattern, "/")
			rules = append(rules, attrRule{dir: dir, attr: attr, line: line,
				rooted: strings.Contains(trimmed, "/"), pattern: strings.Split(strings.TrimPrefix(trimmed, "/"), "/")})
		}
	}
	return rules, ""
}

// globMatch matches one path segment.
func globMatch(glob, name string) bool {
	var re strings.Builder
	re.WriteString("^")
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; c {
		case '*':
			re.WriteString(".*")
		case '?':
			re.WriteString(".")
		case '[':
			if end := strings.IndexByte(glob[i+1:], ']'); end > 0 {
				class := glob[i+1 : i+1+end]
				if class[0] == '!' {
					class = "^" + class[1:]
				}
				re.WriteString("[" + strings.ReplaceAll(class, `\`, `\\`) + "]")
				i += end + 1
				continue
			}
			re.WriteString(`\[`)
		case '\\':
			if i+1 < len(glob) {
				i++
			}
			re.WriteString(regexp.QuoteMeta(string(glob[i])))
		default:
			re.WriteString(regexp.QuoteMeta(string([]byte{c})))
		}
	}
	re.WriteString("$")
	matched, err := regexp.MatchString(re.String(), name)
	return err != nil || matched // an unreadable pattern counts as a match
}

// matchSegments matches a rooted pattern against a path; "**" spans any number
// of segments.
func matchSegments(pattern, segments []string) bool {
	if len(pattern) == 0 {
		return len(segments) == 0
	}
	if pattern[0] == "**" {
		for i := range len(segments) + 1 {
			if matchSegments(pattern[1:], segments[i:]) {
				return true
			}
		}
		return false
	}
	return len(segments) > 0 && globMatch(pattern[0], segments[0]) && matchSegments(pattern[1:], segments[1:])
}

func under(dir, path string) (string, bool) {
	if dir == "" {
		return path, true
	}
	return strings.CutPrefix(path, dir+"/")
}

// covers reports whether a content rule applies to the file at path.
func (r attrRule) covers(path string) bool {
	rel, ok := under(r.dir, path)
	if !ok {
		return false
	}
	segments := strings.Split(rel, "/")
	if r.rooted {
		return matchSegments(r.pattern, segments)
	}
	return globMatch(r.pattern[0], segments[len(segments)-1])
}

// mayDrop reports whether an export-ignore rule could have removed something in
// folder, which the ZIP cannot show. metadata is set instead for an unrooted
// ".git…" name, which a skill folder is unlikely to hold.
func (r attrRule) mayDrop(folder string) (drop, metadata bool) {
	name := r.pattern[len(r.pattern)-1]
	if !r.rooted {
		if _, inside := under(folder, r.dir); !inside && r.dir != folder {
			if _, above := under(r.dir, folder); !above {
				return false, false
			}
		}
		if strings.HasPrefix(name, ".git") {
			return false, true
		}
		return true, false
	}
	if _, inside := under(folder, r.dir); inside || r.dir == folder {
		return true, false
	}
	rel, ok := under(r.dir, folder)
	if !ok {
		return false, false
	}
	// Whether the pattern can still match below the folder.
	segments := strings.Split(rel, "/")
	for i, segment := range segments {
		if i >= len(r.pattern) {
			return false, false // matches an ancestor, so the folder would be gone
		}
		if r.pattern[i] == "**" {
			return true, false
		}
		if !globMatch(r.pattern[i], segment) {
			return false, false
		}
	}
	return len(r.pattern) > len(segments), false
}

func (a *Archive) warn(message string) {
	if a.Warn != nil {
		a.Warn(message)
	}
}

// hidden reads the .gitattributes files the ZIP may have left out: a repository
// can export-ignore them. One that cannot be read refuses the ZIP; github.com
// itself answers 404 for one that does not exist, so a blocked
// raw.githubusercontent.com matters only when there is one. Only those above the
// selected folders are asked for.
//
// shortcut: one left out from inside a skill folder by its own rule is missed;
// listing those needs the tree, which only the API or git have.
func (a *Archive) hidden(r *zipRepo, folders []string) (map[string][]byte, error) {
	found := map[string][]byte{}
	if r.raw == nil {
		return found, nil
	}
	dirs := []string{""}
	for _, f := range folders {
		for i := range len(f) {
			if f[i] == '/' {
				dirs = append(dirs, f[:i])
			}
		}
	}
	for _, dir := range slices.Compact(slices.Sorted(slices.Values(dirs))) {
		file := strings.TrimPrefix(dir+"/.gitattributes", "/")
		if r.entries[file] != nil {
			continue
		}
		res, err := webDo(http.MethodGet, r.raw(file), r.auth, "", false)
		if err == nil {
			switch res.StatusCode {
			case http.StatusNotFound:
			case http.StatusOK:
				var content []byte
				if content, err = io.ReadAll(io.LimitReader(res.Body, 1<<20)); err == nil {
					found[file] = content
				}
			default:
				err = statusError(res)
			}
			res.Body.Close()
		}
		if err != nil {
			return nil, archiveErr("could not read '%s', which the ZIP may leave out (%s), so files missing from the "+
				"download cannot be ruled out; nothing was written. "+
				"`source sync <source> --archive <file.zip>` imports a ZIP without this check", file, err)
		}
	}
	return found, nil
}

func (a *Archive) checkAttributes(r *zipRepo, folders []string) error {
	contents, err := a.hidden(r, folders)
	if err != nil {
		return err
	}
	for path, e := range r.entries {
		if path != ".gitattributes" && !strings.HasSuffix(path, "/.gitattributes") || e.Mode == Symlink {
			continue
		}
		var b bytes.Buffer
		if e.file.UncompressedSize64 > 1<<20 {
			return archiveErr("'%s' is too large to check", path)
		}
		if err := readZipFile(e.file, &b); err != nil {
			return archiveErr("corrupt ZIP: %s", err)
		}
		contents[path] = b.Bytes()
	}
	var rules []attrRule
	for path, content := range contents {
		dir := strings.TrimSuffix(strings.TrimSuffix(path, ".gitattributes"), "/")
		more, macro := parseAttributes(dir, content)
		if macro != "" {
			return archiveErr("'%s' defines an attribute macro (%s); what a ZIP download changes cannot be told, so nothing was written", path, macro)
		}
		rules = append(rules, more...)
	}
	refuse := func(folder string, rule attrRule) error {
		if folder == "" {
			folder = "the repository"
		}
		file := strings.TrimPrefix(rule.dir+"/.gitattributes", "/")
		return archiveErr("%s sets '%s', which can make a ZIP download of '%s' differ from what git fetches; "+
			"nothing was written. Fetch this source with git or the GitHub API instead", file, rule.line, folder)
	}
	for _, folder := range folders {
		for _, rule := range rules {
			if rule.attr == "export-ignore" {
				drop, metadata := rule.mayDrop(folder)
				if drop {
					return refuse(folder, rule)
				}
				if metadata {
					a.warn("the repository leaves '" + strings.Join(rule.pattern, "/") + "' out of ZIP downloads; '" + folder + "' may lack it")
				}
				continue
			}
			for _, e := range r.tree.Entries {
				if !pathIsInRoot(e.Path, folder) || e.Mode == Symlink || !rule.covers(e.Path) {
					continue
				}
				changed, err := rewritten(r.entries[e.Path], rule.attr)
				if err != nil {
					return err
				}
				if changed {
					return refuse(folder, rule)
				}
			}
		}
	}
	return nil
}

// rewritten reports whether the content shows, or cannot rule out, that attr
// changed it.
func rewritten(e *zipEntry, attr string) (bool, error) {
	var needle []byte
	switch attr {
	case "eol":
		needle = []byte("\r\n")
	case "ident":
		needle = []byte("$Id:")
	case "filter":
	default: // export-subst, working-tree-encoding: the result looks like any text
		return true, nil
	}
	body, err := e.file.Open()
	if err != nil {
		return false, archiveErr("corrupt ZIP: %s", err)
	}
	defer body.Close()
	if attr == "filter" {
		// A pointer is what git fetches; anything else was smudged by the server.
		head := make([]byte, len(lfsPointer))
		n, _ := io.ReadFull(body, head)
		return !bytes.Equal(head[:n], lfsPointer), nil
	}
	buf := make([]byte, 32<<10)
	kept := 0
	for {
		n, err := body.Read(buf[kept:])
		if bytes.Contains(buf[:kept+n], needle) {
			return true, nil
		}
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, archiveErr("corrupt ZIP: %s", err)
		}
		total := kept + n
		kept = min(total, len(needle)-1)
		copy(buf, buf[total-kept:total])
	}
}
