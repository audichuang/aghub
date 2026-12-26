package skill

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/paths"
)

// The subset of the Rust `ignore` crate that discovery with RespectGitignore
// uses: .ignore, .gitignore, .git/info/exclude and core.excludesFile, including
// those of parent directories; git's files only inside a repository.
//
// The crate does not read core.ignorecase, so matching is case-sensitive here too.

type pattern struct {
	re              *regexp.Regexp
	negate, dirOnly bool
}

type patterns struct {
	dir  string // absolute directory the patterns are relative to
	list []pattern
}

// match returns (ignored, whether any pattern matched); the last one wins.
func (p patterns) match(path string, dir bool) (bool, bool) {
	rel, err := filepath.Rel(p.dir, path)
	if err != nil {
		return false, false
	}
	rel = filepath.ToSlash(rel)
	for _, pat := range slices.Backward(p.list) {
		if (dir || !pat.dirOnly) && pat.re.MatchString(rel) {
			return !pat.negate, true
		}
	}
	return false, false
}

type level struct {
	ignore, git, exclude patterns
	repository           bool // holds .git or .jj
}

type ignoreRules struct {
	levels []level // shallowest first
	global patterns
	inRepo bool
}

func newIgnoreRules(base string) *ignoreRules {
	abs, err := filepath.Abs(base)
	if err != nil {
		abs = base
	}
	// The crate anchors the global file's patterns at the working directory.
	cwd, err := os.Getwd()
	if err != nil {
		cwd = abs
	}
	r := &ignoreRules{global: loadPatterns(cwd, globalExcludes())}
	var parents []string
	for dir := filepath.Dir(abs); ; dir = filepath.Dir(dir) {
		parents = append(parents, dir)
		if filepath.Dir(dir) == dir {
			break
		}
	}
	for _, dir := range slices.Backward(parents) {
		r = r.enter(dir)
	}
	return r
}

// enter adds the ignore files of dir.
func (r *ignoreRules) enter(dir string) *ignoreRules {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	l := level{
		ignore:     loadPatterns(abs, filepath.Join(abs, ".ignore")),
		git:        loadPatterns(abs, filepath.Join(abs, ".gitignore")),
		repository: paths.Exists(filepath.Join(abs, ".git")) || paths.Exists(filepath.Join(abs, ".jj")),
	}
	if git, ok := gitDir(abs); ok {
		l.exclude = loadPatterns(abs, paths.Join(git, "info/exclude"))
	}
	return &ignoreRules{append(slices.Clip(r.levels), l), r.global, r.inRepo || l.repository}
}

// ignored ranks .ignore over .gitignore over exclude over the global file, and
// within each the deepest directory first.
func (r *ignoreRules) ignored(path string, dir bool) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	var found [3]*bool
	pastRepository := false
	for _, l := range slices.Backward(r.levels) {
		for i, p := range []patterns{l.ignore, l.git, l.exclude} {
			if found[i] != nil || i > 0 && (!r.inRepo || pastRepository) {
				continue
			}
			if ignored, ok := p.match(abs, dir); ok {
				found[i] = &ignored
			}
		}
		pastRepository = pastRepository || l.repository
	}
	for _, f := range found {
		if f != nil {
			return *f
		}
	}
	if !r.inRepo {
		return false
	}
	ignored, _ := r.global.match(abs, dir)
	return ignored
}

// The crate's "lazy" reading of core.excludesFile, not an INI parser.
var excludesFile = regexp.MustCompile(`(?im)^\s*excludesfile\s*=\s*"?\s*(\S+?)\s*"?\s*$`)

func globalExcludes() string {
	home, _ := os.UserHomeDir()
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(home, ".config")
	}
	system := os.Getenv("GIT_CONFIG_SYSTEM")
	if system == "" {
		system = "/etc/gitconfig"
	}
	for _, file := range []string{os.Getenv("GIT_CONFIG_GLOBAL"), filepath.Join(home, ".gitconfig"),
		filepath.Join(config, "git", "config"), system} {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if m := excludesFile.FindSubmatch(data); m != nil {
			return strings.ReplaceAll(string(m[1]), "~", home)
		}
	}
	return filepath.Join(config, "git", "ignore")
}

func loadPatterns(dir, file string) patterns {
	out := patterns{dir: dir}
	for i, line := range textLines(file) {
		if i == 0 {
			line = strings.TrimLeft(line, "\ufeff")
		}
		if p, ok := compilePattern(line); ok {
			out.list = append(out.list, p)
		}
	}
	return out
}

// textLines reads lines as Rust's BufRead::lines does, up to the first one that
// is not UTF-8; the crate ignores the rest of the file.
func textLines(file string) []string {
	data, _ := os.ReadFile(file)
	var out []string
	for line := range strings.Lines(string(data)) {
		if !utf8.ValidString(line) {
			break
		}
		if text, ok := strings.CutSuffix(line, "\n"); ok {
			line = strings.TrimSuffix(text, "\r")
		}
		out = append(out, line)
	}
	return out
}

