package skill

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The subset of the Rust `ignore` crate that discovery with RespectGitignore
// uses: .ignore, .gitignore, .git/info/exclude and core.excludesFile, including
// those of parent directories; git's files only inside a repository.
//
// shortcut: no {a,b} alternates or core.ignorecase; nothing outside tests asks
// discovery to respect ignore files yet.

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
	repository           bool // holds .git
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
	r := &ignoreRules{global: loadPatterns(abs, globalExcludes())}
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
		exclude:    loadPatterns(abs, filepath.Join(abs, ".git", "info", "exclude")),
		repository: exists(filepath.Join(abs, ".git")),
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

func globalExcludes() string {
	home, _ := os.UserHomeDir()
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(home, ".config")
	}
	excludes := regexp.MustCompile(`(?im)^\s*excludesfile\s*=\s*(.+?)\s*$`)
	for _, file := range []string{filepath.Join(home, ".gitconfig"), filepath.Join(config, "git", "config")} {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if m := excludes.FindSubmatch(data); m != nil {
			path := strings.Trim(string(m[1]), `"`)
			if rest, ok := strings.CutPrefix(path, "~/"); ok {
				path = filepath.Join(home, rest)
			}
			return path
		}
	}
	return filepath.Join(config, "git", "ignore")
}

func loadPatterns(dir, file string) patterns {
	out := patterns{dir: dir}
	data, err := os.ReadFile(file)
	if err != nil {
		return out
	}
	for line := range strings.Lines(string(data)) {
		if p, ok := compilePattern(strings.TrimRight(line, "\r\n")); ok {
			out.list = append(out.list, p)
		}
	}
	return out
}

func compilePattern(line string) (pattern, bool) {
	var p pattern
	if !strings.HasSuffix(line, `\ `) {
		line = strings.TrimRight(line, " \t")
	}
	if line == "" || line[0] == '#' {
		return p, false
	}
	line, p.negate = strings.CutPrefix(line, "!")
	line, p.dirOnly = strings.CutSuffix(line, "/")
	anchored := strings.Contains(line, "/")
	line = strings.TrimPrefix(line, "/")

	re := "^"
	if !anchored {
		re += "(?:.*/)?"
	}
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
		case c == '\\' && i+1 < len(line):
			i++
			re += regexp.QuoteMeta(line[i : i+1])
		case c == '[':
			end := strings.IndexByte(line[i+1:], ']')
			if end < 0 {
				return p, false
			}
			class := line[i+1 : i+1+end]
			if rest, ok := strings.CutPrefix(class, "!"); ok {
				class = "^" + rest
			}
			re, i = re+"["+strings.ReplaceAll(class, `\`, `\\`)+"]", i+1+end
		default:
			re += regexp.QuoteMeta(line[i : i+1])
		}
	}
	compiled, err := regexp.Compile(re + "$")
	p.re = compiled
	return p, err == nil
}
