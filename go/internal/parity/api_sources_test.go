package parity

// The sources, update and git scan routes. Fetches go to the same loopback git
// daemon as the CLI cases, through url.insteadOf.

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// tokens forwards a token for every fixture source, so no verdict depends on
// whether this host has a keyring.
func tokens() string {
	all := map[string]any{}
	for _, source := range []string{"o/r", "o/two", "o/absent", "o/g", "shared", "example.invalid/o/r"} {
		all[source] = map[string]string{"token": "fixture-token"}
	}
	for _, repo := range []string{"r", "two", "absent", "g"} {
		all["https://fixture.invalid/o/"+repo+".git"] = map[string]string{"token": "fixture-token"}
	}
	raw, _ := json.Marshal(all)
	return "X-Aghub-Git-Tokens: " + base64.StdEncoding.EncodeToString(raw)
}

// apiFlow is runAPICase for requests that need the scan's session id: {SESSION}
// in a body is the one the latest scan answered.
func apiFlow(t *testing.T, seed func(*sandbox), rewrite map[string]string, calls []apiCall) {
	t.Helper()
	oracle, version := apiOracle(t)
	base := tempBase(t)
	type step struct {
		answer apiAnswer
		tree   string
	}
	run := func(name, bin, as string) []step {
		s := apiSandbox(t, base, name)
		gitSandbox(s, rewrite)
		seed(s)
		if runtime.GOOS != "windows" && !strings.HasPrefix(s.Vars["HOME"], base) {
			t.Fatal("HOME is not temporary: ", s.Vars["HOME"])
		}
		url, _ := startAPI(t, s, bin, as)
		session := ""
		var out []step
		for _, call := range calls {
			call.body = strings.ReplaceAll(call.body, "{SESSION}", session)
			var answer apiAnswer
			if strings.HasSuffix(call.request, "/skills/git/scan") {
				answer, session = askScan(t, s, url, call, session)
			} else {
				answer = ask(t, s, url, call)
			}
			// Rust asks for the default branch's name past url.insteadOf, so
			// over the fixture host it learns none; real remotes name it.
			answer.body = strings.ReplaceAll(answer.body, `"current_branch":"main"`, `"current_branch":""`)
			// Each side writes at its own instant.
			tree := installTimes.ReplaceAllString(timestamps.ReplaceAllString(s.writeTree(), `"$1":X`), `"installedAt":X`)
			tree = strings.ReplaceAll(tree, treeBreak+`      "ref": "main",`, "")
			out = append(out, step{answer, tree})
		}
		s.wipe()
		return out
	}
	want := run("o", oracle, "")
	got := run("g", goBin, version)
	for i, call := range calls {
		w, g := want[i].answer, got[i].answer
		if g != w {
			t.Errorf("call %d %s %s:\n--- oracle %d\n%s\n%s\n--- go %d\n%s\n%s", i, call.request, call.body,
				w.status, w.header, w.body, g.status, g.header, g.body)
		}
		if got[i].tree != want[i].tree {
			t.Fatalf("call %d %s: files differ\n%s", i, call.request, lineDiff(want[i].tree, got[i].tree))
		}
		if os.Getenv("PDUMP") != "" {
			t.Logf("DUMP %d %s -> %d %s", i, call.request, w.status, clip(w.body))
		}
	}
}

