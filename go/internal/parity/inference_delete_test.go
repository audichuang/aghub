package parity

import (
	"database/sql"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/inference"
)

// "inference delete --yes" reads keys, so it cannot run against the released
// oracle. The expected output and file tree are recorded from a debug build of
// the Rust CLI, which honours AGHUB_TEST_CREDENTIAL_FILE:
//
//	AGHUB_ORACLE=<debug aghub-cli> AGHUB_ORACLE_CREDENTIAL_FILE=1 go test -run InferenceDelete -update-delete
//
// With that variable set both builds also run side by side. Never set it on
// macOS: the Rust build would fall back to the real keychain if it ignored it.
var updateDelete = flag.Bool("update-delete", false, "record testdata/inference_delete from the oracle")

const acmeURL = "https://api.acme.example/v1"

const claudeSettings = `{"permissions":{"allow":["Read"]},"model":"claude-acme","env":{"ANTHROPIC_BASE_URL":"` + acmeURL + `","ANTHROPIC_AUTH_TOKEN":"sk-acme","KEEP":"é ☃ \u0001","ANTHROPIC_MODEL":"claude-acme","LAST":"l"},"float":1.50,"big":12345678901234567890,"exp":1e5,"neg":-0,"z":null}`

const codexConfig = `# head comment
# about model
model = "gpt-5"   # keep me
model_provider = "acme"
sandbox = [
  "a",   # one
]

[profiles.work]
model = "acme/gpt"
model_provider = "acme"   # trailing

[profiles.other]
model = "x"
model_provider = "keep"

# about acme
[model_providers.acme]
name = "Acme"
base_url = "` + acmeURL + `"
experimental_bearer_token = "sk-acme"

[model_providers.acme.http_headers]
X-Team = "a"

# about keep
[model_providers.keep]   # keep header
name = 'Keep'

[tui]
theme = "dark"   # last

# trailing comment
`

const openCodeConfig = `{
  // top comment
  "$schema": "https://opencode.ai/config.json",
  "theme": "x",
  "model": "acme/gpt",   // default
  "provider": {
    // acme entry
    "acme": { "npm": "@ai-sdk/openai", "name": "Acme", "options": { "baseURL": "` + acmeURL + `/" }, "models": {"gpt": {}} },
    /* kept */
    "other": {
      "models": {"b": {"name": "B", "limit": {"context": 1}}, "a": {}},
      "options": { "endpoint": "https://other.example", "apiKey": "{env:OTHER_KEY}" }
    },
    "inline": { "options": { "baseURL": "` + acmeURL + `", "apiKey": "sk-acme" } },
    "filekey": { "options": { "baseURL": " ` + acmeURL + ` ", "apiKey": "{file:key.txt}" } },
    "elsewhere": { "options": { "baseURL": "https://elsewhere.example", "apiKey": "sk-acme" } },
  },
  "small_model": "other/a",
}
`

const openCodeAuth = `{
  // logged in from opencode
  "zed": { "type": "oauth", "access": "a", "refresh": "r", "expires": 1 },
  "acme": { "type": "api", "key": "sk-acme" },
}
`

type binding struct{ agent, id, provider, model string }

// deleteWorld is two providers, their keys and agent bindings.
func deleteWorld(s *sandbox, keys string, bindings ...binding) {
	s.t.Helper()
	goDB(s)
	statements := []string{
		`INSERT INTO inference_providers (id, latin_name, display_name, format, api_base_url, preset, masked_api_key)
		 VALUES ('` + idA + `', 'acme', 'Acme', 'openai_response', '` + acmeURL + `', NULL, 'sk-***cme')`,
		`INSERT INTO inference_providers (id, latin_name, display_name, format, api_base_url, preset, masked_api_key)
		 VALUES ('` + idB + `', 'beta', 'Beta', 'openai_completion', 'https://b.example', 'p', '')`,
		`INSERT INTO inference_models VALUES ('` + idA + `', 'gpt')`,
	}
	for _, b := range bindings {
		statements = append(statements, fmt.Sprintf("INSERT INTO agent_provider_bindings (id, agent_id, inference_provider_id, model) VALUES ('%s', '%s', '%s', %s)",
			b.id, b.agent, b.provider, b.model))
	}
	sqlite(s, statements...)
	s.write(filepath.Join(s.Root, "keys.json"), keys)
}

