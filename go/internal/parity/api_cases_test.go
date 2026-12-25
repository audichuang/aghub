package parity

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func seededFiles(seed map[string]string) func(*sandbox) {
	return func(s *sandbox) {
		for path, content := range seed {
			if rest, ok := strings.CutPrefix(path, "@"); ok {
				s.write(filepath.Join(s.Project, rest), content)
				continue
			}
			s.write(filepath.Join(s.Home, path), content)
		}
	}
}

// Every env and header map here has one key: Rust writes a map in random order.

// fakeEditor puts an editor command that does nothing on PATH.
func fakeEditor(name string) func(*sandbox) {
	return func(s *sandbox) {
		path := filepath.Join(s.Root, "bin", name)
		s.write(path, "#!/bin/sh\nexit 0\n")
		if err := os.Chmod(path, 0o755); err != nil {
			s.t.Fatal(err)
		}
	}
}

func apiCases() []apiCase {
	const origin = "Origin: http://localhost:1420"
	agents := seededFiles(map[string]string{
		".claude.json": `{
  "mcpServers": {
    "files": {"command": "npx", "args": ["-y", "server-files"], "env": {"ROOT": "/srv"}},
    "web": {"type": "http", "url": "https://example.com/mcp", "headers": {"X-B": "<&>"}}
  },
  "keep": true
}`,
		".codex/config.toml":         "# mine\nmodel = \"o3\"\n\n[mcp_servers.build]\ncommand = \"make\" # keep\nstartup_timeout_sec = 7\n",
		".cursor/mcp.json":           `{"mcpServers":{"files":{"command":"npx","args":[],"timeout":9}}}`,
		".claude/agents/reviewer.md": "---\nname: reviewer\ndescription: reviews\nmodel: opus\n---\n\nReview the diff.\n",
		".claude/agents/bare.md":     "Just a prompt.\n",
		"@.mcp.json":                 `{"mcpServers":{"local":{"command":"run"},"files":{"command":"other"}}}`,
		"@.claude/agents/proj.md":    "---\nname: proj\ndescription: d\n---\nbody\n",
	})
	stdio := `{"name":"new","transport":{"type":"stdio","command":"node","args":["a b","<>"],"env":{"K":"v"}}}`

	cases := []apiCase{
		{name: "surfaces on an empty home", calls: []apiCall{
			get("/agents"), get("/agents/availability"), get("/agents/disabled"),
			get("/integrations/preferences"), get("/integrations/code-editors"),
			get("/agents/claude/mcps"), get("/agents/all/mcps"), get("/agents/claude/sub-agents"), get("/agents/all/sub-agents"),
			get("/agents/claude/mcps/nope"), get("/agents/claude/sub-agents/nope"),
			send("DELETE /agents/claude/mcps/nope", ""), send("DELETE /agents/claude/mcps/nope?confirm=true", ""),
			send("DELETE /agents/claude/sub-agents/nope?confirm=1", ""),
			send("PUT /agents/claude/mcps/nope", "{}"), send("POST /agents/claude/mcps/nope/disable", ""),
		}},
		{name: "surfaces on a seeded home", seed: agents, calls: []apiCall{
			get("/agents"), get("/agents/availability"),
			get("/agents/claude/mcps"), get("/agents/claude/mcps?scope=project&project_root={PROJ}"),
			get("/agents/claude/mcps?scope=all"), get("/agents/claude/mcps?scope=all&project_root={PROJ}"),
			get("/agents/all/mcps"), get("/agents/all/mcps?scope=all"),
			get("/agents/all/mcps?scope=project&project_root={PROJ}"),
			get("/agents/codex/mcps"), get("/agents/cursor/mcps/files"),
			get("/agents/CLAUDE/mcps/web"), get("/agents/cc/mcps"), get("/agents/jb/mcps"),
			get("/agents/claude/sub-agents"), get("/agents/claude/sub-agents?scope=all"), get("/agents/claude/sub-agents/reviewer"),
			get("/agents/all/sub-agents"), get("/agents/all/sub-agents?scope=all"),
			get("/agents/claude/sub-agents?scope=project&project_root=."),
			get("/agents/claude/sub-agents?scope=all&project_root="),
		}},
		{name: "scope and parameter errors", seed: agents, calls: []apiCall{
			get("/agents/claude/mcps?scope=bad"), get("/agents/claude/mcps?scope"), get("/agents/claude/mcps?scope=project"),
			get("/agents/claude/mcps?scope=project&project_root=%20"), get("/agents/claude/mcps?scope=bad&scope=global"), get("/agents/claude/mcps?scope=project&scope=global"),
			get("/agents/claude/mcps?project_root=a&project_root=b&scope=project"),
			get("/skills-market/search?q=a&q=b&limit=1&limit=2&source=x&source=y"),
			get("/agents/claude/mcps?Scope=bad&other=1&&=x"), get("/agents/claude/mcps?scope=pro%6Aect&project_root={PROJ}"),
			get("/agents/nobody/mcps"), get("/agents/all/mcps?scope=bad"), get("/agents/claude%20/mcps"),
			get("/agents/claude/mcps/a%2Fb"), get("/agents/claude/mcps/%ff+%41"),
			get("/agents/pi/mcps"), get("/agents/warp/mcps?scope=project&project_root={PROJ}"),
			get("/agents/warp/sub-agents"), get("/agents/warp/sub-agents?scope=all"),
			send("POST /agents/warp/sub-agents?scope=all", `{"name":"a","description":"b","instruction":"c"}`),
			send("POST /agents/warp/sub-agents", `{"name":"a","description":"b","instruction":"c"}`),
			send("POST /agents/claude/mcps?scope=all", `{"name":"a","transport":{"type":"stdio","command":" "}}`),
			send("POST /agents/claude/mcps?scope=all", `{"name":"a","transport":{"type":"stdio","command":"x"}}`),
			send("POST /agents/pi/mcps?scope=all", `{"name":"a","transport":{"type":"stdio","command":"x"}}`),
			send("POST /agents/nobody/mcps", "not json"),
		}},
		{name: "mcp bodies that are refused", seed: agents, calls: append(bodies("POST /agents/claude/mcps",
			"", "{", "{} x", "null", "[]", "{}", `{"name":"a"}`, `{"name":1,"transport":{}}`,
			`{"name":"a","transport":"stdio"}`, `{"name":"a","transport":{}}`, `{"name":"a","transport":{"type":"grpc"}}`,
			`{"name":"a","transport":{"type":"stdio"}}`, `{"name":"a","transport":{"type":"stdio","command":"x","args":null}}`,
			`{"name":"a","transport":{"type":"stdio","command":"x","args":[1]}}`,
			`{"name":"a","transport":{"type":"stdio","command":"x","env":{"a":1}}}`,
			`{"name":"a","transport":{"type":"sse"}}`, `{"name":"a","transport":{"type":"sse","url":""}}`,
			`{"name":"a","name":"b","transport":{"type":"stdio","command":"x"}}`,
			`{"name":"a","timeout":-1,"transport":{"type":"stdio","command":"x"}}`,
			`{"name":"a","timeout":0,"transport":{"type":"stdio","command":"x"}}`,
			`{"name":"a","transport":{"type":"stdio","command":"x","timeout":0}}`,
			`{"name":"a","timeout":5,"transport":{"type":"sse","url":"http://x"}}`,
			`{"name":"a","transport":{"type":"stdio","command":"x"}`,
		),
			send("POST /agents/claude/mcps", stdio, "Content-Type: -"),
			send("POST /agents/claude/mcps", strings.Repeat(" ", 1<<20+1)+stdio),
			send("PUT /agents/claude/mcps/files", `{"timeout":0}`),
			send("PUT /agents/claude/mcps/files", `{"transport":{"type":"stdio","command":""}}`),
			send("PUT /agents/claude/mcps/files", `{"enabled":"yes"}`),
			send("PUT /agents/claude/mcps/nope", `{}`),
		)},
		{name: "mcp life", seed: agents, calls: []apiCall{
			send("POST /agents/claude/mcps", stdio, "Content-Type: text/plain"),
			send("POST /agents/claude/mcps", stdio),
			send("POST /agents/cursor/mcps?scope=project&project_root={PROJ}", `{"name":"p","transport":{"type":"sse","url":"https://x/sse","headers":{}},"extra":1,"timeout":null}`),
			send("POST /agents/codex/mcps", `{"name":"t","timeout":5,"transport":{"type":"stdio","command":"x"}}`),
			send("PUT /agents/claude/mcps/files", `{"name":"renamed"}`),
			send("PUT /agents/claude/mcps/renamed", `{"name":"web"}`),
			send("PUT /agents/claude/mcps/renamed", `{"transport":{"type":"streamable_http","url":"https://y"},"enabled":true}`),
			send("PUT /agents/claude/mcps/renamed", `{"enabled":false}`),
			send("PUT /agents/codex/mcps/build", `{"name":"built"}`),
			send("PUT /agents/codex/mcps/build", `{"timeout":3}`),
			send("POST /agents/codex/mcps/build/disable", ""),
			get("/agents/codex/mcps/build"),
			send("POST /agents/codex/mcps/build/enable", "ignored"),
			send("POST /agents/claude/mcps/new/disable", ""),
			send("POST /agents/claude/mcps/new/enable?scope=all", ""),
			send("DELETE /agents/claude/mcps/new", ""),
			send("DELETE /agents/claude/mcps/new?confirm=banana", ""),
			send("DELETE /agents/claude/mcps/new?confirm=%20true", ""),
			send("DELETE /agents/claude/mcps/new?confirm=true&confirm=true", ""),
			send("DELETE /agents/claude/mcps/new?confirm=YES", ""),
			send("DELETE /agents/claude/mcps/web?confirm", ""),
			send("DELETE /agents/claude/mcps/files?scope=all", ""),
		}},
		{name: "mcp fields a change would lose", seed: seededFiles(map[string]string{
			".claude.json":     `{"mcpServers":{"n":{"command":"c","x-own":1},"h":{"type":"sse","url":"http://x","headers":{"a":"1"}}}}`,
			".cursor/mcp.json": `{"mcpServers":{"n":{"command":"c"}}}`,
		}), calls: []apiCall{
			send("PUT /agents/claude/mcps/n", `{"name":"m"}`),
			send("PUT /agents/claude/mcps/h", `{"transport":{"type":"sse","url":"http://y"}}`),
			send("PUT /agents/cursor/mcps/n", `{"timeout":5}`),
			send("POST /mcps/batch", `{"agents":["claude","cursor"],"mcp":{"name":"t","timeout":5,"transport":{"type":"stdio","command":"x"}}}`),
		}},
		// Windows drops a trailing space from a name.
		{name: "a project root ending in a space", unixOnly: true, seed: seededFiles(map[string]string{
			"spaced /.mcp.json": `{"mcpServers":{"n":{"command":"c"}}}`,
			"spaced/.mcp.json":  `{"mcpServers":{"n":{"command":"other"}}}`,
		}), calls: []apiCall{
			send("DELETE /agents/claude/mcps/n?scope=project&project_root={HOME}/spaced%20&confirm=true&agents=copilot,roocode,kilocode", ""),
		}},
		{name: "shared project file", seed: agents, calls: []apiCall{
			send("DELETE /agents/claude/mcps/local?scope=project&project_root={PROJ}&confirm=true", ""),
			send("DELETE /agents/claude/mcps/local?scope=project&project_root={PROJ}&confirm=true&agents=claude,nobody", ""),
			send("DELETE /agents/claude/mcps/local?scope=project&project_root={PROJ}&confirm=true&agents=,", ""),
			send("DELETE /agents/claude/mcps/local?scope=project&project_root={PROJ}&agents=copilot", ""),
			send("DELETE /agents/claude/mcps/local?scope=project&project_root={PROJ}&confirm=true&agents=claude,copilot,roocode,kilocode", ""),
		}},
		{name: "mcp batch", seed: agents, calls: append(bodies("POST /mcps/batch",
			`{}`, `{"agents":[],"mcp":`+stdio+`}`, `{"agents":["claude,cursor"],"mcp":`+stdio+`}`,
			`{"agents":["zz"],"mcp":`+stdio+`}`, `{"agents":[""],"mcp":`+stdio+`}`,
			`{"agents":["claude","pi"],"mcp":`+stdio+`}`,
		),
			send("POST /mcps/batch?scope=all", `{"agents":["claude"],"mcp":`+stdio+`}`),
			send("POST /mcps/batch", `{"agents":["claude","CLAUDE","codex","cursor"],"mcp":`+stdio+`}`),
			send("POST /mcps/batch", `{"agents":["claude","gemini"],"mcp":`+stdio+`}`),
			send("POST /mcps/batch?scope=project&project_root={PROJ}", `{"agents":["claude","copilot"],"mcp":`+stdio+`}`),
		)},
		{name: "mcp transfer and reconcile", seed: agents, calls: append(bodies("POST /mcps/transfer",
			`{}`, `{"source":{},"destinations":[]}`,
			`{"source":{"agent":"zz","scope":"global","name":"files"},"destinations":[]}`,
			`{"source":{"agent":"claude","scope":"bad","name":"files"},"destinations":[]}`,
			`{"source":{"agent":"claude","scope":"project","name":"files"},"destinations":[]}`,
			`{"source":{"agent":"claude","scope":"global","name":"files"},"destinations":[]}`,
			`{"source":{"agent":"claude","scope":"global","name":"nope"},"destinations":[{"agent":"codex","scope":"global"}]}`,
			`{"source":{"agent":"claude","scope":"global","name":"files"},"destinations":[{"agent":"codex","scope":"nope"}]}`,
			`{"source":{"agent":"claude","scope":"global","name":"files"},"destinations":[{"agent":"pi","scope":"global"}]}`,
		),
			send("POST /mcps/transfer", `{"source":{"agent":"claude","scope":"global","name":"files"},"destinations":[{"agent":"codex","scope":"global"},{"agent":"cursor","scope":"global"},{"agent":"claude","scope":"project","project_root":"{PROJ}"}]}`),
			send("POST /mcps/reconcile", `{"source":{"agent":"claude","scope":"global","name":"web"},"added":["codex"],"removed":["claude"]}`),
			send("POST /mcps/reconcile", `{"source":{"agent":"claude","scope":"global","name":"web"},"added":["claude"],"removed":["claude"],"confirm":true}`),
			send("POST /mcps/reconcile", `{"source":{"agent":"claude","scope":"global","name":"web"},"added":["codex","cursor"],"removed":["claude"],"confirm":true}`),
			send("POST /mcps/reconcile", `{"source":{"agent":"codex","scope":"global","name":"web"}}`),
		)},
		{name: "sub-agent life", seed: agents, calls: []apiCall{
			send("POST /agents/claude/sub-agents", `{"name":"Fresh One","description":"d","instruction":"do\nit"}`),
			send("POST /agents/claude/sub-agents", `{"name":"Fresh One","description":"d","instruction":"i"}`),
			send("POST /agents/claude/sub-agents", `{"name":"fresh-one","description":"d","instruction":"i"}`),
			send("POST /agents/claude/sub-agents", `{"name":"..","description":"d","instruction":"i"}`),
			send("POST /agents/claude/sub-agents", `{"name":"x","description":"d"}`),
			send("PUT /agents/claude/sub-agents/reviewer", `{"description":"new","instruction":"other"}`),
			send("PUT /agents/claude/sub-agents/reviewer", `{"name":"bare","description":"d","instruction":"i"}`),
			send("PUT /agents/claude/sub-agents/nope", `{"description":"d","instruction":"i"}`),
			send("PUT /agents/claude/sub-agents/reviewer", `{"name":"checker","description":"new","instruction":"other"}`),
			get("/agents/claude/sub-agents"),
			send("PUT /agents/claude/sub-agents/checker", `{"name":"Checker","description":"d","instruction":"i"}`),
			send("DELETE /agents/claude/sub-agents/Checker", ""),
			send("DELETE /agents/claude/sub-agents/Checker?confirm=true", ""),
			send("POST /agents/codex/sub-agents?scope=project&project_root={PROJ}", `{"name":"c","description":"d","instruction":"i"}`),
			send("PUT /agents/codex/sub-agents/c?scope=project&project_root={PROJ}", `{"name":"c2","description":"e","instruction":"j"}`),
			send("DELETE /agents/codex/sub-agents/c2?scope=project&project_root={PROJ}&confirm=true", ""),
		}},
		{name: "sub-agent transfer and reconcile", seed: agents, calls: append(bodies("POST /sub-agents/transfer",
			`{"source":{"agent":"claude","scope":"global","name":"nope"},"destinations":[{"agent":"codex","scope":"global"}]}`,
			`{"source":{"agent":"claude","scope":"global","name":"reviewer"},"destinations":[{"agent":"warp","scope":"global"}]}`,
		),
			send("POST /sub-agents/transfer", `{"source":{"agent":"claude","scope":"global","name":"reviewer"},"destinations":[{"agent":"codex","scope":"global"},{"agent":"opencode","scope":"global"}]}`),
			send("POST /sub-agents/reconcile", `{"source":{"agent":"claude","scope":"global","name":"bare"},"removed":["claude"]}`),
			send("POST /sub-agents/reconcile", `{"source":{"agent":"claude","scope":"global","name":"bare"},"added":["cursor"],"removed":["claude"],"confirm":true}`),
		)},
		{name: "disabled agents", calls: append(bodies("PUT /agents/disabled",
			`{"agents":["cursor","claude","cursor"]}`, `{"agents":["x"]}`, `{"agents":["CLAUDE","jb"]}`, `[["claude"]]`,
			`["claude"]`, `{}`, `{"agents":1}`, `{"agents":[1]}`, `{"agents":null}`, "x",
		),
			send("PUT /agents/disabled", `{"agents":[]}`, "Content-Type: text/plain"),
			send("PUT /agents/disabled", `{"agents":[]}`, "Content-Type: -"),
			send("PUT /agents/disabled", `{"agents":["pi"]}`, "Content-Type: APPLICATION/JSON; charset=utf-8"),
			get("/agents/disabled"),
			send("PUT //api/v1/agents//disabled/", `{"agents":[]}`),
		)},
		{name: "a broken selection", seed: func(s *sandbox) { s.write(filepath.Join(s.Vars["AGHUB_DATA_DIR"], "agents.json"), "{") },
			calls: []apiCall{get("/agents/disabled"), get("/agents")}},
		{name: "coverage", seed: agents, calls: []apiCall{
			get("/skills/coverage"), get("/skills/coverage?scope=global"),
			get("/skills/coverage?scope=project&project_root={PROJ}"), get("/skills/coverage?scope=project"),
			get("/skills/coverage?scope=all"), get("/skills/coverage?scope=nope"),
		}},
		{name: "routes that do not exist", calls: []apiCall{
			get("/nope"), get("/nope?a=1&b=%20"), get("//"), get("//api"), get("//api/v1"), get("//api/v1/"),
			get("//api/v2/agents"), get("/integrations/../agents"), send("PATCH /agents", ""), send("POST /agents", ""),
			send("DELETE /agents/claude", ""), get("//api/v1//agents//disabled/?"), get("/agent%73/disabled"),
			send("HEAD /agents/disabled", ""), send("HEAD /nope", ""), get("/Agents/disabled"),
		}},
		{name: "guard and cors", calls: []apiCall{
			get("/integrations/preferences", origin),
			get("/integrations/preferences", "Origin: http://tauri.localhost:80"),
			get("/integrations/preferences", "Origin: https://tauri.localhost:443/x"),
			get("/integrations/preferences", "Origin: tauri://localhost"),
			get("/integrations/preferences", "Origin: HTTP://LOCALHOST:1420"),
			get("/integrations/preferences", "Origin: http://localhost:8000"),
			get("/integrations/preferences", "Origin: http://127.0.0.1:1420"),
			get("/integrations/preferences", "Origin: http://evil.example"),
			get("/integrations/preferences", "Origin: https://localhost.evil.com"),
			get("/integrations/preferences", "Origin: http://user@localhost:1420"),
			get("/integrations/preferences", "Origin: TAURI://localhost"),
			get("/integrations/preferences", "Origin: tauri://localhost:5"),
			get("/integrations/preferences", "Origin: null"),
			get("/integrations/preferences", "Origin: file:///x"),
			get("/integrations/preferences", "Origin: abc"),
			get("/integrations/preferences", "Origin: http://[bad"),
			get("/integrations/preferences", "Origin: http://"),
			get("/integrations/preferences", "Origin: http://localhost:99999"),
			get("/integrations/preferences", "Origin:"),
			get("/integrations/preferences", "Host: evil.example"),
			get("/integrations/preferences", "Host: localhost.evil.com:80"),
			get("/integrations/preferences", "Host: LOCALHOST:abc"),
			get("/integrations/preferences", "Host: [::1]:8"),
			get("/integrations/preferences", "Host: tauri.localhost"),
			get("/agents/nobody/mcps", "Host: evil"),
			get("/skills-market/search", "Host: evil"),
			get("/nope", "Host: evil"),
			get("/nope", origin),
			get("/agents/nobody/mcps", origin),
			send("PUT /agents/disabled", "x", "Host: evil"),
			send("PUT /agents/disabled", "x", "Origin: http://evil.example"),
			send("PUT /agents/disabled", "x", "Content-Type: text/plain", "Host: evil"),
			send("POST /credentials", "x", "Origin: http://evil.example"),
			send("HEAD /integrations/preferences", "", origin),
		}},
		{name: "preflights", calls: preflights()},
		{name: "market", calls: []apiCall{
			get("/skills-market/search"), get("/skills-market/search?limit=1"), get("/skills-market/search?source=x"),
			get("/skills-market/search?q=x&source=x"), get("/skills-market/search?q=a+b~*%2F%3D-._%E4%B8%AD&limit=5"),
			get("/skills-market/search?q&limit=%2B5"), get("/skills-market/search?q=&limit=no&source=skills-sh"),
			get("/skills-market/search?q=%ff&limit=-1"),
		}},
		{name: "credential bodies that are refused", calls: append(bodies("POST /credentials",
			"", "{", "{}", `{"name":"a"}`, `{"name":1,"token":"t"}`, `{"name":"a","token":null}`, `[1,2]`,
		), bodies("PUT /credentials/source-bindings", `{}`, `{"source":1}`, `{"source":"a","credentialId":1}`, "x")...)},
		{name: "no keychain", linuxOnly: true, calls: []apiCall{
			get("/credentials"), get("/credentials/source-bindings"),
			send("POST /credentials", `{"name":"a","token":"secret-token"}`),
			send("PUT /credentials/source-bindings", `{"source":"owner/repo"}`),
			send("DELETE /credentials/x", ""),
		}},
		{name: "a missing editor", calls: []apiCall{
			send("POST /integrations/open-with-editor", `{"path":"~/x","editor":"nova"}`),
			send("POST /integrations/open-with-editor", `{"path":"/~/x","editor":"fleet"}`, origin),
			send("POST /integrations/open-with-editor", `{"path":"x","editor":"emacs"}`),
			send("POST /integrations/open-with-editor", `{"path":"x"}`),
			send("POST /integrations/open-with-editor", `{"path":"x","editor":"zed"}`, "Content-Type: text/plain"),
		}},
		{name: "an editor on PATH", unixOnly: true, seed: fakeEditor("nova"), calls: []apiCall{
			send("POST /integrations/open-with-editor", `{"path":"~/x","editor":"nova"}`),
			get("/integrations/code-editors"),
		}},
		{name: "config that cannot be read", seed: seededFiles(map[string]string{
			".claude.json": "{", ".codex/config.toml": "[", ".claude/agents/a.md": "---\n: [\n---\n",
		}), calls: []apiCall{
			get("/agents/claude/mcps"), get("/agents/codex/mcps"), get("/agents/all/mcps"), get("/agents/claude/sub-agents"),
			get("/agents/claude/mcps?scope=all"),
			send("POST /agents/claude/mcps", stdio), send("POST /agents/codex/mcps", stdio),
			send("PUT /agents/claude/mcps/a", "{}"), send("DELETE /agents/claude/mcps/a?confirm=true", ""),
		}},
	}
	return append(cases, apiEdgeCases(agents, stdio)...)
}

