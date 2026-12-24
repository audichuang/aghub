package load

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/serdeyaml"
)

type skillWalk struct {
	names   []string
	seen    map[string]bool
	failure error // the first one; the walk goes on
}

// skillNames lists the skills under dirs, one per name.
func skillNames(dirs []string) ([]string, error) {
	w := &skillWalk{seen: map[string]bool{}}
	for _, dir := range dirs {
		w.dir(dir)
		if w.failure != nil {
			return nil, w.failure
		}
	}
	return w.names, nil
}

func (w *skillWalk) fail(path string, err error) {
	if w.failure == nil {
		w.failure = &model.Error{Code: model.CodeIO, Message: "IO error: " + path + ": " + model.IOMessage(err)}
	}
}

func absent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func (w *skillWalk) dir(dir string) {
	entries, err := paths.ReadDir(dir)
	if err != nil && !absent(err) {
		w.fail(dir, err)
	}
	for _, entry := range entries {
		path := paths.Join(dir, entry.Name())
		info, err := os.Stat(path)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				w.fail(path, err)
			}
			continue
		}
		if !info.IsDir() {
			continue
		}
		name, err := skillName(path)
		switch {
		case err != nil:
			w.fail(path, err)
		case name == nil:
			w.dir(path) // a group directory, or a manifest that does not parse
		case !w.seen[*name]:
			w.seen[*name] = true
			w.names = append(w.names, *name)
		}
	}
}

// skillName reads the name of the skill at path, nil when it is not one. The
// error is a manifest that is there and cannot be read.
func skillName(path string) (*string, error) {
	var manifest string
	unknown := false
	for _, file := range []string{"SKILL.md", "skill.md"} {
		info, err := os.Stat(paths.Join(path, file))
		switch {
		case err == nil && info.Mode().IsRegular():
			manifest = file
		case err != nil && !absent(err):
			unknown = true
		}
		if manifest != "" {
			break
		}
	}
	if manifest == "" && !unknown {
		return nil, nil
	}
	for _, file := range []string{"SKILL.md", "skill.md"} {
		if _, err := os.Stat(paths.Join(path, file)); err != nil {
			continue
		}
		content, err := os.ReadFile(paths.Join(path, file))
		switch {
		case errors.Is(err, syscall.EISDIR):
			return nil, nil
		case err != nil:
			return nil, err
		case !utf8.Valid(content):
			return nil, nil
		}
		return frontmatterName(string(content)), nil
	}
	return nil, nil
}

// frontmatterName is the name of a manifest that has a string name and
// description.
func frontmatterName(content string) *string {
	parts := strings.SplitN(content, "---", 3)
	if len(parts) < 3 || parts[0] != "" {
		return nil
	}
	node, err := serdeyaml.Parse(parts[1])
	if err != nil || node == nil || node.Kind != serdeyaml.Mapping {
		return nil
	}
	name, description := serdeyaml.Get(node, "name"), serdeyaml.Get(node, "description")
	if name == nil || name.Tag != serdeyaml.Str || name.Custom != "" ||
		description == nil || description.Tag != serdeyaml.Str || description.Custom != "" {
		return nil
	}
	return &name.Value
}