const bothKeys = `{"` + idA + `":"sk-acme","` + idB + `":"sk-beta"}`

var usualBindings = []binding{
	{"claude", "c1", idA, "'claude-acme'"}, {"claude", "c2", idB, "NULL"},
	{"codex", "acme", idA, "'gpt'"}, {"codex", "keep", idB, "NULL"},
}

type agentFiles struct{ claude, codex, codexAuth, openCode, openCodeAuth string }

var usualFiles = agentFiles{claudeSettings, codexConfig, `{"OPENAI_API_KEY":"sk-other"}`, openCodeConfig, openCodeAuth}

func (f agentFiles) write(s *sandbox) {
	for path, content := range map[string]string{
		filepath.Join(s.Home, ".claude", "settings.json"):               f.claude,
		filepath.Join(s.Home, ".codex", "config.toml"):                  f.codex,
		filepath.Join(s.Home, ".codex", "auth.json"):                    f.codexAuth,
		filepath.Join(s.Home, ".config", "opencode", "opencode.json"):   f.openCode,
		filepath.Join(s.Vars["XDG_DATA_HOME"], "opencode", "auth.json"): f.openCodeAuth,
	} {
		if content != "" {
			s.write(path, content)
		}
	}
	if f.openCode != "" {
		s.write(filepath.Join(s.Home, ".config", "opencode", "key.txt"), "sk-acme\n")
	}
}

// world is the usual database with the files f changes from the usual ones.
func world(change func(f *agentFiles)) func(*sandbox) {
	return func(s *sandbox) {
		s.t.Helper()
		f := usualFiles
		if change != nil {
			change(&f)
		}
		deleteWorld(s, bothKeys, usualBindings...)
		f.write(s)
	}
}

func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

type deleteCase struct {
	name      string
	args      string // "" = --yes on the first provider
	setup     func(*sandbox)
	needsMode bool // the failure is a read-only file
}

// The goldens hold the unix text of these errors.
var windowsErrors = strings.NewReplacer(
	"No such file or directory (os error 2)", "The system cannot find the file specified. (os error 2)",
	"Permission denied (os error 13)", "Access is denied. (os error 5)")

