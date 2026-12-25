//go:build windows && winfail

package winfail

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32      = windows.NewLazySystemDLL("kernel32.dll")
	attachConsole = kernel32.NewProc("AttachConsole")
	freeConsole   = kernel32.NewProc("FreeConsole")
)

const (
	terminated  = 137
	controlExit = 0xC000013A // STATUS_CONTROL_C_EXIT
)

// console is a process in its own pseudo console, as in a terminal tab.
type console struct {
	process windows.Handle
	pid     uint32
	input   windows.Handle
	pc      windows.Handle
	closed  chan struct{}
	said    *bytes.Buffer // complete only after wait
	drained chan struct{}
}

// start runs exe in a new pseudo console. A process group of its own takes
// Ctrl+Break, and ignores Ctrl+C.
func start(exe string, args, env []string, dir string, group bool) *console {
	var inRead, inWrite, outRead, outWrite, pc windows.Handle
	check(windows.CreatePipe(&inRead, &inWrite, nil, 0))
	check(windows.CreatePipe(&outRead, &outWrite, nil, 0))
	check(windows.CreatePseudoConsole(windows.Coord{X: 120, Y: 40}, inRead, outWrite, 0, &pc))
	windows.CloseHandle(inRead)
	windows.CloseHandle(outWrite)
	// Drained all along: a full pipe would block the console, and closing it.
	output := os.NewFile(uintptr(outRead), "console output")
	said, drained := &bytes.Buffer{}, make(chan struct{})
	go func() {
		io.Copy(said, output)
		output.Close()
		close(drained)
	}()
	attributes, err := windows.NewProcThreadAttributeList(1)
	check(err)
	defer attributes.Delete()
	// The attribute's value is the handle itself, not its address.
	check(attributes.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&pc)), unsafe.Sizeof(pc)))
	si := windows.StartupInfoEx{ProcThreadAttributeList: attributes.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	// Or the child would inherit this process's redirected handles.
	si.Flags = windows.STARTF_USESTDHANDLES
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{exe}, args...)))
	check(err)
	block := utf16.Encode([]rune(strings.Join(env, "\x00") + "\x00\x00"))
	cwd, err := windows.UTF16PtrFromString(dir)
	check(err)
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT)
	if group {
		flags |= windows.CREATE_NEW_PROCESS_GROUP
	}
	var pi windows.ProcessInformation
	check(windows.CreateProcess(nil, line, nil, nil, false, flags, &block[0], cwd, &si.StartupInfo, &pi))
	windows.CloseHandle(pi.Thread)
	return &console{process: pi.Process, pid: pi.ProcessId, input: inWrite, pc: pc, said: said, drained: drained}
}

// hangUp closes the console, as closing the terminal window does.
func (c *console) hangUp() {
	if c.closed == nil {
		c.closed = make(chan struct{})
		go func() {
			windows.ClosePseudoConsole(c.pc)
			close(c.closed)
		}()
	}
}

func (c *console) running() bool {
	state, err := windows.WaitForSingleObject(c.process, 0)
	check(err)
	return state == uint32(windows.WAIT_TIMEOUT)
}

// wait returns the exit code and frees everything.
func (c *console) wait() uint32 {
	state, err := windows.WaitForSingleObject(c.process, 60_000)
	check(err)
	if state != windows.WAIT_OBJECT_0 {
		windows.TerminateProcess(c.process, 1)
		panic("a signalled process did not end within a minute")
	}
	var code uint32
	check(windows.GetExitCodeProcess(c.process, &code))
	c.hangUp()
	<-c.closed
	<-c.drained
	windows.CloseHandle(c.input)
	windows.CloseHandle(c.process)
	return code
}

var crash = regexp.MustCompile(`(fatal error|panic:|Exception|unexpected fault)[^\r\n\x1b]{0,80}`)

type killMethod struct {
	name  string
	group bool
	kill  func(*console)
}

var killMethods = []killMethod{
	{"TerminateProcess", false, func(c *console) { windows.TerminateProcess(c.process, terminated) }},
	{"Ctrl+C", false, func(c *console) {
		var n uint32
		windows.WriteFile(c.input, []byte{3}, &n, nil)
	}},
	{"Ctrl+Break", true, func(c *console) {
		freeConsole.Call()
		if ok, _, _ := attachConsole.Call(uintptr(c.pid)); ok != 0 {
			windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, c.pid)
			freeConsole.Call()
		}
	}},
	{"console closed", false, (*console).hangUp},
}

// state is a cheap look at the folders a command writes, to see it move.
func state(dirs []string) string {
	var b strings.Builder
	for _, dir := range dirs {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			info, err := e.Info()
			if err != nil {
				continue
			}
			fmt.Fprint(&b, e.Name(), info.Size(), info.ModTime().UnixNano(), ";")
		}
	}
	return b.String()
}

