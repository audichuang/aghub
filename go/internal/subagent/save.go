package subagent

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/format"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/unidata"
)

// Save writes each definition to its own file. Files of agents not listed are
// left alone.
func Save(d *agents.Descriptor, root string, scope model.ResourceScope, list []model.SubAgent) error {
	if d.SubAgents == nil {
		return nil
	}
	dir := d.SubAgentDir(root, scope)
	if dir == "" {
		name := "GlobalOnly"
		if scope == model.ProjectOnly {
			name = "ProjectOnly"
		}
		return model.InvalidConfig("Sub-agent directory unavailable for " + name + " scope")
	}
	f := d.SubAgents.Format
	// A cloned project must not redirect writes out of tree; the global dir is
	// the user's own and may be a symlink. Codex checks its dir itself.
	if !f.TOML && scope == model.ProjectOnly {
		if err := ensureWithin(dir, root); err != nil {
			return err
		}
	}
	for _, a := range list {
		var err error
		if f.TOML {
			err = saveCodex(dir, a)
		} else {
			err = saveMarkdown(dir, f, a)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func ensureWithin(dir, root string) error {
	real, err := lock.Canonicalize(root)
	if err != nil {
		return model.InvalidConfig("project root unavailable: " + model.IOMessage(err))
	}
	for probe := dir; ; probe = filepath.Dir(probe) {
		resolved, err := lock.Canonicalize(probe)
		switch {
		case err == nil:
			if rel, err := filepath.Rel(real, resolved); err == nil && filepath.IsLocal(rel) {
				return nil
			}
			return model.InvalidConfig("Refusing sub-agent dir outside the project root: " + dir)
		case !errors.Is(err, fs.ErrNotExist):
			return model.IOError(err)
		case filepath.Dir(probe) == probe:
			return model.InvalidConfig("Sub-agent dir has no existing ancestor: " + dir)
		}
	}
}

// sanitizeFile is the file name a sub-agent is written under.
func sanitizeFile(name string) string {
	mapped := strings.Map(func(r rune) rune {
		if unidata.IsAlphanumeric(r) || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '-'
	}, unidata.Lower(name))
	return strings.Join(strings.FieldsFunc(mapped, func(r rune) bool { return r == '-' }), "-")
}

func safeDir(dir string) error {
	if err := lock.MkdirAll(dir); err != nil {
		return model.IOError(err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return model.IOError(err)
	}
	if !info.IsDir() {
		return model.InvalidConfig("Sub-agent path is not a regular directory: " + dir)
	}
	return nil
}

// destination is the file at path, nil when there is none.
func destination(file string) (fs.FileInfo, error) {
	info, err := os.Lstat(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, model.IOError(err)
	case !info.Mode().IsRegular():
		return nil, model.InvalidConfig("Refusing to overwrite unsafe sub-agent file: " + file)
	}
	return info, nil
}

// sameFile compares by identity, not spelling.
func sameFile(a, b string) bool {
	if runtime.GOOS == "windows" {
		x, errA := lock.Canonicalize(a)
		y, errB := lock.Canonicalize(b)
		return errA == nil && errB == nil && x == y
	}
	x, errA := os.Stat(a)
	y, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(x, y)
}

func saveMarkdown(dir string, f agents.SubAgentFormat, a model.SubAgent) error {
	if err := safeDir(dir); err != nil {
		return err
	}
	safe := sanitizeFile(a.Name)
	if safe == "" || safe == "." || safe == ".." {
		return model.InvalidConfig("Sub-agent name " + jsonc.Quote(a.Name) + " has no usable file name")
	}
	var file string
	if f.NestedFile != "" {
		sub := paths.Join(dir, safe)
		file = paths.Join(sub, f.NestedFile)
		if err := safeDir(sub); err != nil {
			return err
		}
	} else {
		file = paths.Join(dir, safe+f.Suffix)
	}
	info, err := destination(file)
	if err != nil {
		return err
	}
	if info != nil {
		same := a.SourcePath != nil && sameFile(*a.SourcePath, file)
		if !same && a.SourcePath == nil {
			content, err := format.ReadFile(file)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return atPath(file, err)
			}
			same = err == nil && Parse(content, safe).Name == a.Name
		}
		if !same {
			return model.ResourceExists("sub-agent", a.Name)
		}
	}
	// A definition that never came from a file keeps what the destination has
	// that aghub does not model.
	if a.ExtraFrontmatter == nil || len(a.ExtraFrontmatter.Content) == 0 {
		if content, err := paths.ReadFile(file); err == nil && utf8.Valid(content) {
			a.ExtraFrontmatter = Parse(string(content), "").ExtraFrontmatter
		}
	}
	text, err := Render(a)
	if err != nil {
		return err
	}
	if info != nil && info.Mode().Perm()&0o222 == 0 {
		return model.IOError(errors.New("Sub-agent file is read-only"))
	}
	return format.Replace(file, text, info, func() error {
		_, err := destination(file)
		return err
	}, true)
}

// ── Codex ───────────────────────────────────────────────────────────────────

// readCodex reads a regular file that stays inside dir, "" and false when there
// is none.
func readCodex(file, dir string) (string, bool, error) {
	info, err := os.Lstat(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", false, nil
	case err != nil:
		return "", false, model.IOError(err)
	case info.Mode()&fs.ModeSymlink != 0:
		return "", false, model.InvalidConfig("Refusing to follow Codex sub-agent symlink: " + file)
	case !info.Mode().IsRegular():
		return "", false, model.InvalidConfig("Codex sub-agent path is not a regular file: " + file)
	}
	real, err := lock.Canonicalize(file)
	if err != nil {
		return "", false, model.IOError(err)
	}
	if rel, err := filepath.Rel(dir, real); err != nil || !filepath.IsLocal(rel) {
		return "", false, model.InvalidConfig("Codex sub-agent path escapes agents directory: " + file)
	}
	content, err := format.ReadFile(file)
	return content, err == nil, err
}

func saveCodex(dir string, a model.SubAgent) error {
	if err := lock.MkdirAll(dir); err != nil {
		return model.IOError(err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return model.IOError(err)
	}
	if !info.IsDir() {
		return model.InvalidConfig("Codex sub-agent directory is not a real directory: " + dir)
	}
	real, err := lock.Canonicalize(dir)
	if err != nil {
		return model.IOError(err)
	}
	file := paths.Join(dir, sanitizeFile(a.Name)+".toml")
	original, exists, err := readCodex(file, real)
	if err != nil {
		return err
	}
	// Only the entry itself is replaced, never a differently named one that
	// sanitizes to the same path.
	if exists {
		same := a.SourcePath != nil && sameFile(*a.SourcePath, file)
		if !same && a.SourcePath == nil {
			if table, err := format.DecodeTOML(original); err == nil {
				name, _ := table["name"].(string)
				if name == "" {
					name = strings.TrimSuffix(filepath.Base(file), ".toml")
				}
				same = name == a.Name
			}
		}
		if !same {
			return model.ResourceExists("sub-agent", a.Name)
		}
	}
	return format.Replace(file, RenderCodex(a, original), nil, nil, false)
}

// HasUnmanagedFields reports whether a Codex definition carries keys that
// model.SubAgent cannot copy.
func HasUnmanagedFields(path string) (bool, error) {
	dir, err := lock.Canonicalize(filepath.Dir(path))
	if err != nil {
		return false, model.InvalidConfig("Codex sub-agent path has no parent: " + path)
	}
	content, exists, err := readCodex(path, dir)
	if err != nil {
		return false, err
	}
	if !exists {
		return false, model.IOError(syscall.ENOENT)
	}
	table, err := format.DecodeTOML(content)
	if err != nil {
		return false, model.InvalidConfig(err.Error())
	}
	for key := range table {
		if key != "name" && key != "description" && key != "developer_instructions" {
			return true, nil
		}
	}
	return false, nil
}
