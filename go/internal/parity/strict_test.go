//go:build strict

package parity

// What a write leaves when something outside stops it: a kill, a full disk,
// another program on the file, a denied access, another writer. Every file has
// to be its old or its new version, and running the command again has to finish.
//
//	go test -tags strict -run TestStrict ./internal/parity
//
// $AGHUB_STRICT_KILLS sets the kills per command (20); $AGHUB_STRICT_SMALL names
// a small volume for TestStrictDiskFull to fill.

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/inference"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/testhome"
)

// Large enough that a write takes a while and needs new disk blocks.
var filler = strings.Repeat("x", 200_000)

func strictWorld(s *sandbox) {
	claude := "{\n  \"mcpServers\": {\n    \"old\": {\"type\": \"stdio\", \"command\": \"old\"}\n  },\n  \"history\": \"" + filler + "\"\n}\n"
	s.write(filepath.Join(s.Home, ".claude.json"), claude)
	s.write(filepath.Join(s.Project, ".mcp.json"), claude)
	s.write(filepath.Join(s.Home, ".codex", "config.toml"),
		"# kept\nmodel = \"gpt\"\n\n[mcp_servers.old]\ncommand = \"old\" # why\n\n[other]\nhistory = \""+filler+"\"\n")
	for _, dir := range []string{s.Home, s.Project} {
		s.write(filepath.Join(dir, ".claude", "agents", "one.md"), "---\nname: one\ndescription: d\n---\n\n"+filler+"\n")
	}
	s.write(filepath.Join(s.Vars["AGHUB_DATA_DIR"], "agents.json"), `{"disabled":["zed"]}`)
	for _, name := range []string{"kept", "gone"} {
		for _, dir := range []string{s.Home, s.Project} {
			s.write(filepath.Join(dir, ".aghub", name, "SKILL.md"), manifest(name)+filler)
			dirLink(s, filepath.Join(dir, ".aghub", name), filepath.Join(dir, ".claude", "skills", name))
		}
	}
	s.write(filepath.Join(s.Root, "src", "pk", "SKILL.md"), manifest("pk"))
	for i := range 4 {
		s.write(filepath.Join(s.Root, "src", "pk", "references", strconv.Itoa(i)+".md"), filler)
	}
	var entries []locked
	for _, name := range []string{"kept", "gone", "ghost"} {
		entries = append(entries, locked{name: name, source: "o/r", sourceType: "github", url: "u", path: "SKILL.md"})
	}
	lockGlobal(s, entries...)
	projectLock(s, entries...)
	goDB(s)
	sqlite(s, seedRows...)
	s.Vars["AGHUB_TEST_CREDENTIAL_FILE"] = filepath.Join(s.Root, "keys.json")
	s.write(filepath.Join(s.Root, "keys.json"), `{"`+idA+`":"sk-old-123456789"}`)
}

type strictWrite struct {
	args    string // "@" runs it in the project
	fixture func(*sandbox)
	// stale is part of the paths that running an interrupted command again leaves
	// old, in the released Rust build too.
	stale string
	// killed is the same after a kill only, refused after a denied access only.
	killed, refused string
}

func strictWrites(t *testing.T) []strictWrite {
	up := newUpstream(t)
	fetched := func(s *sandbox) {
		gitSandbox(s, map[string]string{"https://fixture.invalid/": up.url})
		everyVerdict(s)
	}
	var out []strictWrite
	for _, args := range []string{
		"add mcps -n new -c run", "update mcps old -c other", "delete mcps old --yes",
		"-a codex add mcps -n new -c run", "-a codex disable mcps old", "@add mcps -p -n new -c run",
		"-a claude add sub-agents -n two -d d --instruction x", "-a claude update sub-agents one -d changed",
		"-a claude delete sub-agents one --yes", "@-a claude update sub-agents one -p -d changed", "-a claude transfer skill --from-agent claude --name kept --to codex",
		"prune-lock --yes", "agents disable codex", "inference update " + idA + " --display-name Changed", "inference delete " + idA + " --yes",
	} {
		out = append(out, strictWrite{args: args, fixture: strictWorld})
	}
	for _, args := range []string{"add skills --from <ROOT>/src/pk", "@add skills -p --from <ROOT>/src/pk"} {
		// A half copied Master "does not parse" and has to be deleted by hand.
		out = append(out, strictWrite{args: args, fixture: strictWorld, killed: "pk"})
	}
	for _, args := range []string{"delete skills gone --yes", "@delete skills gone -p --yes"} {
		// The link goes first, and then no agent has the skill any more.
		out = append(out, strictWrite{args: args, fixture: strictWorld, refused: "gone"})
	}
	for _, args := range []string{"source sync o/r -g --update --yes", "apply-update skills --outdated -g --yes"} {
		// The skill is current by its content, so nobody records it in the lock.
		out = append(out, strictWrite{args: args, fixture: fetched, stale: ".skill-lock.json#"})
	}
	return out
}

