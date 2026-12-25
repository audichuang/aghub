//go:build windows && winfail

package winfail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/format"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
)

// racers is how many processes write at once.
const racers = 24

// race is one kind of write done by many processes, and how to see whose writes
// are there.
type race struct {
	name  string
	setup func(w *world)
	line  func(i int) string
	// done reports whether write i is in the state. Nil when every process runs
	// the same command, which wrong then judges as a whole.
	done  func(w *world, i int) bool
	wrong func(w *world, results []racer) []problem
	// shared names why both builds get this wrong: a problem is then matched
	// with Rust's by its kind alone, not by its words.
	shared string
}

// problem is one thing wrong after a round. What the Rust build shows by itself
// under the same key is shared; anything else fails.
type problem struct{ key, detail string }

var varying = regexp.MustCompile(`\b(seed|body|changed|sk-)\d\d|\b[nk]\d\d\b|\bp[a-x]\b|\.tmp\w+|\d+`)

// signature is an error without what differs from one racer to the next.
func signature(res result) string {
	first, _, _ := strings.Cut(strings.TrimSpace(res.stderr+res.stdout), "\n")
	return fmt.Sprintf("exit %d %s", res.code, varying.ReplaceAllString(first, "#"))
}

// latin is the name of racer i's provider, which takes letters only.
func latin(i int) string { return "p" + string(rune('a'+i)) }

// servers are the MCP servers an agent's config holds; a file that does not
// parse is a failure.
func servers(w *world, agent model.AgentType, path string) []string {
	text, err := os.ReadFile(w.path(path))
	check(err)
	list, err := format.Parse(agents.Get(agent).MCP, string(text))
	if err != nil {
		w.t.Errorf("%s does not parse: %v", path, err)
	}
	var names []string
	for _, s := range list {
		names = append(names, s.Name)
	}
	return names
}

func mcpRace(name string, agent model.AgentType, path, content, flags string) race {
	return race{
		name:  name,
		setup: func(w *world) { w.write(path, content) },
		line:  func(i int) string { return fmt.Sprintf("%s add mcps -n n%02d -c npx", flags, i) },
		done: func(w *world, i int) bool {
			return slices.Contains(servers(w, agent, path), fmt.Sprintf("n%02d", i))
		},
	}
}

func has(w *world, path, part string) bool {
	text, err := os.ReadFile(w.path(path))
	return err == nil && strings.Contains(string(text), part)
}

type provider struct {
	ID          string `json:"id"`
	LatinName   string `json:"latin_name"`
	DisplayName string `json:"display_name"`
}

func providers(w *world) []provider {
	out, err := w.command(context.Background(), goBin, "inference list --json").Output()
	check(err)
	var list []provider
	check(json.Unmarshal(out, &list))
	return list
}

// addProviders makes one provider per racer and returns their ids in order.
func addProviders(w *world) []string {
	for i := range racers {
		if r := w.run(oracleBin, "inference add --latin-name "+latin(i)+" --display-name p --format anthropic --api-base-url https://x.example --api-key sk"); r.code != 0 {
			w.t.Fatal(r)
		}
	}
	ids := make([]string, racers)
	for _, p := range providers(w) {
		ids[p.LatinName[1]-'a'] = p.ID
	}
	return ids
}

// unparsable lists the JSON, JSONC and TOML files of the world that no longer
// parse.
func (w *world) unparsable() []string {
	var out []string
	for name, is := range w.snapshot() {
		if !strings.HasPrefix(is, "file ") {
			continue
		}
		var parse func(string) error
		switch {
		case strings.HasSuffix(name, "/opencode.json"), strings.HasSuffix(name, ".jsonc"):
			parse = func(s string) error { _, err := jsonc.Parse(s); return err }
		case strings.HasSuffix(name, ".json"):
			parse = func(s string) error { return json.Unmarshal([]byte(s), new(any)) }
		case strings.HasSuffix(name, ".toml"):
			parse = func(s string) error { _, err := format.DecodeTOML(s); return err }
		default:
			continue
		}
		text, err := os.ReadFile(w.real(name))
		if err == nil {
			err = parse(string(text))
		}
		if err != nil {
			out = append(out, fmt.Sprintf("%s: %v", name, err))
		}
	}
	slices.Sort(out)
	return out
}

