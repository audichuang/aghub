package parity

import (
	"bufio"
	"crypto/sha512"
	"database/sql"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/inference"
)

// The released oracle reads no credential-file hook: any command that gets as
// far as the keyring would touch the real one. Every case here stops before
// that (or, on Linux, points at a bus that does not exist).

const (
	idA = "11111111-1111-4111-8111-111111111111"
	idB = "22222222-2222-4222-8222-222222222222"
)

func dbPath(s *sandbox) string {
	return filepath.Join(s.Vars["AGHUB_DATA_DIR"], inference.FileName)
}

// sqlite runs statements on the sandbox's database, creating the file.
func sqlite(s *sandbox, statements ...string) {
	s.t.Helper()
	s.mkdir(s.Vars["AGHUB_DATA_DIR"])
	db, err := sql.Open("sqlite", dbPath(s))
	if err != nil {
		s.t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			s.t.Fatalf("%s: %v", statement, err)
		}
	}
}

// rustDB and goDB create the schema with the oracle and with this build.
func rustDB(s *sandbox) {
	s.t.Helper()
	if r := s.exec(oracleBin, "inference", "list"); r.code != 0 {
		s.t.Fatalf("oracle: %s", r.stderr)
	}
}

func goDB(s *sandbox) {
	s.t.Helper()
	if _, err := (inference.Store{Dir: s.Vars["AGHUB_DATA_DIR"]}).List(); err != nil {
		s.t.Fatal(err)
	}
}

var seedRows = []string{
	`INSERT INTO inference_providers (id, latin_name, display_name, format, api_base_url, preset, masked_api_key)
	 VALUES ('` + idA + `', 'acme', 'Acme <1> & "co"', 'anthropic', 'https://a.example/v1', NULL, 'sk-***789')`,
	`INSERT INTO inference_providers (id, latin_name, display_name, format, api_base_url, preset, masked_api_key)
	 VALUES ('` + idB + `', 'beta', '貝塔 🚀', 'openai_completion', 'u', 'openrouter', '')`,
	`INSERT INTO inference_models VALUES ('` + idB + `', 'z-model'), ('` + idB + `', 'a,model')`,
}

// seeded has two providers. The oracle must see them: a case that expects "already
// exists" would otherwise create a provider and write the real keyring.
func seeded(create func(*sandbox), more ...string) func(*sandbox) {
	return func(s *sandbox) {
		s.t.Helper()
		create(s)
		sqlite(s, append(slices.Clone(seedRows), more...)...)
		if r := s.exec(oracleBin, "inference", "list", "--json"); !strings.Contains(r.stdout, idA) {
			s.t.Fatalf("the oracle does not see the fixture: %s%s", r.stdout, r.stderr)
		}
	}
}

// atLevel is a database an older build left after its first n migrations.
func atLevel(n int) func(*sandbox) {
	return func(s *sandbox) {
		s.t.Helper()
		names, err := filepath.Glob("../inference/migrations/*.sql")
		if err != nil || len(names) != 9 {
			s.t.Fatal("migrations not found", names, err)
		}
		statements := []string{`CREATE TABLE _sqlx_migrations (version BIGINT PRIMARY KEY, description TEXT NOT NULL,
			installed_on TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, success BOOLEAN NOT NULL,
			checksum BLOB NOT NULL, execution_time BIGINT NOT NULL)`}
		for i, name := range names[:n] {
			text, err := os.ReadFile(name)
			if err != nil {
				s.t.Fatal(err)
			}
			_, description, _ := strings.Cut(strings.TrimSuffix(filepath.Base(name), ".sql"), "_")
			statements = append(statements, string(text), fmt.Sprintf(
				"INSERT INTO _sqlx_migrations VALUES (%d, '%s', CURRENT_TIMESTAMP, TRUE, X'%x', 1)",
				i+1, strings.ReplaceAll(description, "_", " "), sha512.Sum384(text)))
			if i == 0 { // a row every later migration has to carry over
				statements = append(statements, "INSERT INTO inference_providers VALUES ('"+idA+"', 'old', 'anthropic', 'u')")
			}
		}
		sqlite(s, statements...)
	}
}

