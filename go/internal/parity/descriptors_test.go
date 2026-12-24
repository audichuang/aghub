package parity

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
)

// The descriptor paths only surface in commands that are not ported yet, so
// these tests ask the oracle directly and compare with the Go descriptors:
// -v prints the MCP config file, and get lists where each skill and sub-agent
// was found.

var scopes = []struct {
	flag  string
	scope model.ResourceScope
}{{"-g", model.GlobalOnly}, {"-p", model.ProjectOnly}}

// descriptorWorld is a sandbox whose environment the test process shares, so
// the Go descriptors resolve against it too.
func descriptorWorld(t *testing.T, vars func(*sandbox)) *sandbox {
	t.Helper()
	s := newSandbox(t, tempBase(t), "o")
	s.mkdir(filepath.Join(s.Project, ".claude"))
	s.Dir = s.Project
	if vars != nil {
		vars(s)
	}
	for _, key := range append([]string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA",
		"XDG_STATE_HOME", "XDG_DATA_HOME", "AGHUB_DATA_DIR", "PATH"}, agents.PathOverrideVars...) {
		value, set := s.Vars[key]
		t.Setenv(key, value)
		if !set {
			os.Unsetenv(key)
		}
	}
	return s
}

func TestMCPPathsMatchOracle(t *testing.T) {
	// Files that change which candidate an agent picks.
	alternates := func(s *sandbox) {
		for _, rel := range []string{".config/opencode/opencode.jsonc", ".config/kilo/kilo.jsonc", ".config/amp/settings.jsonc"} {
			s.write(filepath.Join(s.Home, rel), "{}")
		}
		for _, rel := range []string{".opencode/opencode.jsonc", ".kilo/kilo.json", ".amp/settings.jsonc", ".github/mcp.json"} {
			s.write(filepath.Join(s.Project, rel), "{}")
		}
	}
	overridden := func(s *sandbox) {
		overrides(s)
		s.Vars["OPENCLAW_CONFIG_PATH"] = "  ~/claw.json "
	}
	for name, vars := range map[string]func(*sandbox){
		"defaults": nil, "alternates": alternates, "overrides": overridden,
		"redirected profile": func(s *sandbox) {
			for _, key := range []string{"USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
				s.Vars[key] = filepath.Join(s.Root, "elsewhere", key)
			}
		},
		"openclaw state dir": func(s *sandbox) { s.Vars["OPENCLAW_STATE_DIR"] = "~/state" },
		"xdg config":         func(s *sandbox) { s.Vars["XDG_CONFIG_HOME"] = filepath.Join(s.Root, "xdg") },
	} {
		t.Run(name, func(t *testing.T) {
			s := descriptorWorld(t, vars)
			for _, d := range agents.All {
				for _, sc := range scopes {
					out := s.exec(oracleBin, "-v", "-a", string(d.ID), sc.flag, "get", "mcps")
					if out.code != 0 {
						t.Fatalf("%s %s: %s", d.ID, sc.flag, out.stderr)
					}
					want := ""
					for l := range strings.SplitSeq(out.stderr, "\n") {
						if rest, ok := strings.CutPrefix(l, "# Config file: "); ok {
							want = rest
						}
					}
					if got := d.MCPPath(s.Project, sc.scope); got != want {
						t.Errorf("%s %s: MCP path %q, oracle %q", d.ID, sc.flag, got, want)
					}
				}
			}
		})
	}
}

// listed runs `get <what> --json` and returns name -> source_path.
func listed(s *sandbox, id model.AgentType, flag, what string) map[string]string {
	s.t.Helper()
	out := s.exec(oracleBin, "-a", string(id), flag, "get", what, "--json")
	var rows []struct {
		Name       string `json:"name"`
		SourcePath string `json:"source_path"`
	}
	if err := json.Unmarshal([]byte(out.stdout), &rows); err != nil {
		s.t.Fatalf("%s %s get %s: %v\n%s%s", id, flag, what, err, out.stdout, out.stderr)
	}
	found := map[string]string{}
	for _, r := range rows {
		if rest, ok := strings.CutPrefix(r.SourcePath, "~"); ok {
			r.SourcePath = s.Home + rest
		}
		found[r.Name] = r.SourcePath
	}
	return found
}

