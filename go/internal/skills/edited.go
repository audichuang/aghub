package skills

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/unidata"
)

// CodeLocallyEdited says an update would have replaced the user's own edits.
const CodeLocallyEdited = "SKILL_LOCALLY_EDITED"

// installedHashKey is a lock field of this build: "<recorded hash> <hash of what
// was written>", kept only where the two differ because the copier left files of
// the source out or the skill was renamed here. Naming the recorded hash is what
// voids it once another build updates the entry. A third hash is of the content
// before a rename, LF line ends, where it could not be told whether that was
// edited.
const installedHashKey = "installedHash"

// editedMark stands for the second hash of a skill that was already edited when
// aghub rewrote it, so that no content matches.
const editedMark = "edited"

var (
	sha256Hex = regexp.MustCompile("^[0-9a-f]{64}$")
	// PasteSafe is a value that a shell takes as one plain word: they come from
	// other people's repositories, and a command line is made to be pasted.
	PasteSafe  = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9._:/@+-]*$")
	quotedSafe = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9._:/@+ -]*$")
)

// OverwriteCommand is the command line that updates name in spite of its edits.
func OverwriteCommand(name string, scope model.WriteScope) string {
	flag := "-g"
	if scope.ProjectRoot != "" {
		flag = "-p"
	}
	switch {
	case PasteSafe.MatchString(name):
	case quotedSafe.MatchString(name):
		name = "\"" + name + "\""
	default:
		name = "<NAME>"
	}
	return "aghub-cli " + flag + " apply-update skills " + name + " --yes --overwrite-edits"
}

// Uncompared is why one of dirs, found edited, could not be compared at all, ""
// when each could.
func Uncompared(dirs []string) string {
	for _, dir := range dirs {
		if _, err := skill.FolderHash(dir); err != nil {
			return err.Error()
		}
	}
	return ""
}

// locallyEdited refuses to replace dirs with the content of fetched.
func locallyEdited(name string, scope model.WriteScope, dirs []string, fetched string) error {
	out := resyncError(CodeLocallyEdited, "skill '"+name+"' was edited here since it was installed, so it was kept and nothing was written; "+
		"to replace your edits with the source's content, run: "+OverwriteCommand(name, scope))
	if out.Uncompared = Uncompared(dirs); out.Uncompared != "" {
		out.Message = "skill '" + name + "' could not be compared with what was installed (" + out.Uncompared + "), so it may hold edits of yours: " +
			"it was kept and nothing was written; to replace it with the source's content, run: " + OverwriteCommand(name, scope)
	}
	out.Judged = judged(name, fetched)
	return out
}

// InstalledHash is extra's mark without the recorded hash, "" when it has none
// for hash.
func InstalledHash(extra map[string]any, hash string) string {
	mark, _ := extra[installedHashKey].(string)
	of, installed, _ := strings.Cut(mark, " ")
	if of != hash {
		return ""
	}
	return installed
}

func withInstalledHash(extra map[string]any, hash, installed string) map[string]any {
	if installed == "" || installed == hash {
		if _, ok := extra[installedHashKey]; !ok {
			return extra
		}
		out := maps.Clone(extra)
		delete(out, installedHashKey)
		return out
	}
	out := map[string]any{}
	maps.Copy(out, extra)
	out[installedHashKey] = hash + " " + installed
	return out
}

// recordInstalledHash marks the entry of name. A lock that cannot be written
// costs only the protection of a later edit.
func (m Mutation) recordInstalledHash(name, hash, installed string) {
	if installed == "" || installed == hash {
		return
	}
	var err error
	if m.Scope.ProjectRoot == "" {
		err = lock.ModifyGlobal(func(f *lock.GlobalFile) {
			if e, ok := f.Skills[name]; ok {
				e.Extra = withInstalledHash(e.Extra, hash, installed)
				f.Skills[name] = e
			}
		})
	} else {
		err = lock.ModifyLocal(m.Scope.ProjectRoot, func(f *lock.LocalFile) {
			if e, ok := f.Skills[name]; ok {
				e.Extra = withInstalledHash(e.Extra, hash, installed)
				f.Skills[name] = e
			}
		})
	}
	if err != nil {
		m.Log.Warnf("could not record what was installed of '%s': %s", name, err)
	}
}