func sqlCase(create func(*sandbox), statements ...string) func(*sandbox) {
	return func(s *sandbox) {
		create(s)
		sqlite(s, statements...)
	}
}

func TestInference(t *testing.T) {
	full := seeded(rustDB)
	cell := func(name string) func(*sandbox) {
		return seeded(rustDB, "UPDATE inference_providers SET display_name = "+name+", api_base_url = '' WHERE id = '"+idA+"'")
	}
	add := func(extra ...string) []string {
		return append([]string{"inference", "add", "--format", "anthropic"}, extra...)
	}
	valid := []string{"--latin-name", "acme", "--display-name", "d", "--api-base-url", "u"}
	update := func(id string, extra ...string) []string {
		return append([]string{"inference", "update", id}, extra...)
	}

	var cases []parityCase
	// Reading, from a database either build created.
	for name, fixture := range map[string]func(*sandbox){"rust db": full, "go db": seeded(goDB)} {
		for _, args := range []string{
			"inference list", "inference list --json", "inference get " + idA, "inference get " + idB,
			"inference get " + idA + " --json", "inference get " + idB + " --json", "-a all inference list",
		} {
			cases = append(cases, parityCase{name: name + " " + args, args: line(args), fixture: fixture})
		}
	}
	for _, args := range []string{
		"inference list", "inference list --json", "inference get x", "inference get x --json", "inference key x",
		"inference key x --json", "-a bogus inference list", "-a claude,codex inference list --json",
		"-g -p inference list --json", "inference", "inference get", "inference key", "inference add",
		"inference update x --format nope", "inference update x --latin-name a --latin-name b",
	} {
		cases = append(cases, parityCase{name: args, args: line(args)})
	}
	for name, value := range map[string]string{
		"newline": "'a' || char(10) || 'second line'", "tab": "'a' || char(9) || 'b'", "crlf": "'a' || char(13, 10) || 'b'",
		"combining": "'e' || char(769) || char(8203) || '한'", "control": "'a' || char(27) || '[1mb' || char(7)",
		"empty": "''", "preset": "'x', preset = ''",
	} {
		cases = append(cases, parityCase{name: "cell " + name, args: line("inference list"), fixture: cell(value)},
			parityCase{name: "cell get " + name, args: line("inference get " + idA), fixture: cell(value)})
	}
	// Refusals of add, all before the key is stored.
	for name, args := range map[string][]string{
		"latin empty":    add("--latin-name", "  ", "--display-name", "d", "--api-base-url", "u", "--api-key", "k"),
		"latin invalid":  add("--latin-name", "My-1", "--display-name", "d", "--api-base-url", "u", "--api-key", "k"),
		"latin unicode":  add("--latin-name", "é", "--display-name", "d", "--api-base-url", "u", "--api-key", "k", "--json"),
		"display empty":  add("--latin-name", "a", "--display-name", " \t ", "--api-base-url", "u", "--api-key", "k"),
		"url empty":      add("--latin-name", "a", "--display-name", "d", "--api-base-url", "", "--api-key", "k"),
		"model empty":    add(append(valid, "--model", " ", "--api-key", "k")...),
		"model twice":    add(append(valid, "--model", "GPT", "--model", " gpt ", "--api-key", "k", "--json")...),
		"key empty":      add(append(valid, "--api-key", "")...),
		"key blank":      add(append(valid, "--api-key", "   ", "--json")...),
		"key missing":    add(append(valid, "--json")...),
		"key from stdin": add(append(valid, "--api-key", "-")...),
		"already exists": add(append(valid, "--api-key", "k", "--json")...),
		"padded name":    add("--latin-name", " acme ", "--display-name", "d", "--api-base-url", "u", "--api-key", "k"),
	} {
		cases = append(cases, parityCase{name: "add " + name, args: args, fixture: full})
	}
	cases = append(cases, parityCase{name: "add blank env key", args: add(valid...), fixture: func(s *sandbox) {
		s.Vars["AGHUB_INFERENCE_API_KEY"] = " \n "
	}})
	// Updates that leave the key alone succeed in both.
	for name, args := range map[string][]string{
		"nothing":        update(idB),
		"nothing json":   update(idB, "--json"),
		"names":          update(idA, "--latin-name", " gamma ", "--display-name", " New "),
		"own latin name": update(idA, "--latin-name", "acme"),
		"format alias":   update(idA, "--format", " OpenAI-Responses "),
		"url":            update(idA, "--api-base-url", " https://b "),
		"preset":         update(idA, "--preset", " p "),
		"preset clear":   update(idB, "--preset", ""),
		"preset blank":   update(idB, "--preset", "  "),
		"models":         update(idB, "--model", "m1", "--model", "m2,m3", "--json"),
		"model empty":    update("x", "--model", ""),
		"model twice":    update(idB, "--model", "a", "--model", "A"),
		"latin taken":    update(idA, "--latin-name", "beta", "--json"),
		"latin invalid":  update(idA, "--latin-name", "Beta"),
		"latin empty":    update(idA, "--latin-name", ""),
		"display empty":  update(idA, "--display-name", ""),
		"url empty":      update(idA, "--api-base-url", " "),
		"missing id":     update("x", "--api-key", "k", "--latin-name", "Bad"),
		"blank key":      update(idA, "--api-key", "  "),
	} {
		cases = append(cases, parityCase{name: "update " + name, args: args, fixture: full})
	}

	// Schema states: older databases are migrated, newer or modified refused.
	list := line("inference list --json")
	for n := range 10 {
		cases = append(cases, parityCase{name: "level " + strconv.Itoa(n), args: list, fixture: atLevel(n)})
	}
	for name, fixture := range map[string]func(*sandbox){
		"newer":             sqlCase(rustDB, "INSERT INTO _sqlx_migrations VALUES (10, 'x', 0, TRUE, X'00', 1)"),
		"modified":          sqlCase(rustDB, "UPDATE _sqlx_migrations SET checksum = X'00' WHERE version = 3"),
		"dirty":             sqlCase(rustDB, "UPDATE _sqlx_migrations SET success = FALSE WHERE version >= 4"),
		"table dropped":     sqlCase(rustDB, "DROP TABLE inference_providers"),
		"models dropped":    sqlCase(seeded(rustDB), "DROP TABLE inference_models"),
		"bad format":        sqlCase(seeded(goDB), "UPDATE inference_providers SET format = ' GRPC ' WHERE id = '"+idB+"'"),
		"failing migration": sqlCase(atLevel(2), "ALTER TABLE inference_providers ADD COLUMN masked_api_key TEXT"),
		"foreign table":     sqlCase(func(*sandbox) {}, "CREATE TABLE _sqlx_migrations (x)"),
		"not a database": func(s *sandbox) {
			s.write(dbPath(s), strings.Repeat("garbage ", 40))
		},
		"database is a directory": func(s *sandbox) { s.mkdir(dbPath(s)) },
		"data dir is a file":      func(s *sandbox) { s.write(s.Vars["AGHUB_DATA_DIR"], "") },
		"data dir under a file": func(s *sandbox) {
			s.write(filepath.Join(s.Root, "file"), "")
			s.Vars["AGHUB_DATA_DIR"] = filepath.Join(s.Root, "file", "app")
		},
		// The working directory is inside the sandbox, unlike the Windows home.
		"relative data dir": func(s *sandbox) { s.Dir, s.Vars["AGHUB_DATA_DIR"] = s.Project, "rel/app" },
		"empty data dir":    func(s *sandbox) { s.Dir, s.Vars["AGHUB_DATA_DIR"] = s.Project, "" },
	} {
		cases = append(cases, parityCase{name: name, args: list, fixture: fixture})
	}
	if runtime.GOOS != "windows" { // Windows arguments are UTF-16
		cases = append(cases,
			parityCase{name: "invalid utf-8 id", args: []string{"inference", "get", "\xff"}},
			parityCase{name: "invalid utf-8 name", args: add("--latin-name", "a", "--display-name", "\xff", "--api-base-url", "u", "--api-key", "k")},
			parityCase{name: "invalid utf-8 env key", args: add(valid...), fixture: func(s *sandbox) {
				s.Vars["AGHUB_INFERENCE_API_KEY"] = "\xff"
			}})
	}
	// Values only an outside writer can leave in a column.
	for name, statement := range map[string]string{
		"blob id":                    "UPDATE inference_providers SET id = X'6162' WHERE latin_name = 'beta'",
		"blob latin_name":            "UPDATE inference_providers SET latin_name = X'6162'",
		"blob display_name":          "UPDATE inference_providers SET display_name = X'ff00'",
		"blob format":                "UPDATE inference_providers SET format = X'6162'",
		"blob api_base_url":          "UPDATE inference_providers SET api_base_url = X''",
		"blob preset":                "UPDATE inference_providers SET preset = X'6162'",
		"blob masked_api_key":        "UPDATE inference_providers SET masked_api_key = X'6162'",
		"blob model":                 "UPDATE inference_models SET name = X'ff00' WHERE name = 'z-model'",
		"unknown format before blob": "UPDATE inference_providers SET display_name = X'00', format = 'zzz'",
		"blob format before blob id": "UPDATE inference_providers SET latin_name = X'00', format = X'00'",
		"bad utf-8":                  "UPDATE inference_providers SET display_name = CAST(X'61ff00' AS TEXT)",
		"short utf-8 sequence":       "UPDATE inference_providers SET display_name = CAST(X'e28241' AS TEXT)",
		"surrogate":                  "UPDATE inference_providers SET display_name = CAST(X'eda080' AS TEXT)",
		"incomplete utf-8":           "UPDATE inference_providers SET display_name = CAST(X'61e282' AS TEXT)",
	} {
		for _, args := range []string{"inference list --json", "inference get " + idA, "inference update " + idA} {
			cases = append(cases, parityCase{name: name + " " + args, args: line(args), fixture: sqlCase(full, statement)})
		}
	}
	// Only Linux can be given a keyring that certainly is not there. Every way
	// here ends before any item is read: no bus, or a bus with no service.
	if runtime.GOOS == "linux" {
		unreachable := func(vars func(*sandbox) map[string]string) func(*sandbox) {
			return func(s *sandbox) {
				full(s)
				delete(s.Vars, "DBUS_SESSION_BUS_ADDRESS")
				maps.Copy(s.Vars, vars(s))
				s.Vars["AGHUB_TEST_NO_KEYRING"] = "1"
			}
		}
		at := func(address string) func(*sandbox) {
			return unreachable(func(s *sandbox) map[string]string {
				return map[string]string{"DBUS_SESSION_BUS_ADDRESS": strings.ReplaceAll(address, "ROOT", s.Root)}
			})
		}
		buses := map[string]func(*sandbox){
			"missing socket": at("unix:path=/nonexistent/aghub bus"),
			"odd path":       at("unix:path=ROOT/a b%20;x,guid=0123456789abcdef0123456789abcdef"),
			"refused": func(s *sandbox) {
				at("unix:path=ROOT/file")(s)
				s.write(filepath.Join(s.Root, "file"), "")
			},
			"empty address":     at(""),
			"not an address":    at("nonsense"),
			"unknown transport": at("foo:bar=1"),
			"no path":           at("unix:x=1"),
			"bad guid":          at("unix:path=ROOT/x,guid=1"),
			"path too long":     at("unix:path=ROOT/" + strings.Repeat("a", 108)),
			"runtime dir": unreachable(func(s *sandbox) map[string]string {
				return map[string]string{"XDG_RUNTIME_DIR": filepath.Join(s.Root, "run")}
			}),
			"empty runtime dir": unreachable(func(*sandbox) map[string]string { return map[string]string{"XDG_RUNTIME_DIR": ""} }),
		}
		if _, err := exec.LookPath("dbus-daemon"); err == nil {
			buses["no service"] = unreachable(func(s *sandbox) map[string]string {
				return map[string]string{"DBUS_SESSION_BUS_ADDRESS": bareBus(s)}
			})
		}
		for bus, fixture := range buses {
			cases = append(cases, parityCase{name: "no keyring " + bus, args: line("inference key " + idA), fixture: fixture})
		}
		for _, args := range [][]string{
			line("inference key " + idA + " --json"),
			update(idA, "--api-key", "k"),
			add("--latin-name", "delta", "--display-name", "d", "--api-base-url", "u", "--api-key", "k", "--json"),
		} {
			cases = append(cases, parityCase{name: "no keyring " + strings.Join(args, " "), args: args, fixture: buses["missing socket"]})
		}
	}
	slices.SortFunc(cases, func(a, b parityCase) int { return strings.Compare(a.name, b.name) })

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { check(t, c) })
	}
}