func subAgents(w *world) {
	for i := range racers {
		w.write(fmt.Sprintf("~/.claude/agents/n%02d.md", i), strings.ReplaceAll(subAgentMD, "existing", fmt.Sprintf("n%02d", i)))
	}
}

func agentsFileParses(w *world, keep func(enabled []string) bool) bool {
	var file struct{ Enabled []string }
	text, err := os.ReadFile(w.path("$D/agents.json"))
	return err == nil && json.Unmarshal(text, &file) == nil && keep(file.Enabled)
}

const unlockedAgents = "neither build locks agents.json or names its temp file apart: lost updates, failed renames, a corrupted file"

func sources(w *world, prep bool) {
	w.write("~/.claude.json", claudeJSON)
	for i := range racers {
		w.write(fmt.Sprintf("$S/k%02d/SKILL.md", i), strings.ReplaceAll(skillMD, "pk", fmt.Sprintf("k%02d", i)))
		if prep {
			if r := w.run(oracleBin, fmt.Sprintf("add skills --from $S/k%02d", i)); r.code != 0 {
				w.t.Fatal(r)
			}
		}
	}
}

func allAgents(i int) string { return string(model.AllAgents[i]) }

var races = []race{
	mcpRace("mcp add, claude JSON", model.Claude, "~/.claude.json", claudeJSON, ""),
	mcpRace("mcp add, codex TOML", model.AgentType("codex"), "~/.codex/config.toml", codexTOML, "-a codex"),
	mcpRace("mcp add, opencode JSONC", model.AgentType("opencode"), "~/.config/opencode/opencode.json", openCodeJSONC, "-a opencode"),
	mcpRace("mcp add, project", model.Claude, "$P/.mcp.json", projectMCP, "-p"),
	{
		name: "mcp add, delete and disable on one TOML",
		setup: func(w *world) {
			content := codexTOML
			for i := range racers {
				content += fmt.Sprintf("\n[mcp_servers.seed%02d]\ncommand = \"c\"\n", i)
			}
			w.write("~/.codex/config.toml", content)
		},
		line: func(i int) string {
			switch i % 3 {
			case 0:
				return fmt.Sprintf("-a codex add mcps -n n%02d -c npx", i)
			case 1:
				return fmt.Sprintf("-a codex delete mcps seed%02d --yes", i)
			}
			return fmt.Sprintf("-a codex disable mcps seed%02d", i)
		},
		done: func(w *world, i int) bool {
			list := servers(w, "codex", "~/.codex/config.toml")
			switch i % 3 {
			case 0:
				return slices.Contains(list, fmt.Sprintf("n%02d", i))
			case 1:
				return !slices.Contains(list, fmt.Sprintf("seed%02d", i))
			}
			text, _ := os.ReadFile(w.path("~/.codex/config.toml"))
			_, table, found := strings.Cut(string(text), fmt.Sprintf("[mcp_servers.seed%02d]", i))
			table, _, _ = strings.Cut(table, "\n[")
			return found && strings.Contains(table, "enabled = false")
		},
	},
	{
		name:  "sub-agent add",
		setup: func(w *world) { w.write("~/.claude/agents/existing.md", subAgentMD) },
		line:  func(i int) string { return fmt.Sprintf("add sub-agents -n n%02d -d d --instruction body%02d", i, i) },
		done: func(w *world, i int) bool {
			return has(w, fmt.Sprintf("~/.claude/agents/n%02d.md", i), fmt.Sprintf("body%02d", i))
		},
	},
	{
		name:  "skill add from a folder (one lock file)",
		setup: func(w *world) { sources(w, false) },
		line:  func(i int) string { return fmt.Sprintf("add skills --from $S/k%02d", i) },
		done: func(w *world, i int) bool {
			name := fmt.Sprintf("k%02d", i)
			return has(w, "~/.agents/.skill-lock.json", `"`+name+`"`) && has(w, "~/.aghub/"+name+"/SKILL.md", name) &&
				has(w, "~/.claude/skills/"+name+"/SKILL.md", name)
		},
	},
	{
		name:  "skill update",
		setup: func(w *world) { sources(w, true) },
		line:  func(i int) string { return fmt.Sprintf("update skills k%02d -d changed%02d", i, i) },
		done: func(w *world, i int) bool {
			return has(w, fmt.Sprintf("~/.aghub/k%02d/SKILL.md", i), fmt.Sprintf("changed%02d", i))
		},
	},
	{
		name:  "sub-agent update",
		setup: subAgents,
		line:  func(i int) string { return fmt.Sprintf("update sub-agents n%02d -d changed%02d", i, i) },
		done: func(w *world, i int) bool {
			return has(w, fmt.Sprintf("~/.claude/agents/n%02d.md", i), fmt.Sprintf("changed%02d", i))
		},
	},
	{
		name:  "sub-agent delete",
		setup: subAgents,
		line:  func(i int) string { return fmt.Sprintf("delete sub-agents n%02d --yes", i) },
		done: func(w *world, i int) bool {
			_, err := os.Stat(w.path(fmt.Sprintf("~/.claude/agents/n%02d.md", i)))
			return errors.Is(err, fs.ErrNotExist)
		},
	},
	{
		name:  "agents disable",
		setup: func(w *world) {},
		line:  func(i int) string { return "agents disable " + allAgents(i) },
		done: func(w *world, i int) bool {
			return agentsFileParses(w, func(enabled []string) bool { return !slices.Contains(enabled, allAgents(i)) })
		},
		shared: unlockedAgents,
	},
	{
		name:  "agents enable",
		setup: func(w *world) { w.write("$D/agents.json", `{"enabled":[]}`) },
		line:  func(i int) string { return "agents enable " + allAgents(i) },
		done: func(w *world, i int) bool {
			return agentsFileParses(w, func(enabled []string) bool { return slices.Contains(enabled, allAgents(i)) })
		},
		shared: unlockedAgents,
	},
	{
		name:  "inference add",
		setup: func(w *world) { w.run(oracleBin, "inference list") },
		line: func(i int) string {
			return fmt.Sprintf("inference add --latin-name %s --display-name %s --format anthropic --api-base-url https://x.example --api-key sk-%02d", latin(i), latin(i), i)
		},
		done: func(w *world, i int) bool {
			return slices.ContainsFunc(providers(w), func(p provider) bool { return p.LatinName == latin(i) })
		},
	},
}

