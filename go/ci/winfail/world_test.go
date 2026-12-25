//go:build windows && winfail

package winfail

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	gopath "path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	_ "modernc.org/sqlite"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/inference"
	"github.com/audichuang/aghub/go/internal/model"
)

// profilePaths is every place under the real home that the CLI or an agent
// owns.
func profilePaths() []string {
	out := []string{}
	for _, name := range []string{".aghub", ".agents", ".claude", ".claude.json", ".codex", ".config"} {
		out = append(out, filepath.Join(home, name))
	}
	for _, d := range agents.All {
		out = append(out, d.DataDir(), d.MCPPath("", model.GlobalOnly), d.SubAgentDir("", model.GlobalOnly))
		out = append(out, d.SkillReadPaths("", model.GlobalOnly)...)
	}
	out = slices.DeleteFunc(out, func(p string) bool { return !strings.HasPrefix(p, home+string(os.PathSeparator)) })
	slices.Sort(out)
	out = slices.Compact(out)
	// Only the outermost ones.
	var top []string
	for _, p := range out {
		if !slices.ContainsFunc(top, func(t string) bool { return strings.HasPrefix(p, t+string(os.PathSeparator)) }) {
			top = append(top, p)
		}
	}
	return top
}

func wipeProfile() {
	for _, path := range profilePaths() {
		remove(path)
	}
}

// remove deletes a tree, clearing attributes and ACL denials a scenario left.
// Links are removed, never followed.
func remove(path string) {
	if _, err := os.Lstat(path); err != nil {
		return
	}
	if os.RemoveAll(path) == nil {
		return
	}
	exec.Command("icacls", path, "/reset", "/T", "/C", "/L", "/Q").Run()
	exec.Command("attrib", "-r", "-h", "-s", path).Run()
	exec.Command("attrib", "-r", "-h", "-s", path+`\*`, "/s", "/d", "/l").Run()
	if err := os.RemoveAll(path); err != nil {
		panic("cannot clean up: " + err.Error())
	}
}

// world is the files of one run: the real profile, a project, the app data
// directory and a folder of sources.
type world struct {
	t    testing.TB
	root string
	// project, data and src are under root, or on another volume.
	project, data, src string
	extra              []string // further trees the snapshot reads
	id                 string   // the provider a command line names as {id}
	fault              string   // what is in the way, for a hung run
	env                map[string]string
	undo               []func()
}

// placement moves parts of a world elsewhere before any file is written.
type placement func(*world)

func newWorld(t testing.TB, place ...placement) *world {
	t.Helper()
	wipeProfile()
	root := filepath.Join(base, "w")
	remove(root)
	w := &world{t: t, root: root, project: filepath.Join(root, "proj"), data: filepath.Join(root, "data"),
		src: filepath.Join(root, "src"), env: map[string]string{}}
	for _, p := range place {
		p(w)
	}
	// The project root marker: without one "-p" only tests the refusal.
	for _, dir := range []string{w.project, filepath.Join(w.project, ".git"), filepath.Join(w.project, ".claude"),
		w.data, w.src, filepath.Join(root, "bin")} {
		check(os.MkdirAll(dir, 0o755))
	}
	return w
}

var (
	advapi32      = windows.NewLazySystemDLL("advapi32.dll")
	credEnumerate = advapi32.NewProc("CredEnumerateW")
	credDelete    = advapi32.NewProc("CredDeleteW")
	credFree      = advapi32.NewProc("CredFree")
)

// wipeCredentials removes the provider keys the runs stored: the Credential
// Manager refuses new ones (error 8) once a few thousand have piled up.
func wipeCredentials() {
	filter, err := windows.UTF16PtrFromString("provider:*")
	check(err)
	var count uint32
	var list **struct {
		flags, kind uint32
		target      *uint16
	}
	if ok, _, _ := credEnumerate.Call(uintptr(unsafe.Pointer(filter)), 0, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&list))); ok == 0 {
		return // none
	}
	defer credFree.Call(uintptr(unsafe.Pointer(list)))
	for _, c := range unsafe.Slice(list, count) {
		if strings.HasSuffix(windows.UTF16PtrToString(c.target), ".aghub.inference_provider") {
			credDelete.Call(uintptr(unsafe.Pointer(c.target)), uintptr(c.kind), 0)
		}
	}
}

// close undoes the faults and removes everything.
func (w *world) close() {
	w.release()
	wipeCredentials()
	wipeProfile()
	remove(w.root)
}

// release undoes what a fault did to the world.
func (w *world) release() {
	for i := len(w.undo) - 1; i >= 0; i-- {
		w.undo[i]()
	}
	w.undo = nil
}

// path expands "~", "$P", "$D", "$S" and "{id}".
func (w *world) path(s string) string {
	return filepath.FromSlash(w.expand(s))
}

func (w *world) expand(s string) string {
	if rest, ok := strings.CutPrefix(s, "~"); ok {
		s = home + rest
	}
	return strings.NewReplacer("$P", w.project, "$D", w.data, "$S", w.src, "{id}", w.id).Replace(s)
}

