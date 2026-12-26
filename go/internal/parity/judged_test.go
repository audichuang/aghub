package parity

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/testhome"
)

// judgedOf is the "judged" of a refusal, or of its rows, as the client sends it
// back, "" when there is none.
func judgedOf(body string) string {
	type refusal struct{ Judged map[string]string }
	var a struct {
		refusal
		Results, Agents []refusal
	}
	_ = json.Unmarshal([]byte(body), &a)
	all := map[string]string{}
	for _, r := range append(append(a.Results, a.Agents...), a.refusal) {
		for name, hash := range r.Judged {
			all[name] = hash
		}
	}
	if len(all) == 0 {
		return ""
	}
	text, _ := json.Marshal(all)
	return string(text)
}

// A yes is to the content that was refused, not to what the source holds by then.
func TestAPIYesIsToWhatWasShown(t *testing.T) {
	const rename = "POST /skills/accept-rename"
	for _, c := range []struct {
		name, request, body, yes string
		file, moved              string // of the source, and its next version
		written                  string // in the store, with the moved content only
	}{
		{"install", "POST /skills/install", `{"source":"` + guardURL + `","agents":["claude"],"skills":["risky"],"scope":"global"`, `"accept_findings":true`,
			"risky/install.sh", guardPipe + "more\n", "risky/install.sh"},
		// The lock's hash of a folder does not see it, but the copier takes it.
		{"install, node_modules", "POST /skills/install", `{"source":"` + guardURL + `","agents":["claude"],"skills":["risky"],"scope":"global"`, `"accept_findings":true`,
			"risky/node_modules/a.js", "more\n", "risky/node_modules/a.js"},
		{"update", "POST /skills/apply-update", `{"name":"bad","scope":"global","confirm":true`, `"acceptFindings":true`,
			"bad/install.sh", guardPipe + "more\n", "bad/install.sh"},
		{"edited", "POST /skills/apply-update", `{"name":"one","scope":"global","confirm":true`, `"overwriteEdits":true,"acceptFindings":true`,
			"one/SKILL.md", skillMD("one", "v3"), "one/SKILL.md"},
		{"updates", "POST /skills/apply-updates", `{"source":"o/g","names":["one","bad"],"scope":"global","confirm":true`, `"overwriteEdits":true,"acceptFindings":true`,
			"one/SKILL.md", skillMD("one", "v3"), "one/SKILL.md"},
		{"rename of an edited skill", rename, `{"oldName":"one","newName":"renamed","scope":"global","confirm":true`, `"overwriteEdits":true`,
			"renamed/SKILL.md", skillMD("renamed", "v3"), "renamed/SKILL.md"},
		{"rename", rename, `{"oldName":"bad","newName":"risky","scope":"global","confirm":true`, `"acceptFindings":true`,
			"risky/install.sh", guardPipe + "more\n", "risky/install.sh"},
		{"import", "POST /agents/claude/skills/import?scope=global", `{"path":"{LOCAL}"`, `"accept_findings":true`,
			"", guardPipe + "more\n", "local/install.sh"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rewrite, publish := movingUpstream(t)
			seed := all(guarded(rewrite, []string{"one", "bad"}, "one"),
				put("src/local/SKILL.md", skillMD("local", "v1")), put("src/local/install.sh", guardPipe))
			var change func(s *sandbox)
			if c.file == "" {
				change = func(s *sandbox) { s.write(s.at("src/local/install.sh"), c.moved) }
			} else {
				change = func(*sandbox) { publish(c.file, c.moved) }
			}
			fixedAPIDefect(t, seed, func(s *sandbox, call func(apiCall) apiAnswer) string {
				ask := func(more string) apiAnswer {
					body := strings.ReplaceAll(c.body, "{LOCAL}", strings.ReplaceAll(s.at("src/local"), "\\", "/"))
					return call(send(c.request, body+more+"}", tokens()))
				}
				done := func(a apiAnswer) bool { return a.status < 300 && !strings.Contains(a.body, `"success":false`) }
				a := ask("")
				first := judgedOf(a.body)
				if done(a) || first == "" {
					return fmt.Sprintf("the refusal does not name the content: %+v", a)
				}
				change(s)
				before := tree(s)
				a = ask("," + c.yes + `,"judged":` + first)
				if done(a) || !strings.Contains(a.body, `"code":"SKILL_CONTENT_CHANGED"`) || s.text("home/.aghub/"+c.written) == c.moved {
					return fmt.Sprintf("other content than what was shown: %+v", a)
				}
				if after := tree(s); c.name != "updates" && after != before {
					return "it wrote something\n" + lineDiff(before, after)
				}
				a = ask("," + c.yes + `,"judged":{}`)
				if done(a) {
					return fmt.Sprintf("a yes to nothing is taken for one: %+v", a)
				}
				a = ask("")
				second := judgedOf(a.body)
				if second == "" || second == first {
					return fmt.Sprintf("the next refusal is not about the new content: %+v", a)
				}
				a = ask("," + c.yes + `,"judged":` + second)
				if !done(a) || s.text("home/.aghub/"+c.written) != c.moved {
					return fmt.Sprintf("a yes to what is there does not go through: %+v", a)
				}
				return ""
			})
		})
	}
}

