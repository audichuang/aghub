package skill

import (
	"errors"
	"io/fs"
	"os"

	"github.com/audichuang/aghub/go/internal/paths"
)

// ScanOptions tunes ScanSkills.
type ScanOptions struct {
	MaxDepth         int
	FullDepth        bool // keep searching after priority or root skills
	RespectGitignore bool
}

// DefaultScanOptions is depth 5, respecting ignore files.
func DefaultScanOptions() ScanOptions { return ScanOptions{MaxDepth: 5, RespectGitignore: true} }

// ScanError: the path is missing or unreadable.
type ScanError struct {
	Denied bool
	Path   string
}

func (e *ScanError) Error() string {
	if e.Denied {
		return "Permission denied: " + paths.Native(e.Path)
	}
	return "Path not found: " + paths.Native(e.Path)
}

// Candidate is one directory offered to the discovery policy.
type Candidate struct {
	Path       string
	Depth      int // relative to the scan root, which is 0
	HasSkillMD bool
	Name       *string // frontmatter name, nil if missing, unparseable or not a string
}

// DiscoverFromEntries applies the discovery policy: skip entries without a
// SKILL.md or name or deeper than maxDepth, keep the first of each
// (case-sensitive) name, and without fullDepth stop at a root skill.
func DiscoverFromEntries(entries []Candidate, maxDepth int, fullDepth bool) []string {
	var result []string
	seen := map[string]bool{}
	for _, e := range entries {
		if !e.HasSkillMD || e.Depth > maxDepth || e.Name == nil || seen[*e.Name] {
			continue
		}
		seen[*e.Name] = true
		result = append(result, e.Path)
		if e.Depth == 0 && !fullDepth {
			break
		}
	}
	return result
}

// ScanSkills finds skill directories under base: base itself, then the direct
// children of priority, then (if nothing yet, or FullDepth) a recursive walk.
func ScanSkills(base string, opts ScanOptions, priority []string) ([]string, error) {
	if !paths.Exists(base) {
		return nil, &ScanError{Path: base}
	}
	var entries []Candidate
	add := func(path string, depth int, name *string) {
		entries = append(entries, Candidate{path, depth, true, name})
	}

	if findSkillMD(base) != "" {
		if name := skillName(base); name != nil {
			add(base, 0, name)
			if !opts.FullDepth {
				return DiscoverFromEntries(entries, opts.MaxDepth, opts.FullDepth), nil
			}
		}
	}

	for _, dir := range priority {
		if !paths.IsDir(dir) {
			continue
		}
		children, err := readDir(dir)
		if err != nil {
			return nil, &ScanError{Denied: errors.Is(err, fs.ErrPermission), Path: dir}
		}
		for _, child := range children {
			path := join(dir, child.Name())
			if !paths.IsDir(path) || findSkillMD(path) == "" {
				continue
			}
			if name := skillName(path); name != nil {
				rel, ok := paths.StripPrefix(path, base)
				if !ok {
					rel = path
				}
				add(path, len(paths.Components(rel)), name)
			}
		}
	}

	if len(entries) == 0 || opts.FullDepth {
		var rules *ignoreRules
		if opts.RespectGitignore {
			rules = newIgnoreRules(base)
		}
		walk(base, 0, opts.MaxDepth, rules, func(path string, depth int) {
			if paths.IsDir(path) && findSkillMD(path) != "" {
				add(path, depth, skillName(path))
			}
		})
	}
	return DiscoverFromEntries(entries, opts.MaxDepth, opts.FullDepth), nil
}

// skillName is the frontmatter name of dir's SKILL.md, nil if unusable.
func skillName(dir string) *string {
	md := findSkillMD(dir)
	if md == "" {
		return nil
	}
	content, err := readText(md)
	if err != nil {
		return nil
	}
	f, _, err := ParseFrontmatter(content)
	if err != nil {
		return nil
	}
	return f.optional("name")
}

// walk visits path and everything below it depth first, never descending
// symlinked directories below the root and skipping what cannot be read.
func walk(path string, depth, maxDepth int, rules *ignoreRules, visit func(string, int)) {
	visit(path, depth)
	var info os.FileInfo
	var err error
	if depth == 0 {
		info, err = os.Stat(path) // a symlinked root is followed
	} else {
		info, err = os.Lstat(path)
	}
	if err != nil || !info.IsDir() || depth >= maxDepth {
		return
	}
	entries, err := readDir(path)
	if err != nil {
		return
	}
	if rules != nil {
		rules = rules.enter(path)
	}
	for _, e := range entries {
		child := join(path, e.Name())
		if rules != nil && rules.ignored(child, e.IsDir()) {
			continue
		}
		walk(child, depth+1, maxDepth, rules, visit)
	}
}