// bareBus is a private session bus that offers no service at all.
func bareBus(s *sandbox) string {
	s.t.Helper()
	config := filepath.Join(s.Root, "bus.conf")
	s.write(config, `<busconfig><type>session</type><listen>unix:tmpdir=/tmp</listen><auth>EXTERNAL</auth>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`)
	cmd := exec.Command("dbus-daemon", "--config-file="+config, "--print-address", "--nofork")
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		s.t.Fatal(err)
	}
	return strings.TrimSpace(address)
}

// withKeys is a sandbox whose Go runs keep keys in a file.
func withKeys(t *testing.T) *sandbox {
	s := newSandbox(t, tempBase(t), "s")
	s.Vars["AGHUB_TEST_CREDENTIAL_FILE"] = filepath.Join(s.Root, "keys.json")
	return s
}

// ok runs a command that must succeed.
func ok(s *sandbox, bin string, args ...string) string {
	s.t.Helper()
	r := s.exec(bin, args...)
	if r.code != 0 {
		s.t.Fatalf("%q: exit %d: %s", args, r.code, r.stderr)
	}
	return r.stdout
}

func same(s *sandbox, args ...string) string {
	s.t.Helper()
	want, got := ok(s, oracleBin, args...), ok(s, goBin, args...)
	if got != want {
		s.t.Errorf("%q differs\n--- oracle\n%s--- go\n%s", args, want, got)
	}
	return got
}