// lockedHash is the lock's hash of name, "" when it proves nothing, and its extra
// fields.
func lockedHash(name string, scope model.WriteScope) (hash string, extra map[string]any) {
	entry, ok := lockedEntry(name, scope)
	switch {
	case !ok:
		return "", nil
	case entry.local != nil:
		hash, extra = entry.local.ComputedHash, entry.local.Extra
	default:
		extra = entry.global.Extra
		if entry.global.ContentHash != nil {
			hash = *entry.global.ContentHash
		}
	}
	if skill.LockHashUnknown(&hash) || !sha256Hex.MatchString(hash) {
		hash = ""
	}
	return hash, extra
}

// ErrEditUnproven says that only what the source held at the recorded commit
// tells whether a skill was edited.
var ErrEditUnproven = errors.New("whether the skill was edited cannot be told without its recorded commit")

// Edited reports whether one of dirs, the installed copies of the locked skill
// name, holds something the user changed. fetched is the folder about to replace
// them and recorded the source's folder at the lock's commit, "" when there is
// none. Without proof the answer is the one that loses the least.
func Edited(name string, scope model.WriteScope, dirs []string, fetched, recorded string) (edited, proven bool) {
	hash, extra := lockedHash(name, scope)
	if hash == "" {
		return false, true
	}
	mark, renamed := InstalledHash(extra, hash), lock.UpstreamName(extra) != ""
	// A copy still as recorded is what the source held then.
	if recorded == "" && len(dirs) > 1 {
		if i := slices.IndexFunc(dirs, func(dir string) bool { raw, err := skill.FolderHash(dir); return err == nil && raw == hash }); i >= 0 {
			recorded = dirs[i]
		}
	}
	proven = true
	for _, dir := range dirs {
		e, p := editedCopy(dir, fetched, recorded, name, hash, mark, renamed)
		if e && p {
			return true, true
		}
		edited, proven = edited || e, proven && p
	}
	return edited, proven
}

func editedCopy(dir, fetched, recorded, name, hash, mark string, renamed bool) (edited, proven bool) {
	// What cannot be read cannot be told apart from an edit, so it is one: too
	// many files, too much of them, or one of another user.
	raw, err := skill.FolderHash(dir)
	if err != nil {
		return true, true
	}
	if raw == hash {
		return false, true
	}
	have, _, err := contents(dir)
	if err != nil {
		return true, true
	}
	var source, left []part
	if fetched != "" {
		if source, left, err = contents(fetched); err != nil {
			return true, true
		}
	}
	installed, before, _ := strings.Cut(mark, " ")
	untouched := false
	// What the source ships and a copy does not have, and its line ends where
	// nothing else of a file differs.
	extras := slices.DeleteFunc(slices.Clone(left), func(p part) bool { return partOf(have, p.rel) != nil })
	mixed := slices.Clone(have)
	for i, p := range mixed {
		mixed[i].eol = "\n"
		if other := partOf(source, p.rel); other != nil && sameLines(p, *other) {
			mixed[i] = *other
		}
	}
	for _, parts := range [][]part{have, withEOL(have, "\n"), withEOL(have, "\r\n"), mixed} {
		for _, all := range [][]part{parts, append(slices.Clone(parts), extras...)} {
			sum, err := hashParts(all)
			if err != nil {
				return true, true
			}
			if sum == hash || sum == installed && before == "" {
				return false, true
			}
			untouched = untouched || sum == installed
		}
	}
	now := before
	if now == "" {
		if now, err = hashParts(withEOL(have, "\n")); err != nil {
			return true, true
		}
	}
	if fetched != "" {
		// Already what would be installed, as a killed update leaves it.
		if marker := partOf(source, "SKILL.md"); renamed && marker != nil {
			if text, err := paths.ReadFile(marker.path); err == nil {
				if text, err = renamedMarker(text, name); err == nil {
					marker.text = text
				}
			}
		}
		current, errHave := hashParts(withEOL(have, "\n"))
		next, errNext := hashParts(withEOL(source, "\n"))
		if errHave != nil || errNext != nil {
			return true, true
		}
		if next == current {
			return false, true
		}
		if raw, err := skill.FolderHash(fetched); err == nil && raw == hash {
			recorded = fetched
		}
	}
	switch {
	case installed != "" && !untouched:
		return true, true
	case installed == "" && renamed:
		// Renamed before there were marks: its new name explains any difference.
		return false, true
	}
	// Files the copier leaves out are in the recorded hash, so by itself it does
	// not say what the copy was. The recorded commit does.
	if recorded != "" {
		if raw, err := skill.FolderHash(recorded); err == nil && raw == hash {
			if then, err := installedLF(recorded); err == nil {
				return then != now, true
			}
		}
	}
	return !slices.ContainsFunc(left, func(p part) bool { return !skill.CarriedIntoMaster(p.rel) }), false
}