func deleteCases() []deleteCase {
	codex := func(config string) func(*sandbox) { return world(func(f *agentFiles) { f.codex = config }) }
	return append(fixedDeleteCases(), []deleteCase{
		{name: "all agents", setup: world(nil)},
		{name: "all agents json", args: "--json inference delete -y " + idA, setup: world(nil)},
		{name: "all agents verbose", args: "-v inference delete --yes " + idA, setup: world(nil)},
		{name: "second provider", args: "inference delete --yes " + idB, setup: world(nil)},
		{name: "provider only", setup: func(s *sandbox) { deleteWorld(s, bothKeys) }},
		{name: "no key", setup: func(s *sandbox) {
			deleteWorld(s, "{}", usualBindings...)
			usualFiles.write(s)
		}},
		{name: "bindings without configs", setup: func(s *sandbox) { deleteWorld(s, bothKeys, usualBindings...) }},
		{name: "empty configs", setup: world(func(f *agentFiles) { *f = agentFiles{claude: "{}", codex: "# only\n", openCode: "  \n"} })},
		{name: "crlf", setup: world(func(f *agentFiles) {
			f.codex, f.openCode, f.openCodeAuth = crlf(f.codex), crlf(f.openCode), crlf(f.openCodeAuth)
		})},
		{name: "dotted toml", setup: codex("model_provider='acme'\nmodel_providers.acme.name = \"A\"\nmodel_providers.keep.name = \"K\" # k\nprofiles.work.model_provider = \"acme\"\nprofiles.work.model = \"m\"\n")},
		{name: "inline providers", setup: codex("[model_providers]\nacme = { name = \"A\" }\nkeep = { name = \"K\" }  # k\n")},
		{name: "sole provider", setup: codex("model = \"m\"\nmodel_provider = \"acme\"\n\n[model_providers.acme]\nname = \"A\"\n")},
		{name: "explicit providers table", setup: codex("\ufeff[model_providers]\n\n[model_providers.acme]\nname = \"A\"")},
		{name: "claude not active", setup: world(func(f *agentFiles) { f.claude = strings.Replace(f.claude, "sk-acme", "sk-else", 1) })},
		{name: "unknown id", args: "inference delete --yes nope --json", setup: world(nil)},
		{name: "claude invalid", setup: world(func(f *agentFiles) { f.claude = "{ // no comments\n}" })},
		{name: "claude empty", setup: world(func(f *agentFiles) { f.claude = "\n" })},
		{name: "codex invalid", setup: codex("model = \n")},
		{name: "codex duplicate key", args: "--json inference delete --yes " + idA, setup: codex("a = 1\na = 2\n")},
		{name: "codex providers not a table", setup: codex("model_providers = { acme = { name = \"A\" } }\n")},
		{name: "codex reserved binding", setup: func(s *sandbox) {
			deleteWorld(s, bothKeys, binding{"codex", "OpenAI", idA, "NULL"})
			usualFiles.write(s)
		}},
		// An untouched array is rewritten when it holds -0, and only then.
		{name: "opencode numbers", setup: world(func(f *agentFiles) {
			f.openCode = `{"provider": {"kept": {"options": {"a": [1.50, 1e5, -0], "b": [1.50, 1e5]}, "name": "k"}, "acme": {"options": {"baseURL": "` + acmeURL + `", "apiKey": "sk-acme"}}}}`
		})},
		// An exponent of -0 is not the number -0.
		{name: "opencode exponent minus zero", setup: func(s *sandbox) {
			deleteWorld(s, bothKeys)
			agentFiles{
				openCode:     `{"x":2.5e-0,"y":[1e-0,1E-0],"provider":{"acme":{"options":{"baseURL":"` + acmeURL + `","apiKey":"sk-acme"}}}}`,
				openCodeAuth: `{"zed":{"expires":1e-0},"acme":{"type":"api","key":"sk-acme"}}`,
			}.write(s)
		}},
		{name: "opencode invalid", setup: world(func(f *agentFiles) { f.openCode = "{ \"provider\": " })},
		{name: "opencode wrong type", setup: world(func(f *agentFiles) { f.openCode = `{"provider": {"a": {"options": 1}}}` })},
		{name: "opencode null provider", setup: world(func(f *agentFiles) { f.openCode = `{"provider": null}` })},
		{name: "opencode null options", setup: world(func(f *agentFiles) {
			f.openCode = `{"provider": {"acme": {"options": {"baseURL": "` + acmeURL + `", "apiKey": "sk-acme"}}, "k": {"options": null}, "m": {"models": {"a": {"options": null}}}}}`
		})},
		// The url crate rejects the host, so both sides compare as written.
		{name: "opencode invalid punycode host", setup: func(s *sandbox) {
			world(func(f *agentFiles) {
				f.openCode = `{"provider": {"m": {"options": {"baseURL": "https://a.xn--a", "apiKey": "sk-acme"}}, "k": {}}}`
			})(s)
			sqlite(s, "UPDATE inference_providers SET api_base_url = 'https://a.xn--a' WHERE id = '"+idA+"'")
		}},
		// It parses only if "xn--cafe-yvc" (decomposed é) skips the NFC check, and
		// a parsed base URL gains /v1 and stops matching.
		{name: "opencode denormalized punycode host", setup: func(s *sandbox) {
			world(func(f *agentFiles) {
				f.openCode = `{"provider": {"m": {"options": {"baseURL": "https://xn--cafe-yvc.com", "apiKey": "sk-acme"}}, "k": {}}}`
			})(s)
			sqlite(s, "UPDATE inference_providers SET api_base_url = 'https://xn--cafe-yvc.com' WHERE id = '"+idA+"'")
		}},
		{name: "opencode not an object", setup: world(func(f *agentFiles) { f.openCode = "[]" })},
		{name: "opencode auth invalid", args: "--json inference delete --yes " + idA, setup: world(func(f *agentFiles) { f.openCodeAuth = "{ nope }" })},
		{name: "sql delete fails", setup: func(s *sandbox) {
			world(nil)(s)
			sqlite(s, "CREATE TRIGGER boom BEFORE DELETE ON inference_providers BEGIN SELECT RAISE(ABORT, 'boom'); END")
		}},
		{name: "env overrides", setup: func(s *sandbox) {
			deleteWorld(s, bothKeys, usualBindings...)
			s.Vars["CODEX_HOME"] = filepath.Join(s.Root, "codex")
			s.Vars["XDG_CONFIG_HOME"] = filepath.Join(s.Root, "config")
			s.Vars["CLAUDE_CONFIG_DIR"] = filepath.Join(s.Root, "ignored")
			s.write(filepath.Join(s.Root, "codex", "config.toml"), codexConfig)
			s.write(filepath.Join(s.Root, "config", "opencode", "opencode.json"), openCodeConfig)
			s.write(filepath.Join(s.Root, "config", "opencode", "key.txt"), "sk-acme")
		}},
		{name: "env key reference", setup: func(s *sandbox) {
			world(func(f *agentFiles) { f.openCodeAuth = "" })(s)
			s.Vars["OTHER_KEY"] = "sk-acme"
		}},
		{name: "missing key file", setup: func(s *sandbox) {
			world(nil)(s)
			if err := os.Remove(filepath.Join(s.Home, ".config", "opencode", "key.txt")); err != nil {
				s.t.Fatal(err)
			}
		}},
		// Mode bits are the read-only attribute on Windows.
		{name: "claude read only", needsMode: true, setup: func(s *sandbox) {
			world(nil)(s)
			if err := os.Chmod(filepath.Join(s.Home, ".claude", "settings.json"), 0o400); err != nil {
				s.t.Fatal(err)
			}
		}},
		{name: "codex unwritable", needsMode: true, setup: func(s *sandbox) {
			world(nil)(s)
			if err := os.Chmod(filepath.Join(s.Home, ".codex", "config.toml"), 0o400); err != nil {
				s.t.Fatal(err)
			}
		}},
		{name: "symlinked configs", setup: func(s *sandbox) {
			deleteWorld(s, bothKeys, usualBindings...)
			for link, content := range map[string]string{
				filepath.Join(s.Home, ".claude", "settings.json"):             claudeSettings,
				filepath.Join(s.Home, ".codex", "config.toml"):                codexConfig,
				filepath.Join(s.Home, ".config", "opencode", "opencode.json"): openCodeConfig,
			} {
				target := filepath.Join(s.Root, "dotfiles", filepath.Base(link))
				s.write(target, content)
				s.symlink(target, link)
			}
			s.write(filepath.Join(s.Home, ".config", "opencode", "key.txt"), "sk-acme")
		}},
	}...)
}

