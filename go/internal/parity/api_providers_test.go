package parity

// The inference routes against the Rust server. Neither release build has a
// credential hook, so only what stops short of the keyring is compared, plus on
// Linux what a keyring that cannot be reached answers. The routes that succeed
// with a key are unit tests of internal/api.

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// databaseRows is what the provider database holds. The file itself differs
// between runs by its timestamps.
func databaseRows(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var out strings.Builder
	for _, query := range []string{
		"SELECT version, success, hex(checksum) FROM _sqlx_migrations ORDER BY version",
		"SELECT id, latin_name, display_name, format, api_base_url, preset, masked_api_key FROM inference_providers ORDER BY rowid",
		"SELECT provider_id, name FROM inference_models ORDER BY rowid",
		"SELECT id, agent_id, inference_provider_id, model FROM agent_provider_bindings ORDER BY rowid",
	} {
		rows, err := db.Query(query)
		if err != nil {
			fmt.Fprintf(&out, "%v\n", err)
			continue
		}
		columns, _ := rows.Columns()
		for rows.Next() {
			values := make([]any, len(columns))
			into := make([]any, len(columns))
			for i := range values {
				into[i] = &values[i]
			}
			if err := rows.Scan(into...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&out, "%q\n", fmt.Sprint(values...))
		}
		rows.Close()
	}
	return uuidText.ReplaceAllString(out.String(), "<UUID>")
}

// Entries of each agent that no provider of the inventory backs. No OpenCode
// provider holds an inline key: Rust drops the others' keys when it deletes one,
// which the Go build does not (issue #116).
var unbackedConfigs = map[string]string{
	".config/opencode/opencode.json": `{
  // mine
  "model": "acme/one",
  "provider": {
    "acme": {"npm": "@ai-sdk/openai-compatible", "name": "Acme", "options": {"baseURL": "https://a.example/v1"}, "models": {"one": {"name": "One"}, "two": {}}},
    "env": {"npm": "@ai-sdk/anthropic", "options": {"apiKey": "{env:KEY}"}}
  },
  "keep": [1, 2]
}
`,
	".codex/config.toml": `# mine
model = "o3"
model_provider = "acme"

[model_providers.acme]
name = "Acme"
base_url = "https://a.example/v1" # keep
wire_api = "responses"
env_key = "ACME_KEY"

[model_providers.inline]
name = "Inline"
base_url = "https://b.example/v1"
wire_api = "responses"
http_headers = { Authorization = "Bearer sk-toml-444555" }

[profiles.work]
model_provider = "inline"
model = "gpt"
`,
	".claude/settings.json": `{"theme":"dark","env":{"ANTHROPIC_BASE_URL":"https://a.example","ANTHROPIC_AUTH_TOKEN":"sk-claude-666777"},"model":"m"}`,
}

// unbackedAgents seeds unbackedConfigs and OpenCode's credential file, which is under
// $XDG_DATA_HOME.
func unbackedAgents(s *sandbox) {
	seededFiles(unbackedConfigs)(s)
	s.write(filepath.Join(s.Vars["XDG_DATA_HOME"], "opencode", "auth.json"),
		`{"openrouter":{"type":"api","key":"sk-auth-222333"},"gh":{"type":"oauth","refresh":"r"}}`)
}

// seededAt is unbackedAgents plus the two providers of seedRows.
func seededAt(rows ...string) func(*sandbox) {
	return func(s *sandbox) {
		unbackedAgents(s)
		rustDB(s)
		sqlite(s, append(append([]string{}, seedRows...), rows...)...)
	}
}

const (
	opencodeAPI = "/inference/agents/opencode/providers"
	codexAPI    = "/inference/agents/codex"
	claudeAPI   = "/inference/agents/claude"
)