// What the user installed cannot be compared, so nobody can tell whether it is
// edited: the refusal says that, and its way out works, whichever the layout.
func TestSkillThatCannotBeCompared(t *testing.T) {
	const master = "home/.aghub/one"
	many := func(s *sandbox) {
		for i := range 10_001 {
			s.write(s.at(fmt.Sprintf("%s/.venv/%d", master, i)), "")
		}
	}
	unreadable := func(s *sandbox) {
		s.write(s.at(master+"/root.txt"), "x")
		testhome.Restrict(s.t, s.at(master+"/root.txt"), 0)
	}
	closed := func(s *sandbox) {
		s.write(s.at(master+"/assets/a"), "x")
		testhome.Restrict(s.t, s.at(master+"/assets"), 0)
	}
	for name, extra := range map[string]func(*sandbox){"over 10000 files": many, "unreadable file": unreadable, "unreadable folder": closed} {
		why := "io error"
		if name == "over 10000 files" {
			why = "10000"
		}
		rewrite := guardUpstream(t)
		seed := all(guarded(rewrite, []string{"one", "two"}), extra)
		says := func(out string) string {
			if strings.Contains(out, "edited it") || strings.Contains(out, "was edited here") || strings.Contains(out, "You edited") {
				return "it says that the user edited it: " + out
			}
			if strings.Contains(out, "\"uncompared\": \"") {
				return missing(out, why)
			}
			return missing(out, "could not be compared", why)
		}
		for _, c := range []struct {
			args, more string
			written    string
		}{
			{"apply-update skills one -g", "", "one"},
			{"apply-update skills --outdated -g", "", "one"},
			{guardSync + " -g --update", "", "one"},
			{guardSync + " -g --update --skill one", "", "one"},
			{"source accept-rename one renamed -g", "", "renamed"},
		} {
			t.Run(name+" "+c.args, func(t *testing.T) {
				fixedDefect(t, seed, func(s *sandbox, bin string) string {
					runs := []string{" --yes", " --yes --json"}
					if c.args != "apply-update skills one -g" { // whose preview looks at nothing
						runs = append(runs, "", " --json")
					}
					for _, more := range runs {
						r := s.exec(bin, line(c.args+more)...)
						if fault := says(r.stdout + r.stderr); fault != "" || !strings.Contains(r.stdout+r.stderr, "--overwrite-edits") ||
							s.skillText("one") != skillMD("one", "v1") || s.has("home/.aghub/renamed") {
							return fmt.Sprintf("%q: %s: %+v", more, fault, r)
						}
					}
					r := s.exec(bin, line(c.args+" --yes --overwrite-edits")...)
					if r.code != 0 || s.skillText(c.written) != skillMD(c.written, "v2") || c.written != "one" && s.has(master) {
						return fmt.Sprintf("the way out: %+v", r)
					}
					left, _ := filepath.Glob(s.at("home/.aghub/.aghub-*"))
					if len(left) > 0 && name != "unreadable folder" { // which nobody can delete
						return fmt.Sprintf("left behind: %v", left)
					}
					return ""
				})
			})
		}
		t.Run(name+" api", func(t *testing.T) {
			for path, body := range map[string]string{
				"POST /skills/apply-update":  `{"name":"one","scope":"global","confirm":true`,
				"POST /skills/accept-rename": `{"oldName":"one","newName":"renamed","scope":"global","confirm":true`,
			} {
				t.Run(path[strings.LastIndex(path, "/")+1:], func(t *testing.T) {
					fixedAPIDefect(t, seed, func(s *sandbox, call func(apiCall) apiAnswer) string {
						a := call(send(path, body+"}", tokens()))
						if fault := says(a.body); fault != "" || !strings.Contains(a.body, "SKILL_LOCALLY_EDITED") {
							return fault + ": " + a.body
						}
						if a = call(send(path, body+`,"overwriteEdits":true}`, tokens())); !strings.Contains(a.body, `"success":true`) {
							return fmt.Sprintf("the way out: %+v", a)
						}
						return ""
					})
				})
			}
		})
	}
}

