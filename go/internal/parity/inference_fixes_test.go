package parity

import (
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The defects of the Rust build that the Go build fixes. The recordings in
// testdata/inference_delete stay what the oracle does; each difference from them
// is spelled out here.

type deleteChange struct{ rust, fixed string }

// keptOrder: removing keys from Claude's settings.json keeps the order of the
// others, where Rust moves the last key into each hole.
var keptOrder = deleteChange{
	rust: `  "z": null,
  "env": {
    "LAST": "l",
    "KEEP": "é ☃ \u0001"
  },
  "float": 1.5,
  "big": 12345678901234567890,
  "exp": 100000.0,
  "neg": -0.0
}`,
	fixed: `  "env": {
    "KEEP": "é ☃ \u0001",
    "LAST": "l"
  },
  "float": 1.5,
  "big": 12345678901234567890,
  "exp": 100000.0,
  "neg": -0.0,
  "z": null
}`,
}

// typedRemoved: a key held under the address as typed is removed too, though the
// inventory has the /v1 form; Rust leaves it in both files.
var typedRemoved = []deleteChange{
	// The size lines stand alone: the live transcript adds modes to them.
	{"(154 bytes)", "(44 bytes)"},
	{"(318 bytes)", "(208 bytes)"},
	{
		rust: `{"env":{"ANTHROPIC_BASE_URL":"https://x.example","ANTHROPIC_AUTH_TOKEN":"sk-acme","ANTHROPIC_MODEL":"claude-acme","KEEP":"k"},"model":"claude-acme","z":1}`,
		fixed: `{
  "env": {
    "KEEP": "k"
  },
  "z": 1
}`,
	},
	{
		rust: `{
  "provider": {
    "typed": { "npm": "@ai-sdk/openai", "options": { "baseURL": "https://x.example", "apiKey": "sk-acme" } },
    "otherkey": { "options": { "baseURL": "https://x.example", "apiKey": "sk-else" } },
    "elsewhere": { "options": { "baseURL": "https://elsewhere.example", "apiKey": "sk-acme" } }
  }
}`,
		fixed: `{
  "provider": {
    "otherkey": { "options": { "baseURL": "https://x.example", "apiKey": "sk-else" } },
    "elsewhere": { "options": { "baseURL": "https://elsewhere.example", "apiKey": "sk-acme" } }
  }
}`,
	},
}

// keptEntries: removing an OpenCode provider takes out that entry alone, where
// Rust saves the whole state back and rewrites the others (endpoint becomes
// baseURL, names are added).
func keptEntries(rustSize, size string, eol func(string) string) []deleteChange {
	if eol == nil {
		eol = func(s string) string { return s }
	}
	return []deleteChange{
		{"(" + rustSize + " bytes)", "(" + size + " bytes)"},
		{eol(`      "options": {
        "apiKey": "{env:OTHER_KEY}",
        "baseURL": "https://other.example"
      },
      "name": "other"`), eol(`      "options": { "endpoint": "https://other.example", "apiKey": "{env:OTHER_KEY}" }`)},
		{eol(`    "elsewhere": {
      "options": { "baseURL": "https://elsewhere.example", "apiKey": "sk-acme" },
      "name": "elsewhere"
    },`), eol(`    "elsewhere": { "options": { "baseURL": "https://elsewhere.example", "apiKey": "sk-acme" } },`)},
	}
}

// keptSlash: the same for an "acme" entry that stays because it has no key.
var keptSlash = deleteChange{
	`"name": "Acme", "options": { "baseURL": "https://api.acme.example/v1" }`,
	`"name": "Acme", "options": { "baseURL": "https://api.acme.example/v1/" }`,
}

// sizes is a file Go leaves differently: the two size lines and the contents.
func sizes(rustSize, size, rust, fixed string) []deleteChange {
	return []deleteChange{{"(" + rustSize + " bytes)", "(" + size + " bytes)"}, {rust, fixed}}
}

// refused: Rust deletes the provider although the key is in a config it cannot
// read; the Go build keeps the provider and says which file.
func refused(message string) []deleteChange {
	return []deleteChange{
		{`exit 0
--- stdout
id:           ` + idA + `
latin_name:   acme
display_name: Acme
format:       openai_responses
api_base_url: https://api.acme.example/v1
masked_key:   sk-***cme
models:       gpt
--- stderr
`, "exit 1\n--- stdout\n--- stderr\nError: " + message + "\n"},
		{`(50 bytes)
{"`, `(99 bytes)
{"` + idA + `":"sk-acme","`},
		{idB + " beta \n--- rows\n\n", idA + " acme sk-***cme\n" + idB + " beta \n--- rows\n" + idA + " gpt\n"},
	}
}

const pickedFixed = `{
  "model": "claude-mine",
  "env": {
    "ANTHROPIC_DEFAULT_OPUS_MODEL": "claude-mine",
    "KEEP": "k"
  },
  "z": 1
}`

const neverBoundFixed = `{
  "model": "claude-mine",
  "env": {
    "ANTHROPIC_MODEL": "claude-acme",
    "ANTHROPIC_DEFAULT_HAIKU_MODEL": "claude-acme",
    "ANTHROPIC_DEFAULT_OPUS_MODEL": "claude-mine",
    "KEEP": "k"
  },
  "z": 1
}`

const secondKeyFixed = `{
  "env": {
    "ANTHROPIC_BASE_URL": "https://api.acme.example/v1",
    "ANTHROPIC_AUTH_TOKEN": "sk-else",
    "ANTHROPIC_MODEL": "claude-acme"
  }
}`

const unboundCodexFixed = `
[profiles.work]

[profiles.other]
model = "x"
model_provider = "otherkey"

# another key
[model_providers.otherkey]
base_url = "https://api.acme.example/v1"
experimental_bearer_token = "sk-else"

[model_providers.elsewhere] # another address
base_url = "https://elsewhere.example/v1"
experimental_bearer_token = "sk-acme"

[model_providers.keep]
base_url = "https://api.acme.example/v1"
experimental_bearer_token = "sk-acme"
`

const neverBoundCodexFixed = `
[profiles.work]

[profiles.other]
model = "x"
model_provider = "otherkey"

# another key
[model_providers.otherkey]
base_url = "https://api.acme.example/v1"
experimental_bearer_token = "sk-else"

[model_providers.elsewhere] # another address
base_url = "https://elsewhere.example/v1"
experimental_bearer_token = "sk-acme"
`

const rewrittenOpenCode = `{
  "provider": {
    "zeta": {
      "options": {
        "apiKey": "sk-z",
        "baseURL": "https://other.example"
      },
      "name": "zeta"
    },
    // acme goes, the comment stays
    "beta": {
      "name": "beta"
    },
    "slash": {
      "name": "slash/",
      "options": {
        "baseURL": "https://bare.example"
      }
    }
  }
}
`

const removedOpenCode = `{
  "model": null,
  "provider": {
    "zeta": { "options": { "endpoint": "https://other.example", "apiKey": "sk-z" }, "models": {} },
    // acme goes, the comment stays
    "slash/": {"options":{"baseURL":"https://bare.example","n":[1.50, 1e5, -0],"s":"-0 // /*"},"npm":null,"name":null}, /* c */
    "beta": { "options": {} }
  }
}
`

// reservedSettings is claudeSettings without the address and token: no binding
// names them, but they are the deleted provider's. Rust leaves them.
const reservedSettings = `{
  "permissions": {
    "allow": [
      "Read"
    ]
  },
  "model": "claude-acme",
  "env": {
    "KEEP": "é ☃ \u0001",
    "ANTHROPIC_MODEL": "claude-acme",
    "LAST": "l"
  },
  "float": 1.5,
  "big": 12345678901234567890,
  "exp": 100000.0,
  "neg": -0.0,
  "z": null
}`

// deleteChanges are the edits that turn a case's recorded transcript into the Go
// build's. Each must match exactly once.
var deleteChanges = func() map[string][]deleteChange {
	changes := map[string][]deleteChange{"typed address": typedRemoved}
	for _, name := range []string{
		"all agents",
		"all agents json",
		"all agents verbose",
		"crlf",
		"dotted toml",
		"inline providers",
		"sole provider",
		"explicit providers table",
		"codex invalid",
		"codex duplicate key",
		"codex providers not a table",
		"opencode numbers",
		"opencode invalid",
		"opencode wrong type",
		"opencode null provider",
		"opencode null options",
		"opencode not an object",
		"opencode auth invalid",
		"sql delete fails",
		"env key reference",
		"missing key file",
		"codex unwritable",
		"symlinked configs",
	} {
		changes[name] = []deleteChange{keptOrder}
	}
	add := func(name string, c []deleteChange) { changes[name] = append(changes[name], c...) }
	for _, name := range []string{"all agents", "all agents json", "all agents verbose", "claude not active",
		"dotted toml", "explicit providers table", "inline providers", "sole provider", "sql delete fails"} {
		add(name, keptEntries("561", "480", nil))
	}
	add("crlf", keptEntries("584", "496", crlf))
	for _, name := range []string{"env key reference", "env overrides", "symlinked configs"} {
		add(name, append(keptEntries("698", "618", nil), keptSlash))
	}
	for _, name := range []string{"opencode invalid punycode host", "opencode denormalized punycode host"} {
		add(name, sizes("47", "24", `{"provider": { "k": {
      "name": "k"
    }}}`, `{"provider": { "k": {}}}`))
	}
	add("opencode null options", sizes("106", "82", `{"provider": { "k": {
      "name": "k"
    }, "m": {
      "models": {"a": {}},
      "name": "m"
    }}}`, `{"provider": { "k": {"options": null}, "m": {"models": {"a": {"options": null}}}}}`))
	add("opencode numbers", sizes("93", "90", "[1.5, 100000.0, 0]", "[1.50, 1e5, -0]"))
	add("opencode untouched entries", sizes("355", "335", rewrittenOpenCode, removedOpenCode))
	add("codex reserved binding", sizes("282", "279", claudeSettings, reservedSettings))
	add("claude model picked", sizes("252", "121", pickedSettings, pickedFixed))
	add("claude never bound", sizes("252", "211", pickedSettings, neverBoundFixed))
	add("claude second key", sizes("155", "151", secondKey, secondKeyFixed))
	// Rust takes out the bound "acme" alone.
	boundGone := strings.Replace(unboundCodex, "[model_providers.acme]\nbase_url = \""+acmeURL+"\"\nexperimental_bearer_token = \"sk-acme\"\n\n", "", 1)
	add("codex unbound tables", sizes("949", "426", boundGone, unboundCodexFixed))
	add("codex never bound", sizes("1052", "323", unboundCodex, neverBoundCodexFixed))
	add("codex unbound crlf", sizes("171", "64", crlf("\n"+unboundCRLF), ""))
	add("codex inline unbound", sizes("137", "41",
		"twin = { base_url = \""+acmeURL+"\", experimental_bearer_token = \"sk-acme\" }  # t\n", ""))
	add("broken configs with the key", refused(`invalid codex provider config at <ROOT>/home/.codex/config.toml: TOML parse error at line 2, column 9
  |
2 | model = 
  |         ^
string values must be quoted, expected literal string
`))
	add("broken codex auth with the key", refused("invalid codex credential store at <ROOT>/home/.codex/auth.json: expected `,` or `}` at line 1 column 29"))
	add("broken claude with the key", refused("invalid claude provider config at <ROOT>/home/.claude/settings.json: key must be a string at line 1 column 3"))
	return changes
}()

// fixedTranscript applies the case's changes to what the oracle did.
func fixedTranscript(t *testing.T, name, oracle string) string {
	t.Helper()
	for _, c := range deleteChanges[name] {
		if n := strings.Count(oracle, c.rust); n != 1 {
			t.Fatalf("the oracle's transcript holds this %d times, not once:\n%s", n, c.rust)
		}
		oracle = strings.Replace(oracle, c.rust, c.fixed, 1)
	}
	return oracle
}

const typedSettings = `{"env":{"ANTHROPIC_BASE_URL":"https://x.example","ANTHROPIC_AUTH_TOKEN":"sk-acme","ANTHROPIC_MODEL":"claude-acme","KEEP":"k"},"model":"claude-acme","z":1}`

const typedCodex = `[model_providers.acme]
base_url = "https://x.example"
experimental_bearer_token = "sk-acme"
`

const typedOpenCode = `{
  "provider": {
    "typed": { "npm": "@ai-sdk/openai", "options": { "baseURL": "https://x.example", "apiKey": "sk-acme" } },
    "otherkey": { "options": { "baseURL": "https://x.example", "apiKey": "sk-else" } },
    "elsewhere": { "options": { "baseURL": "https://elsewhere.example", "apiKey": "sk-acme" } }
  }
}
`

// typedWorld has the provider stored as https://x.example/v1 and every agent
// config with the address as typed.
func typedWorld(change func(f *agentFiles)) func(*sandbox) {
	return func(s *sandbox) {
		s.t.Helper()
		world(func(f *agentFiles) {
			*f = agentFiles{claude: typedSettings, codex: typedCodex, openCode: typedOpenCode}
			if change != nil {
				change(f)
			}
		})(s)
		sqlite(s, "UPDATE inference_providers SET api_base_url = 'https://x.example/v1' WHERE id = '"+idA+"'")
	}
}

// pickedSettings is claudeSettings after another model was picked: the key is
// still the provider's, so Rust leaves it (the binding no longer matches).
const pickedSettings = `{"model":"claude-mine","env":{"ANTHROPIC_BASE_URL":"https://api.acme.example","ANTHROPIC_AUTH_TOKEN":"sk-acme","ANTHROPIC_MODEL":"claude-acme","ANTHROPIC_DEFAULT_HAIKU_MODEL":"claude-acme","ANTHROPIC_DEFAULT_OPUS_MODEL":"claude-mine","KEEP":"k"},"z":1}`

// secondKey is pickedSettings with the key beside a token that is another one.
const secondKey = `{"env":{"ANTHROPIC_BASE_URL":"` + acmeURL + `","ANTHROPIC_AUTH_TOKEN":"sk-else","ANTHROPIC_API_KEY":"sk-acme","ANTHROPIC_MODEL":"claude-acme"}}`

// unboundCodex holds, beside the bound "acme", tables no binding owns. "keep" is
// bound to the other provider and stays whatever it holds.
const unboundCodex = `model = "gpt"
model_provider = "twin"

[profiles.work]
model = "w"
model_provider = "header"

[profiles.other]
model = "x"
model_provider = "otherkey"

[model_providers.acme]
base_url = "` + acmeURL + `"
experimental_bearer_token = "sk-acme"

# bare origin, same key
[model_providers.twin]
base_url = "https://api.acme.example/"
experimental_bearer_token = "sk-acme"

[model_providers.header]
base_url = "` + acmeURL + `"

[model_providers.header.http_headers]
Authorization = "Bearer sk-acme"

[model_providers.envref]
base_url = "` + acmeURL + `"
env_key = "ACME_KEY"

[model_providers.shared]
base_url = "` + acmeURL + `"
requires_openai_auth = true

# another key
[model_providers.otherkey]
base_url = "` + acmeURL + `"
experimental_bearer_token = "sk-else"

[model_providers.elsewhere] # another address
base_url = "https://elsewhere.example/v1"
experimental_bearer_token = "sk-acme"

[model_providers.keep]
base_url = "` + acmeURL + `"
experimental_bearer_token = "sk-acme"
`

const unboundCRLF = "[model_providers.twin]\nbase_url = \"" + acmeURL + "\"\nexperimental_bearer_token = \"sk-acme\"\n"

// untouchedOpenCode has, beside the removed "acme", everything a save of the
// whole state would rewrite.
const untouchedOpenCode = `{
  "model": null,
  "provider": {
    "zeta": { "options": { "endpoint": "https://other.example", "apiKey": "sk-z" }, "models": {} },
    // acme goes, the comment stays
    "acme": { "options": { "baseURL": "` + acmeURL + `", "apiKey": "sk-acme" } },
    "slash/": {"options":{"baseURL":"https://bare.example","n":[1.50, 1e5, -0],"s":"-0 // /*"},"npm":null,"name":null}, /* c */
    "beta": { "options": {} }
  }
}
`

func unboundCodexWorld(bindings []binding) func(*sandbox) {
	return func(s *sandbox) {
		s.t.Helper()
		deleteWorld(s, bothKeys, bindings...)
		agentFiles{codex: unboundCodex, codexAuth: `{"OPENAI_API_KEY":"sk-acme"}`}.write(s)
		s.Vars["ACME_KEY"] = "sk-acme"
	}
}

// claudeOnly is the usual database with only Claude's settings.
func claudeOnly(settings string, bindings []binding) func(*sandbox) {
	return func(s *sandbox) {
		s.t.Helper()
		deleteWorld(s, bothKeys, bindings...)
		agentFiles{claude: settings}.write(s)
	}
}

func fixedDeleteCases() []deleteCase {
	return []deleteCase{
		{name: "claude model picked", setup: claudeOnly(pickedSettings, usualBindings)},
		{name: "claude never bound", setup: claudeOnly(pickedSettings, nil)},
		{name: "claude second key", setup: claudeOnly(secondKey, usualBindings)},
		// The other bound provider has this address and key: its settings.
		{name: "claude twin bound", setup: func(s *sandbox) {
			claudeOnly(pickedSettings, []binding{{"claude", "c1", idA, "'claude-acme'"}, {"claude", "c2", idB, "NULL"}})(s)
			s.write(filepath.Join(s.Root, "keys.json"), `{"`+idA+`":"sk-acme","`+idB+`":"sk-acme"}`)
			sqlite(s, "UPDATE inference_providers SET api_base_url = 'https://api.acme.example' WHERE id = '"+idB+"'")
		}},
		{name: "codex unbound tables", setup: unboundCodexWorld(usualBindings)},
		{name: "codex never bound", setup: unboundCodexWorld(nil)},
		{name: "codex unbound crlf", setup: func(s *sandbox) {
			deleteWorld(s, bothKeys)
			agentFiles{codex: crlf("# header\nmodel = \"gpt-5\"   # keep me\n\n" + unboundCRLF + "\n[tui]\ntheme = \"dark\"\n")}.write(s)
		}},
		{name: "codex inline unbound", setup: func(s *sandbox) {
			deleteWorld(s, bothKeys)
			agentFiles{codex: "[model_providers]\nother = { name = \"O\" }\ntwin = { base_url = \"" + acmeURL + "\", experimental_bearer_token = \"sk-acme\" }  # t\n"}.write(s)
		}},
		{name: "broken configs with the key", setup: func(s *sandbox) {
			deleteWorld(s, bothKeys)
			agentFiles{codex: "experimental_bearer_token = \"sk-acme\"\nmodel = \n"}.write(s)
		}},
		{name: "broken claude with the key", setup: claudeOnly("{ // sk-acme\n}", nil)},
		// The table takes its key from auth.json, which does not parse.
		{name: "broken codex auth with the key", setup: func(s *sandbox) {
			deleteWorld(s, bothKeys)
			agentFiles{codex: "[model_providers.twin]\nbase_url = \"" + acmeURL + "\"\nrequires_openai_auth = true\n",
				codexAuth: `{"OPENAI_API_KEY":"sk-acme" bad`}.write(s)
		}},
		// Without the key they are not the deletion's business, as in Rust.
		{name: "broken configs without the key", setup: func(s *sandbox) {
			deleteWorld(s, bothKeys)
			agentFiles{claude: "{ // c\n}", codex: "model = \n"}.write(s)
		}},
		{name: "opencode untouched entries", setup: func(s *sandbox) {
			deleteWorld(s, bothKeys)
			agentFiles{openCode: untouchedOpenCode, openCodeAuth: openCodeAuth}.write(s)
		}},
		{name: "typed address", setup: typedWorld(nil)},
		// Another key is another provider's entry, left as Rust leaves it.
		{name: "typed address other key", setup: typedWorld(func(f *agentFiles) {
			f.claude = strings.Replace(f.claude, "sk-acme", "sk-else", 1)
			f.openCode = strings.Replace(f.openCode, `"apiKey": "sk-acme"`, `"apiKey": "sk-else"`, 1)
		})},
	}
}

// Without --yes the Rust build refuses before it looks, so an unknown id is told
// apart only with --yes; the Go build answers both alike.
func TestInferenceDeletePreviewUnknownID(t *testing.T) {
	for name, fixture := range map[string]func(*sandbox){"empty": nil, "seeded": seeded(rustDB)} {
		for _, flags := range []string{"", " --json"} {
			t.Run(name+flags, func(t *testing.T) {
				base := tempBase(t)
				run := func(dir, bin, args string) result {
					s := newSandbox(t, base, dir)
					defer s.wipe()
					if fixture != nil {
						fixture(s)
					}
					r := s.exec(bin, line(args)...)
					r.stdout, r.stderr = s.normalize(r.stdout), s.normalize(r.stderr)
					if _, err := os.Stat(dbPath(s)); bin == goBin && fixture == nil && err == nil {
						t.Error("the preview created the database")
					}
					return r
				}
				want := run("o", oracleBin, "inference delete --yes nope"+flags)
				got := run("g", goBin, "inference delete nope"+flags)
				if got != want || got.code != 1 {
					t.Errorf("got %+v\nwant %+v", got, want)
				}
			})
		}
	}
}

// The Rust build truncates a config and then writes it, so a full disk loses it;
// the Go build keeps the old file whole.
func TestInferenceDeleteDiskFull(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix only")
	}
	big := strings.Replace(claudeSettings, `"LAST":"l"`, `"LAST":"`+strings.Repeat("l", 6<<20)+`"`, 1)
	run := func(t *testing.T, bin, name string) (result, *sandbox, string) {
		s := newSandbox(t, tempBase(t), name)
		s.Vars["AGHUB_TEST_CREDENTIAL_FILE"] = filepath.Join(s.Root, "keys.json")
		world(func(f *agentFiles) { f.claude = big })(s)
		if bin == goBin {
			s.Vars[asCLI] = oracleVersion
		}
		// 4096 blocks are 2 or 4 MiB, by shell: past the database, short of the settings.
		r := s.exec("/bin/sh", "-c", `trap "" XFSZ; ulimit -f 4096; exec "$@"`, "sh", bin, "inference", "delete", "--yes", idA)
		left, err := os.ReadFile(filepath.Join(s.Home, ".claude", "settings.json"))
		if err != nil {
			t.Fatal(err)
		}
		return r, s, string(left)
	}

	r, s, left := run(t, goBin, "g")
	if r.code != 1 || r.stdout != "" || r.stderr != "Error: IO error: File too large (os error 27)\n" {
		t.Errorf("go: %+v", r)
	}
	if left != big {
		t.Errorf("go left %d of %d bytes", len(left), len(big))
	}
	entries, err := os.ReadDir(filepath.Join(s.Home, ".claude"))
	if err != nil || len(entries) != 1 {
		t.Errorf("beside the settings: %v, %v", entries, err)
	}
	// The binding removed just before the write is back.
	db, err := sql.Open("sqlite", dbPath(s))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var bindings int
	if err := db.QueryRow("SELECT COUNT(*) FROM agent_provider_bindings").Scan(&bindings); err != nil || bindings != len(usualBindings) {
		t.Errorf("bindings = %d, %v", bindings, err)
	}

	if os.Getenv("AGHUB_ORACLE_CREDENTIAL_FILE") != "1" || runtime.GOOS == "darwin" {
		return // the released oracle would read the keyring
	}
	o, _, left := run(t, oracleBin, "o")
	if o.code != r.code || o.stderr != r.stderr {
		t.Errorf("oracle: %+v", o)
	}
	if left == big || len(left) >= len(big) {
		t.Errorf("the oracle no longer truncates: %d bytes", len(left))
	}
}
