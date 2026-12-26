package skills

// Clearing up after killed runs. Every temporary entry of aghub names the
// process that made it; once that is gone, and the scope's mutation lock is
// held, nobody uses it.

import (
	"bytes"
	"cmp"
	"errors"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

func init() { lock.OnAcquire = sweep }

const (
	stagePrefix  = ".aghub-stage"  // never the only copy of anything
	backupPrefix = ".aghub-backup" // holds one moved folder under its own name
	subAgentTomb = ".aghub-tomb"
)

var (
	leftDir  = regexp.MustCompile(`^(\.aghub-stage|\.aghub-backup)-(\d+)-\d+$`)
	leftFile = regexp.MustCompile(`^\.(?:tmp|lock)-aghub-(\d+)-[A-Za-z0-9]+$`)
)

// putBack are the folders the last sweep restored: the skills whose removal or
// update was cut short. Guarded by the mutation lock.
var putBack []string

// sweep removes what killed runs left in the scope whose lock was just taken,
// and puts back what they had only moved aside. A failure is left for the next
// run: it must not stop the command that comes now.
func sweep(at lock.Scope) {
	putBack = nil
	scope := model.WriteScope{ProjectRoot: at.Root()}
	if at != lock.Global && scope.ProjectRoot == "" {
		return
	}
	var folders, trees []string // trees may hold leftovers in groups of skills too
	trees = append(AgentSkillDirs(scope), MasterStoreDir(scope))
	for _, d := range agents.All {
		if config := d.MCPPath(scope.ProjectRoot, resourceScope(scope)); config != "" {
			folders = append(folders, paths.Parent(config))
		}
		if dir := d.SubAgentDir(scope.ProjectRoot, resourceScope(scope)); dir != "" {
			original := ".md"
			if d.SubAgents.Format.TOML {
				original = ".toml"
			}
			dirs := []string{dir}
			if d.SubAgents.Format.NestedFile != "" {
				dirs = append(dirs, subfolders(dir)...)
			}
			for _, dir := range dirs {
				folders = append(folders, dir)
				unearth(dir, original)
			}
		}
	}
	if scope.ProjectRoot != "" {
		folders = append(folders, scope.ProjectRoot)
	} else {
		folders = append(folders, paths.Parent(lock.GlobalPath()), paths.AppDataDir())
		if home := paths.Home(); home != "" {
			// settings.json, and OpenCode's auth.json, which no descriptor names.
			folders = append(folders, paths.Join(home, ".claude"),
				paths.Join(cmp.Or(os.Getenv("XDG_DATA_HOME"), paths.Join(home, ".local/share")), "opencode"))
		}
	}
	for _, dir := range trees {
		// A cloned project can point these anywhere.
		if dir != "" && (scope.ProjectRoot == "" || !isLink(dir)) {
			folders = append(append(folders, dir), subfolders(dir)...)
		}
	}
	slices.Sort(folders)
	for _, dir := range slices.Compact(folders) {
		sweepFolder(dir)
	}
}

// subfolders are the folders below dir down to each skill, as discovery walks.
func subfolders(dir string) []string {
	var out []string
	entries, _ := paths.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() || leftDir.MatchString(e.Name()) {
			continue
		}
		path := paths.Join(dir, e.Name())
		out = append(out, path)
		if rootMarker(path) == markerAbsent {
			out = append(out, subfolders(path)...)
		}
	}
	return out
}

func gone(pid string) bool {
	id, err := strconv.Atoi(pid)
	return err == nil && id > 0 && processGone(id)
}

func sweepFolder(dir string) {
	entries, _ := paths.ReadDir(dir)
	for _, e := range entries {
		path := paths.Join(dir, e.Name())
		if m := leftFile.FindStringSubmatch(e.Name()); m != nil && e.Type().IsRegular() && gone(m[1]) {
			_ = os.Remove(path)
		}
		m := leftDir.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() || !gone(m[2]) {
			continue
		}
		if m[1] == stagePrefix {
			_ = paths.RemoveDirAll(path)
		} else {
			restoreFolder(dir, path)
		}
	}
}

// restoreFolder puts the folder kept in backup back into parent, or drops it
// when the skill is there. Where neither is certain it stays.
func restoreFolder(parent, backup string) {
	entries, err := paths.ReadDir(backup)
	if err != nil || len(entries) > 1 {
		return
	}
	if len(entries) == 0 {
		_ = os.Remove(backup)
		return
	}
	kept, name := paths.Join(backup, entries[0].Name()), entries[0].Name()
	target := paths.Join(parent, name)
	// Rust names every one "target", so only its content tells what it was.
	if name == "target" {
		parsed, err := skill.Parse(kept)
		if err != nil {
			return
		}
		found, err := masterSkills(parent) // hidden folders aside: kept is in one
		if err != nil {
			return
		}
		target = paths.Join(parent, sanitize.Name(parsed.Name))
		if present := find(found, parsed.Name); present != nil {
			target = Root(*present)
		}
	}
	switch _, err := os.Lstat(target); {
	case errors.Is(err, fs.ErrNotExist):
		if os.Rename(kept, target) == nil {
			putBack = append(putBack, target)
			_ = os.Remove(backup)
		}
	case err == nil && RegularMarker(paths.Join(target, "SKILL.md")) == nil:
		backup, _ = retire(backup)
		_ = paths.RemoveDirAll(backup)
	}
}

// retire renames a backup that is no longer the only copy of anything to say so,
// and returns its new name: what of it cannot be removed must never be put back.
func retire(backup string) (string, error) {
	stage := paths.Join(paths.Parent(backup), strings.Replace(paths.FileName(backup), backupPrefix, stagePrefix, 1))
	if err := os.Rename(backup, stage); err != nil {
		return backup, err
	}
	return stage, nil
}

// unearth puts back a sub-agent that a killed removal had parked. One beside
// another file of its name is that file's copy, or stays for the user.
func unearth(dir, original string) {
	entries, _ := paths.ReadDir(dir)
	for _, e := range entries {
		stem, ok := strings.CutSuffix(e.Name(), ".md"+subAgentTomb)
		if !ok || stem == "" || !e.Type().IsRegular() {
			continue
		}
		tomb, file := paths.Join(dir, e.Name()), paths.Join(dir, stem+original)
		switch _, err := os.Lstat(file); {
		case errors.Is(err, fs.ErrNotExist):
			_ = os.Rename(tomb, file)
		case err == nil:
			kept, err := os.ReadFile(tomb)
			if there, err2 := os.ReadFile(file); err == nil && err2 == nil && bytes.Equal(kept, there) {
				_ = os.Remove(tomb)
			}
		}
	}
}