// installedLF is the hash of what is installed of dir, line ends as LF.
func installedLF(dir string) (string, error) {
	parts, _, err := contents(dir)
	if err != nil {
		return "", err
	}
	return hashParts(withEOL(parts, "\n"))
}

// editsBeforeRename says whether the skill in dir was edited or, where that
// cannot be told here, the hash of its content, for the mark to keep: once
// renamed, it no longer compares with any source.
func (m Mutation) editsBeforeRename(name, dir string) (edited bool, before string) {
	edited, proven := Edited(name, m.Scope, []string{dir}, "", "")
	if proven {
		return edited, ""
	}
	hash, extra := lockedHash(name, m.Scope)
	if _, before, _ = strings.Cut(InstalledHash(extra, hash), " "); before == "" {
		before, _ = installedLF(dir)
	}
	return false, before
}

// installedHash is the hash of a copy without what desktops and tools drop into
// folders, "" when it cannot be read.
func installedHash(dir string) string {
	parts, _, err := contents(dir)
	if err != nil {
		return ""
	}
	sum, err := hashParts(parts)
	if err != nil {
		return ""
	}
	return sum
}

// part is one file of a content hash, read with the given line ends unless eol
// is "".
type part struct {
	rel, path string
	text      []byte // instead of the file
	eol       string
}

func partOf(parts []part, rel string) *part {
	if i := slices.IndexFunc(parts, func(p part) bool { return p.rel == rel }); i >= 0 {
		return &parts[i]
	}
	return nil
}

func withEOL(parts []part, eol string) []part {
	out := slices.Clone(parts)
	for i := range out {
		out[i].eol = eol
	}
	return out
}

// contents lists the files of a skill folder that say whether it was edited, and
// the others: those the copier leaves out and those a desktop makes.
func contents(dir string) (parts, others []part, err error) {
	files, err := skill.CollectFiles(dir)
	for _, f := range files {
		p := part{rel: f.Rel, path: f.Path}
		base := strings.ToLower(f.Rel[strings.LastIndexByte(f.Rel, '/')+1:])
		if !skill.CarriedIntoMaster(f.Native) || base == ".ds_store" || base == "thumbs.db" || base == "desktop.ini" || strings.HasPrefix(base, "._") {
			others = append(others, p)
		} else {
			parts = append(parts, p)
		}
	}
	return parts, others, err
}

// hashParts is skill.FolderHash of parts.
func hashParts(parts []part) (string, error) {
	parts = slices.Clone(parts)
	slices.SortStableFunc(parts, func(a, b part) int { return unidata.Compare(a.rel, b.rel) })
	h := sha256.New()
	for _, p := range parts {
		io.WriteString(h, p.rel)
		if err := p.writeTo(h); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sameLines(a, b part) bool {
	a.rel, a.eol, b.rel, b.eol = "", "\n", "", "\n"
	x, errA := hashParts([]part{a})
	y, errB := hashParts([]part{b})
	return errA == nil && errB == nil && x == y
}

func (p part) writeTo(w io.Writer) error {
	var from io.Reader = bytes.NewReader(p.text)
	if p.text == nil {
		f, err := os.Open(p.path)
		if err != nil {
			return err
		}
		defer f.Close()
		from = f
	}
	in := bufio.NewReaderSize(from, 16<<10)
	// Git's own test for a file whose line ends it leaves alone.
	head, _ := in.Peek(8000)
	if p.eol == "" || bytes.IndexByte(head, 0) >= 0 {
		_, err := io.Copy(w, in)
		return err
	}
	out := &eolWriter{w: w, eol: p.eol}
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	if out.cr {
		_, err := w.Write([]byte{'\r'})
		return err
	}
	return nil
}

// eolWriter writes every line end as eol. cr is a "\r" not yet written.
type eolWriter struct {
	w   io.Writer
	eol string
	cr  bool
	buf []byte
}

func (e *eolWriter) Write(chunk []byte) (int, error) {
	e.buf = e.buf[:0]
	for _, b := range chunk {
		if e.cr && b != '\n' {
			e.buf = append(e.buf, '\r')
		}
		if e.cr = b == '\r'; e.cr {
			continue
		}
		if b == '\n' {
			e.buf = append(e.buf, e.eol...)
		} else {
			e.buf = append(e.buf, b)
		}
	}
	_, err := e.w.Write(e.buf)
	return len(chunk), err
}
