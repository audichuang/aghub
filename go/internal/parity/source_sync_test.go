package parity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSourceSync compares source sync, accept-rename and apply-update over git.
func TestSourceSync(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	rewrite := map[string]string{"https://fixture.invalid/": newUpstream(t).url}
	git := func(s *sandbox) { gitSandbox(s, rewrite) }
	with := func(fixtures ...func(*sandbox)) func(*sandbox) {
		return all(append([]func(*sandbox){git}, fixtures...)...)
	}
	project := func(s *sandbox) {
		s.mkdir(filepath.Join(s.Project, ".claude"))
		s.Dir = s.Project
	}
	// installed is a clean two-skill install, both one commit behind.
	behind := func(s *sandbox) {
		a, b := entry("alpha", "r"), entry("beta", "r")
		a.hash, b.hash = hashOf(t, skillMD("alpha", "v1")), hashOf(t, skillMD("beta", "v1"))
		lockGlobal(s, a, b)
		for _, name := range []string{"alpha", "beta"} {
			s.write(filepath.Join(s.Home, ".aghub", name, "SKILL.md"), skillMD(name, "v1"))
			dirLink(s, filepath.Join(s.Home, ".aghub", name), filepath.Join(s.Home, ".claude", "skills", name))
		}
	}
	renamed := func(s *sandbox) {
		lockGlobal(s, entry("older", "r"), entry("gamma", "r"), entry("alpha", "r"))
		for _, name := range []string{"older", "gamma", "alpha"} {
			s.write(filepath.Join(s.Home, ".aghub", name, "SKILL.md"), skillMD(name, "v1"))
			dirLink(s, filepath.Join(s.Home, ".aghub", name), filepath.Join(s.Home, ".claude", "skills", name))
		}
	}
	const url = "https://fixture.invalid/o/r.git"
	const sync = "source sync " + url
	cases := []skillWriteCase{
		{name: "overview", fixture: with(), steps: []skillStep{
			run(sync + " -g"),
			run(sync + " -g --json"),
			run(sync + " -g --yes"),
			run(sync + " -g --yes --json"),
			run(sync + " --json"),
			run(sync + " -g -a nope --install-missing"),
			run(sync + " -g --ref nope --install-missing --json"),
			run("source sync https://fixture.invalid/o/absent.git -g --install-missing --yes --json"),
		}},
		{name: "first install", fixture: with(), steps: []skillStep{
			run(sync + " -g --install-missing"),
			run(sync + " -g --install-missing --json"),
			run(sync + " -g --install-missing --yes"),
			run(sync + " -g --install-missing --yes"),
			run(sync + " -g --install-missing --update --yes --json"),
			run(sync + " -g"),
		}},
		{name: "named install", fixture: with(), steps: []skillStep{
			run(sync + " -g --install-missing --skill alpha,nope --yes --json"),
			run(sync + " -g --install-missing --skill alpha --skill beta --universal -a claude,codex --yes"),
			run(sync + " -g --install-missing --skill alpha -a claude,codex --yes"),
			argv("source", "sync", url, "-g", "--install-missing", "--skill", "", "--json"),
			run("install " + url + " -g --install-missing --skill zeta --json"),
		}},
		{name: "every agent", fixture: with(), steps: []skillStep{
			run(sync + " -g --install-missing -a all --skill alpha"),
			run(sync + " -g --install-missing -a all --skill alpha --yes --json"),
			run(sync + " -g --install-missing -a all --skill alpha --yes"),
		}},
		{name: "pinned ref", fixture: with(), steps: []skillStep{
			run(sync + " -g --git-ref v1 --install-missing --yes --json"),
			run(sync + " -g --install-missing --update --yes --json"),
		}},
		{name: "project", fixture: with(project), steps: []skillStep{
			run(sync + " -p --install-missing"),
			run(sync + " -p --install-missing --yes --json"),
			run("source sync o/r -p --update --json"),
		}},
		{name: "untracked master", fixture: with(put("home/.aghub/alpha/SKILL.md", manifest("alpha"))), steps: []skillStep{
			run(sync + " -g --install-missing"),
			run(sync + " -g --install-missing --json"),
			run(sync + " -g --install-missing --yes --json"),
		}},
		{name: "update", fixture: with(behind), steps: []skillStep{
			run("source sync o/r -g --update"),
			run("source sync o/r -g --update --json"),
			run("source sync o/r -g --update --yes"),
			run("source sync o/r -g --update --yes --json"),
		}},
		{name: "update every state", fixture: with(everyVerdict), steps: []skillStep{
			run("source sync o/r -g"),
			run("source sync o/r -g --update --install-missing"),
			run("source sync o/r -g --update --install-missing --yes --json"),
		}},
		{name: "update two refs", fixture: with(func(s *sandbox) {
			pinned := entry("alpha", "r")
			pinned.ref = "v1"
			lockGlobal(s, pinned, entry("beta", "r"))
		}), steps: []skillStep{
			run("source sync o/r -g --update --yes --json"),
			run("source sync o/r -g --update --yes --ref v1 --json"),
		}},
		{name: "apply one", fixture: with(behind), steps: []skillStep{
			run("apply-update skills alpha -g"),
			run("apply-update skills nope -g --yes --json"),
			run("apply-update skills alpha -g --yes"),
			run("apply-update skills beta -g --yes --json"),
		}},
		{name: "apply one project", fixture: with(func(s *sandbox) {
			projectLock(s, entry("beta", "r"))
			installProject(s, "beta", skillMD("beta", "v1"))
		}), steps: []skillStep{
			run("apply-update skills nope -p --yes --json"),
			run("apply-update skills beta -p --yes --json"),
		}},
		{name: "apply failures", fixture: with(func(s *sandbox) {
			local := locked{name: "mine", path: "SKILL.md", source: "/tmp/mine", sourceType: "local"}
			lost := entry("alpha", "r")
			lost.path = "skills/nowhere/SKILL.md"
			pathless := entry("gamma", "r")
			pathless.path = ""
			lockGlobal(s, local, lost, pathless, entry("beta", "r"), entry("older", "r"), entry("zz", "absent"))
			installGlobal(s, "alpha", skillMD("alpha", "v1"))
			installGlobal(s, "older", skillMD("older", "v1"))
		}), steps: []skillStep{
			run("apply-update skills mine -g --yes --json"),
			run("apply-update skills alpha -g --yes --json"),
			run("apply-update skills gamma -g --yes --json"),
			run("apply-update skills beta -g --yes --json"),
			run("apply-update skills older -g --yes --json"),
			run("apply-update skills zz -g --yes --json"),
		}},
		{name: "outdated", fixture: with(everyVerdict), steps: []skillStep{
			run("apply-update skills --outdated -g"),
			run("apply-update skills --outdated -g --json"),
			run("apply-update skills --outdated -g --yes"),
			run("apply-update skills --outdated -g --yes --json"),
		}},
		{name: "outdated nothing", fixture: with(), steps: []skillStep{
			run("apply-update skills --outdated -g"),
			run("apply-update skills --outdated -g --yes --json"),
		}},
		{name: "accept rename", fixture: with(renamed), steps: []skillStep{
			run("source accept-rename older newer -g"),
			run("source accept-rename older newer -g --json"),
			run("source accept-rename older newer -g --yes"),
			run("source accept-rename gamma gamma-two -g --yes --json"),
		}},
		{name: "accept rename refusals", fixture: with(renamed), steps: []skillStep{
			run("source accept-rename nope newer -g"),
			run("source accept-rename older alpha -g --json"),
			run("source accept-rename older Older -g --json"),
			run("source accept-rename older older -g --json"),
			run("source accept-rename older missing -g --yes --json"),
			run("source accept-rename older newer -g --yes --ref nope --json"),
			run("source accept-rename older beta -g --yes"),
		}},
		// The write after the swap fails: everything goes back.
		{name: "unwritable lock", unixOnly: true, fixture: with(behind, skillReadOnly("state/skills", 0o500)), steps: []skillStep{
			run("source sync o/r -g --update --yes --json"),
			run("apply-update skills alpha -g --yes --json"),
			run("source sync o/r -g --install-missing --yes --json"),
		}},
		{name: "unwritable lock rename", unixOnly: true, fixture: with(renamed, skillReadOnly("state/skills", 0o500)), steps: []skillStep{
			run("source accept-rename older newer -g --yes --json"),
		}},
		{name: "unwritable master", unixOnly: true, fixture: with(behind, func(s *sandbox) {
			path := filepath.Join(s.Home, ".aghub")
			if err := os.Chmod(path, 0o500); err != nil {
				s.t.Fatal(err)
			}
			s.t.Cleanup(func() { os.Chmod(path, 0o755) })
		}), steps: []skillStep{
			run("source sync o/r -g --update --yes --json"),
			run("source sync o/r -g --install-missing --yes --json"),
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkWrite(t, c) })
	}

	// -v carries durations, which only compare normalizes.
	verbose := []netCase{
		{name: "-v update", args: "-v source sync o/r -g --update --yes", fixture: behind},
		{name: "-v install", args: "-v " + sync + " -g --install-missing --yes -a claude,cursor", fixture: func(*sandbox) {}},
		{name: "-v preview", args: "-v " + sync + " -g --install-missing --skill alpha", fixture: func(*sandbox) {}},
		{name: "-v apply", args: "-v apply-update skills --outdated -g --yes", fixture: behind},
		{name: "-v apply one", args: "-v apply-update skills alpha -g --yes", fixture: behind},
		{name: "-v rename", args: "-v source accept-rename older newer -g --yes", fixture: renamed},
	}
	for _, c := range verbose {
		// A new lock entry records when it was written; TestSourceSync's
		// write cases compare those files.
		if c.name == "-v update" || strings.HasPrefix(c.name, "-v apply") {
			c.after = []string{globalLockFile}
		}
		t.Run(c.name, func(t *testing.T) { compare(t, c, rewrite) })
	}
}