// asIs is a request whose target reaches the server byte for byte.
func asIs(request string, header ...string) apiCall {
	return apiCall{request: request, header: header, asIs: true}
}

// apiEdgeCases are what Rocket, hyper and serde decide before a handler runs:
// no client of ours sends them, but each once differed.
func apiEdgeCases(agents func(*sandbox), stdio string) []apiCase {
	var types []apiCall
	for _, value := range []string{
		"application/json;", "application/json;;", "application/json;a", "application/json;a=",
		"application/json ;a=b", "application/json;a =b", "application/json;=x", "application/json; a=b c",
		"application/json;a=b;", `application/json;a="`, "application /json", "application/*", "text/plain",
		"APPLICATION/JSON", "application/json;a=b;c=d", `application/json; a=";,\";"; b=c`, "application/json\t;\ta=b",
		"application/json; charset=utf-8",
	} {
		types = append(types, send("PUT /agents/disabled", `{"agents":["codex"]}`, "Content-Type: "+value))
	}

	var targets []apiCall
	for _, line := range []string{
		"GET /api/v1/agents#frag", "GET /api/v1/nope#frag", "GET /api/v1#", "GET /api/v1/agents/claude/mcps#/nope",
		"GET /api/v1/agents/claude/mcps/a#b", "GET /api/v1/agents/claude/mcps?scope=all#x",
		"GET /api/v1/agents/claude/mcps/a<b", "GET /api/v1/agents/claude/mcps/a>b", "GET /api/v1/agents/claude/mcps/a`b",
		`GET /api/v1/agents/claude/mcps/a"{|}b`, `GET /api/v1/agents/claude/mcps?scope=a"b`, "GET /api/v1/agents?<",
		"GET /api/v1/agents/claude/mcps?scope=a`{|}b", "OPTIONS /api/v1/agents<b", "FOO /api/v1/agents<b",
		"get /api/v1/agents", "FOO /api/v1/agents", "PROPFIND /api/v1/nope", "PATCH /api/v1/agents",
		"OPTIONS *", "GET http://127.0.0.1/api/v1/nope", "GET http://127.0.0.1/api/v1/agents/disabled",
	} {
		targets = append(targets, asIs(line), asIs(line, "Origin: http://evil.example"))
	}

	var origins []apiCall
	for _, origin := range []string{
		"http://%6cocalhost:1420", "http://tauri%2elocalhost", "http://%zz", "http://%2f", "http://%00", "http://%ff",
		"http://loc%20alhost", "http://1.2.3.4.5", "http://999.999.999.999", "http://127.1", "http://0x7f.1",
		"http://a.09", "http://localhost.",
	} {
		origins = append(origins, get("/agents/disabled", "Origin: "+origin),
			send("OPTIONS /agents/disabled", "", "Origin: "+origin, "Access-Control-Request-Method: GET"))
	}

	// {"nova":null} is the only known editor here: the others may be installed.
	var editors []apiCall
	for _, v := range []string{
		"null", "1", "true", "[]", "{}", `""`, `"nope"`, `{"nova":null}`, `{"nope":null}`, `{"nova":1}`,
		`{"nova":[]}`, `{"nova"}`, `{"nova" null}`, "{1:null}", `{"nova":null,"zed":null}`, `{"nova":null`,
	} {
		editors = append(editors, send("POST /integrations/open-with-editor", `{"path":"x","editor":`+v+`}`))
	}
	editors = append(editors, bodies("POST /integrations/open-with-editor",
		`["x","nova"]`, `["x"]`, `["x","nova",1]`)...)

	const from, to = `{"agent":"claude","scope":"global","name":"files"}`, `[{"agent":"codex","scope":"global"}]`
	var shapes []apiCall
	for _, path := range []string{"/mcps", "/sub-agents"} {
		for _, scope := range []string{"null", "1", "[]", `{}`, `"all"`, `{"nope":null}`, `{"global":1}`} {
			shapes = append(shapes, send("POST "+path+"/transfer",
				`{"source":{"agent":"claude","scope":`+scope+`,"name":"files"},"destinations":`+to+`}`))
		}
		shapes = append(shapes, bodies("POST "+path+"/reconcile",
			`[["claude","global",null,"files"],["codex"]]`, `{"source":["claude","global","files"]}`)...)
	}
	shapes = append(shapes, send("POST /mcps/transfer", `{"source":`+from+`,"destinations":[["codex",{"global":null}]]}`),
		send("POST /mcps/transfer", `{"source":`+from+`,"destinations":[["codex",{"global":null},null]]}`))
	for _, transport := range []string{
		`["stdio","c"]`, `["stdio"]`, "[]", "[1]", `["nope"]`, `["sse","u",null,null,1]`,
		`["stdio","c",[],null,null]`, `["sse","u",null,null]`, `["streamable_http","u",{"A":"1"},5]`,
		`{"type":"stdio","command":"c","command":"d"}`, `{"type":"stdio","type":"stdio","command":"c"}`,
		`{"type":"stdio","command":"c","x":1,"x":2}`, `{"type":"stdio","command":"c","x":"\ud800"}`,
		`{"type":"q"},"timeout":1,`,
	} {
		name := "t" + strconv.Itoa(len(shapes))
		shapes = append(shapes, send("POST /agents/claude/mcps", `{"name":"`+name+`","transport":`+transport+`}`))
	}
	shapes = append(shapes, bodies("POST /agents/claude/mcps", `["a",{"type":"stdio","command":"c"}]`,
		`["a",{"type":"stdio","command":"c"},null]`)...)
	shapes = append(shapes, bodies("PUT /agents/claude/mcps/files", "[]", "[null]", "[null,null,null,null]")...)
	shapes = append(shapes, bodies("POST /mcps/batch", `[["claude"]]`,
		`[["claude"],["b",{"type":"stdio","command":"c"}]]`, `[["claude"],["b",{"type":"stdio","command":"c"},null]]`)...)
	shapes = append(shapes, bodies("POST /agents/claude/sub-agents", `["s","d"]`, `["s","d","i"]`)...)
	shapes = append(shapes, bodies("PUT /agents/disabled", "[]", `[["codex"]]`)...)
	shapes = append(shapes, send("PUT /credentials/source-bindings", `["a/b"]`), send("POST /credentials", `["n"]`))
	var nested []apiCall
	for _, v := range []string{"[1,]", "[,1]", "[1 2]", `{"a":1,}`, `{"a" 1}`, "{1:2}", "[}", `[{"a":1]`, "[[[]]]", "01", "-"} {
		nested = append(nested, send("POST /agents/claude/sub-agents", `{"zz":`+v+`,"name":"n"}`))
	}

	// An empty project_root reads MCP files from the working directory and no
	// project sub-agents.
	var bare []apiCall
	for _, path := range []string{
		"/agents/claude/mcps", "/agents/all/mcps", "/agents/claude/mcps/local", "/agents/claude/sub-agents",
		"/agents/all/sub-agents", "/agents/claude/sub-agents/proj", "/agents/claude/sub-agents/reviewer",
	} {
		for _, root := range []string{"&project_root=", "&project_root", "&project_root=.", "&project_root=nope"} {
			bare = append(bare, get(path+"?scope=all"+root))
		}
	}

	return []apiCase{
		{name: "content types", calls: types},
		{name: "request targets and methods", seed: agents, calls: targets},
		{name: "origins the url crate rewrites", calls: origins},
		{name: "editor values", calls: editors},
		{name: "bodies in other shapes", seed: agents, calls: append(shapes, send("POST /agents/claude/mcps", stdio))},
		{name: "unknown members", seed: agents, calls: nested},
		{name: "an empty project root", seed: agents, calls: bare},
	}
}

