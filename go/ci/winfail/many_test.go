//go:build windows && winfail

package winfail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/format"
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
	// done reports whether write i is in the state.
	done func(w *world, i int) bool
	// intact says what is wrong with the file after a run, if anything.
	intact func(w *world) error
	// shared names why both builds get this wrong: it is then counted per mix
	// and reported, not failed.
	shared string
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

// providers are the latin names in the database.
func providers(w *world) []string {
	out, err := w.command(context.Background(), goBin, "inference list --json").Output()
	check(err)
	var list []struct {
		ID        string `json:"id"`
		LatinName string `json:"latin_name"`
	}
	check(json.Unmarshal(out, &list))
	var names []string
	for _, p := range list {
		names = append(names, p.LatinName+"="+p.ID)
	}
	return names
}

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
		name:  "agents disable",
		setup: func(w *world) {},
		line:  func(i int) string { return "agents disable " + allAgents(i) },
		done: func(w *world, i int) bool {
			var file struct{ Enabled []string }
			text, err := os.ReadFile(w.path("$D/agents.json"))
			return err == nil && json.Unmarshal(text, &file) == nil && !slices.Contains(file.Enabled, allAgents(i))
		},
		intact: func(w *world) error {
			text, err := os.ReadFile(w.path("$D/agents.json"))
			if err != nil {
				return err
			}
			return json.Unmarshal(text, &struct{ Enabled []string }{})
		},
		shared: "neither build locks agents.json or names its temp file apart: lost updates, failed renames, a corrupted file",
	},
	{
		name:  "inference add",
		setup: func(w *world) { w.run(oracleBin, "inference list") },
		line: func(i int) string {
			return fmt.Sprintf("inference add --latin-name %s --display-name %s --format anthropic --api-base-url https://x.example --api-key sk-%02d", latin(i), latin(i), i)
		},
		done: func(w *world, i int) bool {
			return slices.ContainsFunc(providers(w), func(p string) bool { return strings.HasPrefix(p, latin(i)+"=") })
		},
	},
}

type racer struct {
	res result
	bin string
}

// run starts every process at once.
func (w *world) race(bins []string, line func(int) string) []racer {
	out := make([]racer, racers)
	var ready, done sync.WaitGroup
	gate := make(chan struct{})
	for i := range racers {
		ready.Add(1)
		done.Add(1)
		bin := bins[i%len(bins)]
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		cmd := w.command(ctx, bin, line(i))
		go func() {
			defer done.Done()
			defer cancel()
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			ready.Done()
			<-gate
			err := cmd.Run()
			var exit *exec.ExitError
			if ctx.Err() != nil || err != nil && !errors.As(err, &exit) {
				w.t.Errorf("%s: %v %v", line(i), err, ctx.Err())
				return
			}
			out[i] = racer{result{cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()}, bin}
		}()
	}
	ready.Wait()
	close(gate)
	done.Wait()
	return out
}

const rounds = 5