func (w *world) write(path, content string) {
	path = w.path(path)
	check(os.MkdirAll(filepath.Dir(path), 0o755))
	check(os.WriteFile(path, []byte(content), 0o644))
}

// environ is the whole environment of a run: no agent home override, and only
// System32 and the fake claude on PATH.
func (w *world) environ() []string {
	env := map[string]string{
		"USERPROFILE":    home,
		"HOME":           home,
		"APPDATA":        filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA":   filepath.Join(home, "AppData", "Local"),
		"AGHUB_DATA_DIR": w.data,
		// Without it Rust finds no claude.exe.
		"PATHEXT": ".COM;.EXE;.BAT;.CMD",
		"PATH":    filepath.Join(w.root, "bin") + ";" + filepath.Join(os.Getenv("SystemRoot"), "System32"),
	}
	for _, key := range []string{"SystemRoot", "TEMP", "TMP"} {
		env[key] = os.Getenv(key)
	}
	maps.Copy(env, w.env)
	var out []string
	for _, key := range slices.Sorted(maps.Keys(env)) {
		out = append(out, key+"="+env[key])
	}
	return out
}

// args splits a command line; "+" stands for a space within one word.
func (w *world) args(line string) []string {
	words := strings.Fields(line)
	for i := range words {
		words[i] = w.expand(strings.ReplaceAll(words[i], "+", " "))
	}
	return words
}

type result struct {
	code           int
	stdout, stderr string
}

func (r result) String() string {
	return fmt.Sprintf("exit %d\nstdout: %s\nstderr: %s", r.code, clip(r.stdout), clip(r.stderr))
}

func clip(s string) string {
	if len(s) > 600 {
		return s[:600] + "..."
	}
	return s
}

// command prepares a process without starting it.
func (w *world) command(ctx context.Context, bin, line string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, w.args(line)...)
	cmd.Env = w.environ()
	cmd.Dir = w.project // every command takes -p or not; -g is the default
	return cmd
}

// run runs one command line. A process that does not end is a failure.
func (w *world) run(bin, line string) result {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := w.command(ctx, bin, line)
	// Who was around when a run dragged on: a stuck child keeps the pipes open.
	slow := time.AfterFunc(45*time.Second, func() {
		out, _ := exec.Command("powershell", "-NoProfile", "-Command",
			"Get-CimInstance Win32_Process | Where-Object { $_.Name -match 'aghub|claude|winfail|tool' } | ForEach-Object { '{0} {1} {2} {3}' -f $_.ProcessId,$_.ParentProcessId,$_.Name,$_.CommandLine }").CombinedOutput()
		w.t.Logf("slow run, fault %q: %s %q\n%s", w.fault, bin, line, out)
	})
	defer slow.Stop()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if ctx.Err() != nil {
		w.t.Fatalf("%s %q hung, fault %q", bin, line, w.fault)
	}
	if err != nil && !errors.As(err, &exit) {
		w.t.Fatalf("%s %q: %v", bin, line, err)
	}
	return result{cmd.ProcessState.ExitCode(), normalize(stdout.String()), normalize(stderr.String())}
}