// askScan is ask for a scan, which also returns the id it answered (else prior).
func askScan(t *testing.T, s *sandbox, base string, c apiCall, prior string) (apiAnswer, string) {
	t.Helper()
	req, err := http.NewRequest("POST", base+"/api/v1/skills/git/scan", strings.NewReader(c.body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for _, line := range c.header {
		name, value, _ := strings.Cut(line, ": ")
		req.Header.Set(name, value)
	}
	res, err := httpOnce.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		ID string `json:"session_id"`
	}
	json.Unmarshal(body, &reply)
	if reply.ID != "" {
		prior = reply.ID
	}
	answer := apiAnswer{res.StatusCode, res.Header.Get("Content-Type"),
		uuidText.ReplaceAllString(s.printed(string(body)), "<UUID>")}
	return answer, prior
}

var installTimes = regexp.MustCompile(`"installedAt": *"20[0-9-]+T[^"]*\+[^"]*"`)

// sharedSource is one source name locked to a different repository per scope.
func sharedSource(s *sandbox) {
	a, b := entry("alpha", "r"), entry("alpha", "two")
	a.source, b.source = "shared", "shared"
	lockGlobal(s, a)
	projectLock(s, b)
}

// Intentional difference: with no keyring Rust calls the source unreachable
// ("network"); it was never asked, so this names the keyring.
func TestAPISourceDiffKeyringReason(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only there is a keychain certainly out of reach")
	}
	oracle, version := apiOracle(t)
	up := newUpstream(t)
	base := tempBase(t)
	for _, side := range [][3]string{{oracle, "", "network"}, {goBin, version, "keychainUnavailable"}} {
		s := apiSandbox(t, base, "k"+side[1])
		gitSandbox(s, map[string]string{"https://fixture.invalid/": up.url})
		everyVerdict(s)
		url, _ := startAPI(t, s, side[0], side[1])
		got := ask(t, s, url, get("/skills/sources/diff?source=o/two"))
		want := `{"source":"o/two","needsCredential":false,"uncheckableReason":"` + side[2] + `","skills":[]}`
		if got.status != 200 || strings.TrimSpace(got.body) != want {
			t.Errorf("%s: %d %s, want %s", side[0], got.status, got.body, want)
		}
		s.wipe()
	}
}

// Intentional difference: Rust answers 503 to any scan while the keyring cannot
// be read. A public source needs no token, so only one asking for credentials
// names the keyring. A chosen credential still fails closed.
func TestAPIScanWithoutKeyring(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only there is a keychain certainly out of reach")
	}
	oracle, version := apiOracle(t)
	up := newUpstream(t)
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer private.Close()
	public := `{"url":"https://fixture.invalid/o/r.git"}`
	asks := `{"url":"` + private.URL + `/o/r.git"}`
	chosen := `{"url":"https://fixture.invalid/o/r.git","credential_id":"x"}`
	base := tempBase(t)
	for _, side := range []struct {
		bin, version string
		public       int
	}{{oracle, "", 503}, {goBin, version, 200}} {
		s := apiSandbox(t, base, "n"+side.version)
		gitSandbox(s, map[string]string{"https://fixture.invalid/": up.url})
		url, _ := startAPI(t, s, side.bin, side.version)
		for body, status := range map[string]int{public: side.public, asks: 503, chosen: 503} {
			got := ask(t, s, url, send("POST /skills/git/scan", body))
			if got.status != status || status == 503 && !strings.Contains(got.body, "KEYCHAIN_UNAVAILABLE") {
				t.Errorf("%s %s: %d %s, want %d", side.bin, body, got.status, got.body, status)
			}
		}
		s.wipe()
	}
}