// Writing a key cannot be compared with the oracle, so the expected text is
// spelled out from the Rust source, and the oracle reads the result back.
func TestInferenceTakesTurns(t *testing.T) {
	const key = "sk-do-not-print-0123456789"
	for name, create := range map[string]func(*sandbox){"rust creates": rustDB, "go creates": goDB, "upgrade": atLevel(3)} {
		t.Run(name, func(t *testing.T) {
			s := withKeys(t)
			create(s)

			s.Vars["AGHUB_INFERENCE_API_KEY"] = " " + key + "\n"
			added := ok(s, goBin, "inference", "add", "--latin-name", "newone", "--display-name", "New One",
				"--format", "openai_response", "--api-base-url", "https://n", "--preset", "p", "--model", "m1", "--model", "m2")
			id := strings.Fields(added)[1]
			want := "id:           " + id + "\nlatin_name:   newone\ndisplay_name: New One\nformat:       openai_responses\n" +
				"api_base_url: https://n\npreset:       p\nmasked_key:   sk-d******************6789\nmodels:       m1, m2\n"
			if added != want || len(id) != 36 || id[14] != '4' {
				t.Fatalf("add printed\n%s\nwant\n%s", added, want)
			}
			same(s, "inference", "get", id)
			same(s, "inference", "get", id, "--json")
			same(s, "inference", "list")
			same(s, "inference", "list", "--json")

			if got := ok(s, goBin, "inference", "key", id); got != id+"\tsk-d******************6789\tstored=true\n" {
				t.Errorf("key printed %q", got)
			}
			updated := ok(s, goBin, "inference", "update", id, "--api-key", "abcdefgh", "--json")
			if !strings.Contains(updated, `"masked_api_key": "a******h"`) {
				t.Errorf("update printed %s", updated)
			}
			want = "{\n  \"id\": \"" + id + "\",\n  \"maskedApiKey\": \"a******h\",\n  \"stored\": true\n}\n"
			if got := ok(s, goBin, "inference", "key", id, "--json"); got != want {
				t.Errorf("key --json printed %q", got)
			}
			// The oracle writes the row, this build reads it.
			ok(s, oracleBin, "inference", "update", id, "--display-name", "By Rust", "--model", "r")
			if out := same(s, "inference", "get", id); !strings.Contains(out, "By Rust") {
				t.Errorf("lost the oracle's write: %s", out)
			}
			keys, err := os.ReadFile(s.Vars["AGHUB_TEST_CREDENTIAL_FILE"])
			if err != nil || !strings.Contains(string(keys), "abcdefgh") {
				t.Errorf("stored keys: %s %v", keys, err)
			}
		})
	}
}

