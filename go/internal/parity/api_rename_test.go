package parity

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Intentional difference, so only the Go server is driven: Rust cannot rename
// "My Skill" to "my-skill" at all, and after any other rename its lock keeps the
// old name, so the skill is never updated again.
func TestAPIRenameKeepsUpdates(t *testing.T) {
	_, version := apiOracle(t)
	for _, c := range []struct{ renamed, scope string }{{"my-skill", "global"}, {"Other", "global"}, {"Other", "project"}} {
		renamed, scope := c.renamed, c.scope
		at, in := "?scope=global", `"scope":"global"`
		if scope == "project" {
			at, in = "?scope=project&project_root={PROJ}", `"scope":"project","project_root":"{PROJ}"`
		}
		t.Run(renamed+" "+scope, func(t *testing.T) {
			served, work := t.TempDir(), t.TempDir()
			git := func(dir string, args ...string) {
				cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "core.autocrlf=false"}, args...)...)
				cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v: %s", args, err, out)
				}
			}
			source := filepath.Join(work, "skills", "my-skill", "SKILL.md")
			publish := func(body string) {
				if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(source, []byte(skillMD("My Skill", body)), 0o644); err != nil {
					t.Fatal(err)
				}
				git(work, "add", "-A")
				git(work, "commit", "-qm", body)
			}
			git(work, "init", "-q", "-b", "main")
			publish("v1")
			bare := filepath.Join(served, "o", "r.git")
			git(served, "clone", "-q", "--bare", work, bare)

			s := apiSandbox(t, tempBase(t), "g")
			gitSandbox(s, map[string]string{"https://fixture.invalid/": serveGit(t, served)})
			url, _ := startAPI(t, s, goBin, version)
			auth := tokens()
			want := func(c apiCall, parts ...string) string {
				t.Helper()
				c.header = append(c.header, auth)
				got := ask(t, s, url, c)
				for _, part := range parts {
					if got.status >= 300 || !strings.Contains(got.body, part) {
						t.Fatalf("%s: %d %s, want %s", c.request, got.status, got.body, part)
					}
				}
				return got.body
			}
			check := get("/skills/check-updates" + at)
			diff := get("/skills/sources/diff" + at + "&source=https://fixture.invalid/o/r.git")

			scan := send("POST /skills/git/scan", `{"url":"https://fixture.invalid/o/r.git"}`)
			scan.header = append(scan.header, auth)
			_, session := askScan(t, s, url, scan, "")
			want(send("POST /skills/git/install", `{"session_id":"`+session+`","skill_paths":["skills/my-skill"],"agents":["claude"],`+in+`}`), `"success":true`)
			want(send("PUT /agents/claude/skills/My%20Skill"+at, `{"name":"`+renamed+`"}`))
			want(check, `"name":"`+renamed+`"`, `"status":"upToDate"`)
			want(diff, `"name":"`+renamed+`"`, `"installedCurrent"`)
			if scope == "global" {
				// A copy in another scope has the local name too.
				want(send("POST /skills/transfer", `{"source":{"agent":"claude","scope":"global","name":"`+renamed+
					`"},"destinations":[{"agent":"claude","scope":"project","project_root":"{PROJ}"}]}`), `"success":true`)
				want(get("/skills/check-updates?scope=project&project_root={PROJ}"), `"name":"`+renamed+`"`, `"status":"upToDate"`)
			}

			publish("v2")
			git(work, "push", "-q", bare, "main")
			want(check, `"status":"updateAvailable"`)
			want(diff, `"name":"`+renamed+`"`, `"installedOutdated"`)
			want(send("POST /skills/apply-update", `{"name":"`+renamed+`",`+strings.Replace(in, "project_root", "projectRoot", 1)+`,"confirm":true}`), `"success":true`)

			folder := map[string]string{"my-skill": "my-skill", "Other": "other"}[renamed]
			root := s.Home
			if scope == "project" {
				root = s.Project
			}
			text, err := os.ReadFile(filepath.Join(root, ".claude", "skills", folder, "SKILL.md"))
			if err != nil || !strings.Contains(string(text), "name: "+renamed+"\n") || !strings.Contains(string(text), "v2") {
				t.Fatalf("the installed copy: %v\n%s", err, text)
			}
			want(check, `"status":"upToDate"`)
			want(diff, `"installedCurrent"`)
			s.wipe()
		})
	}
}