func TestAPISources(t *testing.T) {
	up := newUpstream(t)
	rewrite := map[string]string{"https://fixture.invalid/": up.url}
	auth := tokens()
	with := func(c apiCall) apiCall {
		c.header = append(c.header, auth)
		return c
	}
	read := func(path string) apiCall { return with(get(path)) }
	post := func(path, body string) apiCall { return with(send("POST "+path, body)) }

	legacy := func(s *sandbox) { // neither lock records a hash: the check heals both
		lockGlobal(s, entry("alpha", "r"), entry("beta", "r"))
		installGlobal(s, "alpha", skillMD("alpha", "v1"))
		installGlobal(s, "beta", skillMD("beta", "v1"))
		projectLock(s, entry("alpha", "r"))
		installProject(s, "alpha", skillMD("alpha", "v1"))
	}
	current := func(s *sandbox) {
		e := entry("alpha", "r")
		e.hash = hashOf(t, skillMD("alpha", "v1"))
		lockGlobal(s, e, entry("beta", "r"))
		installGlobal(s, "alpha", skillMD("alpha", "v1"))
		installGlobal(s, "beta", skillMD("beta", "v1"))
	}
	brokenLock := func(s *sandbox) {
		lockGlobal(s, entry("alpha", "r"))
		s.write(s.Vars["XDG_STATE_HOME"]+"/skills/.skill-lock.json", "{ nope")
	}

	cases := []struct {
		name  string
		seed  func(*sandbox)
		calls []apiCall
	}{
		{"list", everyVerdict, []apiCall{
			get("/skills/sources"), get("/skills/sources?scope=all&project_root={PROJ}"),
			get("/skills/sources?scope=project&project_root={PROJ}"), get("/skills/sources?scope=all"),
			get("/skills/sources?scope=bogus"),
		}},
		{"diff", everyVerdict, []apiCall{
			read("/skills/sources/diff?source=o/r"),
			read("/skills/sources/diff?source=%20o/r%20&scope=all&project_root={PROJ}"),
			read("/skills/sources/diff?source=o/r&scope=project&project_root={PROJ}"),
			read("/skills/sources/diff?source=o/r&git_ref=v1"),
			read("/skills/sources/diff?source=o/r&git_ref=nope"),
			read("/skills/sources/diff?source=https://fixture.invalid/o/two.git"),
			read("/skills/sources/diff?source=o/absent"),
			read("/skills/sources/diff?source=/tmp/mine"),
			read("/skills/sources/diff?source=git@example.invalid:o/r.git"),
			read("/skills/sources/diff"),
		}},
		{"diff ambiguous", sharedSource, []apiCall{read("/skills/sources/diff?source=shared&scope=all&project_root={PROJ}")}},
		{"check", everyVerdict, []apiCall{
			read("/skills/check-updates?offline=true"),
			read("/skills/check-updates"),
			read("/skills/check-updates?scope=all&project_root={PROJ}"),
			read("/skills/check-updates?scope=project&project_root={PROJ}"),
		}},
		{"check heals", legacy, []apiCall{
			read("/skills/check-updates?scope=all&project_root={PROJ}"),
			read("/skills/check-updates?scope=all&project_root={PROJ}"),
		}},
		{"check broken lock", brokenLock, []apiCall{read("/skills/check-updates")}},
		{"check without a token", current, []apiCall{get("/skills/check-updates")}},
		{"apply", everyVerdict, []apiCall{
			post("/skills/apply-update", `{"name":"beta","scope":"global"}`),
			post("/skills/apply-update", `{"name":"beta","scope":"bogus","confirm":true}`),
			post("/skills/apply-update", `{"name":"beta","scope":"project","confirm":true}`),
			post("/skills/apply-update", `{"name":"nothing","scope":"global","confirm":true}`),
			post("/skills/apply-update", `{"name":"unseen","scope":"global","confirm":true}`),
			post("/skills/apply-update", `{"name":"gone","scope":"global","confirm":true}`),
			post("/skills/apply-update", `{"name":"mine","scope":"global","confirm":true}`),
			post("/skills/apply-update", `{"name":"gamma","scope":"global","confirm":true}`),
			post("/skills/apply-update", `{"name":"beta","scope":"global","confirm":true,"judgedCommit":"0000000000000000000000000000000000000000"}`),
			post("/skills/apply-update", `{"name":"beta","scope":"global","confirm":true}`),
		}},
		{"apply batch", everyVerdict, []apiCall{
			post("/skills/apply-updates", `{"source":"o/r","names":["beta"],"scope":"global"}`),
			post("/skills/apply-updates", `{"source":"o/r","names":[],"scope":"global","confirm":true}`),
			post("/skills/apply-updates", `{"source":"o/r","names":["beta"],"scope":"bogus","confirm":true}`),
			post("/skills/apply-updates", `{"source":"o/two","names":["beta"],"scope":"global","confirm":true}`),
			post("/skills/apply-updates", `{"source":"o/r","names":["alpha","beta","gone","nothing"],"scope":"global","confirm":true}`),
			post("/skills/apply-updates", `{"source":"o/r","names":["beta"],"scope":"project","projectRoot":"{PROJ}","confirm":true}`),
		}},
		{"accept rename", everyVerdict, []apiCall{
			post("/skills/accept-rename", `{"oldName":"gamma","newName":"gamma-two","scope":"global"}`),
			post("/skills/accept-rename", `{"oldName":"gamma","newName":"gamma-two","scope":"bogus","confirm":true}`),
			post("/skills/accept-rename", `{"oldName":"gamma","newName":"nothing","scope":"global","confirm":true}`),
			post("/skills/accept-rename", `{"oldName":"nothing","newName":"gamma-two","scope":"global","confirm":true}`),
			post("/skills/accept-rename", `{"oldName":"gamma","newName":"gamma-two","scope":"global","confirm":true}`),
		}},
		{"credential status", current, []apiCall{
			get("/skills/git/credential-status?url=https://u:p@fixture.invalid/o/r.git"),
			get("/skills/git/credential-status?url=https://fixture.invalid/o/r.git%0a"),
			get("/skills/git/credential-status?url=nonsense"),
			get("/skills/git/credential-status?url=https://fixture.invalid/o/r.git"),
		}},
		{"scan and install", current, []apiCall{
			post("/skills/git/install", `{"session_id":"none","skill_paths":[],"agents":["claude"],"scope":"global"}`),
			post("/skills/git/scan", `{"url":"https://fixture.invalid/o/absent.git"}`),
			post("/skills/git/scan", `{"url":"https://fixture.invalid/o/r.git"}`),
			post("/skills/git/install", `{"session_id":"{SESSION}","skill_paths":["../x"],"agents":["claude"],"scope":"global"}`),
			post("/skills/git/install", `{"session_id":"{SESSION}","skill_paths":["skills/epsilon"],"agents":["claude","codex"],"scope":"global"}`),
			post("/skills/git/install", `{"session_id":"{SESSION}","skill_paths":["skills/newer"],"agents":["claude"],"scope":"global"}`),
			post("/skills/git/scan", `{"url":"https://fixture.invalid/o/r.git"}`),
			post("/skills/git/install", `{"session_id":"{SESSION}","skill_paths":["skills/beta"],"agents":[],"scope":"global"}`),
			post("/skills/git/scan", `{"url":"https://fixture.invalid/o/r.git","branch":"v1"}`),
			post("/skills/git/scan", `{"url":"https://fixture.invalid/o/r.git","branch":"main","session_id":"{SESSION}"}`),
			post("/skills/git/install", `{"session_id":"{SESSION}","skill_paths":["skills/newer"],"agents":["bogus"],"scope":"global"}`),
			post("/skills/git/scan", `{"url":"https://fixture.invalid/o/r.git"}`),
			post("/skills/git/install", `{"session_id":"{SESSION}","skill_paths":["skills/newer"],"agents":["claude"],"scope":"project","project_root":"{PROJ}"}`),
		}},
		{"scan and sync", current, []apiCall{
			post("/skills/git/scan", `{"url":"https://fixture.invalid/o/r.git"}`),
			post("/skills/git/sync", `{"session_id":"{SESSION}","name":"beta","scope":"global","skill_path":"../x","source_paths":[]}`),
			post("/skills/git/sync", `{"session_id":"{SESSION}","name":"beta","scope":"global","skill_path":"skills/nothing/SKILL.md","source_paths":[]}`),
			post("/skills/git/sync", `{"session_id":"{SESSION}","name":"nothing","scope":"global","skill_path":"skills/beta/SKILL.md","source_paths":[]}`),
			post("/skills/git/sync", `{"session_id":"{SESSION}","name":"alpha","scope":"global","skill_path":"skills/beta/SKILL.md","source_paths":[]}`),
			post("/skills/git/sync", `{"session_id":"{SESSION}","name":"beta","scope":"global","skill_path":"skills/beta/SKILL.md","source_paths":[]}`),
			post("/skills/git/sync", `{"session_id":"{SESSION}","name":"beta","scope":"global","skill_path":"skills/beta/SKILL.md","source_paths":[]}`),
		}},
		{"install from source", current, []apiCall{
			post("/skills/install", `{"source":"https://fixture.invalid/o/r.git","agents":["bogus"],"skills":["newer"],"scope":"global"}`),
			post("/skills/install", `{"source":"https://fixture.invalid/o/r.git","agents":["claude"],"skills":["nothing"],"scope":"global"}`),
			post("/skills/install", `{"source":"https://fixture.invalid/o/absent.git","agents":["claude"],"skills":["newer"],"scope":"global"}`),
			post("/skills/install", `{"source":"https://fixture.invalid/o/r.git","agents":["claude"],"skills":["newer"],"scope":"global"}`),
			post("/skills/install", `{"source":"https://fixture.invalid/o/r.git","agents":["claude"],"skills":[],"install_all":true,"scope":"project","project_path":"{PROJ}"}`),
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { apiFlow(t, c.seed, rewrite, c.calls) })
	}
}
