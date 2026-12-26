package parity

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	aghubskill "github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/testhome"
)

// The oracle has no test hook, but both binaries honour git's
// url.insteadOf: https://fixture.invalid/ is served by a git:// server here.
// GitHub REST (github.com sources) has no such seam and is not compared.

// serveGit is `git daemon` for upload-pack, portable to Git for Windows.
func serveGit(t *testing.T, root string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go uploadPack(conn, root)
		}
	}()
	return "git://" + listener.Addr().String() + "/"
}

func uploadPack(conn net.Conn, root string) {
	defer conn.Close()
	in := bufio.NewReader(conn)
	head := make([]byte, 4)
	if _, err := io.ReadFull(in, head); err != nil {
		return
	}
	size, err := strconv.ParseUint(string(head), 16, 16)
	if err != nil || size < 4 {
		return
	}
	packet := make([]byte, size-4)
	if _, err := io.ReadFull(in, packet); err != nil {
		return
	}
	// "git-upload-pack /repo\0host=h\0\0version=2\0"
	command, extra, _ := strings.Cut(string(packet), "\x00")
	repo, ok := strings.CutPrefix(command, "git-upload-pack /")
	if !ok {
		return
	}
	dir := filepath.Join(root, filepath.FromSlash(repo))
	if _, err := os.Stat(dir); err != nil {
		message := "ERR access denied or repository not exported: /" + repo
		fmt.Fprintf(conn, "%04x%s", len(message)+4, message)
		return
	}
	cmd := exec.Command("git", "upload-pack", "--strict", dir)
	if strings.Contains(extra, "version=2") {
		cmd.Env = append(os.Environ(), "GIT_PROTOCOL=version=2")
	}
	cmd.Stdin, cmd.Stdout, cmd.WaitDelay = in, conn, time.Second
	cmd.Run()
}

func skillMD(name, body string) string {
	return "---\nname: " + name + "\ndescription: about " + name + "\n---\n" + body + "\n"
}

// upstream holds the repositories both binaries fetch.
type upstream struct {
	url string // git://127.0.0.1:port/
	tip string // of o/r's default branch
}

