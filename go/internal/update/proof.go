package update

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/skill"
)

type blob struct{ rel, oid string }

// Manifest is one read of an installed folder: its hashes and, when the folder
// can be compared with a git tree, each file's blob id.
type Manifest struct {
	Raw, Comparison string
	SkillName       string // frontmatter name of SKILL.md
	HasName         bool
	files           []blob // sorted
	intact          bool
}

// ReadManifest hashes dir.
func ReadManifest(dir string) (*Manifest, error) {
	m := &Manifest{intact: true}
	var rel string
	var hasher *git.BlobHasher
	var skillMD []byte
	capturing := false
	raw, comparison, err := skill.FolderHashesWith(dir, func(e skill.FileEvent) {
		switch e.Kind {
		case skill.FileBegin:
			if !spelledNatively(e.Rel, e.Native) || !skill.CarriedIntoMaster(e.Native) {
				m.intact = false
			}
			rel, hasher = e.Rel, git.NewBlobHasher(e.Len)
			if capturing = e.Rel == "SKILL.md"; capturing {
				skillMD = []byte{}
			}
		case skill.FileBytes:
			hasher.Update(e.Bytes)
			if capturing {
				skillMD = append(skillMD, e.Bytes...)
			}
		case skill.FileEnd:
			capturing = false
			if oid, ok := hasher.Finish(); ok {
				m.files = append(m.files, blob{rel, oid})
			} else {
				m.intact = false
			}
		}
	})
	if err != nil {
		return nil, err
	}
	m.Raw, m.Comparison = raw, comparison
	sortBlobs(m.files)
	if skillMD != nil && utf8.Valid(skillMD) {
		if parsed, err := skill.ParseSkillMD(string(skillMD)); err == nil {
			m.SkillName, m.HasName = parsed.Name, true
		}
	}
	return m, nil
}

func sortBlobs(files []blob) {
	slices.SortFunc(files, func(a, b blob) int {
		if c := strings.Compare(a.rel, b.rel); c != 0 {
			return c
		}
		return strings.Compare(a.oid, b.oid)
	})
}

func (m *Manifest) equal(o *Manifest) bool {
	return m.Raw == o.Raw && m.Comparison == o.Comparison && m.intact == o.intact &&
		m.SkillName == o.SkillName && m.HasName == o.HasName && slices.Equal(m.files, o.files)
}

// spelledNatively reports that rel is exactly the on-disk spelling.
func spelledNatively(rel, native string) bool {
	if !utf8.ValidString(native) {
		return false
	}
	if isWindows {
		native = strings.ReplaceAll(native, `\`, "/")
	} else if strings.Contains(native, `\`) {
		return false
	}
	return native == rel
}

// proves reports that the tree's folder is certainly identical to the manifest.
// Anything uncertain answers false, which only costs a download.
func proves(tree git.RepoTree, folder string, m *Manifest) bool {
	if folder == "" || !m.intact {
		return false
	}
	prefix := folder + "/"
	var upstream []blob
	folded := map[string]string{}
	for _, e := range tree.Entries {
		rel, ok := strings.CutPrefix(e.Path, prefix)
		if !ok {
			continue
		}
		parts := strings.Split(e.Path, "/")
		if e.Mode == git.Symlink || !skill.CarriedIntoMaster(rel) || !isASCII(e.Path) || !git.IsValidEntryPath(e.Path) ||
			slices.Contains(parts, ".git") || slices.Contains(parts, "node_modules") {
			return false
		}
		// Two spellings of one name would collide on a case-folding disk.
		end := 0
		for _, part := range strings.Split(rel, "/") {
			end += len(part)
			spelled := rel[:end]
			key := asciiLower(spelled)
			if previous, seen := folded[key]; seen && previous != spelled {
				return false
			}
			folded[key] = spelled
			end++
		}
		if e.Mode == git.Regular || e.Mode == git.Executable {
			upstream = append(upstream, blob{rel, asciiLower(e.OID)})
		}
	}
	sortBlobs(upstream)
	return slices.ContainsFunc(upstream, func(b blob) bool { return b.rel == "SKILL.md" }) && slices.Equal(upstream, m.files)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