// inside keeps the dirs a test may write to (not /etc/codex/skills).
func inside(s *sandbox, dirs []string) []string {
	return slices.DeleteFunc(dirs, func(d string) bool {
		return !strings.HasPrefix(d, s.Root) && !strings.HasPrefix(d, s.Home)
	})
}

func skill(s *sandbox, dir, name string) {
	s.write(filepath.Join(dir, name, "SKILL.md"), "---\nname: "+name+"\ndescription: d\n---\nbody\n")
}

func TestSkillDirsMatchOracle(t *testing.T) {
	for name, vars := range map[string]func(*sandbox){"defaults": nil, "overrides": overrides} {
		t.Run(name, func(t *testing.T) {
			s := descriptorWorld(t, vars)
			// Plant one skill in every dir ANY agent reads, so a dir the
			// oracle reads and Go does not (or the reverse) shows up.
			union := []string{
				filepath.Join(s.Home, ".agents/skills"), filepath.Join(s.Home, ".config/agents/skills"),
				filepath.Join(s.Project, ".agents/skills"),
			}
			for _, d := range agents.All {
				union = append(union, d.SkillReadPaths(s.Project, model.Both)...)
			}
			union = inside(s, union)
			for i := range union { // one spelling per dir, or Windows plants each twice
				union[i] = filepath.Clean(union[i])
			}
			slices.Sort(union)
			union = slices.Compact(union)
			names := map[string]string{}
			for i, dir := range union {
				names[dir] = fmt.Sprintf("s%d", i)
				skill(s, dir, names[dir])
				skill(s, dir, "dup") // the first dir read wins
			}
			for _, d := range agents.All {
				for _, sc := range scopes {
					want := map[string]string{}
					dirs := inside(s, d.SkillReadPaths(s.Project, sc.scope))
					for i, dir := range dirs {
						want[names[filepath.Clean(dir)]] = filepath.Join(dir, names[filepath.Clean(dir)], "SKILL.md")
						if i == 0 {
							want["dup"] = filepath.Join(dir, "dup", "SKILL.md")
						}
					}
					got := listed(s, d.ID, sc.flag, "skills")
					for name, path := range got {
						got[name] = filepath.Clean(path)
					}
					if fmt.Sprint(got) != fmt.Sprint(want) {
						t.Errorf("%s %s:\noracle reads %v\nGo expects   %v", d.ID, sc.flag, got, want)
					}
				}
			}
		})
	}
}

func TestSubAgentDirsMatchOracle(t *testing.T) {
	for name, vars := range map[string]func(*sandbox){"defaults": nil, "overrides": overrides} {
		t.Run(name, func(t *testing.T) {
			s := descriptorWorld(t, vars)
			want := map[string]string{} // "<agent> <flag>" -> planted file
			for _, d := range agents.All {
				for _, sc := range scopes {
					dir := d.SubAgentDir(s.Project, sc.scope)
					if dir == "" {
						continue
					}
					agent := string(d.ID) + sc.flag
					format := d.SubAgents.Format
					file := filepath.Join(dir, agent+format.Suffix)
					content := "---\nname: " + agent + "\n---\nbody\n"
					switch {
					case format.TOML:
						content = "name = \"" + agent + "\"\ndeveloper_instructions = \"body\"\n"
					case format.NestedFile != "":
						file = filepath.Join(dir, agent, format.NestedFile)
					}
					s.write(file, content)
					want[string(d.ID)+" "+sc.flag] = file
				}
			}
			for _, d := range agents.All {
				for _, sc := range scopes {
					if want[string(d.ID)+" "+sc.flag] == "" {
						// The oracle refuses a scope with no sub-agent store.
						out := s.exec(oracleBin, "-a", string(d.ID), sc.flag, "get", "sub-agents", "--json")
						if !strings.Contains(out.stdout, model.CodeUnsupportedOperation) {
							t.Errorf("%s %s: Go has no sub-agent dir, oracle says %s", d.ID, sc.flag, out.stdout)
						}
						continue
					}
					var got []string
					for _, path := range listed(s, d.ID, sc.flag, "sub-agents") {
						got = append(got, filepath.Clean(path))
					}
					expected := []string{filepath.Clean(want[string(d.ID)+" "+sc.flag])}
					if !slices.Equal(got, expected) {
						t.Errorf("%s %s: oracle lists %v, Go expects %v", d.ID, sc.flag, got, expected)
					}
				}
			}
		})
	}
}