func newUpstream(t *testing.T) upstream {
	t.Helper()
	served, work := t.TempDir(), t.TempDir()
	git := func(dir string, args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "core.autocrlf=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_DATE=2026-03-04T05:06:07+08:00", "GIT_COMMITTER_DATE=2026-03-04T05:06:07+08:00")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	files := func(set map[string]string) {
		for path, content := range set {
			full := filepath.Join(work, filepath.FromSlash(path))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		git(work, "add", "-A")
		git(work, "commit", "-qm", "commit")
	}
	git(work, "init", "-q", "-b", "main")
	files(map[string]string{
		"skills/alpha/SKILL.md": skillMD("alpha", "v1"),
		"skills/beta/SKILL.md":  skillMD("beta", "v1"),
	})
	git(work, "branch", "v1")
	files(map[string]string{
		"skills/beta/SKILL.md":            skillMD("beta", "v2"),
		"skills/beta/ref.txt":             "reference\n",
		"skills/gamma/SKILL.md":           skillMD("gamma-two", "v1"),
		"skills/epsilon/SKILL.md":         "---\nname: epsilon\ndescription: E\nauthor: a\nversion: \"2\"\n---\n",
		"skills/newer/SKILL.md":           skillMD("newer", "v1"),
		"skills/deprecated/zeta/SKILL.md": skillMD("zeta", "v1"),
		"CHANGELOG.md":                    "- Rename `older` to `newer`.\n",
	})
	bare := filepath.Join(served, "o", "r.git")
	git(served, "clone", "-q", "--bare", work, bare)
	git(served, "clone", "-q", "--bare", work, filepath.Join(served, "o", "two.git"))
	return upstream{url: serveGit(t, served), tip: git(bare, "rev-parse", "HEAD")}
}

// gitSandbox lets a sandbox run git and rewrites the fixture host to url.
func gitSandbox(s *sandbox, rewrite map[string]string) {
	config := filepath.Join(s.Root, "gitconfig")
	var content strings.Builder
	for from, to := range rewrite {
		fmt.Fprintf(&content, "[url %q]\n\tinsteadOf = %s\n", to, from)
	}
	// go-windows-strict.yml runs the fetching cases under each value.
	if value := os.Getenv("AGHUB_PARITY_AUTOCRLF"); value != "" {
		fmt.Fprintf(&content, "[core]\n\tautocrlf = %s\n", value)
	}
	s.write(config, content.String())
	s.Vars["GIT_CONFIG_GLOBAL"], s.Vars["GIT_CONFIG_NOSYSTEM"] = config, "1"
	addGit(s)
}

// addGit puts git on the sandbox PATH, which on Windows holds only System32.
func addGit(s *sandbox) {
	if runtime.GOOS == "windows" {
		git, err := exec.LookPath("git")
		if err != nil {
			s.t.Fatal(err)
		}
		s.Vars["PATH"] += string(os.PathListSeparator) + filepath.Dir(git)
	}
}

type locked struct {
	name, path, source, sourceType, url, ref, hash, refCommit string
}

func (l locked) json(extra string) string {
	out := fmt.Sprintf("%q:{\"source\":%q,\"sourceType\":%q", l.name, l.source, l.sourceType)
	for _, field := range [][2]string{{"sourceUrl", l.url}, {"ref", l.ref}, {"skillPath", l.path}, {"refCommit", l.refCommit}} {
		if field[1] != "" {
			out += fmt.Sprintf(",%q:%q", field[0], field[1])
		}
	}
	return out + extra + "}"
}

func lockGlobal(s *sandbox, entries ...locked) {
	var rows []string
	for _, e := range entries {
		extra := `,"skillFolderHash":"","installedAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-01T00:00:00.000Z"`
		if e.hash != "" {
			extra += fmt.Sprintf(",\"contentHash\":%q", e.hash)
		}
		if e.url == "" { // the global lock requires the field
			extra += `,"sourceUrl":""`
		}
		rows = append(rows, e.json(extra))
	}
	s.write(filepath.Join(s.Vars["XDG_STATE_HOME"], "skills", ".skill-lock.json"),
		`{"version":3,"skills":{`+strings.Join(rows, ",")+"}}")
}

func projectLock(s *sandbox, entries ...locked) {
	var rows []string
	for _, e := range entries {
		rows = append(rows, e.json(fmt.Sprintf(",\"computedHash\":%q", e.hash)))
	}
	s.write(filepath.Join(s.Project, "skills-lock.json"), `{"version":1,"skills":{`+strings.Join(rows, ",")+"}}")
	s.Dir = s.Project
}

func installGlobal(s *sandbox, name, content string) {
	s.write(filepath.Join(s.Home, ".claude", "skills", name, "SKILL.md"), content)
}

func installProject(s *sandbox, name, content string) {
	s.write(filepath.Join(s.Project, ".claude", "skills", name, "SKILL.md"), content)
}

func entry(name, repo string) locked {
	return locked{name: name, path: "skills/" + name + "/SKILL.md", source: "o/" + repo, sourceType: "git",
		url: "https://fixture.invalid/o/" + repo + ".git"}
}

// hashOf is the content hash a lock records for a one-file skill.
func hashOf(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, _, err := aghubskill.FolderHashes(dir)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// everyVerdict covers every verdict: current, outdated, renamed in place, renamed
// by changelog, removed, and one whose copy nothing can see.
func everyVerdict(s *sandbox) {
	gitless := []locked{
		entry("alpha", "r"), entry("beta", "r"), entry("gamma", "r"), entry("older", "r"),
		entry("gone", "r"), entry("alpha2", "two"),
	}
	gitless[5].path = "skills/alpha/SKILL.md"
	unseen := entry("unseen", "r")
	unseen.path = ""
	local := locked{name: "mine", path: "SKILL.md", source: "/tmp/mine", sourceType: "local"}
	ssh := locked{name: "remote", path: "SKILL.md", source: "git@example.invalid:o/r.git", sourceType: "git"}
	lockGlobal(s, append(gitless, unseen, local, ssh)...)
	for _, name := range []string{"alpha", "beta", "gamma", "older", "gone"} {
		installGlobal(s, name, skillMD(name, "v1"))
	}
	pinned := entry("alpha", "r")
	pinned.ref = "v1"
	projectLock(s, pinned, entry("beta", "r"))
	installProject(s, "alpha", skillMD("alpha", "v1"))
	installProject(s, "beta", skillMD("beta", "v2"))
}

// The report of every route, exact but for the reasons and the temp paths.
const routeBlock = `could not fetch the source\. Routes tried:(?:\n|\\n)  git: [^\n]*?(?:\n|\\n)  ZIP download: [^\n]*?` +
	`(?:\n|\\n)aghub does not know where this host offers ZIP downloads\. If the repository's page has one, download it in a browser, then run:(?:\n|\\n)` +
	`  aghub-cli (?:-g|-p|<-g\|-p>) source sync https://fixture\.invalid/o/r --archive <file\.zip>(?: --(?:update|yes|skill alpha))*`

var routeReport = regexp.MustCompile(routeBlock)
var warnedRoutes = regexp.MustCompile(`warning: https://fixture\.invalid/o/r\.git: ` + routeBlock + `\n`)
var transportWhy = regexp.MustCompile(`Git clone failed: Fetch failed: [A-Za-z ]+`)

var durations = regexp.MustCompile(`(took|total)=[0-9.]+[^0-9 \n]+`)
var tempNames = regexp.MustCompile(`\.lock(-aghub-\d+-|\.)\w+`)
var timestamps = regexp.MustCompile(`"(updatedAt|startedAt|finishedAt)": *"[^"]*"`)

type netCase struct {
	name    string
	args    string
	fixture func(*sandbox)
	// after appends files the run wrote to the compared output.
	after []string // relative to the sandbox root
	code  int      // expected of both
	// unordered: several sources are fetched, in no fixed order in either build,
	// so the -v lines are compared as a set.
	unordered bool
	// routes: the server is unreachable over https, so this build also tries the
	// ZIP download and reports every route (#120); exactly that block differs.
	routes bool
	// added is what only this build prints on stdout, once.
	added string
}

// compare is check plus the whole stderr and the files a run leaves behind.
func compare(t *testing.T, c netCase, rewrite map[string]string) {
	t.Helper()
	base := tempBase(t)
	one := func(name, bin string) (result, string) {
		s := newSandbox(t, base, name)
		gitSandbox(s, rewrite)
		c.fixture(s)
		r := s.exec(bin, line(c.args)...)
		var files strings.Builder
		for _, rel := range c.after {
			root := s.Root
			path, ok := strings.CutPrefix(rel, "home/")
			if ok {
				root = s.Home
			} else {
				path = rel
			}
			content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
			fmt.Fprintf(&files, "%s missing=%t\n%s\n", rel, err != nil, content)
		}
		// Directories too: a failed write must not leave one.
		if err := filepath.WalkDir(s.Project, func(path string, _ os.DirEntry, err error) error {
			fmt.Fprintln(&files, path)
			return err
		}); err != nil {
			t.Error(err)
		}
		s.wipe()
		r.stdout = s.printed(r.stdout)
		r.stderr = tempNames.ReplaceAllString(durations.ReplaceAllString(s.printed(r.stderr), "$1=X"), ".lock.X")
		if c.unordered {
			lines := strings.SplitAfter(r.stderr, "\n")
			slices.Sort(lines)
			r.stderr = strings.Join(lines, "")
		}
		return r, timestamps.ReplaceAllString(s.normalize(files.String()), `"$1":X`)
	}
	want, wantFiles := one("o", oracleBin)
	got, gotFiles := one("g", goBin)
	if c.routes {
		for _, out := range []*string{&got.stdout, &got.stderr} {
			*out = warnedRoutes.ReplaceAllString(*out, "")
			*out = routeReport.ReplaceAllString(*out, "<WHY>")
		}
		for _, out := range []*string{&want.stdout, &want.stderr} {
			*out = transportWhy.ReplaceAllString(*out, "<WHY>")
		}
	}
	if c.added != "" {
		if strings.Count(got.stdout, c.added) != 1 {
			t.Errorf("%s: %q is not there once\n%s", c.args, c.added, got.stdout)
		}
		got.stdout = strings.Replace(got.stdout, c.added, "", 1)
	}
	want.stdout, want.stderr = redacted(want.stdout), redacted(want.stderr)
	if want.code != c.code {
		t.Errorf("oracle exit %d, the case expects %d: %s", want.code, c.code, want.stderr)
	}
	if got.code != want.code || got.stdout != want.stdout || got.stderr != want.stderr || gotFiles != wantFiles {
		t.Errorf("%s: exit %d, oracle %d\n--- oracle stdout\n%s--- go stdout\n%s--- oracle stderr\n%s--- go stderr\n%s--- oracle files\n%s--- go files\n%s",
			c.args, got.code, want.code, want.stdout, got.stdout, want.stderr, got.stderr, wantFiles, gotFiles)
	}
}

const globalLockFile = "state/skills/.skill-lock.json"

// TestUpdateOnline compares the commands that fetch, over git.
func TestUpdateOnline(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	up := newUpstream(t)
	rewrite := map[string]string{"https://fixture.invalid/": up.url}
	current := func(s *sandbox) { // eligible for the tip preflight
		e := entry("alpha", "r")
		e.hash, e.refCommit = hashOf(t, skillMD("alpha", "v1")), up.tip
		lockGlobal(s, e)
		installGlobal(s, "alpha", skillMD("alpha", "v1"))
	}
	moved := func(s *sandbox) { // preflight, then a fetch
		e := entry("beta", "r")
		e.hash, e.refCommit = hashOf(t, skillMD("beta", "v1")), strings.Repeat("0", 40)
		lockGlobal(s, e)
		installGlobal(s, "beta", skillMD("beta", "v1"))
	}
	one := func(e locked) func(*sandbox) {
		return func(s *sandbox) { lockGlobal(s, e) }
	}
	badRef := entry("alpha", "r")
	badRef.ref = "nope"
	badRepo := entry("alpha", "absent")

	twoCopies := func(s *sandbox) { // one name, two contents: no local evidence
		lockGlobal(s, entry("alpha", "r"))
		installGlobal(s, "alpha", skillMD("alpha", "v1"))
		s.write(filepath.Join(s.Home, ".cursor", "skills", "alpha", "SKILL.md"), skillMD("alpha", "other"))
	}
	masterOnly := func(s *sandbox) { // stored but granted to no agent
		lockGlobal(s, entry("beta", "r"))
		s.write(filepath.Join(s.Home, ".aghub", "beta", "SKILL.md"), skillMD("beta", "v1"))
	}
	disabled := func(s *sandbox) {
		masterOnly(s)
		installGlobal(s, "beta", skillMD("beta", "v2"))
		settings(`{"disabled":["claude"]}`)(s)
	}
	sha := func(s *sandbox) { // pinned to a commit and unmodified: no request
		e := entry("alpha", "absent")
		e.ref, e.hash = strings.Repeat("a", 40), hashOf(t, skillMD("alpha", "v1"))
		e.path = "skills/alpha/SKILL.md"
		lockGlobal(s, e)
		installGlobal(s, "alpha", skillMD("alpha", "v1"))
	}
	edited := func(s *sandbox) { // the tip has not moved, the local copy has
		current(s)
		installGlobal(s, "alpha", skillMD("alpha", "edited"))
	}
	unnamed := func(s *sandbox) {
		e := entry("", "r")
		e.path = "skills/alpha/SKILL.md"
		lockGlobal(s, e)
	}
	twoRefs := func(s *sandbox) {
		pinned := entry("alpha", "r")
		pinned.ref = "v1"
		lockGlobal(s, pinned, entry("beta", "r"))
		installGlobal(s, "alpha", skillMD("alpha", "v1"))
		installGlobal(s, "beta", skillMD("beta", "v1"))
	}
	split := func(s *sandbox) { // one source name, a different repository per scope
		a, b := entry("alpha", "r"), entry("alpha", "two")
		a.source, b.source = "shared", "shared"
		lockGlobal(s, a)
		projectLock(s, b)
	}

	// An agent whose MCP config does not load counts for none of its skills.
	brokenMCP := func(agentConfig string) func(*sandbox) {
		return func(s *sandbox) {
			current(s)
			s.write(filepath.Join(s.Home, agentConfig), "{ nope")
		}
	}
	brokenOtherCopy := func(s *sandbox) {
		moved(s)
		s.write(filepath.Join(s.Home, ".cursor", "skills", "beta", "SKILL.md"), skillMD("beta", "other"))
		s.write(filepath.Join(s.Home, ".cursor", "mcp.json"), "{ nope")
	}
	oneMCP := func(s *sandbox) {
		current(s)
		s.write(filepath.Join(s.Home, ".claude.json"), `{"mcpServers":{"a":{"command":"c"}}}`)
	}

	cases := []netCase{
		{name: "check broken mcp", args: "check skills --online --json -g", fixture: brokenMCP(".claude.json"), after: []string{globalLockFile}},
		{name: "diff broken mcp", args: "source diff o/r --json -g", fixture: brokenMCP(".claude.json")},
		{name: "check other copy behind broken mcp", args: "check skills --online --json -g", fixture: brokenOtherCopy, after: []string{globalLockFile}},
		{name: "check mcp count", args: "-v check skills --online --json", fixture: oneMCP},
		{name: "check two copies", args: "check skills --online --json", fixture: twoCopies},
		{name: "check master only", args: "-v check skills --online --json", fixture: masterOnly},
		{name: "check disabled agent", args: "check skills --online --json", fixture: disabled},
		{name: "check edited copy", args: "-v check skills --online --json", fixture: edited, after: []string{globalLockFile}, added: ",\n    \"edited\": true"},
		{name: "check two refs", args: "-v check skills --online --json", fixture: twoRefs, unordered: true, after: []string{globalLockFile}},
		{name: "diff unnamed entry", args: "source diff o/r --json -g", fixture: unnamed},
		{name: "check pinned sha", args: "-v check skills --online --json", fixture: sha},
		{name: "diff two origins", args: "source diff shared", fixture: split},
		{name: "diff two origins json", args: "source diff shared --json", fixture: split},
		{name: "diff master only", args: "-v source diff o/r --json -g", fixture: masterOnly},
		{name: "check json", args: "check skills --online --json", fixture: everyVerdict, after: []string{globalLockFile, "proj/skills-lock.json"}},
		{name: "check table", args: "check skills --check-remote", fixture: everyVerdict},
		{name: "check verbose", args: "-v check skills --online", fixture: moved},
		{name: "check current", args: "-v check skills --online --json", fixture: current, after: []string{globalLockFile}},
		{name: "check moved", args: "-v check skills --online --json", fixture: moved, after: []string{globalLockFile}},
		{name: "check missing ref", args: "check skills --online --json", fixture: one(badRef), after: []string{globalLockFile}},
		{name: "check missing repo", args: "check skills --online --json", fixture: one(badRepo)},
		{name: "check sidecar", args: "check skills --online --write-result=out.json", fixture: everyVerdict, after: []string{"home/out.json"}},
		{name: "check sidecar separate value", args: "check skills --write-result out.json --online --json", fixture: everyVerdict, after: []string{"proj/out.json"}},
		{name: "diff table", args: "source diff o/r", fixture: everyVerdict},
		{name: "diff json", args: "source diff o/r --json", fixture: everyVerdict},
		{name: "diff global verbose", args: "-v source diff o/r -g --online", fixture: everyVerdict},
		{name: "diff project", args: "source diff https://fixture.invalid/o/r.git -p --json", fixture: everyVerdict},
		{name: "diff ref", args: "source diff o/r --ref v1 --json", fixture: everyVerdict},
		{name: "diff git-ref alias", args: "source diff o/r --git-ref=main -g", fixture: everyVerdict},
		{name: "diff nothing installed", args: "source diff https://fixture.invalid/o/two.git -g", fixture: func(*sandbox) {}},
		{name: "diff missing ref", args: "source diff o/r --ref nope --json", fixture: everyVerdict, code: 1},
		{name: "diff missing repo", args: "source diff https://fixture.invalid/o/absent.git --json -g", fixture: everyVerdict, code: 1},
	}
	// The warning about it carries the parser's own words.
	for _, agent := range []struct {
		config string
		docs   []string
	}{
		{".codex/config.toml", []string{"{oops", "a = ", "[x", "a = 1\na = 2\n", "[mcp_servers]\nc = 3\n", "[mcp_servers.c]\ncommand = 1\n"}},
		{".grok/config.toml", []string{"[x"}},
		{".vibe/config.toml", []string{"mcp_servers = 1\n"}},
		{".hermes/config.yaml", []string{"a: [", "mcp_servers: 3\n"}},
	} {
		for i, doc := range agent.docs {
			fixture := func(s *sandbox) {
				moved(s)
				s.write(filepath.Join(s.Home, filepath.FromSlash(agent.config)), doc)
			}
			for _, args := range []string{"check skills --online --json -g", "source diff o/r -g"} {
				cases = append(cases, netCase{name: fmt.Sprintf("broken %s %d %s", agent.config, i, args), args: args, fixture: fixture})
			}
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { compare(t, c, rewrite) })
	}
}

// TestUpdateOffline covers what needs no server.
func TestUpdateOffline(t *testing.T) {
	// userinfo goes into one recorded URL. Never into a `source list` case: the
	// oracle prints it back and this build redacts it (TestSourceListRedactsCredentials).
	formsWith := func(userinfo string) func(*sandbox) {
		return func(s *sandbox) {
			lockGlobal(s,
				locked{name: "a", source: "o/r", sourceType: "github", path: "a/SKILL.md"},
				locked{name: "b", source: "git@github.com:o/r.git", sourceType: "github", url: "git@github.com:o/r.git"},
				locked{name: "c", source: "https://" + userinfo + "example.invalid/o/c", sourceType: "git", url: "https://" + userinfo + "example.invalid/o/c.git"},
				locked{name: "d", source: "grp/d", sourceType: "gitlab", path: "SKILL.md"},
				locked{name: "e", source: "/abs/e", sourceType: "local"},
				locked{name: "f", source: "github.com/o/f", sourceType: "github", path: "f/SKILL.md"},
				locked{name: "g", source: "ftp://example.invalid/g", sourceType: "git"},
			)
			projectLock(s, locked{name: "a", source: "o/r", sourceType: "github", path: "a/SKILL.md", hash: "0"},
				locked{name: "h", source: "o/h", sourceType: "mystery"})
		}
	}
	forms := formsWith("")
	two := func(s *sandbox) {
		lockGlobal(s,
			locked{name: "a", source: "x", sourceType: "git", url: "https://one.invalid/o/r.git"},
			locked{name: "b", source: "x", sourceType: "git", url: "https://two.invalid/o/r.git"})
	}
	corrupt := func(s *sandbox) {
		s.write(filepath.Join(s.Vars["XDG_STATE_HOME"], "skills", ".skill-lock.json"), "{")
	}
	corruptProject := func(s *sandbox) {
		s.write(filepath.Join(s.Project, "skills-lock.json"), `{"version":1,"skills":{"a":{}}}`)
		s.Dir = s.Project
	}
	nothing := func(*sandbox) {}
	var cases []parityCase
	add := func(fixture func(*sandbox), name string, args ...string) {
		for _, a := range args {
			cases = append(cases, parityCase{name: name + " " + a, args: line(a), fixture: fixture})
		}
	}
	add(nothing, "empty", "check skills", "check skills --json", "check skills -p", "source list", "source list --json", "source list -p")
	add(formsWith("u:secret@"), "credential", "check skills", "check skills --json", "check skills -g --json")
	add(forms, "forms",
		"check skills", "check skills --json", "check skills -g", "check skills -p --json", "check skills -a claude",
		"source list", "source list --json", "source list -g --json", "source list -p",
		"source diff x/y -g -p", "source diff /abs/e -g --json", "source diff grp/d -g",
		"source diff ftp://example.invalid/g -g --json", "source diff file:///tmp/r -g", "source diff ssh://git@example.invalid/o/r --json -g")
	// This one reaches the fetch. git gives GitHub's usual answer for a missing
	// repository; the real one sometimes throttles git with a 403 instead.
	add(func(s *sandbox) {
		forms(s)
		stubGit(s, "fatal: Authentication failed for 'https://github.com/o/r.git/'")
	}, "forms", "source diff git@github.com:o/r.git -p")
	add(two, "ambiguous", "source diff x", "source diff x --json", "source list")
	add(corrupt, "corrupt", "check skills", "check skills --json", "check skills -p", "source list --json", "source diff o/r --json")
	add(corruptProject, "corrupt project", "check skills --json", "check skills -g", "source list", "source diff o/r -p")
	add(forms, "sidecar refused",
		"check skills --write-result=skills-lock.json", "check skills --write-result=.skill-lock.json --json",
		"check skills --write-result=x/.aghub-mutation.lock", "check skills --write-result=.aghub/x.json",
		"check skills --write-result=.agents/skills/x.json -g", "check skills --write-result=. --json")
	// The warning for a lock that does not parse quotes serde_json.
	for name, content := range map[string]string{
		"empty": "", "array": "[]", "trailing comma": `{"version":3,}`, "comment": "// x\n{}",
		"trailing text": "{}x", "string version": `{"version":"3","skills":{}}`,
		"brace": "{", "BOM": "\ufeff{}", "null": "null", "bare string": `"x"`, "number": "5", "bad literal": "nul",
		"null skills": `{"version":3,"skills":null}`, "missing skills": `{"version":3}`, "missing version": "{ }",
		"negative version": `{"version":-1,"skills":{}}`, "float version": `{"version":3.0,"skills":{}}`,
		"huge version": `{"version":4294967296,"skills":{}}`, "bool version": `{"version":true}`,
		"repeated version": `{"version":3,"version":3}`, "repeated at the end": `{"version":3,"skills":{},"skills"}`,
		"skills array":   `{"version":3,"skills":[]}`,
		"entry string":   `{"version":3,"skills":{"a":"x"}}`,
		"entry empty":    "{\n  \"version\": 3,\n  \"skills\": {\n    \"a\": {}\n  }\n}",
		"entry null":     `{"version":3,"skills":{"a":{"source":null}}}`,
		"entry number":   `{"version":3,"skills":{"a":{"source":"s","ref":7}}}`,
		"entry partial":  `{"version":3,"skills":{"a":{"source":"s","sourceType":"git"}}}`,
		"entry repeated": `{"version":3,"skills":{"a":{"source":"s","source":"t"}}}`,
		"extra value":    `{"version":3,"other":{"a":[1,]},"skills":{}}`,
		"extra literal":  `{"version":3,"other":tru}`,
		"extra control":  "{\"other\":\"a\tb\"}", "extra surrogate": `{"other":"\ud800"}`,
		"prompts":  `{"version":3,"skills":{},"dismissed":{"findSkillsPrompt":1}}`,
		"agents":   `{"version":3,"skills":{},"lastSelectedAgents":["a",1]}`,
		"unclosed": `{"version":3,"skills":{`, "no colon": `{"version" 3}`, "no comma": `{"version":3 "skills":{}}`,
		"number key": "{1:2}", "merge marker": "<<<<<<< HEAD\n{}",
	} {
		add(func(s *sandbox) {
			s.write(filepath.Join(s.Vars["XDG_STATE_HOME"], "skills", ".skill-lock.json"), content)
			s.write(filepath.Join(s.Project, "skills-lock.json"), content)
			s.Dir = s.Project
		}, "lock "+name, "check skills --json", "source list")
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { check(t, c) })
	}

	sidecar := func(s *sandbox) { forms(s); s.write(filepath.Join(s.Project, "file"), "") }
	// Windows drops a trailing separator from a file name; unix refuses it.
	trailing := 1
	if runtime.GOOS == "windows" {
		trailing = 0
	}
	for _, c := range []netCase{
		{name: "sidecar written", args: "check skills --write-result=sub/out.json --json", fixture: sidecar, after: []string{"proj/sub/out.json"}},
		{name: "sidecar global scope", args: "check skills -g --write-result=sub/out.json", fixture: sidecar, after: []string{"proj/sub/out.json"}},
		{name: "sidecar empty path", args: "check skills --write-result=", fixture: sidecar, code: 2},
		{name: "sidecar empty path json", args: "check skills --write-result= --json", fixture: sidecar, code: 2},
		{name: "sidecar trailing slash", args: "check skills --write-result=out.json/", fixture: sidecar, code: trailing, after: []string{"proj/out.json"}},
		{name: "sidecar trailing slash json", args: "check skills --write-result sub/out.json/ --json", fixture: sidecar, code: trailing, after: []string{"proj/sub/out.json"}},
		{name: "sidecar two trailing slashes", args: "check skills --write-result=out.json//", fixture: sidecar, code: trailing, after: []string{"proj/out.json"}},
		{name: "sidecar trailing dot", args: "check skills --write-result=out.json/.", fixture: sidecar, code: trailing, after: []string{"proj/out.json"}},
		{name: "sidecar parent is a file", args: "check skills --write-result=file/out.json --json", fixture: sidecar, code: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			if oracleBin == "" {
				unavailable(t, "AGHUB_ORACLE is not set")
			}
			compare(t, c, nil)
		})
	}
}