func TestGuardRenamePreviewLooksAtTheContent(t *testing.T) {
	const args = "source accept-rename one risky -g"
	fixedDefect(t, guarded(guardUpstream(t), []string{"one"}), func(s *sandbox, bin string) string {
		for _, json := range []string{"", " --json"} {
			dry, wet := s.exec(bin, line(args+json)...), s.exec(bin, line(args+json+" --yes")...)
			if dry.code != 1 || dry != wet || missing(dry.stdout+dry.stderr, "download-exec", "--accept-findings") != "" {
				return fmt.Sprintf("%+v\n--yes: %+v", dry, wet)
			}
		}
		before := tree(s)
		if r := s.exec(bin, line(args+" --accept-findings")...); r.code != 0 || !strings.Contains(r.stdout, "would install") {
			return fmt.Sprintf("%+v", r)
		}
		// What cannot be had is said, and the rest of the preview stands.
		r := s.exec(bin, line(args+" --ref nope")...)
		if fault := missing(r.stdout+r.stderr, "would install", "does not cover"); r.code != 0 || fault != "" {
			return fmt.Sprintf("%s: %+v", fault, r)
		}
		if after := tree(s); after != before {
			return "the preview wrote something\n" + lineDiff(before, after)
		}
		return ""
	})
}

// A new name that the source does not have is refused before --yes too, whatever
// else was said yes to.
func TestGuardRenamePreviewOfANameTheSourceDoesNotHave(t *testing.T) {
	fixedDefect(t, guarded(guardUpstream(t), []string{"one"}), func(s *sandbox, bin string) string {
		before := tree(s)
		flags := []string{"", " --json"}
		if bin == goBin { // the Rust build has no such flag
			flags = append(flags, " --accept-findings", " --overwrite-edits --accept-findings --json")
		}
		for _, more := range flags {
			args := "source accept-rename one renamed-typo -g" + more
			dry, wet := s.exec(bin, line(args)...), s.exec(bin, line(args+" --yes")...)
			if dry.code != 1 || dry != wet || missing(dry.stdout+dry.stderr, "not found") != "" {
				return fmt.Sprintf("%q: %+v\n--yes: %+v", more, dry, wet)
			}
		}
		if after := tree(s); after != before {
			return "it wrote something\n" + lineDiff(before, after)
		}
		return ""
	})
}

// A rename whose last step fails puts folders back that no copy was made of.
func TestRenameRollsBackAnUnreadableSkill(t *testing.T) {
	s := newSandbox(t, tempBase(t), "g")
	defer s.wipe()
	defer testhome.Unrestrict(s.Home)
	guarded(guardUpstream(t), []string{"one"})(s)
	s.write(s.at("home/.aghub/one/root.txt"), "x")
	testhome.Restrict(t, s.at("home/.aghub/one/root.txt"), 0)
	testhome.Restrict(t, s.at("state/skills"), 0o500)
	before := tree(s)
	r := s.exec(goBin, line("source accept-rename one renamed -g --yes --overwrite-edits")...)
	testhome.Unrestrict(s.at("state/skills"))
	if r.code != 1 || s.skillText("one") != skillMD("one", "v1") || !s.has("home/.claude/skills/one") || s.has("home/.aghub/renamed") {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Lstat(s.at("home/.aghub/one/root.txt")); err != nil {
		t.Error(err)
	}
	if left, _ := filepath.Glob(s.at("home/.aghub/.aghub-*")); len(left) > 0 {
		t.Error("left behind: ", left, lineDiff(before, tree(s)))
	}
}