// gitDir is dir's .git, or the shared one a linked worktree's .git file leads to.
func gitDir(dir string) (string, bool) {
	git := filepath.Join(dir, ".git")
	if info, err := os.Stat(git); err != nil || !info.Mode().IsRegular() {
		return git, true
	}
	first := func(file string) string {
		if lines := textLines(file); len(lines) > 0 {
			return lines[0]
		}
		return ""
	}
	private, ok := strings.CutPrefix(first(git), "gitdir: ")
	common := first(filepath.Join(private, "commondir"))
	if !ok || common == "" {
		return "", false
	}
	if strings.HasPrefix(common, ".") {
		common = paths.Join(private, common)
	}
	return common, true
}

// compilePattern translates one line as the ignore crate and its globset do. A
// line globset rejects is dropped.
func compilePattern(line string) (pattern, bool) {
	var p pattern
	if !strings.HasSuffix(line, `\ `) {
		line = strings.TrimRightFunc(line, unicode.IsSpace)
	}
	if line == "" || line[0] == '#' {
		return p, false
	}
	line, p.negate = strings.CutPrefix(line, "!")
	anchored := strings.HasPrefix(line, "/")
	line = strings.TrimPrefix(line, "/")
	if line, p.dirOnly = strings.CutSuffix(line, "/"); p.dirOnly {
		line = strings.TrimSuffix(line, `\`)
	}

	re := "^"
	if !anchored && !strings.Contains(line, "/") {
		re += "(?:.*/)?"
	}
	type group struct {
		before       string
		alternatives []string
	}
	var groups []group
	// closeBranch moves re into the innermost group; empty branches are dropped.
	closeBranch := func() {
		if g := &groups[len(groups)-1]; re != "" {
			g.alternatives = append(g.alternatives, re)
		}
		re = ""
	}
	unclosedClass := false
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case strings.HasPrefix(line[i:], "**/") && (i == 0 || line[i-1] == '/'):
			re, i = re+"(?:.*/)?", i+2
		case line[i:] == "**" && i > 0 && line[i-1] == '/':
			re, i = re+".*", i+1
		case c == '*':
			re += "[^/]*"
		case c == '?':
			re += "[^/]"
		case c == '{':
			groups = append(groups, group{before: re})
			re = ""
		case c == ',' && len(groups) > 0:
			closeBranch()
		case c == '}':
			if len(groups) == 0 {
				return p, false
			}
			closeBranch()
			g := groups[len(groups)-1]
			groups, re = groups[:len(groups)-1], g.before
			if len(g.alternatives) > 0 {
				re += "(?:" + strings.Join(g.alternatives, "|") + ")"
			}
		case c == '\\':
			if i++; i == len(line) {
				return p, false
			}
			r, size := utf8.DecodeRuneInString(line[i:])
			re, i = re+regexp.QuoteMeta(string(r)), i+size-1
		case c == '[' && !unclosedClass:
			class, size, ok := compileClass(line[i+1:])
			switch {
			case size == 0:
				unclosedClass = true
				re += `\[`
			case !ok:
				return p, false
			default:
				re, i = re+class, i+size
			}
		default:
			r, size := utf8.DecodeRuneInString(line[i:])
			re, i = re+regexp.QuoteMeta(string(r)), i+size-1
		}
	}
	if len(groups) > 0 {
		return p, false
	}
	compiled, err := regexp.Compile(re + "$")
	p.re = compiled
	return p, err == nil
}

// compileClass reads a class after its "["; size is 0 when it is never closed,
// and ok is false for a reversed range.
func compileClass(s string) (class string, size int, ok bool) {
	body := s
	negate := len(body) > 0 && (body[0] == '!' || body[0] == '^')
	if negate {
		body = body[1:]
	}
	// A leading "]" is a member.
	end := -1
	if len(body) > 0 {
		if i := strings.IndexByte(body[1:], ']'); i >= 0 {
			end = i + 1
		}
	}
	if end < 0 {
		return "", 0, false
	}
	var ranges [][2]rune
	inRange := false
	for i, r := range body[:end] {
		switch {
		case r == '-' && i > 0 && !inRange:
			inRange = true
		case inRange:
			if r < ranges[len(ranges)-1][0] {
				return "", end, false
			}
			ranges[len(ranges)-1][1], inRange = r, false
		default:
			ranges = append(ranges, [2]rune{r, r})
		}
	}
	if inRange {
		ranges = append(ranges, [2]rune{'-', '-'})
	}
	class = "["
	if negate {
		class += "^"
	}
	for _, r := range ranges {
		class += fmt.Sprintf(`\x{%x}-\x{%x}`, r[0], r[1])
	}
	return class + "]", len(s) - len(body) + end + 1, true
}