// TestUpdateSidecarReadOnly: the error names the temp file it could not create.
func TestUpdateSidecarReadOnly(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	readOnly := func(s *sandbox) {
		dir := filepath.Join(s.Project, "ro")
		s.mkdir(dir)
		testhome.Restrict(s.t, dir, 0o500)
		s.Dir = s.Project
	}
	for _, args := range []string{"check skills --write-result=ro/out.json", "check skills --write-result=ro/../ro/out.json --json"} {
		t.Run(args, func(t *testing.T) { compare(t, netCase{args: args, fixture: readOnly, code: 1}, nil) })
	}
}

// TestUpdateTransport: a server that cannot be reached reads as gix words it,
// with nothing of git's own output.
func TestUpdateTransport(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	notFound := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(notFound.Close)
	fixture := func(s *sandbox) { lockGlobal(s, entry("alpha", "r")) }
	for name, url := range map[string]string{
		"refused": "git://127.0.0.1:1/", "no such host": "git://nonexistent.invalid/",
		"http 404": notFound.URL + "/", "http refused": "http://127.0.0.1:1/",
	} {
		for _, args := range []string{"source diff o/r --json", "source diff o/r", "check skills --online --json"} {
			code := 0
			if strings.HasPrefix(args, "source") {
				code = 1
			}
			t.Run(name+" "+args, func(t *testing.T) {
				// A 404 is an answer the ZIP cannot improve on; the rest are not.
				compare(t, netCase{args: args, fixture: fixture, code: code, routes: name != "http 404"},
					map[string]string{"https://fixture.invalid/": url})
			})
		}
	}
}

