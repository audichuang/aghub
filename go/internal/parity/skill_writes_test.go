package parity

import (
	"archive/zip"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/testhome"
)

// A write case runs several commands in one sandbox and compares, after each
// one, the output and every file, link and mode under the sandbox.

type skillStep struct {
	args string // words; <ROOT>, <HOME> and <PROJ> are replaced
	argv []string
	do   func(*sandbox) // changes the sandbox instead of running a command
	full string         // ulimit -f: a write past so many blocks fails, "" = no limit
}

func run(args string) skillStep          { return skillStep{args: args} }
func argv(args ...string) skillStep      { return skillStep{argv: args} }
func change(do func(*sandbox)) skillStep { return skillStep{do: do} }
func limited(blocks, args string) skillStep {
	return skillStep{args: args, full: blocks}
}
func inProjectDir(s *sandbox) { s.mkdir(filepath.Join(s.Project, ".claude")); s.Dir = s.Project }

type skillWriteCase struct {
	name     string
	fixture  func(*sandbox)
	steps    []skillStep
	unixOnly bool
	// outputOnly: the files differ on purpose, the reason is at the case.
	outputOnly bool
	// refuses: where Rust reports success, Go exits 1 saying this.
	refuses string
}

// Rust's tempfile and Go name a lock temp file with their own random suffix.
var skillTempName = regexp.MustCompile(`\.lock(-aghub-\d+-|\.)[0-9A-Za-z]+`)