// byID are the distinct writes whose command lines need the ids the setup made.
func byID() []race {
	var ids []string
	setup := func(w *world) { ids = addProviders(w) }
	return []race{{
		name:  "inference update",
		setup: setup,
		line:  func(i int) string { return fmt.Sprintf("inference update %s --display-name changed%02d", ids[i], i) },
		done: func(w *world, i int) bool {
			return slices.ContainsFunc(providers(w), func(p provider) bool { return p.ID == ids[i] && p.DisplayName == fmt.Sprintf("changed%02d", i) })
		},
	}, {
		name:  "inference delete",
		setup: setup,
		line:  func(i int) string { return "inference delete --yes " + ids[i] },
		done: func(w *world, i int) bool {
			return !slices.ContainsFunc(providers(w), func(p provider) bool { return p.ID == ids[i] })
		},
	}}
}

// sameLine is every process running one command of the table: the state must be
// that of one clean run, and a process may refuse as a second run does.
func sameLine(t *testing.T, r *report, c command) (race, bool) {
	ref := clean(t, r, c)
	if !ref.ported {
		return race{}, false
	}
	var second []result
	for _, bin := range []string{oracleBin, goBin} {
		w := newWorld(t)
		w.setup(c)
		w.run(bin, c.args)
		second = append(second, w.run(bin, c.args))
		w.close()
	}
	var before tree
	var args string
	return race{
		name:  "same command: " + c.name,
		setup: func(w *world) { w.setup(c); args, before = c.args, w.snapshot() },
		line:  func(int) string { return args },
		wrong: func(w *world, results []racer) []problem {
			var out []problem
			v := judge(before, ref.after, w.snapshot())
			for _, torn := range v.torn {
				out = append(out, problem{"torn " + varying.ReplaceAllString(headline(torn), "#"), torn})
			}
			if !v.new && len(v.torn) == 0 {
				out = append(out, problem{"the write is not there", fmt.Sprint("old state ", v.old)})
			}
			for _, res := range results {
				if res.res.code != 0 && !slices.ContainsFunc(second, func(s result) bool { return signature(s) == signature(res.res) }) && !partial(res.res) {
					out = append(out, problem{"failed " + signature(res.res), "by " + res.bin + ": " + res.res.String()})
				}
			}
			return out
		},
	}, true
}