var rootPaths = regexp.MustCompile(`<ROOT>[^ \n"':]*`)

// tree is every file the run could have written, and the database rows.
func inferenceTree(s *sandbox, modes bool) string {
	s.t.Helper()
	var b strings.Builder
	files := map[string]string{}
	for _, root := range append([]string{s.Root}, leftovers()...) {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if path == root {
					return nil
				}
				return err
			}
			if d.IsDir() && d.Name() == "bin" || strings.HasPrefix(d.Name(), inference.FileName) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Name() == ".aghub-mutation.lock" { // Rust takes no lock here
				return nil
			}
			name, _ := filepath.Rel(s.Root, path)
			if rest, err := filepath.Rel(s.Home, path); err == nil && !strings.HasPrefix(rest, "..") {
				name = filepath.Join("home", rest)
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			mode := ""
			// keys.json is the test hook's own file, not something users have.
			if modes && d.Name() != "keys.json" {
				mode = " " + info.Mode().String()
			}
			switch {
			case d.IsDir():
			case d.Type()&fs.ModeSymlink != 0:
				target, err := os.Readlink(path)
				files[filepath.ToSlash(name)] = "-> " + filepath.ToSlash(s.normalize(target)) + mode
				return err
			default:
				data, err := os.ReadFile(path)
				files[filepath.ToSlash(name)] = fmt.Sprintf("(%d bytes)%s\n%s", len(data), mode, data)
				return err
			}
			return nil
		})
		if err != nil {
			s.t.Fatal(err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(&b, "--- %s %s\n", name, files[name])
	}
	db, err := sql.Open("sqlite", dbPath(s))
	if err != nil {
		s.t.Fatal(err)
	}
	defer db.Close()
	for _, query := range []string{
		"SELECT group_concat(id || ' ' || latin_name || ' ' || masked_api_key, char(10)) FROM (SELECT * FROM inference_providers ORDER BY id)",
		"SELECT group_concat(provider_id || ' ' || name, char(10)) FROM (SELECT * FROM inference_models ORDER BY 1, 2)",
		"SELECT group_concat(agent_id || ' ' || id || ' ' || inference_provider_id || ' ' || coalesce(model, '-'), char(10)) FROM (SELECT * FROM agent_provider_bindings ORDER BY agent_id, id)",
	} {
		var rows sql.NullString
		if err := db.QueryRow(query).Scan(&rows); err != nil {
			s.t.Fatal(err)
		}
		fmt.Fprintf(&b, "--- rows\n%s\n", rows.String)
	}
	return b.String()
}

