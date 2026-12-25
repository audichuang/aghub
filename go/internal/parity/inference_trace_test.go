package parity

import (
	"context"
	"database/sql"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

var elapsed = regexp.MustCompile(`elapsed=\S+ elapsed_secs=\S+`)

// sorted drops what differs between two runs of one build: times, and the order
// of lines, since the oracle logs from sqlx's worker thread and its last SQL
// line and the final "Error:" race.
func sorted(r result) result {
	lines := strings.Split(elapsed.ReplaceAllString(r.stderr, "<ELAPSED>"), "\n")
	slices.Sort(lines)
	r.stderr = strings.Join(lines, "\n")
	return r
}

// sameStderr compares two runs including every line of stderr.
func sameStderr(t *testing.T, args []string, got, want result) {
	t.Helper()
	got, want = sorted(got), sorted(want)
	if got != want {
		t.Errorf("%q differs\n--- oracle: exit %d\n%s%s\n--- go: exit %d\n%s%s", args, want.code, want.stdout, want.stderr, got.code, got.stdout, got.stderr)
	}
}

func checkStderr(t *testing.T, c parityCase) {
	t.Helper()
	base := tempBase(t)
	one := func(name, bin string) result {
		s := newSandbox(t, base, name)
		if c.fixture != nil {
			c.fixture(s)
		}
		r := s.exec(bin, c.args...)
		s.wipe()
		r.stdout, r.stderr = s.normalize(r.stdout), s.normalize(r.stderr)
		return r
	}
	got := one("g", goBin)
	// That thread may also not be done when the oracle exits, so a line is
	// sometimes missing: take its fullest run of several. Go runs once.
	want := one("o", oracleBin)
	least := 1
	if slices.Contains(c.args, "-v") {
		least = 3 // Go must not pass by lacking a line one oracle run lost
	}
	for i := 1; i < least || i < 20 && sorted(got) != sorted(want); i++ {
		if r := one("o"+strconv.Itoa(i), oracleBin); strings.Count(r.stderr, "\n") > strings.Count(want.stderr, "\n") {
			want = r
		}
	}
	sameStderr(t, c.args, got, want)
}

// Under -v both builds print every SQL statement.
func TestInferenceTrace(t *testing.T) {
	full := seeded(rustDB)
	cases := []parityCase{
		{name: "create schema", args: line("-v inference list")},
		{name: "create schema json", args: line("--json inference list -v")},
		{name: "list", args: line("-v inference list"), fixture: full},
		{name: "get", args: line("-v inference get " + idB), fixture: full},
		{name: "get unknown text", args: line("-v inference get x"), fixture: full},
		{name: "get unknown", args: line("-v inference get x --json"), fixture: full},
		{name: "key unknown", args: line("-v inference key x"), fixture: full},
		{name: "update nothing", args: line("-v inference update " + idA), fixture: full},
		{name: "update all", args: line("-v inference update " + idB + " --latin-name gamma --display-name n --format anthropic --api-base-url u --preset p --model a --model b"), fixture: full},
		{name: "update model empty", args: []string{"-v", "inference", "update", idA, "--model", ""}, fixture: full},
		{name: "newer", args: line("-v inference list"), fixture: sqlCase(rustDB, "INSERT INTO _sqlx_migrations VALUES (10, 'x', 0, TRUE, X'00', 1)")},
		{name: "failing migration", args: line("-v inference list"), fixture: sqlCase(atLevel(2), "ALTER TABLE inference_providers ADD COLUMN masked_api_key TEXT")},
		{name: "failing write", args: line("-v inference update " + idA + " --model a"), fixture: sqlCase(full,
			"CREATE TRIGGER boom BEFORE INSERT ON inference_models BEGIN SELECT RAISE(ABORT, 'boom'); END")},
		{name: "not a database", args: line("-v inference list"), fixture: func(s *sandbox) { s.write(dbPath(s), strings.Repeat("garbage ", 40)) }},
	}
	for level := range 9 {
		cases = append(cases, parityCase{name: "level " + string(rune('0'+level)), args: line("-v inference list"), fixture: atLevel(level)})
	}
	// The one OS where the keyring can be made certainly unreachable.
	if runtime.GOOS == "linux" {
		for _, args := range []string{"-v inference key " + idA, "-v inference update " + idA + " --api-key k"} {
			cases = append(cases, parityCase{name: "no keyring " + args, args: line(args), fixture: func(s *sandbox) {
				full(s)
				s.Vars["DBUS_SESSION_BUS_ADDRESS"] = "unix:path=/nonexistent/aghub"
				s.Vars["AGHUB_TEST_NO_KEYRING"] = "1"
			}})
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkStderr(t, c) })
	}
}