type racer struct {
	res        result
	line       int
	bin        string
	start, end time.Time
}

var resumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

func lockFiles(w *world) []string {
	var out []string
	for _, root := range append(profilePaths(), w.root) {
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.Name() == ".aghub-mutation.lock" {
				out = append(out, path)
			}
			return nil
		})
	}
	return out
}

// locks are the mutation lock files the Rust build takes for one of the race's
// commands.
func locks(t *testing.T, rc race) []string {
	w := raceWorld(t, rc)
	defer w.close()
	for _, path := range lockFiles(w) {
		check(os.Remove(path))
	}
	w.run(oracleBin, rc.line(0))
	return lockFiles(w)
}

func raceWorld(t *testing.T, rc race) *world {
	w := newWorld(t)
	if strings.HasPrefix(rc.name, "mcp") || strings.HasPrefix(rc.name, "sub-agent") {
		w.sidestep()
	}
	rc.setup(w)
	return w
}

// overlap is what shows that the processes of a round really ran together.
type overlap struct {
	// queued were still running when the lock all of them need was released.
	queued int
	// running were still running when the first one ended.
	running int
}

// race creates every process suspended and resumes them together. With lock
// files, they are held until all processes had time to reach them.
func (w *world) race(bins []string, line func(int) string, lockPaths []string) ([]racer, overlap) {
	for _, path := range lockPaths {
		check(os.MkdirAll(filepath.Dir(path), 0o755))
		byteLock(0)(w, path)
	}
	out := make([]racer, racers)
	cmds := make([]*exec.Cmd, racers)
	buffers := make([][2]bytes.Buffer, racers)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	for i := range racers {
		out[i].line, out[i].bin = i, bins[i%len(bins)]
		cmds[i] = w.command(ctx, out[i].bin, line(i))
		cmds[i].Stdout, cmds[i].Stderr = &buffers[i][0], &buffers[i][1]
		cmds[i].SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_SUSPENDED}
		check(cmds[i].Start())
	}
	for _, cmd := range cmds {
		h, err := windows.OpenProcess(windows.PROCESS_SUSPEND_RESUME, false, uint32(cmd.Process.Pid))
		check(err)
		status, _, _ := resumeProcess.Call(uintptr(h))
		windows.CloseHandle(h)
		if status != 0 {
			panic(fmt.Sprintf("NtResumeProcess: %#x", status))
		}
	}
	var ended atomic.Int32
	var done sync.WaitGroup
	for i := range racers {
		out[i].start = time.Now()
		done.Add(1)
		go func() {
			defer done.Done()
			err := cmds[i].Wait()
			out[i].end = time.Now()
			ended.Add(1)
			var exit *exec.ExitError
			if ctx.Err() != nil || err != nil && !errors.As(err, &exit) {
				w.t.Errorf("%s: %v %v", line(i), err, ctx.Err())
				return
			}
			out[i].res = result{cmds[i].ProcessState.ExitCode(), normalize(buffers[i][0].String()), normalize(buffers[i][1].String())}
		}()
	}
	var seen overlap
	if len(lockPaths) > 0 {
		time.Sleep(1500 * time.Millisecond)
		seen.queued = racers - int(ended.Load())
		w.release()
	}
	done.Wait()
	first := slices.MinFunc(out, func(a, b racer) int { return a.end.Compare(b.end) }).end
	for _, res := range out {
		if res.end.After(first) {
			seen.running++
		}
	}
	// The one that ended first was running too.
	seen.running++
	return out, seen
}

const busy = "timed out waiting for the skill mutation lock"