// runDelete is the transcript of one run: what it printed and what it left.
func runDelete(t *testing.T, c deleteCase, bin, name string, modes bool) string {
	t.Helper()
	s := newSandbox(t, tempBase(t), name)
	s.Vars["AGHUB_TEST_CREDENTIAL_FILE"] = filepath.Join(s.Root, "keys.json")
	defer s.wipe()
	s.Vars["DBUS_SESSION_BUS_ADDRESS"] = "unix:path=/nonexistent/aghub-test"
	c.setup(s)
	args := c.args
	if args == "" {
		args = "inference delete --yes " + idA
	}
	r := s.exec(bin, line(args)...)
	clean := func(out string) string {
		if runtime.GOOS == "windows" {
			// The goldens have the home under the sandbox, as it is on unix.
			home := filepath.Join(s.Root, "home")
			out = strings.ReplaceAll(out, s.Home, home)
			out = strings.ReplaceAll(out, strings.ReplaceAll(s.Home, `\`, `\\`), strings.ReplaceAll(home, `\`, `\\`))
		}
		return rootPaths.ReplaceAllStringFunc(s.normalize(out), func(path string) string {
			if runtime.GOOS != "windows" {
				return path
			}
			return strings.ReplaceAll(strings.ReplaceAll(path, `\\`, "/"), `\`, "/")
		})
	}
	// The oracle logs from a worker thread, so -v lines compare sorted (see
	// sameStderr).
	lines := strings.Split(elapsed.ReplaceAllString(clean(r.stderr), "<ELAPSED>"), "\n")
	if strings.Contains(args, "-v ") {
		slices.Sort(lines)
	}
	return fmt.Sprintf("exit %d\n--- stdout\n%s--- stderr\n%s%s", r.code, clean(r.stdout), strings.Join(lines, "\n"), inferenceTree(s, modes))
}

func TestInferenceDelete(t *testing.T) {
	live := os.Getenv("AGHUB_ORACLE_CREDENTIAL_FILE") == "1" && runtime.GOOS != "darwin"
	if *updateDelete && !live {
		t.Fatal("-update-delete needs AGHUB_ORACLE_CREDENTIAL_FILE=1, not on macOS")
	}
	for _, c := range deleteCases() {
		t.Run(c.name, func(t *testing.T) {
			if c.needsMode && os.Getuid() == 0 {
				t.Skip("root ignores file modes")
			}
			golden := filepath.Join("testdata", "inference_delete", strings.ReplaceAll(c.name, " ", "_")+".golden")
			if live {
				want, got := redacted(fixedTranscript(t, c.name, runDelete(t, c, oracleBin, "o", true))), runDelete(t, c, goBin, "g", true)
				if got != want {
					t.Errorf("differs from the oracle\n--- oracle\n%s\n--- go\n%s", want, got)
				}
			}
			if *updateDelete {
				if err := os.WriteFile(golden, []byte(runDelete(t, c, oracleBin, "o", false)), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got := runDelete(t, c, goBin, "g", false)
			recorded, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			want := redacted(fixedTranscript(t, c.name, string(recorded)))
			if runtime.GOOS == "windows" {
				want = windowsErrors.Replace(want)
			}
			if got != want {
				t.Errorf("differs from %s\n--- want\n%s\n--- go\n%s", golden, want, got)
			}
		})
	}
}

// Without --yes nothing is read, so the released oracle can be compared.
func TestInferenceDeletePreview(t *testing.T) {
	for _, args := range []string{
		"inference delete " + idA, "inference delete " + idA + " --json",
		"-v inference delete " + idA,
	} {
		t.Run(args, func(t *testing.T) {
			check(t, parityCase{args: line(args), fixture: seeded(rustDB)})
		})
	}
}