// Both builds must leave the same schema and migration records.
func TestInferenceSchema(t *testing.T) {
	dump := func(create func(*sandbox)) string {
		s := newSandbox(t, tempBase(t), "s")
		create(s)
		db, err := sql.Open("sqlite", dbPath(s))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var out string
		if err := db.QueryRow(`SELECT
			(SELECT group_concat(type || ' ' || name || ' ' || coalesce(sql, ''), char(10)) FROM (SELECT * FROM sqlite_master ORDER BY name))
			|| (SELECT group_concat(version || description || success || hex(checksum) || (execution_time >= 0), char(10)) FROM _sqlx_migrations)
			|| (SELECT * FROM pragma_journal_mode) || (SELECT * FROM pragma_page_size)`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if want, got := dump(rustDB), dump(goDB); got != want {
		t.Errorf("schema differs\n--- rust\n%s\n--- go\n%s", want, got)
	}
}

func TestInferenceKeyFromStdin(t *testing.T) {
	s := withKeys(t)
	ok(s, goBin, "inference", "list")
	cmd := exec.Command(goBin, "inference", "add", "--latin-name", "a", "--display-name", "b", "--format", "anthropic", "--api-base-url", "c", "--api-key", "-")
	cmd.Stdin = strings.NewReader("  from-stdin-key \n")
	for name, value := range s.Vars {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	cmd.Env = append(cmd.Env, asCLI+"="+oracleVersion)
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "masked_key:   fr**********ey") {
		t.Fatalf("%v: %s", err, out)
	}
	keys, err := os.ReadFile(s.Vars["AGHUB_TEST_CREDENTIAL_FILE"])
	if err != nil || !strings.Contains(string(keys), `:"from-stdin-key"`) {
		t.Errorf("stored keys: %s %v", keys, err)
	}
}

func TestInferenceKeyNeverPrinted(t *testing.T) {
	const key = "sk-do-not-print-0123456789"
	s := withKeys(t)
	ok(s, goBin, "inference", "list")
	for _, args := range [][]string{
		{"-v", "--json", "inference", "add", "--latin-name", "a", "--display-name", "b", "--format", "anthropic", "--api-base-url", "c", "--api-key", key},
		{"-v", "inference", "add", "--latin-name", "a", "--display-name", "b", "--format", "anthropic", "--api-base-url", "c", "--api-key", key},
		{"-v", "inference", "update", "nope", "--api-key", key},
		{"-v", "inference", "list", "--json"},
	} {
		r := s.exec(goBin, args...)
		if strings.Contains(r.stdout+r.stderr, key) {
			t.Errorf("%q printed the key: %s%s", args[:4], r.stdout, r.stderr)
		}
	}
}