func providerCases() []apiCase {
	bindings := []string{
		"INSERT INTO agent_provider_bindings (id, agent_id, inference_provider_id, model) VALUES ('b-claude', 'claude', '" + idA + "', 'm')",
		"INSERT INTO agent_provider_bindings (id, agent_id, inference_provider_id, model) VALUES ('b-codex', 'codex', '" + idB + "', NULL)",
	}
	valid := `{"latin_name":"gamma","display_name":"G","format":"anthropic","api_base_url":"https://g.example","api_key":"sk-new-123456789"}`
	create := "POST /inference/providers"
	return []apiCase{
		{name: "providers on an empty home", calls: []apiCall{
			get("/inference/providers"), get("/inference/presets"),
			get(opencodeAPI), get(codexAPI + "/providers"), get(codexAPI + "/state"), get(claudeAPI + "/state"),
			get("/inference/providers/nope/password"), send("DELETE /inference/providers/nope", ""),
			send("PUT /inference/providers/nope", "{}"),
			send("DELETE "+claudeAPI+"/state", ""), send("DELETE "+codexAPI+"/state", ""),
		}},
		{name: "provider bodies that are refused", seed: seededAt(), calls: append(bodies(create,
			"", "{", "[]", "{}", `{"latin_name":"gamma"}`,
			strings.Replace(valid, "anthropic", "openai_completion", 1),
			strings.Replace(valid, `"api_key":"sk-new-123456789"`, `"api_key":null`, 1),
			strings.Replace(valid, "gamma", "Gamma", 1), strings.Replace(valid, "gamma", "acme", 1),
			strings.Replace(valid, "gamma", " ", 1), strings.Replace(valid, `"G"`, `""`, 1),
			strings.Replace(valid, "https://g.example", " ", 1), strings.Replace(valid, "sk-new-123456789", " ", 1),
			strings.Replace(valid, "}", `,"models":["a","A"]}`, 1), strings.Replace(valid, "}", `,"models":[" "]}`, 1),
		),
			get("/inference/providers"),
		)},
		{name: "providers change without a key", seed: seededAt(), calls: []apiCall{
			get("/inference/providers"),
			send("PUT /inference/providers/acme", `{}`),
			send("PUT /inference/providers/acme", `{"display_name":" New ","api_base_url":"https://n.example","preset":"openrouter","format":"openai_responses","models":["x","y"]}`),
			send("PUT /inference/providers/acme", `{"preset":null,"models":null}`),
			send("PUT /inference/providers/acme", `{"preset":"","models":[]}`),
			send("PUT /inference/providers/acme", `{"latin_name":"beta"}`),
			send("PUT /inference/providers/acme", `{"latin_name":"B1"}`),
			send("PUT /inference/providers/acme", `{"display_name":""}`),
			send("PUT /inference/providers/acme", `{"format":"grpc"}`),
			send("PUT /inference/providers/acme", `{"models":["a","a"]}`),
			send("PUT /inference/providers/acme", `{"latin_name":"renamed"}`),
			send("PUT /inference/providers/acme", `{}`),
			get("/inference/providers"),
		}},
		{name: "opencode entries", seed: unbackedAgents, calls: []apiCall{
			get(opencodeAPI),
			send("PUT "+opencodeAPI+"/acme", `{"name":"Renamed","api_key":"sk-changed-999"}`),
			send("PUT "+opencodeAPI+"/env", `{"api_key":"sk-env-888"}`),
			send("PUT "+opencodeAPI+"/openrouter", `{"name":"n"}`),
			send("PUT "+opencodeAPI+"/nope", `{"name":"n"}`),
			send("PUT "+opencodeAPI+"/acme", `{"name":" "}`),
			send("PUT "+opencodeAPI+"/acme", `{"api_key":""}`),
			send("POST "+opencodeAPI+"/acme/sync", ""),
			send("POST "+opencodeAPI+"/nope/sync", ""),
			send("DELETE "+opencodeAPI+"/env", ""),
			send("DELETE "+opencodeAPI+"/nope", ""),
			send("DELETE "+opencodeAPI+"/openrouter", ""),
			get(opencodeAPI),
			send("POST "+opencodeAPI, `{}`),
			send("POST "+opencodeAPI, `{"inference_provider_id":"nope"}`),
		}},
		{name: "codex entries", seed: unbackedAgents, calls: []apiCall{
			get(codexAPI + "/providers"), get(codexAPI + "/state"),
			send("PUT "+codexAPI+"/profile", `{"profile_id":"work"}`),
			send("PUT "+codexAPI+"/profile", `{"profile_id":"default"}`),
			send("PUT "+codexAPI+"/profile", `{"profile_id":""}`),
			send("PUT "+codexAPI+"/profiles/work/provider", `{"provider_id":"acme"}`),
			send("PUT "+codexAPI+"/profiles/new/provider", `{"provider_id":"inline"}`),
			send("PUT "+codexAPI+"/profiles/work/provider", `{"provider_id":"nope"}`),
			send("PUT "+codexAPI+"/profiles/work/provider", `{}`),
			send("PUT "+codexAPI+"/providers/inline", `{"name":"Renamed"}`),
			send("PUT "+codexAPI+"/providers/nope", `{"name":"n"}`),
			send("POST "+codexAPI+"/providers/acme/sync", ""),
			send("POST "+codexAPI+"/providers/nope/sync", ""),
			send("DELETE "+codexAPI+"/providers/inline", ""),
			send("DELETE "+codexAPI+"/providers/nope", ""),
			send("DELETE "+codexAPI+"/state", ""),
			get(codexAPI + "/state"),
		}},
		{name: "claude settings", seed: unbackedAgents, calls: []apiCall{
			get(claudeAPI + "/state"),
			send("PUT "+claudeAPI+"/providers/nope", `{"name":"n"}`),
			send("PUT "+claudeAPI+"/providers/nope", `{"api_key":"k"}`),
			send("PUT "+claudeAPI+"/providers/nope", `{}`),
			send("POST "+claudeAPI+"/providers/nope/sync", ""),
			send("DELETE "+claudeAPI+"/providers/nope", ""),
			send("PUT "+claudeAPI+"/providers/official_login", `{}`),
			send("DELETE "+claudeAPI+"/state", ""),
			get(claudeAPI + "/state"),
		}},
		{name: "agent files that do not parse", seed: seededFiles(map[string]string{
			".config/opencode/opencode.json": "{ nope",
			".codex/config.toml":             "model = \n",
			".claude/settings.json":          "[",
		}), calls: []apiCall{
			get(opencodeAPI), get(codexAPI + "/providers"), get(codexAPI + "/state"), get(claudeAPI + "/state"),
			send("DELETE "+opencodeAPI+"/x", ""), send("DELETE "+codexAPI+"/providers/x", ""),
			send("DELETE "+claudeAPI+"/state", ""),
		}},
		{name: "providers without a keychain", linuxOnly: true, seed: seededAt(bindings...), calls: []apiCall{
			get("/inference/providers"),
			send(create, valid),
			get("/inference/providers/acme/password"),
			send("PUT /inference/providers/acme", `{"api_key":"sk-new-123456789"}`),
			send("PUT /inference/providers/acme", `{"api_key":" "}`),
			send("DELETE /inference/providers/acme", ""),
			get(opencodeAPI), get(codexAPI + "/providers"), get(codexAPI + "/state"), get(claudeAPI + "/state"),
			send("POST "+opencodeAPI, `{"inference_provider_id":"`+idA+`"}`),
			send("POST "+codexAPI+"/providers", `{"inference_provider_id":"`+idB+`"}`),
			send("POST "+claudeAPI+"/providers", `{"inference_provider_id":"`+idA+`"}`),
			send("POST "+claudeAPI+"/providers", `{"inference_provider_id":"nope"}`),
			send("POST "+opencodeAPI+"/acme/sync", ""),
			send("POST "+codexAPI+"/providers/acme/sync", ""),
			send("PUT "+claudeAPI+"/providers/b-claude", `{"api_key":"sk-new-123456789"}`),
			send("PUT "+claudeAPI+"/providers/b-claude", `{}`),
			send("POST "+claudeAPI+"/providers/b-claude/sync", ""),
			send("DELETE "+claudeAPI+"/providers/b-claude", ""),
			send("DELETE "+codexAPI+"/providers/b-codex", ""),
			get("/inference/providers"),
		}},
	}
}

func TestAPIProviders(t *testing.T) {
	for _, c := range providerCases() {
		t.Run(c.name, func(t *testing.T) {
			if c.linuxOnly && runtime.GOOS != "linux" {
				t.Skip("linux only")
			}
			runAPICase(t, c)
		})
	}
}
