// Package audit looks for known warning signs in a skill folder. It only reads:
// nothing is executed, changed or sent anywhere. A clean result means "none of
// these patterns", never "safe".
package audit

import (
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
)

// Severity of a finding. Block is what a caller should stop on.
type Severity string

// The severities, worst first.
const (
	Block Severity = "block"
	Warn  Severity = "warn"
	Info  Severity = "info"
)

// Finding is one warning sign. The strings are safe to print: control and
// invisible characters are spelled out and secrets are masked.
type Finding struct {
	Rule     string   `json:"rule"`
	Severity Severity `json:"severity"`
	File     string   `json:"file"` // "/"-separated, relative to the scanned folder
	Line     int      `json:"line"` // 1-based; 0 is the whole file
	Excerpt  string   `json:"excerpt"`
	Why      string   `json:"why"`
	key      string   // what Compare matches on, so that a moved line is not news
}

// Inventory is what the skill contains and mentions. It is not a verdict.
type Inventory struct {
	Scripts  []string `json:"scripts"`
	Commands []string `json:"commands"`
	Hosts    []string `json:"hosts"`
}

// Report is the result of one scan.
type Report struct {
	Files    int       `json:"files"`
	Findings []Finding `json:"findings"`
	Inventory
	digests map[string]string // file -> sha256, for Compare
}

// Count is the number of findings of one severity.
func (r Report) Count(s Severity) (n int) {
	for _, f := range r.Findings {
		if f.Severity == s {
			n++
		}
	}
	return n
}

// Diff is what a new version adds over an old one: the report holds only the
// findings and inventory entries the old version did not have.
type Diff struct {
	Added   []string `json:"added"`
	Changed []string `json:"changed"`
	Removed []string `json:"removed"`
	Report
}

// Bounds of the findings kept, so that a huge dependency tree cannot grow the
// report without limit. The total is per severity: a flood of warnings never
// pushes out what blocks.
const (
	perFileRule = 20
	maxFindings = 1000
)

type scanner struct {
	root     string // resolved
	report   Report
	seen     map[[2]string]int // {file, rule}
	kept     map[Severity]int
	files    []string        // regular files, "/"-separated
	bundled  map[string]bool // base names of scripts, for instructions that name one
	vendored map[string]*vendor
	total    int64
	full     bool
	// networked: some script talks to the network, so another one reading
	// credentials is more than a note.
	networked bool
	commands  map[string]bool
	hosts     map[string]bool
}

type vendor struct {
	severity Severity
	names    []string
	digest   []byte
}