// round runs one race once and lists what is wrong.
func (w *world) round(rc race, bins []string, lockPaths []string) (out []problem, seen overlap, gaveUp int) {
	results, seen := w.race(bins, rc.line, lockPaths)
	if len(lockPaths) > 0 && seen.queued < racers {
		// A command may refuse before it reaches the lock.
		i := slices.IndexFunc(results, func(res racer) bool { return res.end.Before(results[0].start.Add(1500 * time.Millisecond)) })
		detail := fmt.Sprint(racers-seen.queued, " ended while the lock was held")
		if i >= 0 {
			detail += ", e.g. " + results[i].bin + " " + results[i].res.String()
		}
		out = append(out, problem{"did not wait for the lock", detail})
	}
	if len(lockPaths) == 0 && seen.running < 2 {
		out = append(out, problem{"the processes did not overlap", "nothing was tested"})
	}
	// Gave up in the queue, which says so and is no lost update.
	results = slices.DeleteFunc(results, func(res racer) bool {
		if res.res.code == 0 || !strings.Contains(res.res.stderr, busy) {
			return false
		}
		gaveUp++
		return true
	})
	for _, bad := range w.unparsable() {
		out = append(out, problem{"corrupted " + varying.ReplaceAllString(strings.SplitN(bad, ": ", 2)[0], "#"), bad})
	}
	v := judge(tree{}, tree{}, w.snapshot())
	scratch := v.leftovers
	for _, p := range v.torn {
		name, _, _ := strings.Cut(p, " appeared")
		if temporary.MatchString(name[strings.LastIndex(name, "/")+1:]) {
			scratch = append(scratch, name)
		}
	}
	for _, name := range scratch {
		out = append(out, problem{"scratch file left " + varying.ReplaceAllString(name, "#"), name})
	}
	if rc.wrong != nil {
		return append(out, rc.wrong(w, results)...), seen, gaveUp
	}
	for _, res := range results {
		i := res.line
		done := rc.done(w, i)
		switch {
		case res.res.code == 0 && !done:
			out = append(out, problem{"lost update", rc.line(i) + " by " + w.name(res.bin)})
		case res.res.code != 0:
			out = append(out, problem{"failed " + signature(res.res), fmt.Sprintf("%s by %s: %s", rc.line(i), res.bin, res.res)})
			if done {
				out = append(out, problem{"failed but wrote", rc.line(i)})
			}
		}
	}
	return out, seen, gaveUp
}

// kind drops the words of a problem, for races both builds are known to lose.
func kind(key string) string {
	word, _, _ := strings.Cut(key, " ")
	return word
}

// How long the Rust build is given to show a problem the others did: most are a
// matter of timing. A round without a lock takes a fraction of a second.
const (
	lockedRounds, unlockedRounds = 80, 1000
	extraTime                    = 4 * time.Minute
)

