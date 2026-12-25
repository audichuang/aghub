package api

import (
	"cmp"
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/unidata"
	"github.com/audichuang/aghub/go/internal/skills"
)

func init() {
	handle("GET /skills/content", skillContent)
	handle("GET /skills/tree", skillTree)
	handle("GET /skills/lock/global", globalSkillLock)
	handle("GET /skills/lock/project", projectSkillLock)
	handle("POST /skills/open", openSkillFolder)
	handle("POST /skills/edit", editSkillFolder)
}

// readable reads ?path, ?scope and ?project_root and returns path resolved,
// with the folders a read may stay inside. Outside them is refused.
func (r *request) readable(rootOf func(string) string, missing string) (string, []string, error) {
	path, ok := r.param("path")
	if !ok {
		return "", nil, statusError(http.StatusUnprocessableEntity)
	}
	s, err := r.scope()
	if err != nil {
		return "", nil, err
	}
	s = s.forMCP()
	path = rootOf(skills.ExpandTilde(path))
	roots := skills.ReadRoots(s.kind(), s.root)
	if real, ok := skills.Contained(path, roots); ok {
		return real, roots, nil
	}
	if !paths.Exists(path) {
		return "", nil, fail(http.StatusNotFound, missing, "Skill path not found")
	}
	return "", nil, fail(http.StatusForbidden, "SKILL_PATH_OUTSIDE_ROOT",
		"Refusing to read: resolved path is outside the allow-listed skills roots")
}

func skillContent(r *request) (any, error) {
	path, _, err := r.readable(func(path string) string { return path }, "SKILL_FILE_NOT_FOUND")
	if err != nil {
		return nil, err
	}
	unreadable := func(why string) error {
		return fail(http.StatusNotFound, "SKILL_FILE_NOT_FOUND", "Failed to read skill file: "+why)
	}
	text, err := paths.ReadFile(path)
	if err != nil {
		return nil, unreadable(model.IOMessage(err))
	}
	if !utf8.Valid(text) {
		return nil, unreadable(errBadUTF8.Error())
	}
	parsed, err := skill.ParseSkillMD(string(text))
	if err != nil {
		return nil, fail(http.StatusBadRequest, "INVALID_SKILL_FORMAT", "Invalid skill format: "+err.Error())
	}
	return parsed.Content, nil
}

type treeNode struct {
	Name     string     `json:"name"`
	Path     string     `json:"path"`
	Kind     string     `json:"kind"`
	Children []treeNode `json:"children"`
}

// skillNode builds the tree under path, which is real on disk; above are the
// folders on the way to it, as they are on disk. A link is followed only while
// it stays inside roots and does not lead back to one of them, and is left out
// otherwise. Rust follows a loop until the system refuses the path, which takes
// seconds and ends in a 404 with two links.
func skillNode(path, real string, above, roots []string) (treeNode, error) {
	node := treeNode{Name: path, Path: path, Kind: "file", Children: []treeNode{}}
	info, err := os.Stat(path)
	if err != nil {
		return node, fail(http.StatusNotFound, "SKILL_PATH_NOT_FOUND",
			"Failed to read skill path metadata: "+model.IOMessage(err))
	}
	if i := strings.LastIndexAny(path, "/"+string(os.PathSeparator)); i >= 0 && i < len(path)-1 {
		node.Name = path[i+1:]
	}
	if !info.IsDir() {
		return node, nil
	}
	node.Kind = "directory"
	entries, err := paths.ReadDir(path)
	if err != nil && len(entries) == 0 && !errors.Is(err, fs.ErrNotExist) {
		return node, fail(http.StatusNotFound, "SKILL_DIRECTORY_NOT_FOUND",
			"Failed to read skill directory: "+model.IOMessage(err))
	}
	above = append(above, real)
	targets := map[string]string{}
	entries = slices.DeleteFunc(entries, func(e os.DirEntry) bool {
		child := paths.Join(path, e.Name())
		if !skills.IsLink(child) {
			return false
		}
		target, ok := skills.Contained(child, roots)
		targets[e.Name()] = target
		return !ok || slices.ContainsFunc(above, func(dir string) bool { return skills.Within(dir, target) })
	})
	// Folders first, by the entry itself (a link is a file here), then by name.
	rank := func(e os.DirEntry) int {
		if e.IsDir() {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(entries, func(a, b os.DirEntry) int {
		return cmp.Or(rank(a)-rank(b), cmp.Compare(unidata.Lower(a.Name()), unidata.Lower(b.Name())))
	})
	for _, e := range entries {
		next, linked := targets[e.Name()]
		if !linked {
			next = paths.Join(real, e.Name())
		}
		child, err := skillNode(paths.Join(path, e.Name()), next, above, roots)
		if err != nil {
			return node, err
		}
		node.Children = append(node.Children, child)
	}
	return node, nil
}

func skillTree(r *request) (any, error) {
	path, roots, err := r.readable(skills.SourceRoot, "SKILL_PATH_NOT_FOUND")
	if err != nil {
		return nil, err
	}
	return skillNode(path, path, nil, roots)
}

func globalSkillLock(*request) (any, error) {
	type entry struct {
		Name            string  `json:"name"`
		Source          string  `json:"source"`
		SourceType      string  `json:"sourceType"`
		SourceURL       string  `json:"sourceUrl"`
		SkillPath       *string `json:"skillPath,omitempty"`
		SkillFolderHash string  `json:"skillFolderHash"`
		ContentHash     *string `json:"contentHash,omitempty"`
		InstalledAt     string  `json:"installedAt"`
		UpdatedAt       string  `json:"updatedAt"`
		PluginName      *string `json:"pluginName,omitempty"`
	}
	file := lock.ReadGlobal()
	out := struct {
		Version  uint32    `json:"version"`
		Skills   []entry   `json:"skills"`
		Selected *[]string `json:"lastSelectedAgents,omitempty"`
	}{file.Version, []entry{}, file.LastSelectedAgents}
	for _, name := range slices.Sorted(maps.Keys(file.Skills)) {
		e := file.Skills[name]
		out.Skills = append(out.Skills, entry{name, git.StripSourceCredentials(e.Source), e.SourceType,
			git.StripSourceCredentials(e.SourceURL), e.SkillPath, e.SkillFolderHash, e.ContentHash,
			e.InstalledAt, e.UpdatedAt, e.PluginName})
	}
	return out, nil
}

func projectSkillLock(r *request) (any, error) {
	type entry struct {
		Name         string `json:"name"`
		Source       string `json:"source"`
		SourceType   string `json:"sourceType"`
		ComputedHash string `json:"computedHash"`
	}
	root := ""
	if v := r.optional("project_path"); v != nil {
		root = *v
	} else if cwd, err := paths.Getwd(); err == nil {
		root = cwd
	}
	// "" names the lock of the working directory.
	file := lock.ReadLocal(cmp.Or(root, "."))
	out := struct {
		Version uint32  `json:"version"`
		Skills  []entry `json:"skills"`
	}{file.Version, []entry{}}
	for _, name := range slices.Sorted(maps.Keys(file.Skills)) {
		e := file.Skills[name]
		out.Skills = append(out.Skills, entry{name, git.StripSourceCredentials(e.Source), e.SourceType, e.ComputedHash})
	}
	return out, nil
}