// heavy makes a command's write window wide.
func heavy(c command) command {
	switch c.family {
	case "mcp":
		var servers strings.Builder
		for i := range 2000 {
			fmt.Fprintf(&servers, `"s%d": {"type": "stdio", "command": "c%d", "args": ["a", "b"], "env": {}},`+"\n", i, i)
		}
		files := map[string]string{}
		for path, content := range c.files {
			switch {
			case strings.HasSuffix(path, ".toml"):
				for i := range 2000 {
					content += fmt.Sprintf("\n[mcp_servers.s%d]\ncommand = \"c\"\n", i)
				}
			case strings.HasSuffix(path, "opencode.json"):
				content = "// " + strings.Repeat("x", 1<<20) + "\n" + content
			default:
				content = strings.Replace(content, `"mcpServers": {`, `"mcpServers": {`+servers.String(), 1)
			}
			files[path] = content
		}
		c.files = files
	case "skill":
		files := maps.Clone(c.files)
		if files["$S/pk/SKILL.md"] != "" {
			for i := range 120 {
				files[fmt.Sprintf("$S/pk/references/f%03d.md", i)] = strings.Repeat("y", 8<<10)
			}
			files["$S/pk/SKILL.md"] += strings.Repeat("z", 1<<20)
		}
		c.files = files
		if c.args == "add skills -n new -d x" {
			c.args = "add skills -n new -d " + strings.Repeat("d", 20000)
		}
	case "plugin":
		c = padded(c, 1<<20)
	default:
		c = padded(c, 1<<20)
	}
	return c
}

type killStats struct {
	kills, finished       int
	before, after, middle int
	leftovers             int
	codes                 map[uint32]int
	odd                   map[string]int
}

// stale lists the files that are not what a clean run leaves.
func stale(clean, after tree) []string {
	var out []string
	for _, path := range slices.Sorted(maps.Keys(union(clean, after))) {
		// The temporary file a kill leaves behind blocks nothing.
		if is, will := resolved(path, after[path]), resolved(path, clean[path]); is != will && is != "dir" && will != "dir" &&
			!(will == "" && temporary.MatchString(path[strings.LastIndex(path, "/")+1:])) {
			out = append(out, path)
		}
	}
	return out
}

// killOne starts c, signals it at one point of its work and checks what is left.
func killOne(t *testing.T, r *report, bin string, c command, ref reference, m killMethod, i int, took time.Duration, stats *killStats) []string {
	w := newWorld(t)
	defer w.close()
	w.setup(c)
	before := w.snapshot()
	var dirs []string
	for _, p := range ref.written {
		dirs = append(dirs, w.real(p[:strings.LastIndex(p, "/")]))
	}
	slices.Sort(dirs)
	dirs = slices.Compact(dirs)

	var seen string
	// Half the kills sweep the run time, half wait for the files to move.
	changes := 0
	if i%2 == 1 {
		changes = 1 + rand.IntN(8)
		seen = state(dirs)
	}
	began := time.Now()
	p := start(bin, w.args(c.args), w.environ(), w.project, m.group)
	at := time.Duration(float64(took) * 1.1 * float64(i/2%50) / 50)
	for p.running() {
		if changes == 0 {
			if time.Since(began) >= at {
				break
			}
			continue
		}
		if now := state(dirs); now != seen {
			seen = now
			if changes--; changes == 0 {
				time.Sleep(time.Duration(rand.IntN(3)) * 500 * time.Microsecond)
				break
			}
		}
	}
	signalled := p.running()
	if signalled {
		m.kill(p)
	}
	code := p.wait()
	stats.codes[code]++
	// Anything else is a crash: say what was being done to the process.
	if code != 0 && code != terminated && code != controlExit {
		stats.odd[fmt.Sprintf("%#x, %s, signalled %t, at %s", code, m.name, signalled, at.Round(time.Millisecond))]++
		// What the process printed about its own crash, if anything.
		if said := crash.FindString(p.said.String()); said != "" {
			stats.odd[fmt.Sprintf("%#x printed %q", code, said)]++
		}
	}
	// A crash on the way out is a kill too, and what it left is checked.
	if !signalled || code == 0 {
		stats.finished++
		return nil
	}
	stats.kills++

	after := w.snapshot()
	v := judge(before, ref.after, after)
	stats.leftovers += len(v.leftovers)
	switch {
	case v.new:
		stats.after++
	case v.old:
		stats.before++
	default:
		stats.middle++
	}
	var bad []string
	for _, torn := range v.torn {
		bad = append(bad, "torn: "+torn)
	}
	// The next normal run works.
	rerun := w.run(bin, c.args)
	final := w.snapshot()
	again := judge(before, ref.after, final)
	if !again.new || !v.new && rerun.code != 0 && !partial(rerun) {
		bad = append(bad, fmt.Sprintf("the next run does not work: %s %s\nnot new: %s", rerun, strings.Join(again.torn, "; "),
			strings.Join(stale(ref.after, final), " ")))
	}
	for _, line := range c.follow {
		if res := w.run(bin, line); res.code != 0 {
			bad = append(bad, fmt.Sprintf("a later %q does not work: %s", line, res))
			break
		}
	}
	return bad
}

