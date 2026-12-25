package git

// Without a tree to compare with, the ZIP can only be trusted when no
// .gitattributes rule that rewrites or drops files can reach the selection.

import (
	"bytes"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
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
// folder, which the ZIP cannot show.
func (r attrRule) mayDrop(folder string) bool {
	if !r.rooted {
		return pathIsInRoot(r.dir, folder) || pathIsInRoot(folder, r.dir)
	}
	if pathIsInRoot(r.dir, folder) {
		return true
	}
	rel, ok := under(r.dir, folder)
	if !ok {
		return false
	}
	// Whether the pattern can still match below the folder.
	segments := strings.Split(rel, "/")
	for i, segment := range segments {
		if i >= len(r.pattern) {
			return false // matches an ancestor, so the folder would be gone
		}
		if r.pattern[i] == "**" {
			return true
		}
		if !globMatch(r.pattern[i], segment) {
			return false
		}
	}
	return len(r.pattern) > len(segments)
}

// hidden reads the .gitattributes files the ZIP may have left out: a repository
// can export-ignore them. One that cannot be read refuses the ZIP; github.com
// itself answers 404 for one that does not exist, so a blocked
// raw.githubusercontent.com matters only when there is one. Asked for are those
// above the selected folders and in every folder the ZIP shows inside them.
//
// shortcut: a folder left out as a whole, .gitattributes included, is missed;
// listing those needs the tree, which only the API or git have. Of a whole
// repository only the root is asked: github.com slows down whoever asks for one
// file per folder (a minute for 60 folders), and one below it is left out only by
// a rule in the root's, or by its own.
func (r *zipRepo) hidden(folders []string) (map[string][]byte, error) {
	found := map[string][]byte{}
	if r.raw == nil {
		return found, nil
	}
	seen := map[string]bool{}
	var files []string
	ask := func(dir string) {
		file := strings.TrimPrefix(dir+"/.gitattributes", "/")
		if !seen[dir] && r.entries[file] == nil {
			files = append(files, file)
		}
		seen[dir] = true
	}
	parents := func(path string) {
		ask("")
		for i := range len(path) {
			if path[i] == '/' {
				ask(path[:i])
			}
		}
	}
	for _, f := range folders {
		parents(f)
		if f == "" {
			continue
		}
		for _, e := range r.tree.Entries {
			if pathIsInRoot(e.Path, f) {
				parents(e.Path)
			}
		}
	}
	var (
		mu     sync.Mutex
		failed error
		wg     sync.WaitGroup
		next   = make(chan string)
	)
	for range min(8, len(files)) {
		wg.Go(func() {
			for file := range next {
				mu.Lock()
				stop := failed != nil
				mu.Unlock()
				if stop {
					continue
				}
				content, exists, err := r.fetchRaw(file)
				mu.Lock()
				if err != nil && failed == nil {
					failed = archiveErr("could not read '%s', which the ZIP may leave out (%s), so files missing from the "+
						"download cannot be ruled out; nothing was written. "+
						"`source sync <source> --archive <file.zip>` imports a ZIP without this check", file, err)
				} else if exists {
					found[file] = content
				}
				mu.Unlock()
			}
		})
	}
	for _, file := range files {
		next <- file
	}
	close(next)
	wg.Wait()
	return found, failed
}

func (r *zipRepo) fetchRaw(file string) (content []byte, exists bool, err error) {
	res, err := webDo(time.Time{}, http.MethodGet, r.raw(file), r.auth, "", false)
	if err != nil {
		return nil, false, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNotFound:
		return nil, false, nil
	case http.StatusOK:
		content, err = io.ReadAll(io.LimitReader(res.Body, 1<<20))
		return content, err == nil, err
	}
	return nil, false, statusError(res)
}

func (r *zipRepo) checkAttributes(folders []string) error {
	contents, err := r.hidden(folders)
	if err != nil {
		return err
	}
	for _, file := range slices.Sorted(maps.Keys(contents)) {
		if slices.ContainsFunc(folders, func(f string) bool { return pathIsInRoot(file, f) }) {
			return archiveErr("the ZIP leaves out '%s', which git would install, so nothing was written. "+
				"Fetch this source with git or the GitHub API instead", file)
		}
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
				// hidden has already asked for each of these.
				asked := r.raw != nil && folder != "" && !rule.rooted && rule.pattern[0] == ".gitattributes"
				if !asked && rule.mayDrop(folder) {
					return refuse(folder, rule)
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
