package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/audit"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
)

// Why content was not installed: it has warning signs that block, or could not
// be checked for them.
const (
	CodeAuditBlocked = "SKILL_AUDIT_BLOCKED"
	CodeAuditFailed  = "SKILL_AUDIT_FAILED"
)

// FindingsError refuses content before anything of it is written.
type FindingsError struct {
	Name     string
	Findings []audit.Finding // the blocking ones
	Cause    error           // why the check could not run
	Judged   map[string]string
}

// CodeContentChanged says that what was said yes to is not what is there now.
const CodeContentChanged = "SKILL_CONTENT_CHANGED"

// judged is what a refusal of the content in dir says it looked at, for the yes
// to name it: see Mutation.Judged.
func judged(name, dir string) map[string]string { return map[string]string{name: contentHash(dir)} }

// contentHash is of every file the copier takes from dir, "" when they cannot be
// read. The lock's hash will not do: it leaves out node_modules, which is copied.
func contentHash(dir string) string {
	h := sha256.New()
	var walk func(dir, rel string) error
	walk = func(dir, rel string) error {
		entries, err := paths.ReadDir(dir)
		if err != nil {
			return err
		}
		slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		for _, e := range entries {
			path, rel := paths.Join(dir, e.Name()), rel+"/"+e.Name()
			switch {
			case isLink(path) || skill.ExcludedFromMaster(strings.ToValidUTF8(e.Name(), "\uFFFD"), e.IsDir()):
			case e.IsDir():
				err = walk(path, rel)
			case e.Type().IsRegular():
				var f *os.File
				if f, err = os.Open(path); err != nil {
					return err
				}
				file := sha256.New()
				_, err = io.Copy(file, f)
				f.Close()
				fmt.Fprintf(h, "%q %x\n", rel, file.Sum(nil))
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	if walk(dir, "") != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// forContent is m with what the user said yes to narrowed to the content they were
// told about, and the refusal of other content under that name.
func (m Mutation) forContent(name, dir string) (Mutation, error) {
	if m.Judged == nil {
		return m, nil
	}
	want, ok := m.Judged[name]
	if !ok {
		m.OverwriteEdits, m.AcceptFindings = false, false
	} else if contentHash(dir) != want {
		return m, contentChanged(name)
	}
	return m, nil
}

func contentChanged(name string) error {
	return resyncError(CodeContentChanged, "the content of skill '"+audit.Printable(name)+
		"' is no longer what was checked and shown, so nothing of it was written; look at it again first")
}

// Code is the wire code.
func (e *FindingsError) Code() string {
	if e.Cause != nil {
		return CodeAuditFailed
	}
	return CodeAuditBlocked
}

func (e *FindingsError) Error() string {
	name := audit.Printable(e.Name)
	if e.Cause != nil {
		return "skill '" + name + "' could not be checked for known warning signs (" + audit.Printable(e.Cause.Error()) +
			"), so nothing of it was written; --accept-findings installs it unchecked"
	}
	var shown []string
	for _, f := range e.Findings[:min(3, len(e.Findings))] {
		at := f.File
		if f.Line > 0 {
			at = fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		if f.Excerpt != "" {
			at += " [" + f.Excerpt + "]"
		}
		shown = append(shown, f.Rule+" in "+at)
	}
	if more := len(e.Findings) - len(shown); more > 0 {
		shown = append(shown, fmt.Sprintf("and %d more", more))
	}
	return "skill '" + name + "' has known warning signs, so nothing of it was written: " + strings.Join(shown, "; ") +
		". This check looks for known signs only and is no proof of safety; if you trust the source, --accept-findings installs it anyway"
}

// Unwrap gives the failure its wire code.
func (e *FindingsError) Unwrap() error { return &model.Error{Code: e.Code(), Message: e.Error()} }

// inspect looks at content before it is written. had is the installed copy it
// replaces, "" for a new skill: what the user already has is not news.
func (m Mutation) inspect(name, had, fetched string) error {
	if m.AcceptFindings {
		return nil
	}
	var report audit.Report
	var err error
	if had == "" {
		report, err = audit.Scan(fetched)
	} else {
		var diff audit.Diff
		diff, err = audit.Compare(had, fetched)
		report = diff.Report
	}
	if err != nil {
		return &FindingsError{Name: name, Cause: errors.New(model.IOMessage(err)), Judged: judged(name, fetched)}
	}
	var blocking []audit.Finding
	var lesser []string
	for _, f := range report.Findings {
		// What the copier leaves out is never in the installed copy, so an update
		// would name it every time.
		if had != "" && (f.Rule == "outside-link" || !skill.CarriedIntoMaster(f.File+"/x")) {
			continue
		}
		switch f.Severity {
		case audit.Block:
			blocking = append(blocking, f)
		case audit.Warn:
			if !slices.Contains(lesser, f.Rule) {
				lesser = append(lesser, f.Rule)
			}
		}
	}
	if len(blocking) > 0 {
		return &FindingsError{Name: name, Findings: blocking, Judged: judged(name, fetched)}
	}
	if len(lesser) > 0 {
		m.Log.Warnf("skill '%s' has lesser warning signs, which do not stop it: %s (details: aghub-cli audit)",
			audit.Printable(name), strings.Join(lesser, ", "))
	}
	return nil
}