// A statement that waits for a lock is reported as slow, without -v.
func TestInferenceLocked(t *testing.T) {
	for name, c := range map[string]struct {
		hold string
		args []string
	}{
		"write":  {"BEGIN EXCLUSIVE", line("inference update " + idA + " --display-name n --json")},
		"open":   {"PRAGMA locking_mode = EXCLUSIVE; BEGIN EXCLUSIVE", line("inference list --json")},
		"traced": {"BEGIN EXCLUSIVE", line("-v inference update " + idA + " --display-name n")},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSandbox(t, tempBase(t), "s")
			seeded(rustDB)(s)
			db, err := sql.Open("sqlite", dbPath(s))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			holder, err := db.Conn(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Close()
			if _, err := holder.ExecContext(context.Background(), c.hold); err != nil {
				t.Fatal(err)
			}
			var got, want result
			var both sync.WaitGroup // each waits five seconds, and writes nothing
			both.Go(func() { want = s.exec(oracleBin, c.args...) })
			both.Go(func() { got = s.exec(goBin, c.args...) })
			both.Wait()
			// The oracle may exit before its thread has logged the slow
			// statement; only the oracle is run again.
			for i := 0; i < 5 && !strings.Contains(want.stderr, "slow statement"); i++ {
				want = s.exec(oracleBin, c.args...)
			}
			if !strings.Contains(want.stderr, "slow statement") || want.code != 1 {
				t.Fatalf("the oracle was not locked out: %+v", want)
			}
			sameStderr(t, c.args, got, want)
		})
	}
}

// Rows and records whose types only an outside writer can produce, through a
// copy of the table that has lost its constraints.
func TestInferenceLooseColumns(t *testing.T) {
	loose := func(statements ...string) func(*sandbox) {
		return sqlCase(seeded(rustDB), append([]string{
			"CREATE TABLE copy AS SELECT * FROM inference_providers",
			"DROP TABLE inference_providers",
			"CREATE TABLE inference_providers (id, latin_name, display_name, format, api_base_url, preset, masked_api_key)",
			"INSERT INTO inference_providers SELECT id, latin_name, display_name, format, api_base_url, preset, masked_api_key FROM copy",
		}, statements...)...)
	}
	fixtures := map[string]func(*sandbox){
		"null model": sqlCase(seeded(rustDB), "DROP TABLE inference_models", "CREATE TABLE inference_models (provider_id, name)",
			"INSERT INTO inference_models VALUES ('"+idA+"', NULL), ('"+idA+"', 'm')"),
		"all null": loose("UPDATE inference_providers SET id = NULL, latin_name = NULL, display_name = NULL, api_base_url = NULL, preset = NULL, masked_api_key = NULL"),
	}
	for _, column := range []string{"id", "latin_name", "display_name", "format", "api_base_url", "preset", "masked_api_key"} {
		for kind, value := range map[string]string{"null": "NULL", "integer": "7", "real": "1.5"} {
			where := " WHERE latin_name = 'acme'"
			if column == "id" {
				where = " WHERE latin_name = 'beta'"
			}
			fixtures[kind+" "+column] = loose("UPDATE inference_providers SET " + column + " = " + value + where)
		}
	}
	for name, fixture := range fixtures {
		for _, args := range []string{"inference list --json", "inference list", "inference get " + idA, "inference update " + idA + " --display-name n --json"} {
			t.Run(name+" "+args, func(t *testing.T) { checkStderr(t, parityCase{args: line(args), fixture: fixture}) })
		}
	}
	for name, statement := range map[string]string{
		"null version":        "UPDATE _sqlx_migrations SET version = NULL WHERE version = 9",
		"text version":        "UPDATE _sqlx_migrations SET version = 'x' WHERE version = 9",
		"null dirty version":  "UPDATE _sqlx_migrations SET version = NULL, success = FALSE WHERE version = 9",
		"text dirty version":  "UPDATE _sqlx_migrations SET version = 'x', success = FALSE WHERE version = 9",
		"text checksum":       "UPDATE _sqlx_migrations SET checksum = 'x' WHERE version = 9",
		"integer checksum":    "UPDATE _sqlx_migrations SET checksum = 5 WHERE version = 9",
		"later wins on error": "UPDATE _sqlx_migrations SET checksum = 5 WHERE version > 7",
	} {
		t.Run(name, func(t *testing.T) {
			checkStderr(t, parityCase{args: line("inference list --json"), fixture: sqlCase(rustDB, statement)})
		})
	}
}

// SQLite reads a data directory that starts with "file:" as a URI, although the
// directory itself is created under the literal name.
func TestInferenceURIDataDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix only")
	}
	for name, dir := range map[string]func(s *sandbox) string{
		"absolute":       func(s *sandbox) string { return "file:" + filepath.ToSlash(s.Root) + "/u" },
		"existing":       func(s *sandbox) string { return "file:" + filepath.ToSlash(s.Project) },
		"relative":       func(*sandbox) string { return "file:u" },
		"escaped":        func(*sandbox) string { return "file:%2e" },
		"fragment":       func(*sandbox) string { return "file:db#x" },
		"unknown option": func(*sandbox) string { return "file:db?x=1" },
		"bad mode":       func(*sandbox) string { return "file:db?mode=memory" },
		"foreign host":   func(*sandbox) string { return "file://host/x" },
		"not a URI":      func(*sandbox) string { return "File:u" },
		"question mark":  func(*sandbox) string { return "a?b#c%20d" },
	} {
		t.Run(name, func(t *testing.T) {
			c := parityCase{args: line("inference list --json"), fixture: func(s *sandbox) {
				s.Dir = s.Project
				s.Vars["AGHUB_DATA_DIR"] = dir(s)
			}}
			checkStderr(t, c)
			c.args = line("-v inference list")
			checkStderr(t, c)
		})
	}
}