// bench runs one command again and again, each time on a new copy of its world.
type bench struct {
	strictWrite
	t             *testing.T
	base          string
	s             *sandbox
	before, after map[string]string
	took          time.Duration
}

func newBench(t *testing.T, w strictWrite, base string) *bench {
	t.Helper()
	b := &bench{strictWrite: w, t: t, base: base}
	b.reset()
	b.before = b.files()
	start := time.Now()
	if code, said := b.run(w.args); code != 0 {
		t.Fatalf("undisturbed: exit %d\n%s", code, said)
	}
	b.took = time.Since(start)
	b.after = b.files()
	if len(changed(b.before, b.after)) == 0 {
		t.Fatal("the command changes nothing")
	}
	return b
}

func (b *bench) reset() {
	b.t.Helper()
	if b.s != nil {
		b.s.wipe()
		testhome.Unrestrict(b.s.Root)
		if err := os.RemoveAll(b.s.Root); err != nil {
			b.t.Fatal(err)
		}
	}
	b.s = newSandbox(b.t, b.base, "g")
	temp := filepath.Join(b.s.Root, "tmp")
	b.s.mkdir(temp)
	for _, key := range []string{"TMPDIR", "TEMP", "TMP"} {
		b.s.Vars[key] = temp
	}
	b.s.mkdir(filepath.Join(b.s.Project, ".git"))
	b.s.mkdir(filepath.Join(b.s.Project, ".claude"))
	b.fixture(b.s)
}

func (b *bench) command(args string) *exec.Cmd {
	at := *b.s
	at.Dir = at.Home
	if rest, ok := strings.CutPrefix(args, "@"); ok {
		args, at.Dir = rest, at.Project
	}
	bin := goBin
	if os.Getenv("AGHUB_STRICT_RUST") != "" { // to see whether Rust does the same
		bin = oracleBin
	}
	return at.command(bin, words(strings.ReplaceAll(args, "<ROOT>", at.Root))...)
}

func (b *bench) run(args string) (int, string) {
	cmd := b.command(args)
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

// What an interrupted write may leave beside the files it was writing.
var strictLeftover = regexp.MustCompile(`\.tmp|\.lock\.\w+$|\.db-|staging|\.aghub-|quarantine|[/\\]tmp[/\\]`)

// files is what an agent or aghub would read in the sandbox, by path. The key
// file is the tests' own store, which is not written safely.
func (b *bench) files() map[string]string {
	b.t.Helper()
	out := map[string]string{}
	for _, root := range append([]string{b.s.Root}, leftovers()...) {
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if path == filepath.Join(b.s.Root, "bin") {
				return filepath.SkipDir
			}
			name := b.s.normalize(path)
			switch {
			case d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
				target, _ := os.Readlink(path)
				out[name] = "-> " + target
			case d.IsDir(), d.Name() == "keys.json", d.Name() == ".aghub-mutation.lock", strings.Contains(path, ".db-"):
			case d.Name() == inference.FileName:
				out[name] = databaseRows(b.t, path)
			default:
				content, err := os.ReadFile(path)
				if err != nil {
					content = []byte(err.Error())
				}
				text := timestamp.ReplaceAllString(string(content), "<TIME>")
				// One command may update several skills, each on its own.
				var lock struct{ Skills map[string]json.RawMessage }
				if strings.HasSuffix(name, "lock.json") && json.Unmarshal([]byte(text), &lock) == nil {
					for skill, entry := range lock.Skills {
						var fields map[string]any
						json.Unmarshal(entry, &fields)
						out[name+"#"+skill] = fmt.Sprint(fields)
					}
				} else {
					out[name] = text
				}
			}
			return nil
		})
	}
	return out
}

