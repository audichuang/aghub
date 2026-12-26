package parity

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/testhome"
)

// The API side of recover_test.go, over the same owning packages.
func fixedAPIDefect(t *testing.T, seed func(*sandbox), check func(s *sandbox, call func(apiCall) apiAnswer) string) {
	t.Helper()
	oracle, version := apiOracle(t)
	base := tempBase(t)
	one := func(name, bin, as string) string {
		s := apiSandbox(t, base, name)
		defer s.wipe()
		defer testhome.Unrestrict(filepath.Join(s.Home, ".aghub"))
		seed(s)
		url, cmd := startAPI(t, s, bin, as)
		defer cmd.Process.Kill()
		session := "" // {SESSION} in a body, as in apiFlow
		return check(s, func(c apiCall) apiAnswer {
			if strings.HasSuffix(c.request, "/skills/git/scan") {
				var a apiAnswer
				a, session = askScan(t, s, url, c, session)
				return a
			}
			c.body = strings.ReplaceAll(c.body, "{SESSION}", session)
			return ask(t, s, url, c)
		})
	}
	if fault := one("g", goBin, version); fault != "" {
		t.Error(fault)
	}
	if fault := one("o", oracle, ""); fault == "" {
		t.Error("the Rust build passes this check")
	} else {
		t.Log("Rust: ", fault)
	}
}

func TestAPICreateOverAnExistingName(t *testing.T) {
	create := send("POST /agents/claude/skills?scope=global", `{"name":"twice","description":"new","content":"new body"}`)
	kept := skillText("twice", "old")
	fixedAPIDefect(t, seededFiles(map[string]string{".aghub/twice/SKILL.md": kept}), func(s *sandbox, call func(apiCall) apiAnswer) string {
		a := call(create)
		if s.text("home/.aghub/twice/SKILL.md") != kept {
			return "the old skill was overwritten"
		}
		if a.status != 409 || !strings.Contains(a.body, "RESOURCE_EXISTS") {
			return fmt.Sprintf("%+v", a)
		}
		return ""
	})
}

func TestAPIUpdateKilledInTheSwap(t *testing.T) {
	rewrite, dead := map[string]string{"https://fixture.invalid/": newUpstream(t).url}, deadPID(t)
	for _, c := range []apiCall{
		send("POST /skills/apply-update", `{"name":"beta","scope":"global","confirm":true}`, tokens()),
		send("POST /skills/apply-updates", `{"names":["beta"],"source":"https://fixture.invalid/o/r.git","scope":"global","confirm":true}`, tokens()),
	} {
		t.Run(c.request, func(t *testing.T) {
			seed := func(s *sandbox) {
				gitSandbox(s, rewrite)
				killedSwap(t, dead, "home")(s)
			}
			fixedAPIDefect(t, seed, func(s *sandbox, call func(apiCall) apiAnswer) string {
				if a := call(c); !strings.Contains(a.body, `"success":true`) {
					return fmt.Sprintf("%+v", a)
				}
				return clean(s, "home", skillMD("beta", "v2"))
			})
		})
	}
}

func TestAPIDeleteAMasterThatStays(t *testing.T) {
	seed := func(s *sandbox) {
		onlyClaude(s)
		put("home/.aghub/a/sub/f", "x")(s)
		skillReadOnly("home/.aghub/a/sub", 0o555)(s)
	}
	fixedAPIDefect(t, seed, func(s *sandbox, call func(apiCall) apiAnswer) string {
		for try := 1; try <= 2; try++ {
			a := call(send("DELETE /agents/claude/skills/a?scope=global&confirm=true", ""))
			if strings.Contains(a.body, `"success":true`) {
				return fmt.Sprintf("delete %d: %+v", try, a)
			}
			if !s.has("home/.aghub/a/SKILL.md") || !s.has("home/.claude/skills/a") {
				return fmt.Sprintf("delete %d took a part away: %+v", try, a)
			}
		}
		return ""
	})
}