const wantKills = 200

func killFamily(t *testing.T, family string) {
	r := newReport(t, "killed while writing: "+family)
	var list []command
	var refs []reference
	for _, c := range commands {
		if c.family != family {
			continue
		}
		c = heavy(c)
		if ref := clean(t, r, c); ref.ported {
			list, refs = append(list, c), append(refs, ref)
		}
	}
	if len(list) == 0 {
		t.Fatal("no command of this family is ported")
	}
	for _, build := range []struct {
		name, bin string
		want      int
	}{{"go", goBin, wantKills}, {"rust", oracleBin, wantKills / 2}} {
		took := make([][]time.Duration, len(list))
		for n, c := range list {
			for _, m := range killMethods {
				w := newWorld(t)
				w.setup(c)
				began := time.Now()
				p := start(build.bin, w.args(c.args), w.environ(), w.project, m.group)
				if code := p.wait(); code != 0 {
					t.Fatalf("%s %s in a console: exit %d", build.name, c.name, code)
				}
				took[n] = append(took[n], time.Since(began))
				w.close()
			}
		}
		stats := killStats{codes: map[uint32]int{}, odd: map[string]int{}}
		byMethod := map[string]int{}
		kinds := map[string]int{}
		i := 0
		for ; stats.kills < build.want && i < build.want*6; i++ {
			// Every command meets every method at every kind of point.
			n := i / len(killMethods) / 2 % len(list)
			m := killMethods[i%len(killMethods)]
			point := i / len(killMethods)
			slices.Sort(took[n])
			killsBefore := stats.kills
			bad := killOne(t, r, build.bin, list[n], refs[n], m, point, took[n][len(took[n])/2], &stats)
			byMethod[m.name] += stats.kills - killsBefore
			r.cases++
			for _, b := range bad {
				first, _, _ := strings.Cut(b, "\n")
				key := list[n].name + ": " + first
				if len(key) > 200 {
					key = key[:200]
				}
				if kinds[key]++; kinds[key] > 1 {
					continue
				}
				if build.name == "rust" {
					r.note("Rust too: "+key, m.name)
				} else {
					r.fail(list[n].name+" | "+m.name, "%s", b)
				}
			}
		}
		if build.name == "go" {
			if stats.kills < wantKills {
				r.fail(family, "only %d of %d attempts killed the process in time", stats.kills, i)
			}
			for _, m := range killMethods {
				if byMethod[m.name] == 0 {
					r.fail(family, "%s never killed a process", m.name)
				}
			}
		}
		for key, n := range kinds {
			if n > 1 {
				r.note(build.name+" repeats: "+key, fmt.Sprint(n, " times"))
			}
		}
		var codes []string
		for code, n := range stats.codes {
			codes = append(codes, fmt.Sprintf("%#x×%d", code, n))
		}
		slices.Sort(codes)
		for _, what := range slices.Sorted(maps.Keys(stats.odd)) {
			r.extraSummaries = append(r.extraSummaries, fmt.Sprintf("- %s unexpected exit %s: %d", build.name, what, stats.odd[what]))
		}
		r.extraSummaries = append(r.extraSummaries, fmt.Sprintf("- %s: %d kills (%v) in %d attempts; left the old state %d, the new %d, in between %d; scratch files left %d; exit codes %s",
			build.name, stats.kills, byMethod, i, stats.before, stats.after, stats.middle, stats.leftovers, strings.Join(codes, " ")))
	}
}

// TestKillControl signals a Go program that does nothing, to tell what the Go
// runtime does under a signal from what this program does. It only records.
func TestKillControl(t *testing.T) {
	r := newReport(t, "control: signals to a Go program that only sleeps")
	self, err := os.Executable()
	check(err)
	env := append(os.Environ(), controlEnv+"=1")
	codes := map[string]int{}
	for i := range 900 {
		m := killMethods[1+i%3] // the signals, not TerminateProcess
		p := start(self, nil, env, t.TempDir(), m.group)
		time.Sleep(time.Duration(rand.IntN(40)) * time.Millisecond)
		if p.running() {
			m.kill(p)
		}
		codes[fmt.Sprintf("%s: exit %#x", m.name, p.wait())]++
		r.cases++
	}
	for _, what := range slices.Sorted(maps.Keys(codes)) {
		r.extraSummaries = append(r.extraSummaries, fmt.Sprintf("- control %s: %d", what, codes[what]))
	}
}

func TestKillMCP(t *testing.T)       { killFamily(t, "mcp") }
func TestKillSubAgent(t *testing.T)  { killFamily(t, "subagent") }
func TestKillSkill(t *testing.T)     { killFamily(t, "skill") }
func TestKillAgents(t *testing.T)    { killFamily(t, "agents") }
func TestKillInference(t *testing.T) { killFamily(t, "inference") }
func TestKillPlugin(t *testing.T)    { killFamily(t, "plugin") }
