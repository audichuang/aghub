package parity

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// The API side of guard_test.go: the same decisions as stable codes, and fields
// that carry the user's choice.

func TestAPIGuardUpdates(t *testing.T) {
	rewrite := guardUpstream(t)
	seed := guarded(rewrite, []string{"one", "two", "bad"}, "one")
	single := func(name, extra string) apiCall {
		return send("POST /skills/apply-update", `{"name":"`+name+`","scope":"global","confirm":true`+extra+"}", tokens())
	}
	type row struct {
		Success  bool
		Name     string
		Code     string
		Skill    string
		Edited   bool
		Findings []struct{ Rule, File, Excerpt string }
	}
	fixedAPIDefect(t, seed, func(s *sandbox, call func(apiCall) apiAnswer) string {
		for _, path := range []string{"/skills/check-updates?scope=global", "/skills/sources/diff?scope=global&source=" + guardURL} {
			if a := call(get(path, tokens())); a.status != 200 || strings.Count(a.body, `"edited":true`) != 1 {
				return fmt.Sprintf("%s: %+v", path, a)
			}
		}
		lockFile := s.text(globalLockFile)
		var one row
		a := call(single("one", ""))
		if json.Unmarshal([]byte(a.body), &one); a.status != 200 || one.Success || one.Code != "SKILL_LOCALLY_EDITED" {
			return fmt.Sprintf("%+v", a)
		}
		var bad row
		a = call(single("bad", ""))
		if json.Unmarshal([]byte(a.body), &bad); a.status != 200 || bad.Success || bad.Code != "SKILL_AUDIT_BLOCKED" || bad.Skill != "bad" ||
			len(bad.Findings) != 1 || bad.Findings[0].Rule != "download-exec" || strings.Contains(a.body, "s3cr3tvalue9") {
			return fmt.Sprintf("%+v", a)
		}
		if s.skillText("one") != skillMD("one", "v1")+myEdit || s.has("home/.aghub/bad/install.sh") || s.text(globalLockFile) != lockFile {
			return "something was written"
		}
		batch := func(extra string) apiCall {
			return send("POST /skills/apply-updates", `{"source":"o/g","names":["one","two","bad"],"scope":"global","confirm":true`+extra+"}", tokens())
		}
		var rows struct{ Results []row }
		a = call(batch(""))
		if json.Unmarshal([]byte(a.body), &rows); len(rows.Results) != 3 || rows.Results[0].Code != "SKILL_LOCALLY_EDITED" ||
			!rows.Results[1].Success || rows.Results[2].Code != "SKILL_AUDIT_BLOCKED" || s.skillText("two") != skillMD("two", "v2") {
			return fmt.Sprintf("%+v", a)
		}
		if a := call(batch(`,"overwriteEdits":true,"acceptFindings":true`)); strings.Contains(a.body, `"success":false`) ||
			s.skillText("one") != skillMD("one", "v2") || !s.has("home/.aghub/bad/install.sh") {
			return fmt.Sprintf("the fields do not accept it: %+v", a)
		}
		return ""
	})
}

func TestAPIGuardInstalls(t *testing.T) {
	seed := func(s *sandbox) {
		guarded(guardUpstream(t), []string{"one", "bad"}, "one")(s)
		s.write(s.at("src/local/SKILL.md"), skillMD("local", "v1"))
		s.write(s.at("src/local/install.sh"), guardPipe)
	}
	fixedAPIDefect(t, seed, func(s *sandbox, call func(apiCall) apiAnswer) string {
		scan := func() { call(send("POST /skills/git/scan", `{"url":"`+guardURL+`"}`, tokens())) }
		local := strings.ReplaceAll(s.at("src/local"), "\\", "/")
		for _, c := range []struct {
			path, body, accept, code string
			status                   int
			writes                   string // appears once accepted
		}{
			{"/agents/claude/skills/import?scope=global", `{"path":"` + local + `"`, "accept_findings", "SKILL_AUDIT_BLOCKED", 409, "local/install.sh"},
			{"/skills/install", `{"source":"` + guardURL + `","agents":["claude"],"skills":["risky"],"scope":"global"`, "accept_findings", "SKILL_AUDIT_BLOCKED", 200, "risky/install.sh"},
			{"/skills/git/install", `{"session_id":"{SESSION}","skill_paths":["skills/fresh","skills/risky"],"agents":["claude"],"scope":"global"`, "accept_findings", "SKILL_AUDIT_BLOCKED", 200, "risky/install.sh"},
			{"/skills/git/sync", `{"session_id":"{SESSION}","name":"bad","scope":"global","skill_path":"skills/bad/SKILL.md","source_paths":[]`, "accept_findings", "SKILL_AUDIT_BLOCKED", 409, "bad/install.sh"},
			{"/skills/git/sync", `{"session_id":"{SESSION}","name":"one","scope":"global","skill_path":"skills/one/SKILL.md","source_paths":[]`, "overwrite_edits", "SKILL_LOCALLY_EDITED", 409, ""},
		} {
			scan()
			a := call(send("POST "+c.path, c.body+"}", tokens()))
			if a.status != c.status || !strings.Contains(a.body, `"code":"`+c.code+`"`) || strings.Contains(a.body, "s3cr3tvalue9") ||
				c.code == "SKILL_AUDIT_BLOCKED" && !strings.Contains(a.body, `"rule":"download-exec"`) {
				return fmt.Sprintf("%s: %+v", c.path, a)
			}
			if c.writes != "" && s.has("home/.aghub/"+c.writes) || s.skillText("one") != skillMD("one", "v1")+myEdit {
				return c.path + " wrote something"
			}
			if strings.Contains(c.path, "/git/install") {
				if s.skillText("fresh") == "" {
					return "the other skill did not go on: " + a.body
				}
				scan() // the install used the session up
			}
			a = call(send("POST "+c.path, c.body+`,"`+c.accept+`":true}`, tokens()))
			if a.status != 200 && a.status != 201 || strings.Contains(a.body, `"success":false`) || c.writes != "" && !s.has("home/.aghub/"+c.writes) {
				return fmt.Sprintf("%s accepted: %+v", c.path, a)
			}
			if strings.HasPrefix(c.writes, "risky") {
				s.exec(goBin, line("delete skills risky -g --all-agents --yes")...)
			}
		}
		if s.skillText("one") != skillMD("one", "v2") {
			return "the edit was not replaced on request"
		}
		return ""
	})
}

func TestAPIGuardAcceptRename(t *testing.T) {
	fixedAPIDefect(t, guarded(guardUpstream(t), []string{"one"}, "one"), func(s *sandbox, call func(apiCall) apiAnswer) string {
		const body = `{"oldName":"one","newName":"renamed","scope":"global","confirm":true`
		if a := call(send("POST /skills/accept-rename", body+"}", tokens())); !strings.Contains(a.body, `"code":"SKILL_LOCALLY_EDITED"`) ||
			s.skillText("one") != skillMD("one", "v1")+myEdit || s.has("home/.aghub/renamed") {
			return fmt.Sprintf("%+v", a)
		}
		if a := call(send("POST /skills/accept-rename", body+`,"overwriteEdits":true}`, tokens())); !strings.Contains(a.body, `"success":true`) {
			return fmt.Sprintf("%+v", a)
		}
		return ""
	})
}