func bodies(request string, list ...string) []apiCall {
	out := make([]apiCall, len(list))
	for i, body := range list {
		out[i] = send(request, body)
	}
	return out
}

func preflights() []apiCall {
	var out []apiCall
	for _, c := range []struct {
		path    string
		headers []string
	}{
		{"/plugins/uninstall", []string{"Origin: http://localhost:1420", "Access-Control-Request-Method: POST", "Access-Control-Request-Headers: content-type"}},
		{"/agents", []string{"Origin: tauri://localhost", "Access-Control-Request-Method: put", "Access-Control-Request-Headers: AUTHORIZATION , Accept,content-type,x-aghub-git-tokens,accept"}},
		{"/agents", []string{"Origin: http://localhost:1420", "Access-Control-Request-Method: GET", "Access-Control-Request-Headers:"}},
		{"/agents", []string{"Origin: http://localhost:1420", "Access-Control-Request-Method: GET", "Access-Control-Request-Headers: x-nope"}},
		{"/agents", []string{"Origin: http://localhost:1420", "Access-Control-Request-Method: PATCH"}},
		{"/agents", []string{"Origin: http://localhost:1420", "Access-Control-Request-Method: HEAD"}},
		{"/agents", []string{"Origin: http://localhost:1420", "Access-Control-Request-Method: BREW"}},
		{"/agents", []string{"Origin: http://evil.example", "Access-Control-Request-Method: BREW"}},
		{"/agents", []string{"Origin: http://evil.example", "Access-Control-Request-Method: GET"}},
		{"/agents", []string{"Origin: http://localhost:1420"}},
		{"/agents", []string{"Origin: http://localhost:1420", "Access-Control-Request-Method: GET", "Host: evil"}},
		{"/agents", []string{"Host: evil"}},
		{"//api/v1", nil},
		{"//api", nil},
		{"/nothing/here", []string{"Origin: http://localhost:1420", "Access-Control-Request-Method: GET"}},
		{"//nope", nil},
		{"//nope", []string{"Origin: http://localhost:1420", "Access-Control-Request-Method: GET"}},
	} {
		out = append(out, send("OPTIONS "+c.path, "", c.headers...))
	}
	return out
}
