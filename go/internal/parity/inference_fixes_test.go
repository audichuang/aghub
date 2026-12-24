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
	{"(318 bytes)", "(281 bytes)"},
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
    "otherkey": {
      "options": { "baseURL": "https://x.example", "apiKey": "sk-else" },
      "name": "otherkey"
    },
    "elsewhere": {
      "options": { "baseURL": "https://elsewhere.example", "apiKey": "sk-acme" },
      "name": "elsewhere"
    }
  }
}`,
	},
}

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

func fixedDeleteCases() []deleteCase {
	return []deleteCase{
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