// changed lists the paths that differ, temp files left out.
func changed(want, got map[string]string) []string {
	var out []string
	for path := range want {
		if text, ok := got[path]; !ok || text != want[path] {
			out = append(out, path)
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok && !strictLeftover.MatchString(path) {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

// intact fails for a file that is neither its old nor its new version; new files
// named by partial may be half written.
func (b *bench) intact(what, partial string) {
	b.t.Helper()
	now := b.files()
	for path, text := range now {
		old, had := b.before[path]
		fresh, has := b.after[path]
		if !(had && text == old || has && text == fresh || strictLeftover.MatchString(path) ||
			!had && partial != "" && strings.Contains(path, partial)) {
			b.t.Errorf("%s: %s is neither old nor new: %.200q", what, path, text)
		}
	}
	for path := range b.before {
		if _, ok := now[path]; !ok && b.after[path] != "" {
			b.t.Errorf("%s: %s is gone", what, path)
		}
	}
}

// finishes runs the command again, after a repair if need be.
func (b *bench) finishes(what string, stale ...string) {
	b.t.Helper()
	rest := func() []string {
		return slices.DeleteFunc(changed(b.after, b.files()), func(path string) bool {
			// Windows makes a link in two steps, an empty folder first. Killed in
			// between, Rust and Go both leave that folder, for the user to delete.
			if strings.HasPrefix(b.after[path], "-> ") && runtime.GOOS == "windows" {
				entries, err := os.ReadDir(strings.ReplaceAll(path, "<ROOT>", b.s.Root))
				info, statErr := os.Lstat(strings.ReplaceAll(path, "<ROOT>", b.s.Root))
				if err == nil && statErr == nil && len(entries) == 0 && info.Mode().Type() == fs.ModeDir {
					b.t.Logf("%s: half made link %s", what, path)
					return true
				}
			}
			return slices.ContainsFunc(append(stale, b.stale), func(s string) bool { return s != "" && strings.Contains(path, s) })
		})
	}
	code, said := b.run(b.args)
	if len(rest()) == 0 {
		return
	}
	b.run("repair --yes")
	b.run("@repair -p --yes")
	again, more := b.run(b.args)
	if rest := rest(); len(rest) > 0 {
		b.t.Errorf("%s: running it again does not finish it: %q\nexit %d %s\nafter repair: exit %d %s", what, rest, code, said, again, more)
	}
}

func eachStrict(t *testing.T, base func(*testing.T) string, do func(*testing.T, *bench)) {
	for _, w := range strictWrites(t) {
		if os.Getenv("AGHUB_STRICT_RUST") != "" && strings.HasPrefix(w.args, "inference") {
			continue // it would reach the real keyring
		}
		t.Run(w.args, func(t *testing.T) { do(t, newBench(t, w, base(t))) })
	}
}

func modified(dirs map[string]bool) (sum int64) {
	for dir := range dirs {
		if info, err := os.Lstat(dir); err == nil {
			sum += info.ModTime().UnixNano()
		} else {
			sum++
		}
	}
	return sum
}

func TestStrictKill(t *testing.T) {
	kills, _ := strconv.Atoi(os.Getenv("AGHUB_STRICT_KILLS"))
	if kills == 0 {
		kills = 20
	}
	eachStrict(t, tempBase, func(t *testing.T, b *bench) {
		killed := 0
		for try := 0; killed < kills && try < 20*kills && !t.Failed(); try++ {
			b.reset()
			dirs := map[string]bool{}
			for _, path := range changed(b.before, b.after) {
				path, _, _ = strings.Cut(strings.ReplaceAll(path, "<ROOT>", b.s.Root), "#")
				dirs[path], dirs[filepath.Dir(path)] = true, true
			}
			cmd := b.command(b.args)
			start := modified(dirs)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			// Half at any moment, half right after the first change on disk.
			if try%2 == 0 {
				time.Sleep(rand.N(b.took))
			} else {
				for deadline := time.Now().Add(b.took); modified(dirs) == start && time.Now().Before(deadline); {
				}
				time.Sleep(rand.N(4 * time.Millisecond))
			}
			cmd.Process.Kill()
			if <-done == nil {
				continue // it was done before the kill
			}
			killed++
			b.intact("killed", b.killed)
			b.finishes("killed", b.killed)
		}
		if killed < kills && !t.Failed() {
			t.Errorf("only %d of %d runs were killed", killed, kills)
		}
	})
}

// TestStrictObstacles puts something in the way of every file a command changes:
// a program that has it open, with and without sharing (Windows only, elsewhere
// that stops nobody), a read-only file, a folder that takes no change.
func TestStrictObstacles(t *testing.T) {
	obstacles := map[string]func(t *testing.T, path string) (remove func()){
		"read-only file":   func(t *testing.T, path string) func() { testhome.Restrict(t, path, 0o400); return nil },
		"read-only folder": func(t *testing.T, path string) func() { testhome.Restrict(t, path, 0o500); return nil },
	}
	if runtime.GOOS == "windows" {
		for name, exclusive := range map[string]bool{"open": false, "open, not shared": true} {
			obstacles[name] = func(t *testing.T, path string) func() {
				f, err := holdFile(path, exclusive)
				if err != nil {
					t.Fatal(err)
				}
				return func() { f.Close() }
			}
		}
	}
	eachStrict(t, tempBase, func(t *testing.T, b *bench) {
		for _, name := range slices.Sorted(maps.Keys(obstacles)) {
			done := map[string]bool{}
			for _, path := range changed(b.before, b.after) {
				path, _, _ = strings.Cut(path, "#")
				if done[path] {
					continue
				}
				done[path] = true
				b.reset()
				if info, err := os.Lstat(strings.ReplaceAll(path, "<ROOT>", b.s.Root)); err != nil || !info.Mode().IsRegular() {
					continue // a file the command creates, or a link
				}
				what := name + " " + path
				restricted := strings.ReplaceAll(path, "<ROOT>", b.s.Root)
				if folder := filepath.Dir(restricted); name == "read-only folder" {
					if folder == b.s.Home {
						continue // on Windows the whole real profile
					}
					restricted = folder
				}
				remove := obstacles[name](t, restricted)
				code, said := b.run(b.args)
				if remove != nil {
					remove()
				}
				testhome.Unrestrict(restricted)
				if folder := filepath.Dir(restricted); folder != b.s.Home {
					testhome.Unrestrict(folder) // SQLite gives its side files the same mode
				}
				b.intact(what, "")
				if code == 0 && len(changed(b.after, b.files())) > 0 && !strings.Contains(said, "failed") && !strings.Contains(said, "warning: ") {
					t.Errorf("%s: exit 0 but unfinished: %s", what, said)
				}
				if code != 0 && strings.TrimSpace(said) == "" {
					t.Errorf("%s: exit %d without a word", what, code)
				}
				b.finishes(what, b.refused)
			}
		}
	})
}

// fill leaves about free bytes on the volume that holds path.
func fill(t *testing.T, path string, free int) (release func()) {
	t.Helper()
	spare := path + ".spare"
	if err := os.WriteFile(spare, make([]byte, free), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{1 << 20, 1 << 12} {
		for {
			if _, err := f.Write(make([]byte, size)); err != nil || f.Sync() != nil {
				break
			}
		}
	}
	f.Close()
	os.Remove(spare)
	return func() {
		os.Remove(path)
		// The room comes back a moment later: APFS takes its time, and Windows
		// waits for whoever still scans the file.
		for range 100 {
			err := os.WriteFile(spare, make([]byte, 4<<20), 0o644)
			os.Remove(spare)
			if err == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("the volume did not get its room back")
	}
}

// A fetch passes git's own words on, and adding a skill says "already exists" of
// the copy it could not make, as the Rust build does.
var strictDiskFull = regexp.MustCompile(`os error (28|112)\b|disk is full|disk I/O error|unable to open database file|Routes tried|\(network\)|already exists: skill`)

// TestStrictDiskFull leaves each command a little more room until it succeeds.
// On Windows the home cannot be on the small volume, so only the commands whose
// files are all in the sandbox take part.
func TestStrictDiskFull(t *testing.T) {
	small := os.Getenv("AGHUB_STRICT_SMALL")
	if small == "" {
		t.Skip("AGHUB_STRICT_SMALL is not set")
	}
	ran, refused := 0, 0
	base := func(t *testing.T) string {
		dir, err := os.MkdirTemp(small, "f")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		return dir
	}
	eachStrict(t, base, func(t *testing.T, b *bench) {
		for _, path := range changed(b.before, b.after) {
			if !strings.HasPrefix(path, "<ROOT>") {
				t.Logf("not on the small volume: %s", path)
				return
			}
		}
		ran++
		for free := 0; !t.Failed(); free += max(4096, free/4) {
			if free > 8<<20 {
				t.Fatal("never succeeded")
			}
			b.reset()
			release := fill(t, filepath.Join(b.base, "filler"), free)
			code, said := b.run(b.args)
			release()
			what := fmt.Sprintf("%d bytes free", free)
			if code == 0 && len(changed(b.after, b.files())) == 0 {
				if free > 0 {
					return
				}
				continue // needs no new block
			}
			refused++
			b.intact(what, "")
			if !strictDiskFull.MatchString(said) {
				t.Errorf("%s: exit %d does not name the full disk: %s", what, code, said)
			}
			b.finishes(what)
		}
	})
	if ran < 5 || refused < ran {
		t.Errorf("%d commands ran, %d runs met the full disk", ran, refused)
	}
}

// TestStrictOldGit fetches with the git in $AGHUB_STRICT_OLD_GIT, one from 2016.
// The oracle needs no git program, so this build may only differ by naming git.
func TestStrictOldGit(t *testing.T) {
	old := os.Getenv("AGHUB_STRICT_OLD_GIT")
	if old == "" {
		t.Skip("AGHUB_STRICT_OLD_GIT is not set")
	}
	up := newUpstream(t)
	for _, args := range []string{"source diff https://fixture.invalid/o/r.git -g", "check skills --online --json -g"} {
		var seen [2]result
		for i, bin := range []string{oracleBin, goBin} {
			s := newSandbox(t, tempBase(t), []string{"o", "g"}[i])
			gitSandbox(s, map[string]string{"https://fixture.invalid/": up.url})
			s.Vars["PATH"] = old + string(os.PathListSeparator) + s.Vars["PATH"]
			everyVerdict(s)
			seen[i] = s.exec(bin, line(args)...)
			s.wipe()
		}
		t.Logf("%s\noracle %+v\ngo     %+v", args, seen[0], seen[1])
		if seen[0] != seen[1] && !strings.Contains(seen[1].stdout+seen[1].stderr, "unknown option") {
			t.Errorf("%s: differs without saying what git lacks", args)
		}
	}
}

// TestStrictConcurrency starts many writers on one home at once, every other one
// the Rust build where Rust alone keeps every write.
func TestStrictConcurrency(t *testing.T) {
	const writers, rounds = 16, 3
	n := strconv.Itoa
	for _, c := range []struct {
		name, args string // * is the writer's number
		file, want string
		goOnly     bool
		each       func(i int) string // instead of the number
		gone       bool               // the command takes want out
	}{
		{name: "mcp", args: "add mcps -n s*x -c run", file: "home/.claude.json", want: `"s*x"`},
		{name: "codex mcp", args: "-a codex add mcps -n s*x -c run", file: "home/.codex/config.toml", want: "s*x]"},
		{name: "project mcp", args: "@add mcps -p -n s*x -c run", file: "proj/.mcp.json", want: `"s*x"`},
		{name: "skills", args: "add skills --from <ROOT>/src/p*", file: "state/skills/.skill-lock.json", want: `"p*": {`},
		{name: "project skills", args: "@add skills -p --from <ROOT>/src/p*", file: "proj/skills-lock.json", want: `"p*": {`},
		// Rust replaces agents.json without a lock and loses writes.
		{name: "agents", args: "agents disable *", file: "app/agents.json", want: `"*"`, goOnly: true, each: func(i int) string { return string(model.AllAgents[i]) }, gone: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.each == nil {
				c.each = n
			}
			for range rounds {
				s := newSandbox(t, tempBase(t), "g")
				s.mkdir(filepath.Join(s.Project, ".git"))
				s.mkdir(filepath.Join(s.Project, ".claude"))
				s.mkdir(filepath.Join(s.Home, ".claude"))
				for i := range writers {
					s.write(filepath.Join(s.Root, "src", "p"+n(i), "SKILL.md"), manifest("p"+n(i)))
				}
				var wg sync.WaitGroup
				var refused [writers]bool
				for i := range writers {
					at, bin := *s, goBin
					if !c.goOnly && i%2 == 0 {
						bin = oracleBin
					}
					args := strings.NewReplacer("<ROOT>", s.Root, "*", c.each(i)).Replace(c.args)
					at.Dir = s.Home
					if rest, ok := strings.CutPrefix(args, "@"); ok {
						args, at.Dir = rest, s.Project
					}
					cmd := at.command(bin, line(args)...)
					wg.Go(func() {
						out, err := cmd.CombinedOutput()
						// Rust gives up at once where a reader has the file open.
						refused[i] = err != nil && bin == oracleBin && runtime.GOOS == "windows" && strings.Contains(string(out), "(os error ")
						if err != nil && !refused[i] {
							t.Errorf("writer %d: %v\n%s", i, err, out)
						}
					})
				}
				wg.Wait()
				content, err := os.ReadFile(s.at(c.file))
				if err != nil {
					t.Fatal(err)
				}
				for i := range writers {
					if want := strings.Replace(c.want, "*", c.each(i), 1); !refused[i] && strings.Contains(string(content), want) == c.gone {
						t.Errorf("%s: the write of %s was lost", c.file, want)
					}
				}
				for _, path := range strings.Split(s.writeTree(), "\n") {
					if name, _, _ := strings.Cut(path, " "); tempName.MatchString(name) || skillTempName.MatchString(name) {
						t.Errorf("left behind: %s", name)
					}
				}
				s.wipe()
			}
		})
	}
}