var variable = []struct {
	pattern *regexp.Regexp
	with    string
}{
	{regexp.MustCompile(`\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)?`), "<TIME>"},
	{regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`), "<UUID>"},
	{regexp.MustCompile(`\.tmp[A-Za-z0-9]{6}\b`), ".tmpXXXXXX"},
	{regexp.MustCompile(`\.lock\.[A-Za-z0-9]+\b`), ".lock.X"},
	{regexp.MustCompile(`\.settings\.json\.\d+\.\d+\.tmp`), ".settings.json.X.tmp"},
	{regexp.MustCompile(`\.\d+\.claude-tmp`), ".X.claude-tmp"}, // the fake claude's
}

// normalize removes what differs from run to run.
func normalize(s string) string {
	for _, v := range variable {
		s = v.pattern.ReplaceAllString(s, v.with)
	}
	return s
}

// tree is what a world holds: "dir", "link <target>" or "file <content>".
type tree map[string]string

// snapshot reads every file of the world, and the provider database by its rows.
func (w *world) snapshot() tree {
	w.t.Helper()
	out := tree{}
	roots := append(profilePaths(), w.project, w.data, w.src, filepath.Join(w.root, "elsewhere"))
	for _, root := range append(roots, w.extra...) {
		w.walk(out, root, w.name(root), true)
	}
	return out
}

// name is a path as the snapshot spells it, the same for every run.
func (w *world) name(path string) string {
	for _, r := range []struct{ dir, name string }{{w.project, "$P"}, {w.data, "$D"}, {w.src, "$S"}, {w.root, "$W"}, {home, "~"}} {
		if rest, ok := strings.CutPrefix(path, r.dir); ok && (rest == "" || rest[0] == '\\') {
			return r.name + filepath.ToSlash(rest)
		}
	}
	return filepath.ToSlash(path)
}

func (w *world) walk(out tree, path, name string, isRoot bool) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		out[name] = "unreadable"
		return
	}
	// Junctions and symlinks alike. A root that is one is also read through.
	if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		target, _ := os.Readlink(path)
		out[name] = "link " + w.name(strings.TrimPrefix(target, `\??\`))
		if !isRoot {
			return
		}
		if info, err = os.Stat(path); err != nil {
			return
		}
	}
	if info.IsDir() {
		if out[name] == "" {
			out[name] = "dir"
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			out[name] = "unreadable"
			return
		}
		for _, e := range entries {
			w.walk(out, filepath.Join(path, e.Name()), name+"/"+normalize(e.Name()), false)
		}
		return
	}
	base := filepath.Base(path)
	switch {
	// The lock file stays, and is empty; the database is read through SQLite.
	case base == ".aghub-mutation.lock", strings.HasPrefix(base, inference.FileName) && base != inference.FileName:
		return
	case base == inference.FileName:
		out[name] = "file " + dump(path)
		return
	}
	content, err := os.ReadFile(path)
	if err != nil {
		out[name] = "unreadable"
		return
	}
	out[name] = strings.TrimPrefix(out[name]+" ", " ") + "file " + normalize(string(content))
}

// dump is the rows of every table, so that two databases compare by content.
func dump(path string) string {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return "unopenable: " + err.Error()
	}
	defer db.Close()
	var ok string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&ok); err != nil || ok != "ok" {
		return fmt.Sprintf("corrupt: %q %v", ok, err)
	}
	var out []string
	for _, table := range []string{"inference_providers", "inference_models", "agent_provider_bindings"} {
		rows, err := db.Query("SELECT * FROM " + table)
		if err != nil {
			continue // no schema yet
		}
		columns, _ := rows.Columns()
		for rows.Next() {
			values := make([]any, len(columns))
			for i := range values {
				values[i] = new(any)
			}
			check(rows.Scan(values...))
			line := table
			for _, v := range values {
				line += fmt.Sprintf(" |%v", *v.(*any))
			}
			out = append(out, normalize(line))
		}
		rows.Close()
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

// temporary matches the names a write gives its own scratch files.
var temporary = regexp.MustCompile(`(^\.tmpXXXXXX|^\.lock\.|\.tmp$|-tmp$|-clone-\d+$|-backup-\d+$|\.aghub-tomb$)`)

// verdict is how the state after a run relates to the states before it and after
// a clean one.
type verdict struct {
	torn      []string // neither the old nor the new version
	leftovers []string // scratch files that stayed
	old, new  bool     // every file is the old, or the new, version
}

// resolved spells a relative link as the absolute one it stands for: a build
// that falls back to a junction reaches the same place.
func resolved(name, entry string) string {
	if target, ok := strings.CutPrefix(entry, "link "); ok && strings.HasPrefix(target, "..") {
		return "link " + gopath.Join(gopath.Dir(name), target)
	}
	return entry
}

func judge(before, clean, after tree) verdict {
	var v verdict
	v.old, v.new = true, true
	for _, path := range slices.Sorted(maps.Keys(union(before, clean, after))) {
		was, will, is := resolved(path, before[path]), resolved(path, clean[path]), resolved(path, after[path])
		if is == "dir" || (is == "" && (was == "dir" || will == "dir")) {
			continue
		}
		if was == "" && will == "" {
			if temporary.MatchString(path[strings.LastIndex(path, "/")+1:]) {
				v.leftovers = append(v.leftovers, path)
			} else {
				v.torn = append(v.torn, path+" appeared: "+clip(is))
				v.old, v.new = false, false
			}
			continue
		}
		if is != was {
			v.old = false
		}
		if is != will {
			v.new = false
		}
		if is != was && is != will {
			v.torn = append(v.torn, fmt.Sprintf("%s is neither version\n  old: %s\n  new: %s\n  is:  %s", path, clip(was), clip(will), clip(is)))
		}
	}
	// A Master skill folder is one thing: some of its new files only is torn.
	missing, present := map[string]bool{}, map[string]bool{}
	for path, will := range clean {
		folder := master.FindString(path)
		if folder == "" || will == "dir" || before[path] != "" {
			continue
		}
		if after[path] == "" {
			missing[folder] = true
		} else {
			present[folder] = true
		}
	}
	for folder := range missing {
		if present[folder] {
			v.torn = append(v.torn, folder+" holds only part of the skill")
		}
	}
	return v
}

var master = regexp.MustCompile(`^(~|\$P)/\.aghub/[^/]+/`)

func union(trees ...tree) tree {
	out := tree{}
	for _, t := range trees {
		maps.Copy(out, t)
	}
	return out
}

// diff lists the paths on which two snapshots differ.
func diff(a, b tree) string {
	var out []string
	for _, path := range slices.Sorted(maps.Keys(union(a, b))) {
		if a[path] != b[path] {
			out = append(out, fmt.Sprintf("  %s\n    rust: %s\n    go:   %s", path, clip(a[path]), clip(b[path])))
		}
	}
	return strings.Join(out[:min(len(out), 8)], "\n")
}