func concurrent(t *testing.T, r *report, rc race, rounds int) {
	t.Helper()
	lockPaths := locks(t, rc)
	rust := map[string]bool{}
	type found struct {
		problem
		where string
	}
	var pending []found
	// round runs once and returns its problems, one per key.
	round := func(bins []string) ([]problem, overlap, int) {
		w := raceWorld(t, rc)
		defer w.close()
		problems, seen, gaveUp := w.round(rc, bins, lockPaths)
		r.cases++
		keys := map[string]bool{}
		for i := range problems {
			if rc.shared != "" {
				problems[i].key = kind(problems[i].key)
			}
		}
		problems = slices.DeleteFunc(problems, func(p problem) bool {
			dup := keys[p.key]
			keys[p.key] = true
			return dup
		})
		return problems, seen, gaveUp
	}
	rustRound := func(where string) {
		problems, _, _ := round([]string{oracleBin})
		for _, p := range problems {
			rust[p.key] = true
			r.note("Rust alone: "+rc.name+": "+p.key, where)
			r.example("rust "+rc.name+p.key, "%s", p.detail)
		}
	}
	for _, mix := range []struct {
		name string
		bins []string
	}{{"rust", []string{oracleBin}}, {"go", []string{goBin}}, {"go+rust", []string{goBin, oracleBin}}} {
		least := overlap{racers, racers}
		var timedOut int
		for n := range rounds {
			where := fmt.Sprintf("%s | %s | round %d", rc.name, mix.name, n)
			if mix.name == "rust" {
				rustRound(where)
				continue
			}
			problems, seen, gaveUp := round(mix.bins)
			least = overlap{min(least.queued, seen.queued), min(least.running, seen.running)}
			timedOut += gaveUp
			for _, p := range problems {
				switch {
				// Rust's rename gives up on a config another process is reading.
				case strings.HasPrefix(p.key, "failed ") && strings.Contains(p.detail, " by "+oracleBin+":") && strings.Contains(p.detail, "Access is denied"):
					r.note("Rust's rename refuses a config file another process is reading: "+rc.name, where)
				// Skills are listed before the lock, as in Rust.
				case strings.HasPrefix(rc.name, "skill add") && strings.Contains(p.detail, `skills\k`) && strings.Contains(p.detail, "(os error 32)"):
					r.note("an add failed reading a link another process was creating, before it took the lock: "+rc.name, where)
				// The binding goes before config.toml is written, as in Rust,
				// so a second delete of the same provider can see neither.
				case rc.name == "same command: inference delete" && strings.Contains(p.detail, "is defined in config.toml, cannot delete via aghub"):
					r.note("shared with Rust by its code (RemoveProvider unbinds, then writes): a concurrent delete of the same provider is told it is unmanaged", where)
				default:
					pending = append(pending, found{p, where})
				}
			}
		}
		if mix.name != "rust" {
			row := fmt.Sprintf("| %s | %s | %d | %s | %d |", rc.name, mix.name, rounds, together(lockPaths, least), timedOut)
			t.Log(row)
			r.extraSummaries = append(r.extraSummaries, row)
		}
	}
	unmatched := func() bool { return slices.ContainsFunc(pending, func(f found) bool { return !rust[f.key] }) }
	extra, rounds, began := 0, lockedRounds, time.Now()
	if len(lockPaths) == 0 {
		rounds = unlockedRounds
	}
	for ; extra < rounds && time.Since(began) < extraTime && unmatched(); extra++ {
		rustRound(fmt.Sprintf("%s | rust | extra round %d", rc.name, extra))
	}
	if extra > 0 {
		r.note("Rust needed extra rounds", fmt.Sprintf("%s: %d", rc.name, extra))
	}
	for _, f := range pending {
		if rust[f.key] {
			r.note("shared with Rust, which alone shows it too: "+rc.name+": "+f.key, f.where)
			r.example("shared "+rc.name+f.key, "%s", f.detail)
		} else {
			r.fail(f.where, "%s: %s", f.key, f.detail)
		}
	}
}

func together(lockPaths []string, least overlap) string {
	if len(lockPaths) > 0 {
		return fmt.Sprintf("%d/%d queued at %d lock file(s)", least.queued, racers, len(lockPaths))
	}
	return fmt.Sprintf("no lock; %d/%d running when the first ended", least.running, racers)
}

func overlapReport(t *testing.T, name string) *report {
	r := newReport(t, name)
	r.extraSummaries = []string{"", "| race | builds | rounds | fewest at once | gave up on the lock |", "|---|---|---|---|---|"}
	return r
}

// TestConcurrent: distinct writes by many processes of both builds on one home,
// so that a lost one shows.
func TestConcurrent(t *testing.T) {
	r := overlapReport(t, fmt.Sprintf("%d processes at once, distinct writes", racers))
	for _, rc := range append(slices.Clone(races), byID()...) {
		t.Run(rc.name, func(t *testing.T) {
			r.t = t
			concurrent(t, r, rc, 5)
		})
	}
	r.t = t
}

// TestConcurrentSame: every write command of the table, run by many processes
// at once.
func TestConcurrentSame(t *testing.T) {
	r := overlapReport(t, fmt.Sprintf("%d processes at once, the same command", racers))
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			r.t = t
			if rc, ported := sameLine(t, r, c); ported {
				concurrent(t, r, rc, 3)
			}
		})
	}
	r.t = t
}