// TestUpdateCommitRef: over git the oracle panics on a full commit id as --ref
// (gix: "we map by name only and have no object-id in refspec"). This build
// reports an ordinary fetch failure instead, on purpose.
func TestUpdateCommitRef(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	up := newUpstream(t)
	s := newSandbox(t, tempBase(t), "s")
	gitSandbox(s, map[string]string{"https://fixture.invalid/": up.url})
	lockGlobal(s, entry("alpha", "r"))
	args := line("source diff o/r --json --ref " + strings.Repeat("a", 40))
	if r := s.exec(oracleBin, args...); r.code != 101 {
		t.Errorf("oracle exit %d: it no longer panics, compare it like the others\n%s", r.code, r.stderr)
	}
	r := s.exec(goBin, args...)
	if r.code != 1 || !strings.Contains(r.stdout, "Failed to fetch source repository 'o/r': ") {
		t.Errorf("exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
}

// TestUpdateHealBusyLock: a heal that cannot take the lock warns and keeps the
// results. Each binary waits the lock out, so this takes 20 s.
func TestUpdateHealBusyLock(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	up := newUpstream(t)
	release := func() {}
	t.Cleanup(func() { release() })
	held := func(s *sandbox) {
		release()
		lockGlobal(s, entry("alpha", "r"))
		installGlobal(s, "alpha", skillMD("alpha", "v1"))
		// The test holds the lock the sandbox's environment resolves to.
		s.t.Setenv("HOME", s.Home)
		s.t.Setenv("USERPROFILE", s.Home)
		s.t.Setenv("XDG_STATE_HOME", s.Vars["XDG_STATE_HOME"])
		guard, err := lock.Acquire("test", lock.Global)
		if err != nil {
			s.t.Fatal(err)
		}
		release = guard.Release
	}
	compare(t, netCase{args: "check skills --online --json", fixture: held, after: []string{globalLockFile}},
		map[string]string{"https://fixture.invalid/": up.url})
}