// TestConcurrent: many processes of both builds on one home.
func TestConcurrent(t *testing.T) {
	r := newReport(t, fmt.Sprintf("%d processes at once, %d rounds each", racers, rounds))
	mixes := []struct {
		name string
		bins []string
	}{{"go+rust", []string{goBin, oracleBin}}, {"go", []string{goBin}}, {"rust", []string{oracleBin}}}
	// Inference delete needs the ids, so its lines are built per world.
	var ids []string
	all := append(slices.Clone(races), race{
		name: "inference delete",
		setup: func(w *world) {
			for i := range racers {
				if r := w.run(oracleBin, "inference add --latin-name "+latin(i)+" --display-name p --format anthropic --api-base-url https://x.example --api-key sk"); r.code != 0 {
					w.t.Fatal(r)
				}
			}
			ids = make([]string, racers)
			for _, p := range providers(w) {
				name, id, _ := strings.Cut(p, "=")
				ids[name[1]-'a'] = id
			}
		},
		line: func(i int) string { return "inference delete --yes " + ids[i] },
		done: func(w *world, i int) bool {
			return !slices.ContainsFunc(providers(w), func(p string) bool { return strings.HasSuffix(p, "="+ids[i]) })
		},
	})
	for _, rc := range all {
		t.Run(rc.name, func(t *testing.T) {
			r.t = t
			// What the Rust build alone gets wrong is a defect both share.
			var rustLost, rustFailed bool
			for _, mix := range slices.Backward(mixes) {
				for round := range rounds {
					w := newWorld(t)
					if strings.HasPrefix(rc.name, "mcp") || strings.HasPrefix(rc.name, "sub-agent") {
						w.sidestep()
					}
					rc.setup(w)
					results := w.race(mix.bins, rc.line)
					r.cases++
					where := fmt.Sprintf("%s | %s | round %d", rc.name, mix.name, round)
					var lost, failed []string
					for i, res := range results {
						done := rc.done(w, i)
						switch {
						case res.res.code == 0 && !done:
							lost = append(lost, rc.line(i)+" by "+w.name(res.bin))
						case res.res.code != 0:
							failed = append(failed, fmt.Sprintf("%s by %s: %s", rc.line(i), res.bin, res.res))
							if done {
								lost = append(lost, rc.line(i)+" failed but wrote")
							}
						}
					}
					v := judge(tree{}, tree{}, w.snapshot())
					var scratch []string
					for _, p := range v.torn {
						name, _, _ := strings.Cut(p, " appeared")
						if temporary.MatchString(name[strings.LastIndex(name, "/")+1:]) {
							scratch = append(scratch, name)
						}
					}
					scratch = append(scratch, v.leftovers...)
					var broken error
					if rc.intact != nil {
						broken = rc.intact(w)
					}
					w.close()
					if rc.shared != "" {
						if len(lost)+len(failed)+len(scratch) > 0 || broken != nil {
							r.note(fmt.Sprintf("shared with Rust (%s): %s, %s: %d lost, %d failed, %d scratch, corrupted %t",
								rc.shared, rc.name, mix.name, len(lost), len(failed), len(scratch), broken != nil), where)
						}
						continue
					}
					if broken != nil {
						r.fail(where, "corrupted: %v", broken)
					}
					if mix.name == "rust" {
						if len(lost) > 0 {
							rustLost = true
							r.note("Rust alone loses updates: "+rc.name, fmt.Sprint(len(lost), " lost, e.g. ", lost[0]))
						}
						if len(failed) > 0 {
							rustFailed = true
							r.note("Rust alone fails under load: "+rc.name, fmt.Sprint(len(failed), " failed, e.g. ", failed[0]))
						}
						if len(scratch) > 0 {
							r.note("Rust alone leaves scratch files: "+rc.name, strings.Join(scratch, " "))
						}
						continue
					}
					if len(lost) > 0 {
						if rustLost {
							r.note("lost updates in "+mix.name+" too: "+rc.name, fmt.Sprint(len(lost), " lost"))
						} else {
							r.fail(where, "%d updates lost: %s", len(lost), strings.Join(lost[:min(len(lost), 5)], "; "))
						}
					}
					// A command lists the skills before it takes the lock, as in
					// Rust, and cannot open a link another is creating then.
					failed = slices.DeleteFunc(failed, func(f string) bool {
						if !strings.HasPrefix(rc.name, "skill add") || !strings.Contains(f, `skills\k`) || !strings.Contains(f, "(os error 32)") {
							return false
						}
						r.note("an add failed reading a link another process was creating, before it took the lock: "+rc.name, where)
						return true
					})
					// Rust renames with MoveFileEx, which refuses a file that
					// anything, its own readers included, has open.
					failed = slices.DeleteFunc(failed, func(f string) bool {
						if !strings.Contains(f, " by "+oracleBin+":") || !strings.Contains(f, "Access is denied") {
							return false
						}
						r.note("Rust's rename refuses a config file another process is reading: "+rc.name, where)
						return true
					})
					if len(failed) > 0 {
						if rustFailed {
							r.note("failed in "+mix.name+" too: "+rc.name, fmt.Sprint(len(failed), " failed, e.g. ", failed[0]))
						} else {
							r.fail(where, "%d failed: %s", len(failed), strings.Join(failed[:min(len(failed), 3)], "; "))
						}
					}
					if len(scratch) > 0 {
						r.fail(where, "scratch files left: %s", strings.Join(scratch, " "))
					}
				}
			}
		})
	}
	r.t = t
}