var timestamp = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?`)

// stamp is a file's write time when a fixture set it, not when a run did.
func stamp(info fs.FileInfo) string {
	if time.Since(info.ModTime()) < time.Hour {
		return ""
	}
	return info.ModTime().UTC().Format(" 2006-01-02 15:04:05")
}

// tree lists what is in the sandbox: type and mode, content or link target,
// extended attributes and old write times.
func tree(s *sandbox) string {
	var out strings.Builder
	for _, root := range append([]string{s.Root}, leftovers()...) {
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				fmt.Fprintf(&out, "%s unreadable\n", s.normalize(path))
				return nil
			}
			if path == filepath.Join(s.Root, "bin") || path == filepath.Join(s.Root, "claude") {
				return filepath.SkipDir
			}
			info, err := os.Lstat(path)
			if err != nil {
				return nil
			}
			rel := s.normalize(path)
			switch {
			case info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
				target, _ := os.Readlink(path)
				fmt.Fprintf(&out, "%s -> %s\n", rel, s.normalize(target))
			case info.IsDir():
				fmt.Fprintf(&out, "%s/ %v%s%s\n", rel, info.Mode().Perm(), xattrs(path), stamp(info))
			default:
				content, err := os.ReadFile(path)
				if err != nil {
					content = []byte("unreadable")
				}
				fmt.Fprintf(&out, "%s %v %q%s%s\n", rel, info.Mode().Perm(), timestamp.ReplaceAllString(s.normalize(string(content)), "<TIME>"), xattrs(path), stamp(info))
			}
			return nil
		})
	}
	return out.String()
}

func checkWrite(t *testing.T, c skillWriteCase) {
	t.Helper()
	if c.unixOnly && runtime.GOOS == "windows" {
		t.Skip("unix only")
	}
	base := tempBase(t)
	type observed struct {
		result
		tree string
	}
	one := func(name, bin string) []observed {
		s := newSandbox(t, base, name)
		defer s.wipe()
		if c.fixture != nil {
			c.fixture(s)
		}
		var out []observed
		for _, st := range c.steps {
			if st.do != nil {
				st.do(s)
				continue
			}
			args := st.argv
			if args == nil {
				args = line(st.args)
			}
			expanded := make([]string, len(args))
			for i, a := range args {
				expanded[i] = strings.NewReplacer("<ROOT>", s.Root, "<HOME>", s.Home, "<PROJ>", s.Project).Replace(a)
			}
			var r result
			if st.full == "" {
				r = s.exec(bin, expanded...)
			} else {
				s.Vars[asCLI] = oracleVersion // the oracle does not read it
				r = s.exec("/bin/sh", append([]string{"-c", `trap "" XFSZ; ulimit -f "$0"; exec "$@"`, st.full, bin}, expanded...)...)
			}
			r.stdout = skillTempName.ReplaceAllString(s.printed(r.stdout), ".lock.*")
			r.stderr = skillTempName.ReplaceAllString(s.printed(r.stderr), ".lock.*")
			out = append(out, observed{r, tree(s)})
		}
		return out
	}
	want := one("o", oracleBin)
	got := one("g", goBin)
	i := 0
	for _, st := range c.steps {
		if st.do != nil {
			continue
		}
		w, g := want[i], got[i]
		i++
		label := fmt.Sprintf("step %d %q%q", i, st.args, st.argv)
		switch said := g.stdout + g.stderr; {
		case c.refuses != "" && w.code == 0 && g.code == 1 && strings.Contains(said, c.refuses):
			g.result = w.result
		// Rust says "already exists" of any failure; Go names the one it met.
		case w.code == 1 && g.code == 1 && strings.Contains(w.stdout+w.stderr, "Resource already exists: skill '") &&
			strings.Contains(said, "IO error: ") && (strings.Contains(said, "(os error ") || strings.Contains(said, "IO error: could not link ")):
			g.result = w.result
		}
		g.stdout = withoutGoOnly(t, w.stdout, g.stdout)
		if g.code != w.code {
			t.Fatalf("%s: exit %d, oracle %d\ngo stderr: %s\noracle stderr: %s", label, g.code, w.code, g.stderr, w.stderr)
		}
		if g.stdout != w.stdout {
			t.Errorf("%s: stdout differs\n--- oracle\n%s--- go\n%s", label, w.stdout, g.stdout)
		}
		if g.stderr != w.stderr {
			t.Errorf("%s: stderr differs\n--- oracle\n%s--- go\n%s", label, w.stderr, g.stderr)
		}
		if g.tree != w.tree && !c.outputOnly {
			t.Fatalf("%s: files differ\n--- oracle\n%s--- go\n%s", label, w.tree, g.tree)
		}
	}
}

// at resolves a slash path under the sandbox. "home/" is the home, which is
// not under the sandbox root on Windows.
func (s *sandbox) at(rel string) string {
	if rest, ok := strings.CutPrefix(rel, "home/"); ok {
		return filepath.Join(s.Home, filepath.FromSlash(rest))
	}
	return filepath.Join(s.Root, filepath.FromSlash(rel))
}

func put(rel, content string) func(*sandbox) {
	return func(s *sandbox) { s.write(s.at(rel), content) }
}

func all(fixtures ...func(*sandbox)) func(*sandbox) {
	return func(s *sandbox) {
		for _, f := range fixtures {
			f(s)
		}
	}
}

func manifest(name string, extra ...string) string {
	out := "---\nname: " + name + "\ndescription: about " + name + "\n"
	for _, e := range extra {
		out += e + "\n"
	}
	return out + "---\nbody of " + name + "\n"
}

// source is a skill folder with everything the copier treats specially.
func source(s *sandbox) {
	s.flagged = true
	dir := filepath.Join(s.Root, "src", "pk")
	s.write(filepath.Join(dir, "SKILL.md"), manifest("pk", "license: MIT"))
	s.write(filepath.Join(dir, "scripts", "run.sh"), "echo hi\n")
	s.write(filepath.Join(dir, "metadata.json"), "{}")
	s.write(filepath.Join(dir, "scripts", "metadata.json"), "{}")
	s.write(filepath.Join(dir, "__pycache__", "a.pyc"), "x")
	s.write(filepath.Join(dir, "__pypackages__", "a"), "x")
	s.write(filepath.Join(dir, ".git", "HEAD"), "ref")
	s.write(filepath.Join(dir, "node_modules", "m.js"), "x")
	s.write(filepath.Join(dir, ".hidden"), "x")
	s.write(filepath.Join(dir, "references", "__pycache__"), "a file of that name")
	if runtime.GOOS != "windows" {
		if err := os.Chmod(filepath.Join(dir, "scripts", "run.sh"), 0o755); err != nil {
			s.t.Fatal(err)
		}
		s.symlink(filepath.Join(dir, "SKILL.md"), filepath.Join(dir, "linked.md"))
	}
}

func zipped(s *sandbox) {
	file, err := os.Create(filepath.Join(s.Root, "src", "pk.skill"))
	if err != nil {
		s.t.Fatal(err)
	}
	defer file.Close()
	z := zip.NewWriter(file)
	w, err := z.Create("pk/SKILL.md")
	if err != nil {
		s.t.Fatal(err)
	}
	w.Write([]byte(manifest("pk")))
	if err := z.Close(); err != nil {
		s.t.Fatal(err)
	}
}

func skillReadOnly(rel string, mode os.FileMode) func(*sandbox) {
	return func(s *sandbox) {
		testhome.Restrict(s.t, s.at(rel), mode)
	}
}

func link(target, at string) func(*sandbox) {
	return func(s *sandbox) {
		dirLink(s, s.at(target), s.at(at))
	}
}

func remove(rel string) skillStep {
	return change(func(s *sandbox) {
		if err := os.RemoveAll(s.at(rel)); err != nil {
			s.t.Fatal(err)
		}
	})
}

// lockFor writes a one-entry global lock.
func lockFor(name, owner, kind, url string) func(*sandbox) {
	return func(s *sandbox) {
		globalLock(s, fmt.Sprintf(`{"version":3,"future":{"kept":1},"skills":{%q:{"source":%q,"sourceType":%q,"sourceUrl":%q,"skillFolderHash":"","installedAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-01T00:00:00.000Z","extra":true}}}`,
			name, owner, kind, url))
	}
}

func TestSkillWrites(t *testing.T) {
	const from = "add skills --from <ROOT>/src/pk"
	// What refuses a rename over the lock: its directory's mode on unix, the
	// file's read-only attribute on Windows.
	sealed := "state/skills"
	if runtime.GOOS == "windows" {
		sealed += "/.skill-lock.json"
	}
	cases := []skillWriteCase{
		{name: "manual add", steps: []skillStep{
			run("add skills --name alpha --json"),
			run("add skills --name alpha --json"),
			run("add skills --name alpha"),
			run("-v add skills --name alpha"),
			run("-a codex add skills --name alpha --json"),
			run("get skills --json"),
		}},
		{name: "manual add fields", steps: []skillStep{
			argv("add", "skills", "--name", "My Skill: v2", "-d", "two\nlines", "--author", "a: b", "--version", "1.0",
				"--tools", "Read, Bash", "--tools", "Edit", "--json"),
			argv("add", "skills", "--name", "empty", "-d", "", "--author", "", "--version", "", "--tools", "", "--json"),
			argv("add", "skills", "--name", "true", "-d", "- yes", "--version", "0x10", "--json"),
			argv("add", "skills", "--name", "中文 技能", "-d", "é \t #", "--json"),
			run("add skills --name plain -v"),
		}},
		{name: "manual add of names without a letter", refuses: "already exists with different content", outputOnly: true, steps: []skillStep{
			argv("add", "skills", "--name", "", "--json"),
			argv("add", "skills", "--name", "..", "--json"),
		}},
		{name: "add usage", steps: []skillStep{
			run("add skills --json"),
			run("add skills --instruction x --name a --json"),
			run("add skills --instruction= --universal"),
			run("add skills --name a --universal --json"),
			run("add skills --name b --command c --env A=1 --timeout 3"),
			run("add skills --from <ROOT>/none --json"),
			run("-v add skills --from <ROOT>/none --name x"),
			run("-a all add skills --name x --json"),
			run("--all add skills --name x --json"),
			run("-p add skills --name x --json"),
			run("-v -p add skills --name x"),
		}},
		{name: "manual add over an existing master", refuses: "already exists with different content", outputOnly: true, fixture: put("home/.aghub/kept/SKILL.md", manifest("kept", "author: me")), steps: []skillStep{
			run("-v add skills --name kept -d other --json"),
		}},
		{name: "manual add over a master that does not parse", fixture: put("home/.aghub/bad/SKILL.md", "no frontmatter"), steps: []skillStep{
			run("add skills --name bad --json"),
		}},
		{name: "manual add with the slot taken by a folder", fixture: put("home/.claude/skills/taken/notes.txt", "mine"), steps: []skillStep{
			run("add skills --name taken --json"),
		}},
		{name: "manual add with the slot taken by a file", fixture: put("home/.claude/skills/taken", "mine"), steps: []skillStep{
			run("add skills --name taken --json"),
		}},
		{name: "manual add with the slot linked elsewhere", fixture: all(put("other/notes", "x"), link("other", "home/.claude/skills/taken")), steps: []skillStep{
			run("add skills --name taken --json"),
		}},
		{name: "manual add beside an unmigrated copy", fixture: put("home/.claude/skills/old/SKILL.md", manifest("old")), steps: []skillStep{
			run("add skills --name old --json"),
		}},

		{name: "from folder", fixture: source, steps: []skillStep{
			run(from + " --json"),
			run(from + " --json"),
			run(from),
			run("-v " + from),
			run("-a cursor " + from + " --json"),
			run("-a codex " + from + " --name other"),
			run(from + " --name pk --json"),
			change(put("src/pk/SKILL.md", manifest("pk", "author: changed"))),
			run(from + " --json"),
			run("-a gemini " + from + " --json"),
			remove("home/.claude/skills/pk"),
			run(from + " --json"),
		}},
		{name: "from spellings", fixture: source, steps: []skillStep{
			run("add skills --from <ROOT>/src/pk/ --json"),
			run("-a cursor add skills --from <ROOT>/src/pk/SKILL.md --json"),
			run("-a kiro add skills --from <ROOT>/home/../src//./pk --json"),
		}},
		{name: "from a relative path", fixture: all(source, func(s *sandbox) { s.Dir = filepath.Join(s.Root, "src") }), steps: []skillStep{
			run("add skills --from pk --json"),
			run("-a cursor add skills --from ./pk/SKILL.md --json"),
		}},
		{name: "from a bare marker", fixture: all(source, func(s *sandbox) { s.Dir = filepath.Join(s.Root, "src", "pk") }), steps: []skillStep{
			run("add skills --from SKILL.md --json"),
			run("add skills --from ./SKILL.md --json"),
		}},
		{name: "from a home path", fixture: put("home/mine/pk/SKILL.md", manifest("pk")), steps: []skillStep{
			run("add skills --from ~/mine/pk --json"),
		}},
		{name: "from the master itself", fixture: put("home/.aghub/pk/SKILL.md", manifest("pk")), steps: []skillStep{
			run("add skills --from <HOME>/.aghub/pk --json"),
		}},
		{name: "from a package or a lone file", fixture: all(source, zipped, put("src/one.md", manifest("one"))), steps: []skillStep{
			run("add skills --from <ROOT>/src/pk.skill --json"),
			run("add skills --from <ROOT>/src/one.md --json"),
			run("add skills --from <ROOT>/src/pk/scripts/run.sh --json"),
			run("add skills --from <ROOT>/src/pk/scripts --json"),
		}},
		{name: "from a lowercase marker", fixture: put("src/low/skill.md", manifest("low")), steps: []skillStep{
			run("add skills --from <ROOT>/src/low --json"),
		}},
		{name: "from renamed", fixture: put("src/pk/SKILL.md", "---\nname: pk\ndescription: d\nzeta: [1, {a: b}]\nalpha: null\n---\n\n\nbody\n\n"), steps: []skillStep{
			run("add skills --from <ROOT>/src/pk --name New_Name --json"),
			run("add skills --from <ROOT>/src/pk --name New_Name --json"),
			run("add skills --from <ROOT>/src/pk --json"),
		}},
		{name: "from renamed onto a master", fixture: all(source, put("home/.aghub/taken/SKILL.md", manifest("taken"))), steps: []skillStep{
			run(from + " --name taken --json"),
		}},
		{name: "from renamed lowercase marker", outputOnly: true, fixture: put("src/low/skill.md", manifest("low")), steps: []skillStep{
			run("add skills --from <ROOT>/src/low --name other --json"),
		}},
		{name: "from adopts an identical master", fixture: all(source, put("home/.aghub/pk/SKILL.md", manifest("pk", "license: MIT")),
			put("home/.aghub/pk/scripts/run.sh", "echo hi\n"), put("home/.aghub/pk/.hidden", "x"),
			put("home/.aghub/pk/references/__pycache__", "a file of that name")), steps: []skillStep{
			run(from + " --json"),
		}},
		{name: "from beside a different master", fixture: all(source, put("home/.aghub/pk/SKILL.md", manifest("pk"))), steps: []skillStep{
			run(from + " --json"),
		}},
		{name: "from beside a linked master", fixture: all(source, put("other/SKILL.md", manifest("pk")), link("other", "home/.aghub/pk")), steps: []skillStep{
			run(from + " --json"),
		}},
		{name: "from beside a master holding a link", fixture: all(source, put("home/.aghub/pk/SKILL.md", manifest("pk")),
			put("other/notes", "x"), link("other", "home/.aghub/pk/ref")), steps: []skillStep{
			run(from + " --json"),
		}},
		{name: "from owned by another source", fixture: all(source, lockFor("pk", "o/r", "github", "https://token@github.com/o/r.git")), steps: []skillStep{
			run(from + " --json"),
		}},
		{name: "from with its own lock entry", fixture: all(source, func(s *sandbox) {
			lockFor("pk", filepath.Join(s.Root, "src", "pk"), "local", filepath.Join(s.Root, "src", "pk"))(s)
		}), steps: []skillStep{
			run(from + " --json"),
		}},
		{name: "from keeps other lock entries", fixture: all(source, lockFor("other", "o/r", "github", "u")), steps: []skillStep{
			run(from + " --json"),
		}},
		{name: "from with a broken lock", fixture: all(source, func(s *sandbox) { globalLock(s, "<<<<<<< HEAD\n") }), steps: []skillStep{
			run(from + " --json"),
			run("-v " + from),
			run("add skills --name manual --json"),
		}},
		// The failure after the destructive skillStep: the Master and the link are
		// written, then the lock cannot be, and both must go.
		{name: "from rolls back when the lock cannot be written", fixture: all(source, lockFor("other", "o/r", "github", "u")), steps: []skillStep{
			run("add skills --name seed"),
			change(skillReadOnly(sealed, 0o555)),
			run(from + " --json"),
			change(skillReadOnly(sealed, 0o755)),
		}},
		{name: "from rolls back when the slot is taken", fixture: all(source, put("home/.claude/skills/pk/notes", "mine")), steps: []skillStep{
			run(from + " --json"),
		}},
		{name: "from keeps a found master when the slot is taken", fixture: all(source, put("home/.claude/skills/pk/notes", "mine"),
			put("home/.aghub/pk/SKILL.md", manifest("pk", "license: MIT"))), steps: []skillStep{
			run(from + " --json"),
		}},
		{name: "from a source with an unreadable file", fixture: all(source, skillReadOnly("src/pk/scripts/run.sh", 0o000)), steps: []skillStep{
			run(from + " --json"),
		}},
		{name: "unwritable skills dir", fixture: all(source, func(s *sandbox) { s.mkdir(filepath.Join(s.Home, ".claude", "skills")) },
			skillReadOnly("home/.claude/skills", 0o555)), steps: []skillStep{
			run(from + " --json"),
			run("add skills --name manual --json"),
		}},
		{name: "unwritable store", fixture: all(source, func(s *sandbox) { s.mkdir(filepath.Join(s.Home, ".aghub")) },
			skillReadOnly("home/.aghub", 0o555)), steps: []skillStep{
			run(from + " --json"),
			run("add skills --name manual --json"),
		}},
		{name: "broken agent config", fixture: all(source, put("home/.claude.json", "{")), steps: []skillStep{
			run(from + " --json"),
			run("add skills --name manual --json"),
			run("update skills manual --json"),
		}},

		{name: "project", fixture: all(source, inProjectDir), steps: []skillStep{
			run("-p add skills --name manual --json"),
			run("-p add skills --name manual --json"),
			run("-v -p " + from),
			run("-p -a cursor " + from + " --json"),
			run("-p -a codex add skills --name shared --json"),
			run("-p update skills manual -d new --json"),
			run("-p update skills pk --tools Read --json"),
		}},
		{name: "project with a linked store", fixture: all(source, inProjectDir, func(s *sandbox) { s.mkdir(filepath.Join(s.Root, "elsewhere")) },
			link("elsewhere", "proj/.aghub")), steps: []skillStep{
			run("-p add skills --name manual --json"),
			run("-p " + from + " --json"),
		}},
		{name: "project at home", fixture: all(source, func(s *sandbox) { s.mkdir(filepath.Join(s.Home, ".claude")) }), steps: []skillStep{
			run("-p add skills --name manual --json"),
		}},
		{name: "global store behind a link", fixture: all(source, func(s *sandbox) { s.mkdir(filepath.Join(s.Root, "elsewhere")) },
			link("elsewhere", "home/.aghub")), steps: []skillStep{
			run(from + " --json"),
			run("-a cursor add skills --name manual --json"),
		}},
	}
	// Every agent's slot, in both scopes: the notes on shared directories and
	// the agents that cannot hold skills.
	for _, agent := range model.AllAgents {
		cases = append(cases, skillWriteCase{name: "agent " + string(agent), fixture: all(source, inProjectDir), steps: []skillStep{
			run("-a " + string(agent) + " add skills --name manual --json"),
			run("-a " + string(agent) + " " + from + " --json"),
			run("-a " + string(agent) + " -p add skills --name mine --json"),
			run("-a " + string(agent) + " -p " + from + " --json"),
			run("-a " + string(agent) + " update skills manual -d changed --json"),
		}})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkWrite(t, c) })
	}
}

func TestSkillUpdates(t *testing.T) {
	master := "home/.aghub/a/SKILL.md"
	installed := func(content string) func(*sandbox) {
		return all(put(master, content), link("home/.aghub/a", "home/.claude/skills/a"))
	}
	fm := func(front, body string) string { return "---\n" + front + "---\n" + body }
	cases := []skillWriteCase{
		{name: "fields", fixture: installed(fm("name: a\ndescription: d\nlicense: MIT\nzeta:\n- 1\n- k: v\n'quoted key': \"x: y\"\nAlpha: 1.50\nmulti: |\n  one\n  two\n",
			"\n\n# Title\n\ntext\n\n")), steps: []skillStep{
			run("update skills a --json"),
			argv("update", "skills", "a", "-d", "new\ndesc", "--author", "me", "--version", "2", "--tools", " Read ,, Bash "),
			run("-v update skills a --json"),
			argv("update", "skills", "a", "--tools", "", "--author", "", "--json"),
			run("get skills --json"),
		}},
		{name: "from disk values", fixture: installed(fm("name: a\ndescription: d\nauthor: 7\nversion: 1.10\nallowed-tools: \"Read, Bash\"\n1: one\ntrue: two\n? [a]\n: b\n", "body")), steps: []skillStep{
			run("update skills a -d x --json"),
		}},
		{name: "empty body", fixture: installed(fm("name: a\ndescription: d\n", "")), steps: []skillStep{run("update skills a -d x --json")}},
		{name: "crlf", fixture: installed("---\r\nname: a\r\ndescription: d\r\nk: v\r\n---\r\nbody\r\nmore\r\n"), steps: []skillStep{run("update skills a -d x --json")}},
		{name: "nested tags", fixture: installed(fm("name: a\ndescription: d\nk: !x [ !y 1 ]\n", "body")), steps: []skillStep{
			run("update skills a -d x --json"),
		}},
		// serde_yaml reads this and cannot write it: both lose the frontmatter.
		{name: "unwritable value empties the frontmatter", fixture: installed(fm("name: a\ndescription: d\nk: {? {a: b} : c}\n", "body")), steps: []skillStep{
			run("update skills a -d x --json"),
		}},
		{name: "tagged value", fixture: installed(fm("name: a\ndescription: d\nk: !x 1\n", "body")), steps: []skillStep{run("update skills a -d x --json")}},
		{name: "unmigrated copy", fixture: put("home/.claude/skills/old/SKILL.md", manifest("old", "keep: me")), steps: []skillStep{
			run("update skills old -d x --json"),
			run("update skills old"),
		}},
		{name: "grouped folder", fixture: put("home/.claude/skills/group/deep/SKILL.md", manifest("nested")), steps: []skillStep{
			run("update skills nested --author z --json"),
		}},
		{name: "lowercase marker", fixture: put("home/.claude/skills/low/skill.md", manifest("low")), steps: []skillStep{
			run("update skills low -d x --json"),
		}},
		{name: "missing and usage", fixture: installed(manifest("a")), steps: []skillStep{
			run("update skills nope --json"),
			run("-v update skills nope"),
			run("update skills a --instruction x --json"),
			run("-a all update skills a --json"),
			run("--all update skills a --json"),
			run("-p update skills a --json"),
			run("-a cursor update skills a --json"),
		}},
		{name: "linked manifest stays a link", fixture: all(put("dotfiles/SKILL.md", manifest("a")), func(s *sandbox) {
			s.symlink(filepath.Join(s.Root, "dotfiles", "SKILL.md"), filepath.Join(s.Home, ".claude", "skills", "a", "SKILL.md"))
		}), steps: []skillStep{run("update skills a -d x --json")}},
		{name: "read-only manifest is left whole", fixture: all(installed(manifest("a")), skillReadOnly(master, 0o444)), steps: []skillStep{
			run("update skills a -d x --json"),
		}},
		{name: "read-only folder, writable manifest", fixture: all(installed(manifest("a")), skillReadOnly("home/.aghub/a", 0o555)), steps: []skillStep{
			run("update skills a -d x --json"),
		}},
		{name: "mode is kept", unixOnly: true, fixture: all(installed(manifest("a")), skillReadOnly(master, 0o600)), steps: []skillStep{
			run("update skills a -d x --json"),
		}},
		{name: "project store linked away", fixture: all(inProjectDir, put("elsewhere/a/SKILL.md", manifest("a")), link("elsewhere", "proj/.aghub"),
			link("elsewhere/a", "proj/.claude/skills/a")), steps: []skillStep{
			run("-p update skills a -d x --json"),
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkWrite(t, c) })
	}
}

// aged gives a file an old write time and an extended attribute.
func aged(rel string) func(*sandbox) {
	return func(s *sandbox) {
		then := time.Unix(1_000_000_000, 0)
		if err := os.Chtimes(s.at(rel), then, then); err != nil {
			s.t.Fatal(err)
		}
		setXattr(s.t, s.at(rel))
	}
}

func TestSkillWritesFileMetadata(t *testing.T) {
	for _, c := range []skillWriteCase{
		{name: "add", fixture: all(source, aged("src/pk/SKILL.md"), aged("src/pk/scripts/run.sh")), steps: []skillStep{
			run("add skills --from <ROOT>/src/pk --json"),
			run("add skills --from <ROOT>/src/pk --name renamed --json"),
		}},
		{name: "update", fixture: all(put("home/.claude/skills/a/SKILL.md", manifest("a")), aged("home/.claude/skills/a/SKILL.md")), steps: []skillStep{
			run("update skills a --json"),
		}},
	} {
		t.Run(c.name, func(t *testing.T) { checkWrite(t, c) })
	}
}

// A file where a command needs a folder: mkdir's own error, not "not a directory".
func TestSkillWritesFileInTheWay(t *testing.T) {
	const from = "add skills --from <ROOT>/src/pk"
	// "…/.aghub-mutation.lock/x" puts a directory where the lock file goes.
	for _, path := range []string{"home/.aghub", "home/.aghub/a", "home/.claude", "home/.claude/skills", "home/.agents", "home/.codex", "state", "state/skills",
		"app", "proj/.aghub", "proj/.claude/skills", "proj/.agents",
		"state/skills/.aghub-mutation.lock/x", "proj/.agents/.aghub-mutation.lock/x"} {
		steps := []skillStep{run("add skills -n a"), run("add skills -n a --json"), run("-v add skills -n a"), run("-a codex add skills -n a"),
			run(from + " --json"), run("agents disable zed"), run("agents enable zed --json")}
		if strings.HasPrefix(path, "proj/") {
			steps = []skillStep{run("-p add skills -n a"), run("-p add skills -n a --json"), run("-p -a codex add skills -n a"), run("-p " + from)}
		}
		t.Run(path, func(t *testing.T) {
			checkWrite(t, skillWriteCase{fixture: all(source, inProjectDir, put(path, "x")), steps: steps})
		})
	}
}

// Rust writes the manifest in place, so its other names follow the change.
func TestUpdateHardLinkedManifest(t *testing.T) {
	hardLink := func(s *sandbox) {
		if err := os.Link(s.at("home/.aghub/a/SKILL.md"), s.at("home/.aghub/a/COPY.md")); err != nil {
			s.t.Skip("no hard links here: ", err)
		}
	}
	checkWrite(t, skillWriteCase{fixture: all(put("home/.aghub/a/SKILL.md", manifest("a")), link("home/.aghub/a", "home/.claude/skills/a"), hardLink),
		steps: []skillStep{run("update skills a -d y --json"), run("update skills a -d z")}})
}

// A write that fails half way, at each file a command writes.
func TestSkillWritesDiskFull(t *testing.T) {
	const from = "add skills --from <ROOT>/src/pk"
	big := all(source, put("src/pk/big", strings.Repeat("x", 100_000)))
	longLock := lockFor("other", "o/r", "github", strings.Repeat("u", 5000))
	long := "update skills a -d " + strings.Repeat("n", 5000)
	cases := []skillWriteCase{
		{name: "file larger than the limit", fixture: big, steps: []skillStep{limited("50", from), limited("50", from+" --name other --json")}},
		{name: "nothing fits", fixture: source, steps: []skillStep{
			limited("0", from), limited("0", from+" --json"), limited("0", from+" --name other"), limited("0", from+" --name other --json"),
		}},
		// Rust leaves an empty SKILL.md here, which refuses the next add; TestAddOnAFullDisk pins that Go does not.
		{name: "add manually", outputOnly: true, steps: []skillStep{limited("0", "add skills --name manual")}},
		{name: "add manually json", outputOnly: true, steps: []skillStep{limited("0", "add skills --name manual --json")}},
		{name: "lock does not fit", fixture: all(source, longLock), steps: []skillStep{
			limited("2", from), limited("2", "-v "+from), limited("2", from+" --json"), limited("2", from+" --name other --json"),
			limited("2", "add skills --name manual --json"), run(from + " --json"),
		}},
		{name: "project lock does not fit", fixture: all(source, inProjectDir), steps: []skillStep{limited("0", "-p "+from+" --json")}},
		{name: "prune", fixture: held, steps: []skillStep{
			limited("0", "prune-lock --yes --json"), limited("0", "prune-lock --yes"), limited("0", "delete skills a --all-agents --yes --json"),
		}},
		// The lock file of the Go build's agents.json writes is there on both sides.
		{name: "agents", fixture: put("state/skills/.aghub-mutation.lock", ""), outputOnly: true, steps: []skillStep{limited("0", "agents disable zed --json"), limited("0", "agents enable zed")}}, // Rust leaves agents.json.tmp
		// Rust truncates the manifest here; atomicfile's TestFullDiskLeavesTheOldFile pins that Go does not.
		{name: "update", outputOnly: true, fixture: put("home/.claude/skills/a/SKILL.md", manifest("a")), steps: []skillStep{limited("2", long)}},
		{name: "update json", outputOnly: true, fixture: put("home/.claude/skills/a/SKILL.md", manifest("a")), steps: []skillStep{limited("2", long+" --json")}},
	}
	for _, c := range cases {
		c.unixOnly = true
		t.Run(c.name, func(t *testing.T) { checkWrite(t, c) })
	}
}

func TestAddOnAFullDisk(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix only")
	}
	s := newSandbox(t, tempBase(t), "g")
	defer s.wipe()
	s.Vars[asCLI] = oracleVersion
	r := s.exec("/bin/sh", append([]string{"-c", `trap "" XFSZ; ulimit -f 0; exec "$0" "$@"`, goBin}, line("add skills --name manual")...)...)
	if r.code != 1 {
		t.Errorf("%+v", r)
	}
	if left, err := os.ReadDir(filepath.Join(s.Home, ".aghub")); err != nil || len(left) != 0 {
		t.Errorf("left behind: %v %v", left, err)
	}
	if r := s.exec(goBin, line("add skills --name manual")...); r.code != 0 {
		t.Errorf("the retry: %+v", r)
	}
}

// claude plugin list answers one plugin installed at <ROOT>/plugin.
func TestPluginOwnedSkills(t *testing.T) {
	plugin := func(s *sandbox) {
		s.write(filepath.Join(s.Root, "plugin", ".claude-plugin", "plugin.json"), `{"name":"tool","version":"1.0.0"}`)
		installFakeClaude(s, map[string]string{
			"list":   `[{"id":"tool@market","version":"1.0.0","scope":"user","enabled":true,"installPath":"<ROOT>/plugin"}]`,
			"market": "[]",
		})
		s.write(filepath.Join(s.Home, ".claude", "plugins", "installed_plugins.json"),
			`{"version":2,"plugins":{"tool@market":[{"scope":"user","installPath":"`+
				strings.ReplaceAll(filepath.Join(s.Root, "plugin"), `\`, `\\`)+`","version":"1.0.0"}]}}`)
	}
	owned := manifest("owned")
	cases := []skillWriteCase{
		{name: "update inside a plugin", fixture: all(plugin, put("plugin/skills/owned/SKILL.md", owned),
			link("plugin/skills/owned", "home/.claude/skills/owned")), steps: []skillStep{
			run("update skills owned -d x --json"),
			run("update skills owned -d x"),
			run("-v update skills owned -d x"),
		}},
		{name: "reconcile cannot take a plugin's skill", fixture: all(plugin, put("plugin/skills/owned/SKILL.md", owned),
			link("plugin/skills/owned", "home/.claude/skills/owned")), steps: []skillStep{
			run("reconcile skill --from-agent claude --name owned --remove claude --dry-run --json"),
			run("reconcile skill --from-agent claude --name owned --remove claude --yes --json"),
			run("reconcile skill --from-agent claude --name owned --remove claude --yes"),
		}},
		{name: "update beside a plugin", fixture: all(plugin, put("home/.claude/skills/free/SKILL.md", manifest("free"))), steps: []skillStep{
			run("update skills free -d x --json"),
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkWrite(t, c) })
	}
}

// hold takes the mutation lock of the sandbox's global or project scope, which
// the binaries of the following steps then fail to get, until release.
func hold(project bool, held **lock.Guard) skillStep {
	return change(func(s *sandbox) {
		scope := lock.Global
		if project {
			scope = lock.Project(s.Project)
		} else {
			s.t.Setenv("XDG_STATE_HOME", s.Vars["XDG_STATE_HOME"])
		}
		g, err := lock.Acquire("parity", scope)
		if err != nil {
			s.t.Fatal(err)
		}
		*held = g
		s.t.Cleanup(g.Release)
	})
}

// Each command here waits out the full lock timeout in both binaries.
func TestSkillWritesLockHeld(t *testing.T) {
	var held *lock.Guard
	release := change(func(*sandbox) { held.Release() })
	cases := []skillWriteCase{
		{name: "global", fixture: all(source, put("home/.claude/skills/up/SKILL.md", manifest("up"))), steps: []skillStep{
			hold(false, &held),
			run("add skills --from <ROOT>/src/pk --json"),
			run("update skills up -d z"),
			release,
		}},
		{name: "project", fixture: inProjectDir, steps: []skillStep{
			hold(true, &held),
			run("-p add skills --name q --json"),
			release,
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkWrite(t, c) })
	}
}

func TestAgentToggles(t *testing.T) {
	stored := func(text string) func(*sandbox) { return put("app/agents.json", text) }
	cases := []skillWriteCase{
		{name: "disable then enable", steps: []skillStep{
			run("agents disable codex --json"),
			run("agents disable claude,jb,codex"),
			run("-v agents enable codex"),
			run("-p agents enable jetbrains -a cursor"),
			run("agents disable all --json"),
			run("agents enable claude --json"),
			run("agents enable all"),
		}},
		{name: "bad names", steps: []skillStep{
			run("agents enable nope --json"),
			run("agents enable all,codex"),
			run("agents disable ,"),
		}},
		{name: "legacy deny-list", fixture: stored(`{"disabled":["codex","future-agent"]}`), steps: []skillStep{run("agents disable zed --json")}},
		{name: "allow-list", fixture: stored(`{"enabled":["codex","future-agent"],"other":1}`), steps: []skillStep{run("agents enable zed --json")}},
		{name: "corrupt file is kept", fixture: stored("{not json"), steps: []skillStep{run("agents disable zed --json"), run("agents enable zed")}},
		{name: "unwritable data dir", fixture: all(stored(`{}`), skillReadOnly("app", 0o555)), steps: []skillStep{run("agents disable zed --json")}},
	}
	for _, c := range cases {
		// The Go build writes agents.json under the mutation lock, so its file is
		// there on both sides.
		lockFile := put("state/skills/.aghub-mutation.lock", "")
		if seed := c.fixture; seed != nil {
			c.fixture = all(lockFile, seed)
		} else {
			c.fixture = lockFile
		}
		t.Run(c.name, func(t *testing.T) { checkWrite(t, c) })
	}
}