// Scan reads every file under dir.
func Scan(dir string) (Report, error) {
	root := paths.ResolveExisting(dir)
	info, err := os.Stat(root)
	if err != nil {
		return Report{}, err
	}
	if !info.IsDir() {
		return Report{}, fmt.Errorf("not a directory: %s", dir)
	}
	if _, err := paths.ReadDir(root); err != nil {
		return Report{}, err
	}
	s := &scanner{
		root: root, seen: map[[2]string]int{}, kept: map[Severity]int{}, bundled: map[string]bool{}, vendored: map[string]*vendor{},
		commands: map[string]bool{}, hosts: map[string]bool{},
		report: Report{Findings: []Finding{}, digests: map[string]string{}},
	}
	// All names first: an instruction may name a script that is read later.
	s.walk(root, "", 0)
	for _, rel := range s.files {
		s.file(rel)
	}
	for i, f := range s.report.Findings {
		if s.networked && f.Rule == "credential-access" {
			s.report.Findings[i].Severity = Warn
			s.report.Findings[i].Why = "It reads a place where passwords, keys or browser data are kept, and another script here talks to the network."
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(s.vendored)) {
		v := s.vendored[dir]
		s.add(Finding{
			Rule: "vendored-code", Severity: v.severity, File: dir, Excerpt: clean(strings.Join(v.names, ", ")),
			Why: "Dependencies shipped inside a skill are code that nobody reading SKILL.md sees, and can imitate a well-known package.",
			key: hex.EncodeToString(v.digest),
		})
	}
	slices.SortStableFunc(s.report.Findings, func(a, b Finding) int {
		if n := rank(a.Severity) - rank(b.Severity); n != 0 {
			return n
		}
		if n := strings.Compare(a.File, b.File); n != 0 {
			return n
		}
		return a.Line - b.Line
	})
	s.report.Commands, s.report.Hosts = sorted(s.commands), sorted(s.hosts)
	if s.report.Scripts == nil {
		s.report.Scripts = []string{}
	}
	return s.report, nil
}

func rank(s Severity) int {
	return slices.Index([]Severity{Block, Warn, Info}, s)
}

func sorted(set map[string]bool) []string {
	out := slices.Sorted(maps.Keys(set))
	if out == nil {
		out = []string{}
	}
	return out
}

// add records a finding. file is as on disk.
func (s *scanner) add(f Finding) {
	f.File = clean(f.File)
	k := [2]string{f.File, f.Rule}
	if s.seen[k]++; s.seen[k] > perFileRule {
		return
	}
	if s.kept[f.Severity]++; s.kept[f.Severity] > maxFindings {
		return
	}
	s.report.Findings = append(s.report.Findings, f)
}

func (s *scanner) unchecked(severity Severity, file, what string) {
	s.add(Finding{
		Rule: "not-checked", Severity: severity, File: file, Excerpt: clean(what),
		Why: "Part of the folder was not read, so nothing is known about it.",
		key: what,
	})
}

func (s *scanner) walk(dir, rel string, depth int) {
	if s.full {
		return
	}
	if depth > skill.MaxDepth {
		s.unchecked(Block, rel, "folders nested more than 64 deep")
		return
	}
	entries, err := paths.ReadDir(dir)
	if err != nil {
		s.unchecked(Warn, rel, "the folder cannot be listed")
		return
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, e := range entries {
		if s.full {
			return
		}
		name := e.Name()
		full, child := paths.Join(dir, name), name
		if rel != "" {
			child = rel + "/" + name
		}
		info, err := os.Lstat(full)
		if err != nil {
			s.unchecked(Warn, child, "the entry cannot be read")
			continue
		}
		switch mode := info.Mode(); {
		// Windows reports a junction as irregular, not as a symlink.
		case mode&(fs.ModeSymlink|fs.ModeIrregular) != 0:
			s.link(full, dir, child)
		case mode.IsDir():
			// Never installed into the master store.
			if name != ".git" {
				s.walk(full, child, depth+1)
			}
		case !mode.IsRegular():
			s.unchecked(Warn, child, "not a regular file")
		default:
			// Python writes these when a bundled script runs.
			if strings.HasSuffix(name, ".pyc") && strings.HasSuffix(rel, "__pycache__") {
				continue
			}
			s.total += info.Size()
			if len(s.files) >= skill.MaxFiles || s.total > skill.MaxTotalBytes {
				s.full = true
				s.unchecked(Block, child, "more than 10000 files or 256 MiB; the rest was not read")
				return
			}
			s.files = append(s.files, child)
			lower := strings.ToLower(name)
			if k := extensions[path.Ext(lower)]; k != other && k != markdown {
				if dir, _ := vendorDir(child); dir == "" {
					s.bundled[lower] = true
				}
			}
		}
	}
}

// link reports a link whose target is not among what gets read: outside the
// folder, or in its .git. Links are never followed.
func (s *scanner) link(path, dir, rel string) {
	target, err := os.Readlink(path)
	if err != nil {
		s.unchecked(Warn, rel, "a special file that is neither a file nor a link")
		return
	}
	full := target
	if !filepath.IsAbs(target) {
		full = paths.Join(dir, target)
	}
	if rel, err := filepath.Rel(s.root, paths.ResolveExisting(full)); err == nil && filepath.IsLocal(rel) &&
		!slices.Contains(strings.Split(filepath.ToSlash(rel), "/"), ".git") {
		return
	}
	s.add(Finding{
		Rule: "outside-link", Severity: Block, File: rel, Excerpt: clean("-> " + target),
		Why: "A link that leaves the skill lets it read or overwrite files elsewhere on this computer.",
		key: target,
	})
}

// Compare scans both folders and keeps what only the new one has.
func Compare(oldDir, newDir string) (Diff, error) {
	before, err := Scan(oldDir)
	if err != nil {
		return Diff{}, err
	}
	after, err := Scan(newDir)
	if err != nil {
		return Diff{}, err
	}
	d := Diff{Added: []string{}, Changed: []string{}, Removed: []string{}, Report: after}
	for _, file := range slices.Sorted(maps.Keys(after.digests)) {
		switch was, ok := before.digests[file]; {
		case !ok:
			d.Added = append(d.Added, clean(file))
		case was != after.digests[file]:
			d.Changed = append(d.Changed, clean(file))
		}
	}
	for _, file := range slices.Sorted(maps.Keys(before.digests)) {
		if _, ok := after.digests[file]; !ok {
			d.Removed = append(d.Removed, clean(file))
		}
	}
	had := map[[3]string]int{}
	for _, f := range before.Findings {
		had[[3]string{f.Rule, f.File, f.key}]++
	}
	d.Findings = []Finding{}
	for _, f := range after.Findings {
		k := [3]string{f.Rule, f.File, f.key}
		if had[k] > 0 {
			had[k]--
			continue
		}
		d.Findings = append(d.Findings, f)
	}
	added := func(now, then []string) []string {
		return slices.DeleteFunc(slices.Clone(now), func(v string) bool { return slices.Contains(then, v) })
	}
	d.Scripts = added(after.Scripts, before.Scripts)
	d.Commands = added(after.Commands, before.Commands)
	d.Hosts = added(after.Hosts, before.Hosts)
	return d, nil
}
